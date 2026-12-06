package workflows

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/ericfitz/tmi/test/integration/framework"
)

// TestSurveyResponseWorkflow covers the full survey response lifecycle:
// - POST /admin/surveys (setup: create survey)
// - POST /intake/survey_responses (CreateIntakeSurveyResponse)
// - GET /intake/survey_responses (ListIntakeSurveyResponses)
// - GET /intake/survey_responses/{survey_response_id} (GetIntakeSurveyResponse)
// - PUT /intake/survey_responses/{survey_response_id} (UpdateIntakeSurveyResponse)
// - PATCH /intake/survey_responses/{survey_response_id} (PatchIntakeSurveyResponse)
// - DELETE /intake/survey_responses/{survey_response_id} (DeleteIntakeSurveyResponse)
// - GET /triage/survey_responses (ListTriageSurveyResponses)
// - GET /triage/survey_responses/{survey_response_id} (GetTriageSurveyResponse)
// - PATCH /triage/survey_responses/{survey_response_id} (PatchTriageSurveyResponse)
//
// Total: 10 operations
// confidentialReviewersGroupUUID is the well-known UUID of the built-in
// Confidential Project Reviewers group.
const confidentialReviewersGroupUUID = "00000000-0000-0000-0000-000000000003"

// newReviewerClient authenticates userID and adds that user to the given
// built-in group in the server's database. Group membership is resolved per
// request, so no re-authentication is needed.
func newReviewerClient(t *testing.T, serverURL, userID, groupUUID string) *framework.IntegrationClient {
	t.Helper()
	tokens, err := framework.AuthenticateUser(userID)
	framework.AssertNoError(t, err, "Authentication failed for "+userID)
	c, err := framework.NewClient(serverURL, tokens)
	framework.AssertNoError(t, err, "Failed to create client for "+userID)

	db, err := framework.NewDevDatabase()
	framework.AssertNoError(t, err, "Failed to open database")
	defer db.Close()
	userUUID, err := db.QueryString(fmt.Sprintf(
		"SELECT internal_uuid FROM users WHERE provider_user_id = '%s' AND provider = 'tmi' FETCH FIRST 1 ROWS ONLY", userID))
	framework.AssertNoError(t, err, "Failed to look up user")
	if userUUID == "" {
		t.Fatalf("user %s not found in database", userID)
	}
	err = db.InsertIgnoreDuplicate(fmt.Sprintf(
		"INSERT INTO group_members (id, group_internal_uuid, user_internal_uuid, subject_type, added_at, notes) "+
			"VALUES ('%s-%s', '%s', '%s', 'user', CURRENT_TIMESTAMP, 'Integration test reviewer')",
		userID, groupUUID[len(groupUUID)-4:], groupUUID, userUUID))
	framework.AssertNoError(t, err, "Failed to add group member")
	t.Cleanup(func() {
		if cdb, cerr := framework.NewDevDatabase(); cerr == nil {
			defer cdb.Close()
			_ = cdb.ExecSQL(fmt.Sprintf("DELETE FROM group_members WHERE id = '%s-%s'", userID, groupUUID[len(groupUUID)-4:]))
		}
	})
	return c
}

