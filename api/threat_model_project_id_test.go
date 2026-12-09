package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// project_id is part of ThreatModelInput, so POST sets it and PUT replaces it
// (write-semantics rule 5): sending it keeps or changes it, and omitting it,
// null or "" clears it. PUT used to drop it on every call (#1269). Setting a
// new value requires membership in the project's team (ValidateProjectLink).

const (
	// The test owner (TestFixtures.OwnerUser, internal UUID ownerLinkUUID)
	// belongs to linkTeamID, which holds linkProjectID and linkOtherProjectID.
	// foreignProjectID belongs to a team the owner is not in.
	ownerLinkUUID      = "owner-link-internal-uuid"
	linkTeamID         = "44444444-4444-4444-4444-444444444444"
	foreignTeamID      = "55555555-5555-5555-5555-555555555555"
	linkProjectID      = "6666aaaa-6666-4666-8666-66666666aaaa"
	linkOtherProjectID = "77777777-7777-4777-8777-777777777777"
	foreignProjectID   = "88888888-8888-4888-8888-888888888888"
	missingProjectID   = "99999999-9999-4999-8999-999999999999"
)

// setupProjectLinkAuth seeds the team auth tables: the owner is a member of
// linkTeamID only.
func setupProjectLinkAuth(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupTestTeamAuthDB(t)
	seedTeamAuthData(t, db, linkTeamID, ownerLinkUUID)
	require.NoError(t, db.Create(&models.TeamRecord{
		ID: models.DBVarchar(foreignTeamID), Name: "Foreign Team", CreatedByInternalUUID: "someone-else",
	}).Error)
	seedProjectAuthData(t, db, linkProjectID, linkTeamID)
	seedProjectAuthData(t, db, linkOtherProjectID, linkTeamID)
	seedProjectAuthData(t, db, foreignProjectID, foreignTeamID)
	return db
}

// setupThreatModelRouterWithInternalUUID mirrors setupThreatModelRouterWithUser
// and also sets userInternalUUID, which the project-link check reads.
func setupThreatModelRouterWithInternalUUID(userName, internalUUID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	InitTestFixtures()
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("userEmail", userName)
		c.Set("userID", userName)
		c.Set("userProvider", "test")
		c.Set("userIdP", "test")
		if internalUUID != "" {
			c.Set("userInternalUUID", internalUUID)
		}
		c.Next()
	})
	r.Use(ThreatModelMiddleware())
	handler := NewThreatModelHandler(NewWebSocketHubForTests())
	r.POST("/threat_models", handler.CreateThreatModel)
	r.GET("/threat_models/:threat_model_id", handler.GetThreatModelByID)
	r.PUT("/threat_models/:threat_model_id", handler.UpdateThreatModel)
	r.PATCH("/threat_models/:threat_model_id", handler.PatchThreatModel)
	return r
}

func sendThreatModelJSON(t *testing.T, r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req, err := http.NewRequest(method, path, bytes.NewBuffer(raw))
	require.NoError(t, err)
	if method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/json-patch+json")
	} else {
		req.Header.Set("Content-Type", "application/json")
	}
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

func ownerLinkRouter() *gin.Engine {
	InitTestFixtures()
	return setupThreatModelRouterWithInternalUUID(TestFixtures.OwnerUser, ownerLinkUUID)
}

func TestCreateThreatModel_ProjectID(t *testing.T) {
	setupProjectLinkAuth(t)
	r := ownerLinkRouter()

	t.Run("MemberProjectIsSet", func(t *testing.T) {
		w := sendThreatModelJSON(t, r, http.MethodPost, "/threat_models", map[string]any{
			"name": "Project link on create", "project_id": linkProjectID,
		})
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		created := decodeThreatModel(t, w)
		require.NotNil(t, created.ProjectId, "response must carry project_id")
		assert.Equal(t, linkProjectID, created.ProjectId.String())
		stored := storedProjectID(t, created.Id.String())
		require.NotNil(t, stored, "store must keep project_id")
		assert.Equal(t, linkProjectID, *stored)
	})

	// A project the caller cannot access and one that does not exist get the
	// same 403, so the check is not an existence oracle.
	for name, pid := range map[string]string{"ForeignProjectIsForbidden": foreignProjectID, "MissingProjectIsForbidden": missingProjectID} {
		t.Run(name, func(t *testing.T) {
			w := sendThreatModelJSON(t, r, http.MethodPost, "/threat_models", map[string]any{
				"name": "Bad link", "project_id": pid,
			})
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		})
	}

	t.Run("NoInternalUUIDIsForbidden", func(t *testing.T) {
		bare := setupThreatModelRouterWithInternalUUID(TestFixtures.OwnerUser, "")
		w := sendThreatModelJSON(t, bare, http.MethodPost, "/threat_models", map[string]any{
			"name": "No identity", "project_id": linkProjectID,
		})
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	})
}

