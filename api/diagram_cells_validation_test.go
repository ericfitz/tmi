package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The cases file is shared with tmi-ux: both must agree on every case.
func TestDiagramValidationCases(t *testing.T) {
	raw, err := os.ReadFile("../api-schema/diagram-validation-cases.json")
	require.NoError(t, err)
	var cases []struct {
		Name  string          `json:"name"`
		Valid bool            `json:"valid"`
		Rule  string          `json:"rule"`
		Cells json.RawMessage `json:"cells"`
	}
	require.NoError(t, json.Unmarshal(raw, &cases))
	require.NotEmpty(t, cases)

	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			var cells []DfdDiagram_Cells_Item
			require.NoError(t, json.Unmarshal(tc.Cells, &cells))
			err := validateDiagramCells(cells)
			if tc.Valid {
				require.NoError(t, err)
				// The server's own re-encoding must stay valid.
				require.NoError(t, SanitizeDiagramCellMetadata(cells))
				for i := range cells {
					node, nodeErr := cells[i].AsNode()
					if shape, _ := cells[i].Discriminator(); shape != string(EdgeShapeFlow) {
						require.NoError(t, nodeErr)
						require.NoError(t, SafeFromNode(&cells[i], node))
					} else {
						edge, edgeErr := cells[i].AsEdge()
						require.NoError(t, edgeErr)
						require.NoError(t, SafeFromEdge(&cells[i], edge))
					}
				}
				require.NoError(t, validateDiagramCells(cells), "after re-encoding")
				return
			}
			var reqErr *RequestError
			require.ErrorAs(t, err, &reqErr)
			assert.Equal(t, http.StatusBadRequest, reqErr.Status)
			assert.Contains(t, reqErr.Message, tc.Rule+":")
			assert.True(t, strings.HasPrefix(reqErr.Message, "cell "), reqErr.Message)
		})
	}
}

// A diagram may hold 10,000 cells, all in one parent chain.
func TestValidateCellStructure_LongParentChain(t *testing.T) {
	const n = 10000
	id := func(i int) string { return fmt.Sprintf("22222222-2222-4222-8222-%012d", i) }
	chain := func(rootParent string) []DfdDiagram_Cells_Item {
		parts := make([]string, n)
		for i := range parts {
			parent := rootParent
			if i > 0 {
				parent = `"` + id(i-1) + `"`
			}
			parts[i] = `{"id":"` + id(i) + `","shape":"process","x":0,"y":0,"width":40,"height":30,"parent":` + parent + `}`
		}
		var cells []DfdDiagram_Cells_Item
		require.NoError(t, json.Unmarshal([]byte("["+strings.Join(parts, ",")+"]"), &cells))
		return cells
	}
	require.NoError(t, validateCellStructure(chain("null")))
	require.ErrorContains(t, validateCellStructure(chain(`"`+id(n-1)+`"`)), "parent_loop:")
}

func TestSanitizeDiagramCellMetadata_RejectsUndecodableCell(t *testing.T) {
	for name, body := range map[string]string{
		"node": `{"id":"not-a-uuid","shape":"process","x":0,"y":0,"width":40,"height":30}`,
		"edge": `{"id":"not-a-uuid","shape":"flow"}`,
	} {
		t.Run(name, func(t *testing.T) {
			var cell DfdDiagram_Cells_Item
			require.NoError(t, cell.UnmarshalJSON([]byte(body)))
			var reqErr *RequestError
			require.ErrorAs(t, SanitizeDiagramCellMetadata([]DfdDiagram_Cells_Item{cell}), &reqErr)
		})
	}
}

// diagramCells decodes a cells JSON array without validating it.
func diagramCells(t *testing.T, body string) []DfdDiagram_Cells_Item {
	t.Helper()
	var cells []DfdDiagram_Cells_Item
	require.NoError(t, json.Unmarshal([]byte(body), &cells))
	return cells
}

