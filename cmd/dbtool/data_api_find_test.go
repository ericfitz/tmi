package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// newTestAPIClient returns an apiClient pointed at a stub server.
func newTestAPIClient(t *testing.T, handler http.HandlerFunc) *apiClient {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return newAPIClient(srv.URL, "test-token")
}

func writeJSON(t *testing.T, w http.ResponseWriter, payload map[string]any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		t.Fatalf("encode stub response: %v", err)
	}
}

// The /admin/groups case: matches on group_name, returns internal_uuid.
func TestFindExistingByFieldHTTP_UsesMatchKeyAndIDKey(t *testing.T) {
	c := newTestAPIClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{"groups": []any{
			map[string]any{"group_name": "other", "internal_uuid": "uuid-other"},
			map[string]any{"group_name": "administrators", "internal_uuid": "uuid-admin"},
		}})
	})

	got, err := c.findExistingByFieldHTTP("/admin/groups", "groups", "group_name", "administrators", "internal_uuid")
	if err != nil || got != "uuid-admin" {
		t.Fatalf("got %q, %v, want %q", got, err, "uuid-admin")
	}
}

func TestFindExistingByFieldHTTP_NoMatchReturnsEmpty(t *testing.T) {
	c := newTestAPIClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{"groups": []any{
			map[string]any{"group_name": "other", "internal_uuid": "uuid-other"},
		}})
	})

	if got, err := c.findExistingByFieldHTTP("/admin/groups", "groups", "group_name", "absent", "internal_uuid"); err != nil || got != "" {
		t.Fatalf("got %q, %v, want empty and no error", got, err)
	}
}

func TestFindExistingByFieldHTTP_ErrorStatusIsAnError(t *testing.T) {
	c := newTestAPIClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})

	if got, err := c.findExistingByFieldHTTP("/teams", "teams", "name", "anything", "id"); err == nil {
		t.Fatalf("got %q and no error, want an error", got)
	}
}

// Auth previously came from the SDK's configured DefaultHeader; it must still
// be sent now that these lookups go through apiRequest.
func TestFindExistingByFieldHTTP_SendsBearerToken(t *testing.T) {
	var gotAuth string
	c := newTestAPIClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		writeJSON(t, w, map[string]any{"teams": []any{}})
	})

	if _, err := c.findExistingByFieldHTTP("/teams", "teams", "name", "x", "id"); err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if gotAuth != "Bearer test-token" {
		t.Fatalf("got %q, want %q", gotAuth, "Bearer test-token")
	}
}

func TestFindExistingByNameHTTP_DefaultsToNameAndID(t *testing.T) {
	c := newTestAPIClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{"teams": []any{
			map[string]any{"name": "platform", "id": "team-1"},
		}})
	})

	if got, err := c.findExistingByNameHTTP("/teams", "teams", "platform"); err != nil || got != "team-1" {
		t.Fatalf("got %q, %v, want %q", got, err, "team-1")
	}
}

// Each former SDK helper must hit the right path and read the right array key.
func TestFindExistingHelpers_UseCorrectPathAndItemsKey(t *testing.T) {
	cases := []struct {
		name     string
		wantPath string
		itemsKey string
		idKey    string
		nameKey  string
		call     func(c *apiClient) (string, error)
	}{
		{"threat model", "/threat_models", "threat_models", "id", "name",
			func(c *apiClient) (string, error) { return c.findExistingTM("target") }},
		{"team", "/teams", "teams", "id", "name",
			func(c *apiClient) (string, error) { return c.findExistingTeam("target") }},
		{"project", "/projects", "projects", "id", "name",
			func(c *apiClient) (string, error) { return c.findExistingProject("target") }},
		{"webhook", "/admin/webhooks/subscriptions", "subscriptions", "id", "name",
			func(c *apiClient) (string, error) { return c.findExistingWebhook("target") }},
		{"group", "/admin/groups", "groups", "internal_uuid", "group_name",
			func(c *apiClient) (string, error) { return c.findExistingGroup("target") }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			c := newTestAPIClient(t, func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				writeJSON(t, w, map[string]any{tc.itemsKey: []any{
					map[string]any{tc.nameKey: "target", tc.idKey: "found-id"},
				}})
			})

			if got, err := tc.call(c); err != nil || got != "found-id" {
				t.Fatalf("got %q, %v, want %q", got, err, "found-id")
			}
			if gotPath != tc.wantPath {
				t.Fatalf("path %q, want %q", gotPath, tc.wantPath)
			}
		})
	}
}

// findIDInList must stop after a bounded number of pages and return an error
// rather than looping forever against an endpoint that never ends (#1379).
func TestFindIDInList_StopsAtMaxPages(t *testing.T) {
	fullPage := make([]any, listPageSize)
	for i := range fullPage {
		fullPage[i] = map[string]any{"id": fmt.Sprintf("other-%d", i), "name": "other"}
	}
	const safetyLimit = 150
	var requests int
	c := newTestAPIClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests > safetyLimit {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSON(t, w, map[string]any{"teams": fullPage})
	})

	got, err := c.findExistingByNameHTTP("/teams", "teams", "missing")
	if err == nil || got != "" {
		t.Fatalf("got id %q, err %v, want empty id and page-cap error", got, err)
	}
	if requests > safetyLimit {
		t.Fatalf("findIDInList exceeded safety limit (%d requests) with no page cap", requests)
	}
	if requests != 100 {
		t.Fatalf("got %d page requests, want 100", requests)
	}
}

func TestFindIDInList_FindsMatchOnLastAllowedPage(t *testing.T) {
	const targetPage = 99 // 0-indexed 100th page
	c := newTestAPIClient(t, func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		page := offset / listPageSize
		items := make([]any, listPageSize)
		for i := range items {
			items[i] = map[string]any{"id": fmt.Sprintf("other-%d-%d", page, i), "name": "other"}
		}
		if page == targetPage {
			items[listPageSize-1] = map[string]any{"id": "last-page-id", "name": "target"}
		}
		writeJSON(t, w, map[string]any{"teams": items})
	})

	got, err := c.findExistingByNameHTTP("/teams", "teams", "target")
	if err != nil || got != "last-page-id" {
		t.Fatalf("got %q, %v, want %q", got, err, "last-page-id")
	}
}
