package main

import (
	"fmt"
	"net/http"
	"strconv"
	"testing"
)

// seedStub serves one list endpoint page by page, as the API does, and counts
// the creates a seeder sends to it.
type seedStub struct {
	itemsKey string
	items    []any
	status   int // list response status; 0 means 200
	creates  int
}

func (s *seedStub) client(t *testing.T) *apiClient {
	return newTestAPIClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			s.creates++
			w.WriteHeader(http.StatusCreated)
			writeJSON(t, w, map[string]any{"id": "created-id"})
			return
		}
		if s.status != 0 {
			w.WriteHeader(s.status)
			return
		}
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		start := min(offset, len(s.items))
		end := min(start+limit, len(s.items))
		writeJSON(t, w, map[string]any{s.itemsKey: s.items[start:end], "total": len(s.items)})
	})
}

// fillerThenTarget returns two full pages of other rows followed by target.
func fillerThenTarget(target map[string]any) []any {
	items := make([]any, 0, 201)
	for i := range 200 {
		items = append(items, map[string]any{"id": fmt.Sprintf("other-%d", i), "name": "other"})
	}
	return append(items, target)
}

// Re-seeding must reuse a fixture wherever it sits in the list: stopping at
// the first page created a second copy on servers with over 100 rows (#1374).
func TestReseed_ReusesFixtureBeyondFirstPage(t *testing.T) {
	cases := []struct {
		name     string
		itemsKey string
		target   map[string]any
		seed     func(c *apiClient) (*SeedResult, error)
	}{
		{"threat model", "threat_models", map[string]any{"id": "existing", "name": "target"},
			func(c *apiClient) (*SeedResult, error) {
				return c.seedThreatModel(SeedEntry{Kind: kindThreatModel, Data: map[string]any{"name": "target"}}, RefMap{})
			}},
		{"survey response", "survey_responses", map[string]any{"id": "existing", "survey_id": "survey-1", "status": "draft"},
			func(c *apiClient) (*SeedResult, error) {
				return c.seedSurveyResponse(SeedEntry{Kind: kindSurveyResponse, Data: map[string]any{"survey_id": "survey-1"}}, RefMap{})
			}},
		{"usability feedback", "items", map[string]any{"id": "existing", "client_id": "client", "surface": "surface"},
			func(c *apiClient) (*SeedResult, error) {
				return c.seedUsabilityFeedback(SeedEntry{Kind: kindUsabilityFeedback,
					Data: map[string]any{"client_id": "client", "surface": "surface"}})
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &seedStub{itemsKey: tc.itemsKey, items: fillerThenTarget(tc.target)}
			res, err := tc.seed(stub.client(t))
			if err != nil {
				t.Fatalf("seed: %v", err)
			}
			if res.ID != "existing" || stub.creates != 0 {
				t.Fatalf("got id %q with %d creates, want the existing row and no create", res.ID, stub.creates)
			}
		})
	}
}

// The threat model feedback listing holds its rows under "items".
func TestReseed_ReusesThreatModelFeedback(t *testing.T) {
	stub := &seedStub{itemsKey: "items", items: []any{map[string]any{"id": "existing"}}}
	res, err := stub.client(t).seedFeedback(
		SeedEntry{Kind: kindFeedback, Data: map[string]any{"threat_model_ref": "tm"}},
		RefMap{"tm": &SeedResult{ID: "tm-1"}})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if res.ID != "existing" || stub.creates != 0 {
		t.Fatalf("got id %q with %d creates, want the existing row and no create", res.ID, stub.creates)
	}
}

// A lookup that failed says nothing about whether the fixture exists, so
// seeding must stop instead of creating what may be a second copy.
func TestReseed_FailedLookupDoesNotCreate(t *testing.T) {
	stub := &seedStub{status: http.StatusServiceUnavailable}
	_, err := stub.client(t).seedThreatModel(
		SeedEntry{Kind: kindThreatModel, Data: map[string]any{"name": "target"}}, RefMap{})
	if err == nil || stub.creates != 0 {
		t.Fatalf("got err %v with %d creates, want an error and no create", err, stub.creates)
	}
}
