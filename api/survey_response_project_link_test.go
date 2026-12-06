package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Setting a project link on a survey response (intake POST/PUT/PATCH, triage
// PATCH) requires membership in the project's team, like the threat model
// paths; a converted threat model inherits the link and the project-name
// fallback only when the converting reviewer passes the same check (#1269).

func TestValidateProjectLink(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupProjectLinkAuth(t)
	member := TestUserIdentity{Email: "m@tmi.local", ProviderID: "m", InternalUUID: ownerLinkUUID, IdP: "tmi"}
	stranger := triageTestUser("stranger")
	admin := triageTestUser("admin")
	installTriageMembership(t).grant(admin, GroupAdministrators)

	pid := func(s string) *uuid.UUID { u := uuid.MustParse(s); return &u }
	cases := []struct {
		name              string
		user              TestUserIdentity
		requested, stored *uuid.UUID
		wantStatus        int // 0 = allowed
	}{
		{"nil needs nothing", stranger, nil, pid(foreignProjectID), 0},
		{"unchanged needs nothing", stranger, pid(foreignProjectID), pid(foreignProjectID), 0},
		{"member may link", member, pid(linkProjectID), nil, 0},
		{"member may relink", member, pid(linkOtherProjectID), pid(linkProjectID), 0},
		{"stranger may not link", stranger, pid(linkProjectID), nil, http.StatusForbidden},
		{"member may not link a foreign project", member, pid(foreignProjectID), pid(linkProjectID), http.StatusForbidden},
		{"missing project looks the same as a foreign one", member, pid(missingProjectID), nil, http.StatusForbidden},
		{"admin may link any project", admin, pid(foreignProjectID), nil, 0},
		{"admin may not link a missing project", admin, pid(missingProjectID), nil, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := CreateTestGinContext("PUT", "/x")
			tc.user.SetContext(c)
			err := ValidateProjectLink(c, tc.requested, tc.stored)
			if tc.wantStatus == 0 {
				assert.NoError(t, err)
				return
			}
			var reqErr *RequestError
			require.ErrorAs(t, err, &reqErr)
			assert.Equal(t, tc.wantStatus, reqErr.Status)
		})
	}
}

func surveyLinkBody(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

func ownerLinkIdentity() TestUserIdentity {
	u := TestUsers.Owner
	u.InternalUUID = ownerLinkUUID
	return u
}

func TestIntakeSurveyResponse_ProjectLinkAuthz(t *testing.T) {
	gin.SetMode(gin.TestMode)
	owner := ownerLinkIdentity()

	t.Run("CreateForeignIsForbidden", func(t *testing.T) {
		setupProjectLinkAuth(t)
		respStore := newMockSurveyResponseStore()
		saveSurveyStores(t, newMockSurveyStore(), respStore)
		c, w := CreateTestGinContextWithBody("POST", "/intake/survey_responses", "application/json",
			surveyLinkBody(t, map[string]any{"survey_id": uuid.New().String(), "project_id": foreignProjectID}))
		owner.SetContext(c)
		(&Server{}).CreateIntakeSurveyResponse(c)
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		assert.Empty(t, respStore.responses, "a forbidden create must store nothing")
	})

	seed := func(t *testing.T) (*mockSurveyResponseStore, uuid.UUID, uuid.UUID) {
		t.Helper()
		setupProjectLinkAuth(t)
		respStore := newMockSurveyResponseStore()
		saveSurveyStores(t, nil, respStore)
		surveyID := uuid.New()
		responseID := seedSurveyResponse(respStore, surveyID, ResponseStatusDraft, owner.InternalUUID)
		respStore.accessMap[respStore.accessKey(responseID, owner.InternalUUID)] = AuthorizationRoleOwner
		linked := uuid.MustParse(linkProjectID)
		respStore.responses[responseID].ProjectId = &linked
		return respStore, surveyID, responseID
	}

	t.Run("PutForeignIsForbidden", func(t *testing.T) {
		respStore, surveyID, responseID := seed(t)
		c, w := CreateTestGinContextWithBody("PUT", fmt.Sprintf("/intake/survey_responses/%s", responseID), "application/json",
			surveyLinkBody(t, map[string]any{"survey_id": surveyID.String(), "project_id": foreignProjectID}))
		owner.SetContext(c)
		(&Server{}).UpdateIntakeSurveyResponse(c, responseID, UpdateIntakeSurveyResponseParams{})
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		assert.Equal(t, linkProjectID, respStore.responses[responseID].ProjectId.String())
	})

	t.Run("PatchForeignIsForbidden", func(t *testing.T) {
		respStore, _, responseID := seed(t)
		c, w := CreateTestGinContextWithBody("PATCH", fmt.Sprintf("/intake/survey_responses/%s", responseID), "application/json-patch+json",
			surveyLinkBody(t, []map[string]any{{"op": "replace", "path": "/project_id", "value": foreignProjectID}}))
		owner.SetContext(c)
		(&Server{}).PatchIntakeSurveyResponse(c, responseID, PatchIntakeSurveyResponseParams{})
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		assert.Equal(t, linkProjectID, respStore.responses[responseID].ProjectId.String())
	})

	t.Run("PatchMemberProjectIsAllowed", func(t *testing.T) {
		respStore, _, responseID := seed(t)
		c, w := CreateTestGinContextWithBody("PATCH", fmt.Sprintf("/intake/survey_responses/%s", responseID), "application/json-patch+json",
			surveyLinkBody(t, []map[string]any{{"op": "replace", "path": "/project_id", "value": linkOtherProjectID}}))
		owner.SetContext(c)
		(&Server{}).PatchIntakeSurveyResponse(c, responseID, PatchIntakeSurveyResponseParams{})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, linkOtherProjectID, respStore.responses[responseID].ProjectId.String())
	})
}

