package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// project_id is part of ThreatModelInput, so POST sets it and PUT replaces it
// (write-semantics rule 5): sending it keeps or changes it, and omitting it,
// null or "" clears it. PUT used to drop it on every call (#1269).

func sendThreatModelJSON(t *testing.T, r *gin.Engine, method, path string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req, err := http.NewRequest(method, path, bytes.NewBuffer(raw))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeThreatModel(t *testing.T, w *httptest.ResponseRecorder) ThreatModel {
	t.Helper()
	var tm ThreatModel
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &tm))
	return tm
}

func storedProjectID(t *testing.T, id string) *string {
	t.Helper()
	stored, err := ThreatModelStore.Get(id)
	require.NoError(t, err)
	if stored.ProjectId == nil {
		return nil
	}
	s := stored.ProjectId.String()
	return &s
}

func TestCreateThreatModel_SetsProjectID(t *testing.T) {
	r := setupThreatModelRouter()
	projectID := uuid.New().String()

	w := sendThreatModelJSON(t, r, http.MethodPost, "/threat_models", map[string]any{
		"name":       "Project link on create",
		"project_id": projectID,
	})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	created := decodeThreatModel(t, w)
	require.NotNil(t, created.ProjectId, "response must carry project_id")
	assert.Equal(t, projectID, created.ProjectId.String())
	stored := storedProjectID(t, created.Id.String())
	require.NotNil(t, stored, "store must keep project_id")
	assert.Equal(t, projectID, *stored)
}

func TestUpdateThreatModel_ProjectIDReplaceSemantics(t *testing.T) {
	projectID := uuid.New().String()
	otherProjectID := uuid.New().String()

	setup := func(t *testing.T) (*gin.Engine, string) {
		t.Helper()
		r := setupThreatModelRouter()
		w := sendThreatModelJSON(t, r, http.MethodPost, "/threat_models", map[string]any{
			"name":       "Project link on PUT",
			"project_id": projectID,
		})
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		return r, decodeThreatModel(t, w).Id.String()
	}

	t.Run("SentValueIsKept", func(t *testing.T) {
		r, id := setup(t)
		w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, map[string]any{
			"name":       "Renamed",
			"project_id": projectID,
		})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		got := decodeThreatModel(t, w)
		require.NotNil(t, got.ProjectId, "PUT that sends project_id must keep it")
		assert.Equal(t, projectID, got.ProjectId.String())
		stored := storedProjectID(t, id)
		require.NotNil(t, stored)
		assert.Equal(t, projectID, *stored)
	})

	t.Run("SentValueChangesIt", func(t *testing.T) {
		r, id := setup(t)
		w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, map[string]any{
			"name":       "Moved",
			"project_id": otherProjectID,
		})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		stored := storedProjectID(t, id)
		require.NotNil(t, stored)
		assert.Equal(t, otherProjectID, *stored)
	})

	for name, body := range map[string]map[string]any{
		"OmittedClears":     {"name": "Unlinked"},
		"NullClears":        {"name": "Unlinked", "project_id": nil},
		"EmptyStringClears": {"name": "Unlinked", "project_id": ""},
	} {
		t.Run(name, func(t *testing.T) {
			r, id := setup(t)
			w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, body)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Nil(t, decodeThreatModel(t, w).ProjectId)
			assert.Nil(t, storedProjectID(t, id))
		})
	}

	t.Run("MalformedIsRejected", func(t *testing.T) {
		r, id := setup(t)
		w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, map[string]any{
			"name":       "Bad link",
			"project_id": "not-a-uuid",
		})
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		stored := storedProjectID(t, id)
		require.NotNil(t, stored, "a rejected PUT must not touch the stored project_id")
		assert.Equal(t, projectID, *stored)
	})
}