const (
	vNodeA = "33333333-3333-4333-8333-000000000001"
	vNodeB = "33333333-3333-4333-8333-000000000002"
	vEdge  = "33333333-3333-4333-8333-000000000003"

	flatNodeA     = `{"id":"` + vNodeA + `","shape":"process","x":1,"y":2,"width":120,"height":60}`
	flatNodeB     = `{"id":"` + vNodeB + `","shape":"store","x":200,"y":2,"width":120,"height":60}`
	edgeAB        = `{"id":"` + vEdge + `","shape":"flow","source":{"cell":"` + vNodeA + `"},"target":{"cell":"` + vNodeB + `"}}`
	validCells    = `[` + flatNodeA + `,` + flatNodeB + `,` + edgeAB + `]`
	danglingEdge  = `[` + flatNodeA + `,` + edgeAB + `]`
	mixedGeometry = `[{"id":"` + vNodeA + `","shape":"process","x":1,"y":2,"size":{"width":120,"height":60}}]`
	entityNode    = `[{"id":"` + vNodeA + `","shape":"process","x":1,"y":2,"width":120,"height":60,"data":{"_metadata":[{"key":"k","value":"a&#8203;b"}]}}]`
	unknownNode   = `[{"id":"` + vNodeA + `","shape":"process","x":1,"y":2,"width":120,"height":60,"bogus":1,"data":{"_metadata":[{"key":"k","value":"v"}]}}]`
)

// Route tests run behind the request validator, as in production.
func TestDiagramRoutesRejectMalformedCells(t *testing.T) {
	gin.SetMode(gin.TestMode)
	validator, err := SetupOpenAPIValidation()
	require.NoError(t, err)

	// setup stores a diagram holding cells and returns its URL and a router.
	setup := func(t *testing.T, cells string) (*gin.Engine, string, string) {
		t.Helper()
		tm, d := createTestThreatModelWithDiagram(t, setupThreatModelDiagramRouter(), "TM", "d", "Diagram", "d")
		id := d.Id.String()
		d.Cells = diagramCells(t, cells)
		require.NoError(t, DiagramStore.Update(context.Background(), id, d))

		handler := NewThreatModelDiagramHandler(NewWebSocketHubForTests())
		r := gin.New()
		r.Use(StrictJSONValidationMiddleware(), validator, func(c *gin.Context) {
			c.Set("userEmail", TestFixtures.OwnerUser)
			c.Set("userID", TestFixtures.OwnerUser)
			c.Set("userProvider", "test")
			c.Set("userIdP", "test")
		})
		r.PUT("/threat_models/:threat_model_id/diagrams/:diagram_id", func(c *gin.Context) {
			handler.UpdateDiagram(c, c.Param("threat_model_id"), c.Param("diagram_id"))
		})
		r.PATCH("/threat_models/:threat_model_id/diagrams/:diagram_id", func(c *gin.Context) {
			handler.PatchDiagram(c, c.Param("threat_model_id"), c.Param("diagram_id"))
		})
		return r, "/threat_models/" + tm.Id.String() + "/diagrams/" + id, id
	}
	send := func(r *gin.Engine, method, url, body string) *httptest.ResponseRecorder {
		contentType := "application/json"
		if method == http.MethodPatch {
			contentType = "application/json-patch+json"
		}
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	stored := func(t *testing.T, id string) string {
		t.Helper()
		d, err := DiagramStore.Get(id)
		require.NoError(t, err)
		raw, err := json.Marshal(d)
		require.NoError(t, err)
		return string(raw)
	}

	for name, req := range map[string]struct{ method, body, want string }{
		"PUT unknown member":                {http.MethodPut, `{"name":"D","type":"DFD-1.0.0","cells":` + unknownNode + `}`, "bogus"},
		"PUT mixed node geometry":           {http.MethodPut, `{"name":"D","type":"DFD-1.0.0","cells":` + mixedGeometry + `}`, "position and size"},
		"PATCH mixed node geometry":         {http.MethodPatch, `[{"op":"replace","path":"/cells","value":` + mixedGeometry + `}]`, "position and size"},
		"PUT edge to a missing node":        {http.MethodPut, `{"name":"D","type":"DFD-1.0.0","cells":` + danglingEdge + `}`, "edge_endpoint:"},
		"PUT hidden name as entity":         {http.MethodPut, `{"name":"a&#8203;b","type":"DFD-1.0.0","cells":` + validCells + `}`, "Unicode"},
		"PUT repeated member":               {http.MethodPut, `{"name":"D","type":"DFD-1.0.0","cells":[` + repeatedNode + `]}`, "duplicate key"},
		"PUT hidden character as entity":    {http.MethodPut, `{"name":"D","type":"DFD-1.0.0","cells":` + entityNode + `}`, "Unicode"},
		"PATCH unknown member":              {http.MethodPatch, `[{"op":"replace","path":"/cells","value":` + unknownNode + `}]`, "/cells"},
		"PATCH removes a node an edge uses": {http.MethodPatch, `[{"op":"remove","path":"/cells/1"}]`, "edge_endpoint:"},
	} {
		t.Run(name, func(t *testing.T) {
			r, url, id := setup(t, validCells)
			before := stored(t, id)
			w := send(r, req.method, url, req.body)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), req.want)
			assert.Equal(t, before, stored(t, id))
		})
	}

	t.Run("renaming a diagram with flat-form nodes", func(t *testing.T) {
		r, url, _ := setup(t, validCells)
		w := send(r, http.MethodPatch, url, `[{"op":"replace","path":"/name","value":"Renamed"}]`)
		assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	})
}