func TestTriagePatchSurveyResponse_ProjectLinkAuthz(t *testing.T) {
	f := newTriageFixture(t)
	setupProjectLinkAuth(t)

	c, w := CreateTestGinContextWithBody("PATCH", "/x", "application/json-patch+json",
		surveyLinkBody(t, []map[string]any{{"op": "replace", "path": "/project_id", "value": foreignProjectID}}))
	f.sr.SetContext(c)
	f.server.PatchTriageSurveyResponse(c, f.normalID)
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.Nil(t, f.respStore.responses[f.normalID].ProjectId)
}

// The project-name fallback is how a response pointing at another team's
// project would leak that project's name into a threat model the submitter
// owns; without linkProject neither the name nor the link is copied.
func TestCreateThreatModelFromResponse_ProjectLinkGate(t *testing.T) {
	origTMStore, origAnswerStore, origSurveyStore := ThreatModelStore, GlobalSurveyAnswerStore, GlobalSurveyStore
	origAsset, origDoc, origRepo := GlobalAssetRepository, GlobalDocumentRepository, GlobalRepositoryRepository
	t.Cleanup(func() {
		ThreatModelStore, GlobalSurveyAnswerStore, GlobalSurveyStore = origTMStore, origAnswerStore, origSurveyStore
		GlobalAssetRepository, GlobalDocumentRepository, GlobalRepositoryRepository = origAsset, origDoc, origRepo
	})
	ThreatModelStore = &MockThreatModelStore{data: make(map[string]ThreatModel)}
	GlobalSurveyAnswerStore = &mockSurveyAnswerStore{}
	GlobalSurveyStore = nil
	GlobalAssetRepository, GlobalDocumentRepository, GlobalRepositoryRepository = nil, nil, nil

	projectStore := newMockProjectStore()
	seedProjectInStore(projectStore, foreignProjectID, "Secret Foreign Project", foreignTeamID)
	saveTeamProjectStores(t, nil, projectStore)

	newResponse := func() *SurveyResponse {
		id, ready := uuid.New(), ResponseStatusReadyForReview
		pid := uuid.MustParse(foreignProjectID)
		return &SurveyResponse{
			Id: &id, SurveyId: uuid.New(), Status: &ready, ProjectId: &pid,
			Owner: &User{PrincipalType: UserPrincipalTypeUser, Provider: "tmi", ProviderId: "alice-provider-id", Email: "alice@example.com"},
		}
	}

	t.Run("WithoutLinkAccess", func(t *testing.T) {
		tm, err := createThreatModelFromResponse(t.Context(), newResponse(), nil, false)
		require.NoError(t, err)
		assert.Nil(t, tm.ProjectId, "no link without project access")
		assert.False(t, strings.Contains(tm.Name, "Secret Foreign Project"), "project name leaked into %q", tm.Name)
	})

	t.Run("WithLinkAccess", func(t *testing.T) {
		tm, err := createThreatModelFromResponse(t.Context(), newResponse(), nil, true)
		require.NoError(t, err)
		require.NotNil(t, tm.ProjectId)
		assert.Equal(t, foreignProjectID, tm.ProjectId.String())
		assert.Contains(t, tm.Name, "Secret Foreign Project")
	})
}
