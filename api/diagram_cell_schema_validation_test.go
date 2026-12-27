package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #1219: a diagram stored with an edge whose data._metadata holds
// {"key":"port","value":""} (Metadata.value has minLength 1) could never be
// saved again, because PATCH validates cells against the schema and the write
// path that stored them did not. Every cell write path must apply the same
// constraint.

// edgeWithMetadata builds a flow edge carrying the given _metadata entries.
func edgeWithMetadata(t *testing.T, id string, md []Metadata) DfdDiagram_Cells_Item {
	t.Helper()
	item, err := CreateEdge(id, EdgeShapeFlow, uuid.New().String(), uuid.New().String())
	require.NoError(t, err)
	edge, err := item.AsEdge()
	require.NoError(t, err)
	edge.Data = &CellData{UnderscoreMetadata: &md}
	require.NoError(t, SafeFromEdge(&item, edge))
	return item
}

var emptyPortMetadata = []Metadata{
	{Key: "protocol", Value: "internal"},
	{Key: "port", Value: ""},
}

func TestValidateCellSchema(t *testing.T) {
	id := uuid.New().String()

	t.Run("rejects empty metadata value", func(t *testing.T) {
		err := validateCellSchema(edgeWithMetadata(t, id, emptyPortMetadata))
		require.Error(t, err)
	})

	t.Run("accepts valid edge", func(t *testing.T) {
		err := validateCellSchema(edgeWithMetadata(t, id, []Metadata{{Key: "port", Value: "443"}}))
		require.NoError(t, err)
	})

	t.Run("accepts valid node", func(t *testing.T) {
		node, err := CreateNode(id, NodeShapeProcess, 10, 10, 120, 80)
		require.NoError(t, err)
		require.NoError(t, validateCellSchema(node))
	})

	t.Run("rejects unknown shape", func(t *testing.T) {
		var item DfdDiagram_Cells_Item
		require.NoError(t, item.UnmarshalJSON([]byte(`{"id":"`+id+`","shape":"bogus"}`)))
		require.Error(t, validateCellSchema(item))
	})
}

// TestOpenAPIValidation_PutDiagramRejectsEmptyMetadataValue pins the REST PUT
// path, which the OpenAPI request validator already covers.
func TestOpenAPIValidation_PutDiagramRejectsEmptyMetadataValue(t *testing.T) {
	gin.SetMode(gin.TestMode)
	validator, err := SetupOpenAPIValidation()
	require.NoError(t, err)
	r := gin.New()
	r.Use(validator)
	r.PUT("/threat_models/:threat_model_id/diagrams/:diagram_id", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{}) })

	edge := edgeWithMetadata(t, uuid.New().String(), emptyPortMetadata)
	cellJSON, err := edge.MarshalJSON()
	require.NoError(t, err)
	body := `{"name":"D","type":"DFD-1.0.0","cells":[` + string(cellJSON) + `]}`

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/threat_models/"+testUUID1+"/diagrams/"+uuid.New().String(), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
}

// The contract accepts what the tmi-ux editor produces.
func TestCellSchemaAcceptsEditorOutput(t *testing.T) {
	decode := func(t *testing.T, body string) DfdDiagram_Cells_Item {
		t.Helper()
		var item DfdDiagram_Cells_Item
		require.NoError(t, item.UnmarshalJSON([]byte(body)))
		return item
	}
	id := uuid.New().String()
	node := func(extra string) string {
		return `{"id":"` + id + `","shape":"process","position":{"x":1,"y":2},` + extra + `}`
	}

	t.Run("multi-line edge label", func(t *testing.T) {
		item := decode(t, `{"id":"`+id+`","shape":"flow","source":{"cell":"`+uuid.New().String()+
			`"},"target":{"cell":"`+uuid.New().String()+`"},"labels":[{"attrs":{"text":{"text":"a\nb"}}}]}`)
		require.NoError(t, validateCellSchema(item))
		_, err := item.AsEdge()
		require.NoError(t, err)
	})

	t.Run("port label survives metadata sanitizing", func(t *testing.T) {
		cells := []DfdDiagram_Cells_Item{decode(t, node(`"size":{"width":80,"height":60},`+
			`"data":{"_metadata":[{"key":"k","value":"v"}]},`+
			`"ports":{"items":[{"id":"p1","group":"in","label":{"text":"p","position":{"name":"outside"}}}]}`))}
		require.NoError(t, validateCellSchema(cells[0]))
		require.NoError(t, SanitizeDiagramCellMetadata(cells))
		raw, err := cells[0].MarshalJSON()
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"label":{"position":{"name":"outside"},"text":"p"}`)
	})
}