func TestUpdateThreatModel_ProjectIDReplaceSemantics(t *testing.T) {
	setup := func(t *testing.T) (*gin.Engine, *gorm.DB, string) {
		t.Helper()
		db := setupProjectLinkAuth(t)
		r := ownerLinkRouter()
		w := sendThreatModelJSON(t, r, http.MethodPost, "/threat_models", map[string]any{
			"name": "Project link on PUT", "project_id": linkProjectID,
		})
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		return r, db, decodeThreatModel(t, w).Id.String()
	}

	t.Run("SentValueIsKept", func(t *testing.T) {
		r, _, id := setup(t)
		w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, map[string]any{
			"name": "Renamed", "project_id": linkProjectID,
		})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		got := decodeThreatModel(t, w)
		require.NotNil(t, got.ProjectId, "PUT that sends project_id must keep it")
		assert.Equal(t, linkProjectID, got.ProjectId.String())
		stored := storedProjectID(t, id)
		require.NotNil(t, stored)
		assert.Equal(t, linkProjectID, *stored)
	})

	t.Run("SentValueChangesIt", func(t *testing.T) {
		r, _, id := setup(t)
		w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, map[string]any{
			"name": "Moved", "project_id": linkOtherProjectID,
		})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		stored := storedProjectID(t, id)
		require.NotNil(t, stored)
		assert.Equal(t, linkOtherProjectID, *stored)
	})

	for name, body := range map[string]map[string]any{
		"OmittedClears":     {"name": "Unlinked"},
		"NullClears":        {"name": "Unlinked", "project_id": nil},
		"EmptyStringClears": {"name": "Unlinked", "project_id": ""},
	} {
		t.Run(name, func(t *testing.T) {
			r, _, id := setup(t)
			w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, body)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Nil(t, decodeThreatModel(t, w).ProjectId)
			assert.Nil(t, storedProjectID(t, id))
		})
	}

	t.Run("MalformedIsRejected", func(t *testing.T) {
		r, _, id := setup(t)
		w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, map[string]any{
			"name": "Bad link", "project_id": "not-a-uuid",
		})
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		stored := storedProjectID(t, id)
		require.NotNil(t, stored, "a rejected PUT must not touch the stored project_id")
		assert.Equal(t, linkProjectID, *stored)
	})

	t.Run("ForeignProjectIsForbidden", func(t *testing.T) {
		r, _, id := setup(t)
		w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, map[string]any{
			"name": "Bad link", "project_id": foreignProjectID,
		})
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		stored := storedProjectID(t, id)
		require.NotNil(t, stored)
		assert.Equal(t, linkProjectID, *stored)
	})

	// Keeping or clearing a link needs no project access: a writer who left
	// the team (or never joined it) can still edit the threat model.
	t.Run("UnchangedValueNeedsNoMembership", func(t *testing.T) {
		r, db, id := setup(t)
		require.NoError(t, db.Where("user_internal_uuid = ?", ownerLinkUUID).Delete(&models.TeamMemberRecord{}).Error)
		w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, map[string]any{
			"name": "Still linked", "project_id": linkProjectID,
		})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		stored := storedProjectID(t, id)
		require.NotNil(t, stored)
		assert.Equal(t, linkProjectID, *stored)
	})

	t.Run("UnchangedValueComparesUUIDsNotStrings", func(t *testing.T) {
		r, db, id := setup(t)
		require.NoError(t, db.Where("user_internal_uuid = ?", ownerLinkUUID).Delete(&models.TeamMemberRecord{}).Error)
		w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, map[string]any{
			"name": "Still linked", "project_id": strings.ToUpper(linkProjectID),
		})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	})

	t.Run("ClearingNeedsNoMembership", func(t *testing.T) {
		r, db, id := setup(t)
		require.NoError(t, db.Where("user_internal_uuid = ?", ownerLinkUUID).Delete(&models.TeamMemberRecord{}).Error)
		w := sendThreatModelJSON(t, r, http.MethodPut, "/threat_models/"+id, map[string]any{"name": "Unlinked"})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Nil(t, storedProjectID(t, id))
	})
}

func TestPatchThreatModel_ProjectIDLink(t *testing.T) {
	setup := func(t *testing.T) (*gin.Engine, string) {
		t.Helper()
		setupProjectLinkAuth(t)
		r := ownerLinkRouter()
		w := sendThreatModelJSON(t, r, http.MethodPost, "/threat_models", map[string]any{"name": "Project link on PATCH"})
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		return r, decodeThreatModel(t, w).Id.String()
	}
	patch := func(value any) []map[string]any {
		return []map[string]any{{"op": "replace", "path": "/project_id", "value": value}}
	}

	t.Run("MemberProjectIsSet", func(t *testing.T) {
		r, id := setup(t)
		w := sendThreatModelJSON(t, r, http.MethodPatch, "/threat_models/"+id, patch(linkProjectID))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		stored := storedProjectID(t, id)
		require.NotNil(t, stored)
		assert.Equal(t, linkProjectID, *stored)
	})

	for name, pid := range map[string]string{"ForeignProjectIsForbidden": foreignProjectID, "MissingProjectIsForbidden": missingProjectID} {
		t.Run(name, func(t *testing.T) {
			r, id := setup(t)
			w := sendThreatModelJSON(t, r, http.MethodPatch, "/threat_models/"+id, patch(pid))
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.Nil(t, storedProjectID(t, id))
		})
	}
}
