package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// putThreatModelAs sends PUT /threat_models/{id} as the given user and role.
func putThreatModelAs(t *testing.T, userEmail string, role Role, payload map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("userEmail", userEmail)
		c.Set("userID", userEmail)
		c.Set("userProvider", "test")
		c.Set("userIdP", "test")
		c.Set("userRole", role)
		c.Next()
	})
	handler := NewThreatModelHandler(NewWebSocketHubForTests())
	router.PUT("/threat_models/:threat_model_id", handler.UpdateThreatModel)

	body, err := json.Marshal(payload)
	require.NoError(t, err)
	req, _ := http.NewRequest("PUT", "/threat_models/"+TestFixtures.ThreatModelID, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// fixtureACLPayload returns the fixture threat model's stored ACL as request
// entries, with optional per-entry overrides keyed by provider_id.
func fixtureACLPayload(overrides map[string]map[string]any) []map[string]any {
	entries := []struct {
		id   string
		role string
	}{
		{TestFixtures.OwnerUser, "owner"},
		{TestFixtures.WriterUser, "writer"},
		{TestFixtures.ReaderUser, "reader"},
	}
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		entry := map[string]any{"principal_type": "user", "provider": "test", "provider_id": e.id, "role": e.role}
		for k, v := range overrides[e.id] {
			entry[k] = v
		}
		out = append(out, entry)
	}
	return out
}

func basePutPayload() map[string]any {
	return map[string]any{"name": "Renamed", "threat_model_framework": "STRIDE"}
}

// requireFixtureACLUnchanged asserts the stored ACL still grants the writer
// and reader their original roles with their original provider and type.
func requireFixtureACLUnchanged(t *testing.T) {
	t.Helper()
	tm, err := ThreatModelStore.Get(TestFixtures.ThreatModelID)
	require.NoError(t, err)
	got := map[string]Authorization{}
	for _, a := range derefAuthSlice(tm.Authorization) {
		got[a.ProviderId] = a
	}
	for id, role := range map[string]AuthorizationRole{TestFixtures.WriterUser: RoleWriter, TestFixtures.ReaderUser: RoleReader} {
		a, ok := got[id]
		require.True(t, ok, "ACL entry for %s was removed", id)
		assert.Equal(t, role, a.Role)
		assert.Equal(t, "test", a.Provider)
		assert.Equal(t, AuthorizationPrincipalTypeUser, a.PrincipalType)
	}
}

// TestUpdateThreatModel_WriterCannotClearACL is a regression test for #1268:
// a writer's PUT that omitted authorization, or sent [], skipped the owner
// check and the store then deleted every ACL entry.
func TestUpdateThreatModel_WriterCannotClearACL(t *testing.T) {
	cases := map[string]func(map[string]any){
		"omitted": func(map[string]any) {},
		"empty":   func(p map[string]any) { p["authorization"] = []map[string]any{} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			InitTestFixtures()
			payload := basePutPayload()
			mutate(payload)
			w := putThreatModelAs(t, TestFixtures.WriterUser, RoleWriter, payload)
			assert.Equal(t, http.StatusForbidden, w.Code, "body: %s", w.Body.String())
			requireFixtureACLUnchanged(t)
		})
	}
}

// TestUpdateThreatModel_WriterCannotAlterACLSubject is a regression test for
// #1268: authorizationEqual compared only provider_id and role, so a writer
// could change an entry's provider or principal type without the owner check.
func TestUpdateThreatModel_WriterCannotAlterACLSubject(t *testing.T) {
	cases := map[string]map[string]any{
		"provider":       {"provider": "github"},
		"principal_type": {"principal_type": "group"},
	}
	for name, override := range cases {
		t.Run(name, func(t *testing.T) {
			InitTestFixtures()
			payload := basePutPayload()
			payload["authorization"] = fixtureACLPayload(map[string]map[string]any{TestFixtures.ReaderUser: override})
			w := putThreatModelAs(t, TestFixtures.WriterUser, RoleWriter, payload)
			assert.Equal(t, http.StatusForbidden, w.Code, "body: %s", w.Body.String())
			requireFixtureACLUnchanged(t)
		})
	}
}