type restoreRecorder struct {
	DiagramStoreInterface
	restored bool
}

func (s *restoreRecorder) Restore(string) error {
	s.restored = true
	return errors.New("unused")
}

func TestRollbackDiagram_RejectsInvalidSnapshot(t *testing.T) {
	store := &restoreRecorder{}
	orig := DiagramStore
	defer func() { DiagramStore = orig }()
	DiagramStore = store

	id := uuid.New()
	snapshot, err := json.Marshal(DfdDiagram{Id: &id, Name: "d", Type: DfdDiagramTypeDFD100, Cells: diagramCells(t, danglingEdge)})
	require.NoError(t, err)

	_, err = (&AuditHandler{}).rollbackDiagram(context.Background(),
		&AuditEntryResponse{ObjectID: id.String(), ChangeType: "deleted"}, snapshot)

	var reqErr *RequestError
	require.ErrorAs(t, err, &reqErr)
	assert.Equal(t, http.StatusBadRequest, reqErr.Status)
	assert.False(t, store.restored)
}

func TestGormDiagramStore_RejectsMalformedCells(t *testing.T) {
	_, ds, _, tmID := setupStampedStores(t)
	created := createStampedDiagram(t, ds, tmID)
	id := created.Id.String()
	count := ds.Count()

	bad := created
	bad.Cells = diagramCells(t, danglingEdge)
	var reqErr *RequestError
	require.ErrorAs(t, ds.Update(context.Background(), id, bad), &reqErr)
	_, err := ds.CreateWithThreatModel(bad, tmID, nil)
	require.ErrorAs(t, err, &reqErr)

	got, err := ds.Get(id)
	require.NoError(t, err)
	assert.Empty(t, got.Cells)
	assert.Equal(t, count, ds.Count())
}

// A repeated member name makes the struct decode and the map decode disagree, so
// what would be checked is not what would be stored.
const repeatedNode = `{"id":"` + vNodeA + `","shape":"process","x":1,"y":2,"width":120,"height":60,` +
	`"attrs":{"text":{"text":"a\u202eb"}},"attrs":{},"data":{"_metadata":[]}}`

func TestValidateDiagramCells_Refuses(t *testing.T) {
	for name, tc := range map[string]struct{ cell, want string }{
		"repeated member":  {repeatedNode, "repeated member"},
		"invalid UTF-8":    {strings.Replace(flatNodeA, `"x":1`, `"x":1,"attrs":{"text":{"text":"a`+"\xff"+`b"}}`, 1), "UTF-8"},
		"submitted member": {strings.Replace(flatNodeA, `"x":1`, `"x":1,"secret-value":1`, 1), "undeclared member"},
	} {
		t.Run(name, func(t *testing.T) {
			var cell DfdDiagram_Cells_Item
			require.NoError(t, cell.UnmarshalJSON([]byte(tc.cell)))
			err := validateDiagramCells([]DfdDiagram_Cells_Item{cell})
			require.ErrorContains(t, err, tc.want)
			assert.NotContains(t, err.Error(), "secret-value")
		})
	}
	require.ErrorContains(t, validateDiagramCells(make([]DfdDiagram_Cells_Item, 10001)), "10000")
}
