package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