func TestSurveyResponseWorkflow(t *testing.T) {
	if os.Getenv("INTEGRATION_TESTS") != "true" {
		t.Skip("Skipping integration test (set INTEGRATION_TESTS=true to run)")
	}

	serverURL := os.Getenv("TMI_SERVER_URL")
	if serverURL == "" {
		serverURL = "http://localhost:8080"
	}

	if err := framework.EnsureOAuthStubRunning(); err != nil {
		t.Fatalf("OAuth stub not running: %v\nPlease run: make start-oauth-stub", err)
	}

	// The admin (charlie) creates and deletes the survey; the submitter is an
	// ordinary user (alice) who is not a reviewer on any database state, so the
	// reviewer-only triage assertions hold on fresh and non-fresh databases (#1156).
	adminTokens, err := framework.AuthenticateAdmin()
	framework.AssertNoError(t, err, "Admin authentication failed")
	adminClient, err := framework.NewClient(serverURL, adminTokens)
	framework.AssertNoError(t, err, "Failed to create admin client")

	tokens, err := framework.AuthenticateUser("alice")
	framework.AssertNoError(t, err, "Submitter authentication failed")
	client, err := framework.NewClient(serverURL, tokens)
	framework.AssertNoError(t, err, "Failed to create integration client")

	meResp, err := client.Do(framework.Request{Method: "GET", Path: "/me"})
	framework.AssertNoError(t, err, "Failed to get user profile")
	framework.AssertStatusOK(t, meResp)

	// Extract user email for authorization entries
	var meData map[string]interface{}
	err = json.Unmarshal(meResp.Body, &meData)
	framework.AssertNoError(t, err, "Failed to parse user profile")
	userEmail, _ := meData["email"].(string)
	userProvider, _ := meData["provider"].(string)
	t.Logf("Submitter ready: %s (%s)", userEmail, userProvider)

	var surveyID string
	var responseID string

	// Setup: create a survey to respond to
	t.Run("Setup_CreateSurvey", func(t *testing.T) {
		fixture := framework.NewSurveyFixture().
			WithName(framework.UniqueName("Response Test Survey")).
			WithStatus("active")

		resp, err := adminClient.Do(framework.Request{
			Method: "POST",
			Path:   "/admin/surveys",
			Body:   fixture,
		})
		framework.AssertNoError(t, err, "Failed to create survey")
		framework.AssertStatusCreated(t, resp)

		surveyID = framework.ExtractID(t, resp, "id")
		client.SaveState("survey_id", surveyID)

		t.Logf("Setup: created survey %s", surveyID)
	})

	// Build authorization entry for the authenticated user
	userAuth := []map[string]interface{}{
		{
			"principal_type": "user",
			"provider":       userProvider,
			"provider_id":    userEmail,
			"role":           "owner",
		},
	}

	t.Run("CreateResponse", func(t *testing.T) {
		fixture := framework.NewSurveyResponseFixture(surveyID).
			WithAuthorization(userAuth)

		resp, err := client.Do(framework.Request{
			Method: "POST",
			Path:   "/intake/survey_responses",
			Body:   fixture,
		})
		framework.AssertNoError(t, err, "Failed to create survey response")
		framework.AssertStatusCreated(t, resp)

		responseID = framework.ExtractID(t, resp, "id")
		framework.AssertValidUUID(t, resp, "id")
		framework.AssertJSONField(t, resp, "survey_id", surveyID)
		framework.AssertJSONField(t, resp, "status", "draft")
		framework.AssertJSONFieldExists(t, resp, "created_at")
		framework.AssertJSONFieldExists(t, resp, "modified_at")
		framework.AssertJSONFieldExists(t, resp, "survey_json")
		framework.AssertJSONFieldExists(t, resp, "survey_version")

		client.SaveState("response_id", responseID)

		t.Logf("Created survey response: %s", responseID)
	})

	t.Run("GetResponse", func(t *testing.T) {
		resp, err := client.Do(framework.Request{
			Method: "GET",
			Path:   "/intake/survey_responses/" + responseID,
		})
		framework.AssertNoError(t, err, "Failed to get survey response")
		framework.AssertStatusOK(t, resp)

		framework.AssertJSONField(t, resp, "id", responseID)
		framework.AssertJSONField(t, resp, "survey_id", surveyID)
		framework.AssertJSONField(t, resp, "status", "draft")
		framework.AssertJSONFieldExists(t, resp, "authorization")

		t.Logf("Retrieved survey response: %s", responseID)
	})

	t.Run("ListResponses", func(t *testing.T) {
		resp, err := client.Do(framework.Request{
			Method: "GET",
			Path:   "/intake/survey_responses",
		})
		framework.AssertNoError(t, err, "Failed to list survey responses")
		framework.AssertStatusOK(t, resp)

		var response struct {
			SurveyResponses []map[string]interface{} `json:"survey_responses"`
			Total           int                      `json:"total"`
			Limit           int                      `json:"limit"`
			Offset          int                      `json:"offset"`
		}
		err = json.Unmarshal(resp.Body, &response)
		framework.AssertNoError(t, err, "Failed to parse survey responses")

		found := false
		for _, r := range response.SurveyResponses {
			if id, ok := r["id"].(string); ok && id == responseID {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected to find response %s in list", responseID)
		}

		t.Logf("Listed %d survey responses (total: %d)", len(response.SurveyResponses), response.Total)
	})

	t.Run("UpdateResponse", func(t *testing.T) {
		updatePayload := map[string]interface{}{
			"survey_id":     surveyID,
			"authorization": userAuth,
			"answers": map[string]interface{}{
				"project_name":        "Updated Project Name",
				"project_description": "Updated project description",
			},
		}

		resp, err := client.Do(framework.Request{
			Method: "PUT",
			Path:   "/intake/survey_responses/" + responseID,
			Body:   updatePayload,
		})
		framework.AssertNoError(t, err, "Failed to update survey response")
		framework.AssertStatusOK(t, resp)

		framework.AssertJSONField(t, resp, "id", responseID)

		t.Logf("Updated survey response: %s", responseID)
	})

	// #1307: the draft PUT dropped ui_state and project_id and stored both as
	// null, so every tmi-ux autosave wiped them.
	t.Run("UpdateResponse_KeepsUIStateAndProjectID", func(t *testing.T) {
		teamResp, err := client.Do(framework.Request{Method: "POST", Path: "/teams", Body: framework.NewTeamFixture().
			WithName(framework.UniqueName("Survey Response Team")).WithStatus("active")})
		framework.AssertNoError(t, err, "Failed to create team")
		framework.AssertStatusCreated(t, teamResp)
		teamID := framework.ExtractID(t, teamResp, "id")
		projResp, err := client.Do(framework.Request{Method: "POST", Path: "/projects", Body: framework.NewProjectFixture(teamID).
			WithName(framework.UniqueName("Survey Response Project")).WithStatus("active")})
		framework.AssertNoError(t, err, "Failed to create project")
		framework.AssertStatusCreated(t, projResp)
		projectID := framework.ExtractID(t, projResp, "id")
		t.Cleanup(func() {
			_, _ = client.Do(framework.Request{Method: "DELETE", Path: "/projects/" + projectID})
			_, _ = client.Do(framework.Request{Method: "DELETE", Path: "/teams/" + teamID})
		})

		put := func(body map[string]interface{}) *framework.Response {
			resp, err := client.Do(framework.Request{Method: "PUT", Path: "/intake/survey_responses/" + responseID, Body: body})
			framework.AssertNoError(t, err, "PUT failed")
			return resp
		}
		resp := put(map[string]interface{}{
			"survey_id":  surveyID,
			"answers":    map[string]interface{}{"project_name": "Updated Project Name"},
			"ui_state":   map[string]interface{}{"currentPageNo": 2},
			"project_id": projectID,
		})
		framework.AssertStatusOK(t, resp)
		framework.AssertJSONField(t, resp, "project_id", projectID)

		getResp, err := client.Do(framework.Request{Method: "GET", Path: "/intake/survey_responses/" + responseID})
		framework.AssertNoError(t, err, "GET failed")
		framework.AssertStatusOK(t, getResp)
		var got struct {
			UIState   map[string]interface{} `json:"ui_state"`
			ProjectID string                 `json:"project_id"`
		}
		framework.AssertNoError(t, json.Unmarshal(getResp.Body, &got), "Failed to parse response")
		if got.UIState["currentPageNo"] != float64(2) {
			t.Errorf("ui_state not stored: got %v", got.UIState)
		}
		if got.ProjectID != projectID {
			t.Errorf("project_id not stored: got %q, want %q", got.ProjectID, projectID)
		}

		// A project that does not exist gets the same 403 as one the caller
		// cannot access, so the link check is not an existence oracle (#1269).
		resp = put(map[string]interface{}{"survey_id": surveyID, "project_id": "00000000-0000-4000-8000-000000000000"})
		if resp.StatusCode != 403 {
			t.Errorf("nonexistent project_id: got %d, want 403 (%s)", resp.StatusCode, resp.Body)
		}

		// PUT replaces: omitting both clears them (and frees the project for cleanup).
		resp = put(map[string]interface{}{"survey_id": surveyID, "answers": map[string]interface{}{"project_name": "Updated Project Name"}})
		framework.AssertStatusOK(t, resp)
		var cleared map[string]interface{}
		framework.AssertNoError(t, json.Unmarshal(resp.Body, &cleared), "Failed to parse response")
		if cleared["ui_state"] != nil || cleared["project_id"] != nil {
			t.Errorf("PUT without ui_state/project_id must clear them: got ui_state=%v project_id=%v", cleared["ui_state"], cleared["project_id"])
		}
	})

	t.Run("PatchResponse_UpdateAnswers", func(t *testing.T) {
		patchPayload := []map[string]interface{}{
			{
				"op":   "replace",
				"path": "/answers",
				"value": map[string]interface{}{
					"project_name":        "Patched Project",
					"project_description": "Patched via JSON Patch",
				},
			},
		}

		resp, err := client.Do(framework.Request{
			Method: "PATCH",
			Path:   "/intake/survey_responses/" + responseID,
			Body:   patchPayload,
		})
		framework.AssertNoError(t, err, "Failed to patch survey response")
		framework.AssertStatusOK(t, resp)

		t.Logf("Patched survey response answers: %s", responseID)
	})

	t.Run("PatchResponse_SubmitForReview", func(t *testing.T) {
		patchPayload := []map[string]interface{}{
			{
				"op":    "replace",
				"path":  "/status",
				"value": "submitted",
			},
		}

		resp, err := client.Do(framework.Request{
			Method: "PATCH",
			Path:   "/intake/survey_responses/" + responseID,
			Body:   patchPayload,
		})
		framework.AssertNoError(t, err, "Failed to submit survey response")
		framework.AssertStatusOK(t, resp)

		framework.AssertJSONField(t, resp, "status", "submitted")

		t.Logf("Submitted survey response for review: %s", responseID)
	})

	t.Run("ListTriageResponses", func(t *testing.T) {
		resp, err := client.Do(framework.Request{
			Method: "GET",
			Path:   "/triage/survey_responses",
		})
		framework.AssertNoError(t, err, "Failed to list triage survey responses")
		framework.AssertStatusOK(t, resp)

		var response struct {
			SurveyResponses []map[string]interface{} `json:"survey_responses"`
			Total           int                      `json:"total"`
			Limit           int                      `json:"limit"`
			Offset          int                      `json:"offset"`
		}
		err = json.Unmarshal(resp.Body, &response)
		framework.AssertNoError(t, err, "Failed to parse triage responses")

		t.Logf("Listed %d triage survey responses (total: %d)", len(response.SurveyResponses), response.Total)
	})

	// #1100: triage is open only to reviewer-group members; the submitter (here
	// the ordinary user alice, who owns the response) gets 404 on the per-id routes.
	srClient := newReviewerClient(t, serverURL, "test-sr-reviewer", securityReviewersGroupUUID)
	cprClient := newReviewerClient(t, serverURL, "test-cpr-reviewer", confidentialReviewersGroupUUID)

	markReady := []map[string]interface{}{
		{"op": "replace", "path": "/status", "value": "ready_for_review"},
	}

	t.Run("TriageDeniedToSubmitter", func(t *testing.T) {
		resp, err := client.Do(framework.Request{Method: "GET", Path: "/triage/survey_responses/" + responseID})
		framework.AssertNoError(t, err, "Failed to get triage survey response")
		framework.AssertStatusCode(t, resp, 404)

		resp, err = client.Do(framework.Request{Method: "PATCH", Path: "/triage/survey_responses/" + responseID, Body: markReady})
		framework.AssertNoError(t, err, "Failed to patch triage survey response")
		framework.AssertStatusCode(t, resp, 404)

		// Cross-group: a Confidential Project Reviewers member cannot triage a
		// non-confidential response.
		resp, err = cprClient.Do(framework.Request{Method: "GET", Path: "/triage/survey_responses/" + responseID})
		framework.AssertNoError(t, err, "Failed to get triage survey response as cpr")
		framework.AssertStatusCode(t, resp, 404)
	})

	t.Run("SubmitterCannotSelfApproveViaIntake", func(t *testing.T) {
		fixture := framework.NewSurveyResponseFixture(surveyID).WithAuthorization(userAuth)
		resp, err := client.Do(framework.Request{Method: "POST", Path: "/intake/survey_responses", Body: fixture})
		framework.AssertNoError(t, err, "Failed to create draft survey response")
		framework.AssertStatusCreated(t, resp)
		draftID := framework.ExtractID(t, resp, "id")

		resp, err = client.Do(framework.Request{Method: "PATCH", Path: "/intake/survey_responses/" + draftID, Body: markReady})
		framework.AssertNoError(t, err, "Failed to patch intake survey response")
		framework.AssertStatusCode(t, resp, 400)

		resp, err = client.Do(framework.Request{Method: "DELETE", Path: "/intake/survey_responses/" + draftID})
		framework.AssertNoError(t, err, "Failed to delete draft survey response")
		framework.AssertStatusCode(t, resp, 204)
	})

	t.Run("GetTriageResponse", func(t *testing.T) {
		resp, err := srClient.Do(framework.Request{
			Method: "GET",
			Path:   "/triage/survey_responses/" + responseID,
		})
		framework.AssertNoError(t, err, "Failed to get triage survey response")
		framework.AssertStatusOK(t, resp)

		framework.AssertJSONField(t, resp, "id", responseID)
		framework.AssertJSONField(t, resp, "status", "submitted")

		t.Logf("Retrieved triage survey response: %s", responseID)
	})

	t.Run("PatchTriageResponse_MarkReadyForReview", func(t *testing.T) {
		resp, err := srClient.Do(framework.Request{
			Method: "PATCH",
			Path:   "/triage/survey_responses/" + responseID,
			Body:   markReady,
		})
		framework.AssertNoError(t, err, "Failed to patch triage survey response")
		framework.AssertStatusOK(t, resp)

		framework.AssertJSONField(t, resp, "status", "ready_for_review")

		t.Logf("Marked survey response as ready_for_review: %s", responseID)
	})

	t.Run("ConfidentialResponse_TriageByCPROnly", func(t *testing.T) {
		fixture := framework.NewSurveyResponseFixture(surveyID).
			WithAuthorization(userAuth).
			WithConfidential(true)
		resp, err := client.Do(framework.Request{Method: "POST", Path: "/intake/survey_responses", Body: fixture})
		framework.AssertNoError(t, err, "Failed to create confidential survey response")
		framework.AssertStatusCreated(t, resp)
		confID := framework.ExtractID(t, resp, "id")

		submit := []map[string]interface{}{{"op": "replace", "path": "/status", "value": "submitted"}}
		resp, err = client.Do(framework.Request{Method: "PATCH", Path: "/intake/survey_responses/" + confID, Body: submit})
		framework.AssertNoError(t, err, "Failed to submit confidential survey response")
		framework.AssertStatusOK(t, resp)

		resp, err = srClient.Do(framework.Request{Method: "GET", Path: "/triage/survey_responses/" + confID})
		framework.AssertNoError(t, err, "Failed to get confidential response as sr")
		framework.AssertStatusCode(t, resp, 404)

		resp, err = cprClient.Do(framework.Request{Method: "GET", Path: "/triage/survey_responses/" + confID})
		framework.AssertNoError(t, err, "Failed to get confidential response as cpr")
		framework.AssertStatusOK(t, resp)

		resp, err = cprClient.Do(framework.Request{Method: "PATCH", Path: "/triage/survey_responses/" + confID, Body: markReady})
		framework.AssertNoError(t, err, "Failed to patch confidential response as cpr")
		framework.AssertStatusOK(t, resp)
	})

	// Create a second response for delete testing (only draft responses can be deleted)
	var draftResponseID string

	t.Run("CreateDraftResponse_ForDelete", func(t *testing.T) {
		fixture := framework.NewSurveyResponseFixture(surveyID).
			WithAuthorization(userAuth)

		resp, err := client.Do(framework.Request{
			Method: "POST",
			Path:   "/intake/survey_responses",
			Body:   fixture,
		})
		framework.AssertNoError(t, err, "Failed to create draft response")
		framework.AssertStatusCreated(t, resp)

		draftResponseID = framework.ExtractID(t, resp, "id")

		t.Logf("Created draft response for delete test: %s", draftResponseID)
	})

	t.Run("DeleteDraftResponse", func(t *testing.T) {
		resp, err := client.Do(framework.Request{
			Method: "DELETE",
			Path:   "/intake/survey_responses/" + draftResponseID,
		})
		framework.AssertNoError(t, err, "Failed to delete draft response")
		framework.AssertStatusNoContent(t, resp)

		// Verify deleted
		resp, err = client.Do(framework.Request{
			Method: "GET",
			Path:   "/intake/survey_responses/" + draftResponseID,
		})
		framework.AssertStatusNotFound(t, resp)

		t.Logf("Deleted draft response: %s", draftResponseID)
	})

	t.Run("ErrorHandling_InvalidSurveyId", func(t *testing.T) {
		fixture := map[string]interface{}{
			"survey_id":     "00000000-0000-0000-0000-000000000000",
			"authorization": userAuth,
		}

		resp, err := client.Do(framework.Request{
			Method: "POST",
			Path:   "/intake/survey_responses",
			Body:   fixture,
		})
		framework.AssertNoError(t, err, "Request failed unexpectedly")
		framework.AssertStatusBadRequest(t, resp)

		t.Log("Invalid survey_id correctly rejected")
	})

	// Cleanup
	t.Run("Cleanup_DeleteSurvey", func(t *testing.T) {
		// Note: survey with responses cannot be deleted, so this tests the conflict case
		resp, err := adminClient.Do(framework.Request{
			Method: "DELETE",
			Path:   "/admin/surveys/" + surveyID,
		})
		framework.AssertNoError(t, err, "Request failed")
		// Should get 409 since the submitted response still exists
		framework.AssertStatusCode(t, resp, 409)

		t.Log("Survey with responses correctly cannot be deleted")
	})

	t.Log("All survey response workflow tests completed successfully")
}
