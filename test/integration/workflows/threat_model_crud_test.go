package workflows

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/ericfitz/tmi/test/integration/framework"
)

// TestThreatModelCRUD covers the following OpenAPI operations:
// - POST /threat_models (createThreatModel)
// - GET /threat_models (listThreatModels)
// - GET /threat_models/{id} (getThreatModel)
// - PUT /threat_models/{id} (updateThreatModel)
// - PATCH /threat_models/{id} (patchThreatModel)
// - DELETE /threat_models/{id} (deleteThreatModel)
// - POST /threat_models/{id}/threats (createThreat)
// - GET /threat_models/{id}/threats (listThreats)
// - GET /threat_models/{id}/threats/{threat_id} (getThreat)
// - PUT /threat_models/{id}/threats/{threat_id} (updateThreat)
// - PATCH /threat_models/{id}/threats/{threat_id} (patchThreat)
// - DELETE /threat_models/{id}/threats/{threat_id} (deleteThreat)
// - POST /threat_models/{id}/threats/bulk (bulkCreateThreats)
// - PUT /threat_models/{id}/threats/bulk (bulkUpdateThreats)
// - PATCH /threat_models/{id}/threats/bulk (bulkPatchThreats)
//
// Total: 15 operations
func TestThreatModelCRUD(t *testing.T) {
	// Setup
	if os.Getenv("INTEGRATION_TESTS") != "true" {
		t.Skip("Skipping integration test (set INTEGRATION_TESTS=true to run)")
	}

	serverURL := os.Getenv("TMI_SERVER_URL")
	if serverURL == "" {
		serverURL = "http://localhost:8080"
	}

	// Ensure OAuth stub is running
	if err := framework.EnsureOAuthStubRunning(); err != nil {
		t.Fatalf("OAuth stub not running: %v\nPlease run: make start-oauth-stub", err)
	}

	// Authenticate
	userID := framework.UniqueUserID()
	tokens, err := framework.AuthenticateUser(userID)
	framework.AssertNoError(t, err, "Authentication failed")

	// Create client
	client, err := framework.NewClient(serverURL, tokens)
	framework.AssertNoError(t, err, "Failed to create integration client")

	var threatModelID string
	var threatID string

	t.Run("CreateThreatModel", func(t *testing.T) {
		fixture := framework.NewThreatModelFixture().
			WithName("Integration Test Threat Model").
			WithDescription("Created by integration test suite")

		resp, err := client.Do(framework.Request{
			Method: "POST",
			Path:   "/threat_models",
			Body:   fixture,
		})
		framework.AssertNoError(t, err, "Failed to create threat model")
		framework.AssertStatusCreated(t, resp)

		// Extract and validate ID
		threatModelID = framework.ExtractID(t, resp, "id")
		framework.AssertValidUUID(t, resp, "id")

		// Validate response fields
		framework.AssertJSONField(t, resp, "name", "Integration Test Threat Model")
		framework.AssertJSONField(t, resp, "description", "Created by integration test suite")
		framework.AssertJSONFieldExists(t, resp, "created_at")
		framework.AssertJSONFieldExists(t, resp, "modified_at")
		framework.AssertValidTimestamp(t, resp, "created_at")
		framework.AssertValidTimestamp(t, resp, "modified_at")

		// Save to workflow state
		client.SaveState("threat_model_id", threatModelID)

		t.Logf("✓ Created threat model: %s", threatModelID)
	})

	t.Run("GetThreatModel", func(t *testing.T) {
		resp, err := client.Do(framework.Request{
			Method: "GET",
			Path:   "/threat_models/" + threatModelID,
		})
		framework.AssertNoError(t, err, "Failed to get threat model")
		framework.AssertStatusOK(t, resp)

		// Validate fields match what we created
		framework.AssertJSONField(t, resp, "id", threatModelID)
		framework.AssertJSONField(t, resp, "name", "Integration Test Threat Model")
		framework.AssertJSONField(t, resp, "description", "Created by integration test suite")
		framework.AssertValidTimestamp(t, resp, "created_at")
		framework.AssertValidTimestamp(t, resp, "modified_at")

		t.Logf("✓ Retrieved threat model: %s", threatModelID)
	})

	t.Run("ListThreatModels", func(t *testing.T) {
		resp, err := client.Do(framework.Request{
			Method: "GET",
			Path:   "/threat_models",
		})
		framework.AssertNoError(t, err, "Failed to list threat models")
		framework.AssertStatusOK(t, resp)

		// Validate response is a wrapped object with pagination
		var response struct {
			ThreatModels []map[string]interface{} `json:"threat_models"`
			Total        int                      `json:"total"`
			Limit        int                      `json:"limit"`
			Offset       int                      `json:"offset"`
		}
		err = json.Unmarshal(resp.Body, &response)
		framework.AssertNoError(t, err, "Failed to parse threat models response")

		// Should contain at least our created threat model
		found := false
		for _, tm := range response.ThreatModels {
			if id, ok := tm["id"].(string); ok && id == threatModelID {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected to find threat model %s in list", threatModelID)
		}

		t.Logf("✓ Listed %d threat models (total: %d, limit: %d, offset: %d)", len(response.ThreatModels), response.Total, response.Limit, response.Offset)
	})

	t.Run("UpdateThreatModel", func(t *testing.T) {
		updateFixture := framework.NewThreatModelFixture().
			WithName("Updated Threat Model").
			WithDescription("Updated via PUT")

		resp, err := client.Do(framework.Request{
			Method: "PUT",
			Path:   "/threat_models/" + threatModelID,
			Body:   updateFixture,
		})
		framework.AssertNoError(t, err, "Failed to update threat model")
		framework.AssertStatusOK(t, resp)

		// Validate updated fields
		framework.AssertJSONField(t, resp, "id", threatModelID)
		framework.AssertJSONField(t, resp, "name", "Updated Threat Model")
		framework.AssertJSONField(t, resp, "description", "Updated via PUT")

		t.Logf("✓ Updated threat model with PUT: %s", threatModelID)
	})

	t.Run("PatchThreatModel", func(t *testing.T) {
		// JSON Patch format per RFC 6902
		patchPayload := []map[string]interface{}{
			{
				"op":    "replace",
				"path":  "/description",
				"value": "Patched via PATCH operation",
			},
		}

		resp, err := client.Do(framework.Request{
			Method: "PATCH",
			Path:   "/threat_models/" + threatModelID,
			Body:   patchPayload,
		})
		framework.AssertNoError(t, err, "Failed to patch threat model")
		framework.AssertStatusOK(t, resp)

		// Validate patched field
		framework.AssertJSONField(t, resp, "description", "Patched via PATCH operation")
		// Name should remain unchanged from PUT operation
		framework.AssertJSONField(t, resp, "name", "Updated Threat Model")

		t.Logf("✓ Patched threat model: %s", threatModelID)
	})

	// #1269: PUT dropped project_id and stored null on every call. It is now
	// part of ThreatModelInput, so PUT replaces it like any optional field.
	t.Run("UpdateThreatModel_ProjectID", func(t *testing.T) {
		teamResp, err := client.Do(framework.Request{Method: "POST", Path: "/teams", Body: framework.NewTeamFixture().
			WithName(framework.UniqueName("TM Project Team")).WithStatus("active")})
		framework.AssertNoError(t, err, "Failed to create team")
		framework.AssertStatusCreated(t, teamResp)
		teamID := framework.ExtractID(t, teamResp, "id")
		projResp, err := client.Do(framework.Request{Method: "POST", Path: "/projects", Body: framework.NewProjectFixture(teamID).
			WithName(framework.UniqueName("TM Project")).WithStatus("active")})
		framework.AssertNoError(t, err, "Failed to create project")
		framework.AssertStatusCreated(t, projResp)
		projectID := framework.ExtractID(t, projResp, "id")

		put := func(body map[string]interface{}) *framework.Response {
			resp, err := client.Do(framework.Request{Method: "PUT", Path: "/threat_models/" + threatModelID, Body: body})
			framework.AssertNoError(t, err, "PUT failed")
			return resp
		}
		getProjectID := func() *string {
			resp, err := client.Do(framework.Request{Method: "GET", Path: "/threat_models/" + threatModelID})
			framework.AssertNoError(t, err, "GET failed")
			framework.AssertStatusOK(t, resp)
			var got struct {
				ProjectID *string `json:"project_id"`
			}
			framework.AssertNoError(t, json.Unmarshal(resp.Body, &got), "Failed to parse threat model")
			return got.ProjectID
		}
		// Unlink before deleting the project, so the cleanup never trips the FK.
		t.Cleanup(func() {
			_, _ = client.Do(framework.Request{Method: "PUT", Path: "/threat_models/" + threatModelID,
				Body: map[string]interface{}{"name": "Updated Threat Model"}})
			_, _ = client.Do(framework.Request{Method: "DELETE", Path: "/projects/" + projectID})
			_, _ = client.Do(framework.Request{Method: "DELETE", Path: "/teams/" + teamID})
		})

		resp := put(map[string]interface{}{"name": "Updated Threat Model", "project_id": projectID})
		framework.AssertStatusOK(t, resp)
		framework.AssertJSONField(t, resp, "project_id", projectID)

		// A second PUT that still sends it keeps it.
		resp = put(map[string]interface{}{"name": "Updated Threat Model", "description": "Patched via PATCH operation", "project_id": projectID})
		framework.AssertStatusOK(t, resp)
		if got := getProjectID(); got == nil || *got != projectID {
			t.Errorf("project_id not kept by PUT: got %v, want %q", got, projectID)
		}

		// A project that does not exist gets the same 403 as one the caller
		// cannot access, so the link check is not an existence oracle.
		resp = put(map[string]interface{}{"name": "Updated Threat Model", "project_id": "00000000-0000-4000-8000-000000000000"})
		if resp.StatusCode != 403 {
			t.Errorf("nonexistent project_id: got %d, want 403 (%s)", resp.StatusCode, resp.Body)
		}

		// Another user, outside the project's team, cannot link their own
		// threat model to it (POST, PUT or PATCH).
		otherTokens, err := framework.AuthenticateUser(framework.UniqueUserID())
		framework.AssertNoError(t, err, "Authentication failed for second user")
		other, err := framework.NewClient(serverURL, otherTokens)
		framework.AssertNoError(t, err, "Failed to create second client")
		createResp, err := other.Do(framework.Request{Method: "POST", Path: "/threat_models",
			Body: map[string]interface{}{"name": framework.UniqueName("Foreign link"), "project_id": projectID}})
		framework.AssertNoError(t, err, "POST failed")
		if createResp.StatusCode != 403 {
			t.Errorf("POST with another team's project_id: got %d, want 403 (%s)", createResp.StatusCode, createResp.Body)
		}
		ownResp, err := other.Do(framework.Request{Method: "POST", Path: "/threat_models",
			Body: map[string]interface{}{"name": framework.UniqueName("Unlinked")}})
		framework.AssertNoError(t, err, "POST failed")
		framework.AssertStatusCreated(t, ownResp)
		ownID := framework.ExtractID(t, ownResp, "id")
		t.Cleanup(func() { _, _ = other.Do(framework.Request{Method: "DELETE", Path: "/threat_models/" + ownID}) })
		putResp, err := other.Do(framework.Request{Method: "PUT", Path: "/threat_models/" + ownID,
			Body: map[string]interface{}{"name": "Unlinked", "project_id": projectID}})
		framework.AssertNoError(t, err, "PUT failed")
		if putResp.StatusCode != 403 {
			t.Errorf("PUT with another team's project_id: got %d, want 403 (%s)", putResp.StatusCode, putResp.Body)
		}
		patchResp, err := other.Do(framework.Request{Method: "PATCH", Path: "/threat_models/" + ownID,
			Body: []map[string]interface{}{{"op": "replace", "path": "/project_id", "value": projectID}}})
		framework.AssertNoError(t, err, "PATCH failed")
		if patchResp.StatusCode != 403 {
			t.Errorf("PATCH with another team's project_id: got %d, want 403 (%s)", patchResp.StatusCode, patchResp.Body)
		}

		// Omitting it unlinks the threat model (rule 5: PUT replaces).
		resp = put(map[string]interface{}{"name": "Updated Threat Model", "description": "Patched via PATCH operation"})
		framework.AssertStatusOK(t, resp)
		if got := getProjectID(); got != nil {
			t.Errorf("project_id not cleared by a PUT that omits it: got %q", *got)
		}
	})

	t.Run("CreateThreat", func(t *testing.T) {
		threatFixture := map[string]interface{}{
			"name":        "SQL Injection",
			"description": "Database injection vulnerability",
			"severity":    "high",
			"status":      "Open",
		}

		resp, err := client.Do(framework.Request{
			Method: "POST",
			Path:   fmt.Sprintf("/threat_models/%s/threats", threatModelID),
			Body:   threatFixture,
		})
		framework.AssertNoError(t, err, "Failed to create threat")
		framework.AssertStatusCreated(t, resp)

		// Extract threat ID
		threatID = framework.ExtractID(t, resp, "id")
		framework.AssertValidUUID(t, resp, "id")

		// Validate fields
		framework.AssertJSONField(t, resp, "name", "SQL Injection")
		framework.AssertJSONField(t, resp, "severity", "high")
		framework.AssertValidTimestamp(t, resp, "created_at")

		// Save to workflow state
		client.SaveState("threat_id", threatID)

		t.Logf("✓ Created threat: %s", threatID)
	})

	t.Run("GetThreat", func(t *testing.T) {
		resp, err := client.Do(framework.Request{
			Method: "GET",
			Path:   fmt.Sprintf("/threat_models/%s/threats/%s", threatModelID, threatID),
		})
		framework.AssertNoError(t, err, "Failed to get threat")
		framework.AssertStatusOK(t, resp)

		// Validate fields
		framework.AssertJSONField(t, resp, "id", threatID)
		framework.AssertJSONField(t, resp, "name", "SQL Injection")
		framework.AssertJSONField(t, resp, "severity", "high")

		t.Logf("✓ Retrieved threat: %s", threatID)
	})

	t.Run("ListThreats", func(t *testing.T) {
		resp, err := client.Do(framework.Request{
			Method: "GET",
			Path:   fmt.Sprintf("/threat_models/%s/threats", threatModelID),
		})
		framework.AssertNoError(t, err, "Failed to list threats")
		framework.AssertStatusOK(t, resp)

		// Validate response is a wrapped object with pagination
		var response struct {
			Threats []map[string]interface{} `json:"threats"`
			Total   int                      `json:"total"`
			Limit   int                      `json:"limit"`
			Offset  int                      `json:"offset"`
		}
		err = json.Unmarshal(resp.Body, &response)
		framework.AssertNoError(t, err, "Failed to parse threats response")

		// Should contain our created threat
		found := false
		for _, threat := range response.Threats {
			if id, ok := threat["id"].(string); ok && id == threatID {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected to find threat %s in list", threatID)
		}

		t.Logf("✓ Listed %d threats (total: %d, limit: %d, offset: %d)", len(response.Threats), response.Total, response.Limit, response.Offset)
	})

	t.Run("UpdateThreat", func(t *testing.T) {
		updatePayload := map[string]interface{}{
			"name":        "SQL Injection (Updated)",
			"description": "Updated threat description",
			"severity":    "critical",
			"status":      "In Progress",
		}

		resp, err := client.Do(framework.Request{
			Method: "PUT",
			Path:   fmt.Sprintf("/threat_models/%s/threats/%s", threatModelID, threatID),
			Body:   updatePayload,
		})
		framework.AssertNoError(t, err, "Failed to update threat")
		framework.AssertStatusOK(t, resp)

		// Validate updated fields
		framework.AssertJSONField(t, resp, "name", "SQL Injection (Updated)")
		framework.AssertJSONField(t, resp, "severity", "critical")
		framework.AssertJSONField(t, resp, "status", "in_progress")

		t.Logf("✓ Updated threat with PUT: %s", threatID)
	})

	t.Run("PatchThreat", func(t *testing.T) {
		// JSON Patch format per RFC 6902
		patchPayload := []map[string]interface{}{
			{
				"op":    "replace",
				"path":  "/status",
				"value": "Resolved",
			},
		}

		resp, err := client.Do(framework.Request{
			Method: "PATCH",
			Path:   fmt.Sprintf("/threat_models/%s/threats/%s", threatModelID, threatID),
			Body:   patchPayload,
		})
		framework.AssertNoError(t, err, "Failed to patch threat")
		framework.AssertStatusOK(t, resp)

		// Validate patched field
		// The display form "Resolved" is stored and returned as canonical "resolved" (#925).
		framework.AssertJSONField(t, resp, "status", "resolved")
		// Name should remain unchanged
		framework.AssertJSONField(t, resp, "name", "SQL Injection (Updated)")

		t.Logf("✓ Patched threat: %s", threatID)
	})

	t.Run("BulkCreateThreats", func(t *testing.T) {
		bulkFixture := []map[string]interface{}{
			{
				"name":        "XSS Vulnerability",
				"description": "Cross-site scripting risk",
				"severity":    "medium",
				"status":      "Open",
			},
			{
				"name":        "CSRF Attack",
				"description": "Cross-site request forgery",
				"severity":    "high",
				"status":      "Open",
			},
		}

		resp, err := client.Do(framework.Request{
			Method: "POST",
			Path:   fmt.Sprintf("/threat_models/%s/threats/bulk", threatModelID),
			Body:   bulkFixture,
		})
		framework.AssertNoError(t, err, "Failed to bulk create threats")
		framework.AssertStatusCreated(t, resp)

		// Validate response is an array with 2 items
		var createdThreats []map[string]interface{}
		err = json.Unmarshal(resp.Body, &createdThreats)
		framework.AssertNoError(t, err, "Failed to parse bulk create response")

		if len(createdThreats) != 2 {
			t.Errorf("Expected 2 threats created, got %d", len(createdThreats))
		}

		t.Logf("✓ Bulk created %d threats", len(createdThreats))
	})

	t.Run("BulkUpdateThreats", func(t *testing.T) {
		// First, list all threats to get IDs for bulk update
		resp, err := client.Do(framework.Request{
			Method: "GET",
			Path:   fmt.Sprintf("/threat_models/%s/threats", threatModelID),
		})
		framework.AssertNoError(t, err, "Failed to list threats for bulk update")

		var listResp struct {
			Threats []map[string]interface{} `json:"threats"`
			Total   int                      `json:"total"`
			Limit   int                      `json:"limit"`
			Offset  int                      `json:"offset"`
		}
		err = json.Unmarshal(resp.Body, &listResp)
		framework.AssertNoError(t, err, "Failed to parse threats list")
		threats := listResp.Threats

		if len(threats) < 2 {
			t.Skip("Need at least 2 threats for bulk update test")
		}

		// Prepare bulk update payload with first 2 threats
		// PUT requires complete objects with all required fields (name, threat_type)
		bulkUpdatePayload := []map[string]interface{}{
			{
				"id":          threats[0]["id"],
				"name":        threats[0]["name"],
				"threat_type": threats[0]["threat_type"],
				"severity":    "low",
			},
			{
				"id":          threats[1]["id"],
				"name":        threats[1]["name"],
				"threat_type": threats[1]["threat_type"],
				"severity":    "medium",
			},
		}

		resp, err = client.Do(framework.Request{
			Method: "PUT",
			Path:   fmt.Sprintf("/threat_models/%s/threats/bulk", threatModelID),
			Body:   bulkUpdatePayload,
		})
		framework.AssertNoError(t, err, "Failed to bulk update threats")
		framework.AssertStatusOK(t, resp)

		t.Log("✓ Bulk updated threats with PUT")
	})

	t.Run("BulkPatchThreats", func(t *testing.T) {
		// First, list all threats to get IDs for bulk patch
		resp, err := client.Do(framework.Request{
			Method: "GET",
			Path:   fmt.Sprintf("/threat_models/%s/threats", threatModelID),
		})
		framework.AssertNoError(t, err, "Failed to list threats for bulk patch")

		var listResp struct {
			Threats []map[string]interface{} `json:"threats"`
			Total   int                      `json:"total"`
			Limit   int                      `json:"limit"`
			Offset  int                      `json:"offset"`
		}
		err = json.Unmarshal(resp.Body, &listResp)
		framework.AssertNoError(t, err, "Failed to parse threats list")
		threats := listResp.Threats

		if len(threats) < 2 {
			t.Skip("Need at least 2 threats for bulk patch test")
		}

		// Bulk patch format: { "patches": [ { "id": "...", "operations": [...] } ] }
		bulkPatchPayload := map[string]interface{}{
			"patches": []map[string]interface{}{
				{
					"id": threats[0]["id"],
					"operations": []map[string]interface{}{
						{"op": "replace", "path": "/status", "value": "Closed"},
					},
				},
				{
					"id": threats[1]["id"],
					"operations": []map[string]interface{}{
						{"op": "replace", "path": "/status", "value": "Mitigated"},
					},
				},
			},
		}

		resp, err = client.Do(framework.Request{
			Method: "PATCH",
			Path:   fmt.Sprintf("/threat_models/%s/threats/bulk", threatModelID),
			Body:   bulkPatchPayload,
			Headers: map[string]string{
				"Content-Type": "application/json", // Override default json-patch content type
			},
		})
		framework.AssertNoError(t, err, "Failed to bulk patch threats")
		framework.AssertStatusOK(t, resp)

		t.Log("✓ Bulk patched threats")
	})

	t.Run("DeleteThreat", func(t *testing.T) {
		resp, err := client.Do(framework.Request{
			Method: "DELETE",
			Path:   fmt.Sprintf("/threat_models/%s/threats/%s", threatModelID, threatID),
		})
		framework.AssertNoError(t, err, "Failed to delete threat")
		framework.AssertStatusNoContent(t, resp)

		// Verify threat is deleted
		resp, err = client.Do(framework.Request{
			Method: "GET",
			Path:   fmt.Sprintf("/threat_models/%s/threats/%s", threatModelID, threatID),
		})
		framework.AssertStatusNotFound(t, resp)

		t.Logf("✓ Deleted threat: %s", threatID)
	})

	t.Run("DeleteThreatModel", func(t *testing.T) {
		resp, err := client.Do(framework.Request{
			Method: "DELETE",
			Path:   "/threat_models/" + threatModelID,
		})
		framework.AssertNoError(t, err, "Failed to delete threat model")
		framework.AssertStatusNoContent(t, resp)

		// Verify threat model is deleted
		resp, err = client.Do(framework.Request{
			Method: "GET",
			Path:   "/threat_models/" + threatModelID,
		})
		framework.AssertStatusNotFound(t, resp)

		t.Logf("✓ Deleted threat model: %s", threatModelID)
	})

	t.Run("ErrorHandling_NotFound", func(t *testing.T) {
		// Test 404 for non-existent threat model
		resp, err := client.Do(framework.Request{
			Method: "GET",
			Path:   "/threat_models/00000000-0000-0000-0000-000000000000",
		})
		framework.AssertNoError(t, err, "Request failed unexpectedly")
		framework.AssertStatusNotFound(t, resp)

		t.Log("✓ 404 handling validated")
	})

	t.Run("ErrorHandling_BadRequest", func(t *testing.T) {
		// Test 400 for invalid payload (missing required fields)
		resp, err := client.Do(framework.Request{
			Method: "POST",
			Path:   "/threat_models",
			Body:   map[string]string{}, // Missing required 'name' field
		})
		framework.AssertNoError(t, err, "Request failed unexpectedly")
		framework.AssertStatusBadRequest(t, resp)

		t.Log("✓ 400 handling validated")
	})

	t.Log("✓ All threat model CRUD tests completed successfully")
}
