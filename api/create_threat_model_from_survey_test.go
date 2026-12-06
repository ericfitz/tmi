package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCollectionAnswer_Repositories(t *testing.T) {
	answer := json.RawMessage(`[
		{"name": "frontend", "uri": "https://github.com/org/frontend"},
		{"name": "backend", "uri": "https://github.com/org/backend"}
	]`)
	repos, fallback := parseCollectionAnswer("repositories", answer)
	assert.Len(t, repos, 2)
	assert.Empty(t, fallback)

	repo0 := repos[0].(Repository)
	assert.Equal(t, "frontend", *repo0.Name)
	assert.Equal(t, "https://github.com/org/frontend", repo0.Uri)

	repo1 := repos[1].(Repository)
	assert.Equal(t, "backend", *repo1.Name)
	assert.Equal(t, "https://github.com/org/backend", repo1.Uri)
}

func TestParseCollectionAnswer_Documents(t *testing.T) {
	answer := json.RawMessage(`[
		{"name": "Design Doc", "uri": "https://docs.example.com/design"}
	]`)
	docs, fallback := parseCollectionAnswer("documents", answer)
	assert.Len(t, docs, 1)
	assert.Empty(t, fallback)

	doc := docs[0].(Document)
	assert.Equal(t, "Design Doc", doc.Name)
	assert.Equal(t, "https://docs.example.com/design", doc.Uri)
}

func TestParseCollectionAnswer_Assets(t *testing.T) {
	answer := json.RawMessage(`[
		{"name": "Database", "type": "data-store", "description": "Main PostgreSQL DB"}
	]`)
	assets, fallback := parseCollectionAnswer("assets", answer)
	assert.Len(t, assets, 1)
	assert.Empty(t, fallback)

	asset := assets[0].(Asset)
	assert.Equal(t, "Database", asset.Name)
	assert.Equal(t, AssetType("data-store"), asset.Type)
	assert.Equal(t, "Main PostgreSQL DB", *asset.Description)
}

func TestParseCollectionAnswer_IncompleteObject(t *testing.T) {
	answer := json.RawMessage(`[
		{"name": "frontend"},
		{"name": "backend", "uri": "https://github.com/org/backend"}
	]`)
	repos, fallback := parseCollectionAnswer("repositories", answer)
	assert.Len(t, repos, 1)
	assert.Len(t, fallback, 1)

	assert.Equal(t, "repositories.name", fallback[0].Key)
	assert.Equal(t, "frontend", fallback[0].Value)
}

func TestParseCollectionAnswer_UnrecognizedCollection(t *testing.T) {
	answer := json.RawMessage(`[{"name": "test"}]`)
	items, fallback := parseCollectionAnswer("unknowns", answer)
	assert.Empty(t, items)
	assert.Len(t, fallback, 1)
}

func TestParseCollectionAnswer_InvalidJSON(t *testing.T) {
	answer := json.RawMessage(`"just a string"`)
	items, fallback := parseCollectionAnswer("repositories", answer)
	assert.Empty(t, items)
	assert.Len(t, fallback, 1)
}

func TestCreateThreatModelFromSurveyResponse_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{}

	// Empty store with no getErr — Get(...) returns (nil, nil), which the
	// centralized RequireSurveyResponseAccess maps to 404. (A real DB error
	// must surface as 500; that case is covered separately.)
	mockResponseStore := &mockSurveyResponseStore{
		responses: map[uuid.UUID]*SurveyResponse{},
	}
	origStore := GlobalSurveyResponseStore
	GlobalSurveyResponseStore = mockResponseStore
	defer func() { GlobalSurveyResponseStore = origStore }()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/triage/survey_responses/"+uuid.New().String()+"/create_threat_model", nil)
	c.Set("userInternalUUID", "user-123")
	c.Set("userEmail", "alice@example.com")
	c.Set("userID", "alice-provider-id")

	server.CreateThreatModelFromSurveyResponse(c, uuid.New())

	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestCreateThreatModelFromSurveyResponse_WrongStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{}

	responseID := uuid.New()
	draftStatus := ResponseStatusDraft
	owner := &User{
		PrincipalType: UserPrincipalTypeUser,
		Provider:      "tmi",
		ProviderId:    "alice-provider-id",
		Email:         "alice@example.com",
	}

	mockResponseStore := &mockSurveyResponseStore{
		responses: map[uuid.UUID]*SurveyResponse{
			responseID: {
				Id:             &responseID,
				Status:         &draftStatus,
				Owner:          owner,
				IsConfidential: new(bool),
			},
		},
		accessMap: map[string]AuthorizationRole{
			responseID.String() + ":user-123": AuthorizationRoleOwner,
		},
	}
	origStore := GlobalSurveyResponseStore
	GlobalSurveyResponseStore = mockResponseStore
	defer func() { GlobalSurveyResponseStore = origStore }()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/triage/survey_responses/"+responseID.String()+"/create_threat_model", nil)
	asTriageUser(t, c, GroupSecurityReviewers)

	server.CreateThreatModelFromSurveyResponse(c, responseID)

	assert.Equal(t, http.StatusConflict, w.Code)
}