// TestUpdateThreatModel_WriterUnchangedACLAllowed: a writer that sends the
// stored ACL back unchanged is not changing authorization.
func TestUpdateThreatModel_WriterUnchangedACLAllowed(t *testing.T) {
	InitTestFixtures()
	payload := basePutPayload()
	payload["authorization"] = fixtureACLPayload(nil)
	w := putThreatModelAs(t, TestFixtures.WriterUser, RoleWriter, payload)
	require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())
	requireFixtureACLUnchanged(t)

	tm, err := ThreatModelStore.Get(TestFixtures.ThreatModelID)
	require.NoError(t, err)
	assert.Equal(t, "Renamed", tm.Name)
}

// TestUpdateThreatModel_OwnerCanClearACL: the owner may clear the ACL with [].
func TestUpdateThreatModel_OwnerCanClearACL(t *testing.T) {
	InitTestFixtures()
	payload := basePutPayload()
	payload["authorization"] = []map[string]any{}
	w := putThreatModelAs(t, TestFixtures.OwnerUser, RoleOwner, payload)
	require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())

	tm, err := ThreatModelStore.Get(TestFixtures.ThreatModelID)
	require.NoError(t, err)
	for _, a := range derefAuthSlice(tm.Authorization) {
		assert.NotEqual(t, TestFixtures.WriterUser, a.ProviderId, "writer entry should be cleared")
		assert.NotEqual(t, TestFixtures.ReaderUser, a.ProviderId, "reader entry should be cleared")
	}
}

// TestUpdateThreatModel_RejectsOwnerAndSecurityReviewer is a regression test
// for #1287: the PUT handler decoded owner and security_reviewer although the
// spec forbids them, so a writer could name themselves security reviewer and
// have the business rules grant them owner after the owner check. Both fields
// are now rejected with 400 and nothing is stored.
func TestUpdateThreatModel_RejectsOwnerAndSecurityReviewer(t *testing.T) {
	// The case table reads TestFixtures, so initialize it first; otherwise an
	// isolated run builds the table from empty user names.
	InitTestFixtures()
	cases := map[string]struct {
		role  Role
		user  string
		field string
		value any
	}{
		"writer_security_reviewer_self": {RoleWriter, TestFixtures.WriterUser, "security_reviewer", map[string]any{
			"principal_type": "user", "provider": "test", "provider_id": TestFixtures.WriterUser,
			"display_name": "Writer", "email": TestFixtures.WriterUser,
		}},
		"writer_owner": {RoleWriter, TestFixtures.WriterUser, "owner", TestFixtures.WriterUser},
		"owner_owner":  {RoleOwner, TestFixtures.OwnerUser, "owner", TestFixtures.WriterUser},
		"owner_reviewer": {RoleOwner, TestFixtures.OwnerUser, "security_reviewer", map[string]any{
			"principal_type": "user", "provider": "test", "provider_id": TestFixtures.WriterUser,
			"display_name": "Writer", "email": TestFixtures.WriterUser,
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			InitTestFixtures()
			before, err := ThreatModelStore.Get(TestFixtures.ThreatModelID)
			require.NoError(t, err)

			payload := basePutPayload()
			payload["authorization"] = fixtureACLPayload(nil)
			payload[tc.field] = tc.value
			w := putThreatModelAs(t, tc.user, tc.role, payload)
			assert.Equal(t, http.StatusBadRequest, w.Code, "body: %s", w.Body.String())
			// The 400 must come from the prohibited-field check, not from some
			// unrelated validation failure in the field's value.
			assert.Contains(t, w.Body.String(), "Field '"+tc.field+"' is not allowed in PUT requests")

			after, err := ThreatModelStore.Get(TestFixtures.ThreatModelID)
			require.NoError(t, err)
			assert.Equal(t, before.Owner, after.Owner)
			assert.Equal(t, before.SecurityReviewer, after.SecurityReviewer)
			assert.Equal(t, before.Name, after.Name)
			assert.Equal(t, derefAuthSlice(before.Authorization), derefAuthSlice(after.Authorization))
			requireFixtureACLUnchanged(t)
		})
	}
}
