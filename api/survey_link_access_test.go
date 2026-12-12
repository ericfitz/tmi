package api

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type surveyLinkModelStore struct {
	ThreatModelStoreInterface
	owner User
	err   error
}

func (s surveyLinkModelStore) GetAuthorization(string) ([]Authorization, User, error) {
	return nil, s.owner, s.err
}

func TestSurveyLinkAccess(t *testing.T) {
	original := ThreatModelStore
	t.Cleanup(func() { ThreatModelStore = original })
	id := uuid.New()
	owner := ownerLinkIdentity()
	c, _ := CreateTestGinContextWithBody("POST", "/", "application/json", nil)
	owner.SetContext(c)
	ThreatModelStore = surveyLinkModelStore{owner: User{Provider: owner.IdP, ProviderId: owner.ProviderID}}
	require.NoError(t, validateSurveyLinks(c, nil, &id, nil))
	ThreatModelStore = surveyLinkModelStore{err: ErrThreatModelNotFound}
	missing := validateSurveyLinks(c, nil, &id, nil)
	var denied *RequestError
	require.ErrorAs(t, missing, &denied)
	require.Equal(t, 403, denied.Status)
	require.NoError(t, validateSurveyLinks(c, nil, &id, &SurveyResponse{LinkedThreatModelId: &id}))
	require.NoError(t, validateSurveyLinks(c, nil, nil, &SurveyResponse{LinkedThreatModelId: &id}))
	ThreatModelStore = surveyLinkModelStore{owner: User{Provider: "other", ProviderId: "other"}}
	require.EqualError(t, validateSurveyLinks(c, nil, &id, nil), missing.Error())
	for _, method := range []string{"POST", "PUT", "PATCH", "triage"} {
		t.Run(method, func(t *testing.T) {
			ops := surveyLinkBody(t, []map[string]any{{"op": "add", "path": "/linked_threat_model_id", "value": id}})
			if method == "triage" {
				f := newTriageFixture(t)
				ctx, w := CreateTestGinContextWithBody("PATCH", "/x", "application/json-patch+json", ops)
				f.sr.SetContext(ctx)
				f.server.PatchTriageSurveyResponse(ctx, f.normalID)
				require.Equal(t, 403, w.Code, w.Body.String())
				require.Nil(t, f.respStore.responses[f.normalID].LinkedThreatModelId)
				return
			}
			store := newMockSurveyResponseStore()
			saveSurveyStores(t, newMockSurveyStore(), store)
			sid := uuid.New()
			body := surveyLinkBody(t, map[string]any{"survey_id": sid, "linked_threat_model_id": id})
			content := "application/json"
			if method == "PATCH" {
				body = ops
				content = "application/json-patch+json"
			}
			ctx, w := CreateTestGinContextWithBody(method, "/x", content, body)
			owner.SetContext(ctx)
			server := &Server{}
			if method == "POST" {
				server.CreateIntakeSurveyResponse(ctx)
				require.Empty(t, store.responses)
			} else {
				rid := seedSurveyResponse(store, sid, ResponseStatusDraft, owner.InternalUUID)
				store.accessMap[store.accessKey(rid, owner.InternalUUID)] = AuthorizationRoleOwner
				if method == "PUT" {
					server.UpdateIntakeSurveyResponse(ctx, rid, UpdateIntakeSurveyResponseParams{})
				} else {
					server.PatchIntakeSurveyResponse(ctx, rid, PatchIntakeSurveyResponseParams{})
				}
				require.Nil(t, store.responses[rid].LinkedThreatModelId)
			}
			require.Equal(t, 403, w.Code, w.Body.String())
		})
	}
}