func TestCreateThreatModelFromSurveyResponse_DuplicateTM(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{}

	responseID := uuid.New()
	readyStatus := ResponseStatusReadyForReview
	existingTMID := uuid.New()
	owner := &User{PrincipalType: UserPrincipalTypeUser, Provider: "tmi", ProviderId: "alice"}

	mockResponseStore := &mockSurveyResponseStore{
		responses: map[uuid.UUID]*SurveyResponse{
			responseID: {Id: &responseID, Status: &readyStatus, Owner: owner, IsConfidential: new(bool), CreatedThreatModelId: &existingTMID},
		},
		accessMap: map[string]AuthorizationRole{responseID.String() + ":user-123": AuthorizationRoleOwner},
	}
	origStore := GlobalSurveyResponseStore
	GlobalSurveyResponseStore = mockResponseStore
	defer func() { GlobalSurveyResponseStore = origStore }()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/triage/survey_responses/"+responseID.String()+"/create_threat_model", nil)
	asTriageUser(t, c, GroupSecurityReviewers)

	server.CreateThreatModelFromSurveyResponse(c, responseID)
	assert.Equal(t, http.StatusConflict, w.Code)
}

func TestCreateThreatModelFromSurveyResponse_NilOwner(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{}

	responseID := uuid.New()
	readyStatus := ResponseStatusReadyForReview

	mockResponseStore := &mockSurveyResponseStore{
		responses: map[uuid.UUID]*SurveyResponse{
			responseID: {Id: &responseID, Status: &readyStatus, Owner: nil, IsConfidential: new(bool)},
		},
		accessMap: map[string]AuthorizationRole{responseID.String() + ":user-123": AuthorizationRoleOwner},
	}
	origStore := GlobalSurveyResponseStore
	GlobalSurveyResponseStore = mockResponseStore
	defer func() { GlobalSurveyResponseStore = origStore }()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/triage/survey_responses/"+responseID.String()+"/create_threat_model", nil)
	asTriageUser(t, c, GroupSecurityReviewers)

	server.CreateThreatModelFromSurveyResponse(c, responseID)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestCreateThreatModelFromSurveyResponse_AccessDenied(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{}

	responseID := uuid.New()
	readyStatus := ResponseStatusReadyForReview
	owner := &User{PrincipalType: UserPrincipalTypeUser, Provider: "tmi", ProviderId: "alice"}

	mockResponseStore := &mockSurveyResponseStore{
		responses: map[uuid.UUID]*SurveyResponse{
			responseID: {Id: &responseID, Status: &readyStatus, Owner: owner},
		},
		accessMap: map[string]AuthorizationRole{}, // No access
	}
	origStore := GlobalSurveyResponseStore
	GlobalSurveyResponseStore = mockResponseStore
	defer func() { GlobalSurveyResponseStore = origStore }()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/triage/survey_responses/"+responseID.String()+"/create_threat_model", nil)
	asTriageUser(t, c)

	server.CreateThreatModelFromSurveyResponse(c, responseID)
	// T5 (#357): access denied collapses to 404 to avoid existence disclosure.
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestCreateThreatModelFromResponse_DefaultStatus(t *testing.T) {
	// Save and restore global stores
	origTMStore := ThreatModelStore
	origAnswerStore := GlobalSurveyAnswerStore
	origSurveyStore := GlobalSurveyStore
	origAssetStore := GlobalAssetRepository
	origDocStore := GlobalDocumentRepository
	origRepoStore := GlobalRepositoryRepository
	defer func() {
		ThreatModelStore = origTMStore
		GlobalSurveyAnswerStore = origAnswerStore
		GlobalSurveyStore = origSurveyStore
		GlobalAssetRepository = origAssetStore
		GlobalDocumentRepository = origDocStore
		GlobalRepositoryRepository = origRepoStore
	}()

	// Set up mock stores
	ThreatModelStore = &MockThreatModelStore{data: make(map[string]ThreatModel)}
	GlobalSurveyAnswerStore = &mockSurveyAnswerStore{}
	GlobalSurveyStore = nil
	GlobalAssetRepository = nil
	GlobalDocumentRepository = nil
	GlobalRepositoryRepository = nil

	responseID := uuid.New()
	surveyID := uuid.New()
	owner := User{
		PrincipalType: UserPrincipalTypeUser,
		Provider:      "tmi",
		ProviderId:    "alice-provider-id",
		Email:         "alice@example.com",
	}
	readyStatus := ResponseStatusReadyForReview

	response := &SurveyResponse{
		Id:       &responseID,
		SurveyId: surveyID,
		Status:   &readyStatus,
		Owner:    &owner,
	}

	createdTM, err := createThreatModelFromResponse(t.Context(), response, nil, true)
	assert.NoError(t, err)
	assert.NotNil(t, createdTM)
	assert.NotNil(t, createdTM.Status, "status should not be nil for survey-created threat models")
	assert.Equal(t, "not_started", *createdTM.Status)
	assert.NotNil(t, createdTM.StatusUpdated, "status_updated should be set")
}

func TestCreateThreatModelFromResponse_NilReviewerLeavesUnset(t *testing.T) {
	// Save and restore global stores
	origTMStore := ThreatModelStore
	origAnswerStore := GlobalSurveyAnswerStore
	origSurveyStore := GlobalSurveyStore
	origAssetStore := GlobalAssetRepository
	origDocStore := GlobalDocumentRepository
	origRepoStore := GlobalRepositoryRepository
	defer func() {
		ThreatModelStore = origTMStore
		GlobalSurveyAnswerStore = origAnswerStore
		GlobalSurveyStore = origSurveyStore
		GlobalAssetRepository = origAssetStore
		GlobalDocumentRepository = origDocStore
		GlobalRepositoryRepository = origRepoStore
	}()

	// Set up mock stores
	ThreatModelStore = &MockThreatModelStore{data: make(map[string]ThreatModel)}
	GlobalSurveyAnswerStore = &mockSurveyAnswerStore{}
	GlobalSurveyStore = nil
	GlobalAssetRepository = nil
	GlobalDocumentRepository = nil
	GlobalRepositoryRepository = nil

	responseID := uuid.New()
	surveyID := uuid.New()
	owner := User{
		PrincipalType: UserPrincipalTypeUser,
		Provider:      "tmi",
		ProviderId:    "alice-provider-id",
		Email:         "alice@example.com",
	}
	reviewer := User{
		PrincipalType: UserPrincipalTypeUser,
		Provider:      "tmi",
		ProviderId:    "bob-provider-id",
		Email:         "bob@example.com",
	}
	readyStatus := ResponseStatusReadyForReview

	response := &SurveyResponse{
		Id:         &responseID,
		SurveyId:   surveyID,
		Status:     &readyStatus,
		Owner:      &owner,
		ReviewedBy: &reviewer,
	}

	createdTM, err := createThreatModelFromResponse(t.Context(), response, nil, true)
	assert.NoError(t, err)
	assert.NotNil(t, createdTM)
	assert.Nil(t, createdTM.SecurityReviewer, "a nil reviewer leaves security_reviewer unset; ReviewedBy is never used")
}

func TestProcessMappedAnswers_EmptyValuesFiltered(t *testing.T) {
	// Simulate answers where some have empty/null values
	answers := []SurveyAnswerRow{
		{QuestionName: "filled_question", AnswerValue: json.RawMessage(`"some value"`), MapsToTmField: nil},
		{QuestionName: "empty_string", AnswerValue: json.RawMessage(`""`), MapsToTmField: nil},
		{QuestionName: "null_answer", AnswerValue: json.RawMessage(`null`), MapsToTmField: nil},
		{QuestionName: "whitespace_only", AnswerValue: json.RawMessage(`"   "`), MapsToTmField: nil},
	}

	result := processMappedAnswers(answers)

	// The processMappedAnswers function includes all metadata; the filtering
	// happens in createThreatModelFromResponse. Verify the raw output here.
	assert.Len(t, result.metadata, 4, "processMappedAnswers should include all entries")

	// Verify empty values are present (these are what cause the 500)
	emptyCount := 0
	for _, m := range result.metadata {
		if strings.TrimSpace(m.Value) == "" {
			emptyCount++
		}
	}
	assert.Equal(t, 3, emptyCount, "should have 3 entries with empty values")
}

// TestCreateThreatModelFromSurveyResponse_DefaultsSecurityReviewerToPromoter
// verifies that promotion sets the new threat model's security reviewer to the
// promoting triager (the caller), not to the response's ReviewedBy, and that the
// reviewer holds the owner role while the requester stays owner (#1301 C4).
func TestCreateThreatModelFromSurveyResponse_DefaultsSecurityReviewerToPromoter(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		// confidential makes the response confidential; the caller then joins
		// Confidential Project Reviewers instead of Security Reviewers.
		confidential bool
		// requesterIsTriager makes the response owner the same user as the caller.
		requesterIsTriager bool
		// serviceAccount sets the display name a client-credentials token carries;
		// the identity is still the credential owner's.
		serviceAccount bool
	}{
		{name: "interactive triager"},
		{name: "service account acts as credential owner", serviceAccount: true},
		{name: "triager is the requester", requesterIsTriager: true},
		{name: "confidential response", confidential: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			origTMStore := ThreatModelStore
			origAnswerStore := GlobalSurveyAnswerStore
			origSurveyStore := GlobalSurveyStore
			origAssetStore := GlobalAssetRepository
			origDocStore := GlobalDocumentRepository
			origRepoStore := GlobalRepositoryRepository
			origResponseStore := GlobalSurveyResponseStore
			defer func() {
				ThreatModelStore = origTMStore
				GlobalSurveyAnswerStore = origAnswerStore
				GlobalSurveyStore = origSurveyStore
				GlobalAssetRepository = origAssetStore
				GlobalDocumentRepository = origDocStore
				GlobalRepositoryRepository = origRepoStore
				GlobalSurveyResponseStore = origResponseStore
			}()

			tmStore := &MockThreatModelStore{data: make(map[string]ThreatModel)}
			ThreatModelStore = tmStore
			GlobalSurveyAnswerStore = &mockSurveyAnswerStore{}
			GlobalSurveyStore = nil
			GlobalAssetRepository = nil
			GlobalDocumentRepository = nil
			GlobalRepositoryRepository = nil

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			responseID := uuid.New()
			c.Request = httptest.NewRequest("POST", "/triage/survey_responses/"+responseID.String()+"/create_threat_model", nil)

			group := GroupSecurityReviewers
			if tc.confidential {
				group = GroupConfidentialProjectReviewers
			}
			triager := asTriageUser(t, c, group)
			if tc.serviceAccount {
				c.Set("userDisplayName", "[Service Account] promotion-bot")
			}

			requester := &User{
				PrincipalType: UserPrincipalTypeUser,
				Provider:      "tmi",
				ProviderId:    "alice-provider-id",
				Email:         "alice@example.com",
			}
			if tc.requesterIsTriager {
				requester = &User{
					PrincipalType: UserPrincipalTypeUser,
					Provider:      triager.IdP,
					ProviderId:    triager.ProviderID,
					Email:         openapi_types.Email(triager.Email),
				}
			}
			// ReviewedBy is deliberately a third user: it must not become the reviewer.
			otherReviewer := &User{
				PrincipalType: UserPrincipalTypeUser,
				Provider:      "tmi",
				ProviderId:    "bob-provider-id",
				Email:         "bob@example.com",
			}
			readyStatus := ResponseStatusReadyForReview
			isConfidential := tc.confidential
			GlobalSurveyResponseStore = &mockSurveyResponseStore{
				responses: map[uuid.UUID]*SurveyResponse{
					responseID: {
						Id:             &responseID,
						Status:         &readyStatus,
						Owner:          requester,
						ReviewedBy:     otherReviewer,
						IsConfidential: &isConfidential,
					},
				},
				accessMap: map[string]AuthorizationRole{responseID.String() + ":user-123": AuthorizationRoleOwner},
			}

			(&Server{}).CreateThreatModelFromSurveyResponse(c, responseID)
			require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

			require.Len(t, tmStore.data, 1)
			var createdTM ThreatModel
			for _, tm := range tmStore.data {
				createdTM = tm
			}

			require.NotNil(t, createdTM.SecurityReviewer, "security_reviewer should default to the promoting triager")
			assert.Equal(t, triager.IdP, createdTM.SecurityReviewer.Provider)
			assert.Equal(t, triager.ProviderID, createdTM.SecurityReviewer.ProviderId)
			assert.Equal(t, triager.Email, string(createdTM.SecurityReviewer.Email))
			assert.Equal(t, tc.confidential, createdTM.IsConfidential != nil && *createdTM.IsConfidential)

			require.NotNil(t, createdTM.Authorization)
			roles := map[string]AuthorizationRole{}
			entries := map[string]int{}
			for _, a := range *createdTM.Authorization {
				roles[a.ProviderId] = a.Role
				entries[a.ProviderId]++
			}
			assert.Equal(t, RoleOwner, roles[triager.ProviderID], "promoting triager must hold owner role")
			assert.Equal(t, RoleOwner, roles[requester.ProviderId], "requester must remain owner")
			assert.Equal(t, 1, entries[triager.ProviderID], "triager must have exactly one authorization entry")
			assert.NotContains(t, roles, otherReviewer.ProviderId, "ReviewedBy must not be granted access")
			assert.Equal(t, requester.ProviderId, createdTM.Owner.ProviderId)
			if tc.requesterIsTriager {
				assert.Len(t, *createdTM.Authorization, 1, "triager == requester must not duplicate the owner entry")
			}
		})
	}
}
