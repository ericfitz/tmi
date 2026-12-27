package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/ericfitz/tmi/internal/dberrors"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #1388: every successful diagram write increases version by exactly 1.
func TestGormDiagramStore_EveryWriteBumpsVersionOnce(t *testing.T) {
	ctx := context.Background()
	_, ds, _, tmID := setupStampedStores(t)
	d := createStampedDiagram(t, ds, tmID)
	id := d.Id.String()
	version := func() int32 {
		got, err := ds.Get(id)
		require.NoError(t, err)
		return *got.Version
	}

	require.NoError(t, ds.Update(ctx, id, d))
	assert.EqualValues(t, 2, version(), "unversioned write")

	v, err := ds.UpdateWithVersion(ctx, id, d, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 3, v)
	assert.EqualValues(t, 3, version(), "versioned write")

	require.ErrorIs(t, ds.Update(ctx, uuid.NewString(), d), ErrDiagramNotFound)
}

func TestDiagramSave_VersionContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tmStore, ds, user, tmID := setupStampedStores(t)
	origTM, origDiagram := ThreatModelStore, DiagramStore
	t.Cleanup(func() { ThreatModelStore, DiagramStore = origTM, origDiagram })
	ThreatModelStore, DiagramStore = tmStore, ds

	hub := NewWebSocketHubForTests()
	h := NewThreatModelDiagramHandler(hub)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("userEmail", string(user.Email))
		c.Set("userID", user.ProviderUserID.String)
		c.Set("userProvider", string(user.Provider))
	})
	r.PUT("/threat_models/:threat_model_id/diagrams/:diagram_id", func(c *gin.Context) {
		h.UpdateDiagram(c, c.Param("threat_model_id"), c.Param("diagram_id"))
	})
	r.PATCH("/threat_models/:threat_model_id/diagrams/:diagram_id", func(c *gin.Context) {
		h.PatchDiagram(c, c.Param("threat_model_id"), c.Param("diagram_id"))
	})
	send := func(method, id, ifMatch, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/threat_models/"+tmID+"/diagrams/"+id, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	r.POST("/threat_models/:threat_model_id/diagrams", func(c *gin.Context) {
		h.CreateDiagram(c, c.Param("threat_model_id"))
	})
	const put = `{"name":"put","type":"DFD-1.0.0","cells":[]}`
	const patch = `[{"op":"replace","path":"/name","value":"patched"}]`

	t.Run("body and ETag carry the new version", func(t *testing.T) {
		id := createStampedDiagram(t, ds, tmID).Id.String()
		for i, tc := range []struct{ method, ifMatch, body string }{
			{http.MethodPut, `"1"`, put},
			{http.MethodPut, "", put},
			{http.MethodPatch, `"3"`, patch},
			{http.MethodPatch, "", patch},
		} {
			w := send(tc.method, id, tc.ifMatch, tc.body)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var got DfdDiagram
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
			require.NotNil(t, got.Version)
			assert.EqualValues(t, i+2, *got.Version, "%s %q", tc.method, tc.ifMatch)
			assert.Equal(t, fmt.Sprintf(`"%d"`, i+2), w.Header().Get("ETag"))
		}
	})

	t.Run("create returns version 1", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/threat_models/"+tmID+"/diagrams", strings.NewReader(`{"name":"new","type":"DFD-1.0.0"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var got DfdDiagram
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.NotNil(t, got.Version)
		assert.EqualValues(t, 1, *got.Version)
	})

	t.Run("rollback returns the stored version", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
		rollback := func(id string, change string, snapshot []byte) {
			entry := &AuditEntryResponse{ObjectID: id, ThreatModelID: tmID, ObjectType: models.ObjectTypeDiagram, ChangeType: change}
			restored, err := (&AuditHandler{}).performRollback(c, entry, snapshot)
			require.NoError(t, err)
			got, err := ds.Get(restored["id"].(string))
			require.NoError(t, err)
			assert.EqualValues(t, *got.Version, restored["version"], change)
		}
		d := createStampedDiagram(t, ds, tmID)
		id := d.Id.String()
		version := int32(99)
		d.Version = &version
		snapshot, err := json.Marshal(d)
		require.NoError(t, err)
		require.NoError(t, ds.Update(context.Background(), id, d))
		rollback(id, models.ChangeTypeUpdated, snapshot) // update
		require.NoError(t, ds.SoftDelete(context.Background(), id))
		rollback(id, models.ChangeTypeDeleted, snapshot) // undelete, then update
		require.NoError(t, ds.HardDelete(id))
		// Recreate: the row gets a new ID (not this issue), so only the
		// reported version can be checked here.
		entry := &AuditEntryResponse{ObjectID: id, ThreatModelID: tmID, ObjectType: models.ObjectTypeDiagram, ChangeType: models.ChangeTypeDeleted}
		restored, err := (&AuditHandler{}).performRollback(c, entry, snapshot)
		require.NoError(t, err)
		assert.EqualValues(t, 1, restored["version"], "recreate")
	})

	t.Run("live edit makes the old version stale", func(t *testing.T) {
		id := createStampedDiagram(t, ds, tmID).Id.String()
		cellID := uuid.New()
		node, err := CreateNode(cellID.String(), NodeShapeProcess, 10, 10, 120, 80)
		require.NoError(t, err)
		_, err = hub.ApplyDiagramOperation(id, CellPatchOperation{Type: cellOperationTypePatch,
			Cells: []CellOperation{{ID: cellID.String(), Operation: "add", Data: &node}}})
		require.NoError(t, err)

		for method, body := range map[string]string{http.MethodPut: put, http.MethodPatch: patch} {
			w := send(method, id, `"1"`, body)
			assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), `"version_mismatch"`)
		}
		got, err := ds.Get(id)
		require.NoError(t, err)
		assert.Len(t, got.Cells, 1)
	})
}

type failingDiagramStore struct {
	DiagramStoreInterface
	err error
}

func (s failingDiagramStore) UpdateWithVersion(context.Context, string, DfdDiagram, int) (int, error) {
	return 0, s.err
}

func (s failingDiagramStore) Update(context.Context, string, DfdDiagram) error { return s.err }

// The rollback operation documents 503 and 404, and no 409.
func TestAuditRollback_MapsStoreErrors(t *testing.T) {
	orig := DiagramStore
	t.Cleanup(func() { DiagramStore = orig })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	id := uuid.New()
	snapshot, err := json.Marshal(DfdDiagram{Id: &id, Name: "d", Type: DfdDiagramTypeDFD100, Cells: []DfdDiagram_Cells_Item{}})
	require.NoError(t, err)

	for storeErr, status := range map[error]int{
		ErrVersionMismatch:    http.StatusServiceUnavailable,
		dberrors.ErrTransient: http.StatusServiceUnavailable,
		ErrDiagramNotFound:    http.StatusNotFound,
	} {
		DiagramStore = failingDiagramStore{err: storeErr}
		_, err = (&AuditHandler{}).performRollback(c, &AuditEntryResponse{ObjectID: id.String(),
			ObjectType: models.ObjectTypeDiagram, ChangeType: models.ChangeTypeUpdated}, snapshot)
		var reqErr *RequestError
		require.ErrorAs(t, err, &reqErr, "%v", storeErr)
		assert.Equal(t, status, reqErr.Status, "%v", storeErr)
	}
}
