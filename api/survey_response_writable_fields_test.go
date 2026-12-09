package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Regression tests for #1307: the intake create and PUT handlers bound
// ui_state and project_id from the body but never copied them into the entity
// they stored, so every draft autosave nulled both.

func TestUpdateIntakeSurveyResponse_StoresUIStateAndProjectID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{}
	respStore := newMockSurveyResponseStore()
	saveSurveyStores(t, nil, respStore)

	surveyID := uuid.New()
	responseID := seedSurveyResponse(respStore, surveyID, ResponseStatusDraft, TestUsers.Owner.InternalUUID)
	respStore.accessMap[respStore.accessKey(responseID, TestUsers.Owner.InternalUUID)] = AuthorizationRoleOwner
	projectID := seedOwnerProjectLink(t)

	bodyBytes, err := json.Marshal(map[string]any{
		"survey_id":  surveyID.String(),
		"answers":    map[string]any{"q1": "a"},
		"ui_state":   map[string]any{"currentPageNo": 2},
		"project_id": projectID.String(),
	})
	require.NoError(t, err)
	c, w := CreateTestGinContextWithBody("PUT", fmt.Sprintf("/intake/survey_responses/%s", responseID), "application/json", bodyBytes)
	TestUsers.Owner.SetContext(c)

	server.UpdateIntakeSurveyResponse(c, responseID, UpdateIntakeSurveyResponseParams{})

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got SurveyResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.NotNil(t, got.UiState, "ui_state must survive the PUT")
	assert.Equal(t, float64(2), (*got.UiState)["currentPageNo"])
	require.NotNil(t, got.ProjectId, "project_id must survive the PUT")
	assert.Equal(t, projectID, *got.ProjectId)

	stored := respStore.responses[responseID]
	require.NotNil(t, stored.UiState)
	require.NotNil(t, stored.ProjectId)
	assert.Equal(t, projectID, *stored.ProjectId)
}

func TestCreateIntakeSurveyResponse_StoresUIStateAndProjectID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{}
	respStore := newMockSurveyResponseStore()
	saveSurveyStores(t, newMockSurveyStore(), respStore)
	projectID := seedOwnerProjectLink(t)

	bodyBytes, err := json.Marshal(map[string]any{
		"survey_id":  uuid.New().String(),
		"ui_state":   map[string]any{"currentPageNo": 3},
		"project_id": projectID.String(),
	})
	require.NoError(t, err)
	c, w := CreateTestGinContextWithBody("POST", "/intake/survey_responses", "application/json", bodyBytes)
	TestUsers.Owner.SetContext(c)

	server.CreateIntakeSurveyResponse(c)

	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var got SurveyResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.NotNil(t, got.UiState, "ui_state must survive the create")
	assert.Equal(t, float64(3), (*got.UiState)["currentPageNo"])
	require.NotNil(t, got.ProjectId, "project_id must survive the create")
	assert.Equal(t, projectID, *got.ProjectId)
}

// seedOwnerProjectLink seeds a project in a team TestUsers.Owner belongs to,
// so the project-link check (ValidateProjectLink) lets the owner set it.
func seedOwnerProjectLink(t *testing.T) uuid.UUID {
	t.Helper()
	db := setupTestTeamAuthDB(t)
	seedTeamAuthData(t, db, testTeamID, TestUsers.Owner.InternalUUID)
	seedProjectAuthData(t, db, testProjectID, testTeamID)
	return uuid.MustParse(testProjectID)
}
