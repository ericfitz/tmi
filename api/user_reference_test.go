package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func addUser(t *testing.T, db *gorm.DB, provider, providerUserID, email string) string {
	t.Helper()
	// Time-ordered, so First() prefers the row a test adds first.
	id, err := uuid.NewV7()
	require.NoError(t, err)
	u := models.User{
		InternalUUID: models.DBVarchar(id.String()),
		Provider:     models.DBVarchar(provider),
		Email:        models.DBVarchar(email),
		Name:         "Test User",
	}
	if providerUserID != "" {
		u.ProviderUserID = models.NewNullableDBVarchar(&providerUserID)
	}
	require.NoError(t, db.Create(&u).Error)
	return string(u.InternalUUID)
}

func userEntry(provider, providerID, email string) Authorization {
	a := Authorization{
		PrincipalType: AuthorizationPrincipalTypeUser,
		Provider:      provider,
		ProviderId:    providerID,
		Role:          AuthorizationRoleReader,
	}
	if email != "" {
		e := openapi_types.Email(email)
		a.Email = &e
	}
	return a
}

// grantedUser saves one entry and returns the user the access row points at.
func grantedUser(t *testing.T, db *gorm.DB, entry Authorization) string {
	t.Helper()
	tmID := uuid.New().String()
	require.NoError(t, NewGormThreatModelStore(db).saveAuthorizationTx(db, tmID, []Authorization{entry}))
	var row models.ThreatModelAccess
	require.NoError(t, db.First(&row, "threat_model_id = ?", tmID).Error)
	return row.UserInternalUUID.String
}

// Only a login may bind a provider_user_id: a stored caller-supplied value
// would let the caller claim someone else's identifier.
func TestEnrichAuthorization_NewUserKeepsNoCallerSuppliedID(t *testing.T) {
	db := setupAuthSubjectTestDB(t)
	first := userEntry("google", "bob@example.com", "carol@example.com")
	require.NoError(t, EnrichAuthorizationEntry(context.Background(), db, &first))

	var users []models.User
	require.NoError(t, db.Find(&users).Error)
	require.Len(t, users, 1)
	assert.False(t, users[0].ProviderUserID.Valid)

	second := userEntry("google", "bob@example.com", "")
	require.NoError(t, EnrichAuthorizationEntry(context.Background(), db, &second))
	assert.NotEqual(t, string(users[0].InternalUUID), grantedUser(t, db, second))
	assert.Equal(t, "bob@example.com", string(*second.Email))
}

func TestEnrichAuthorization_UnknownIDWithoutEmailIsRejected(t *testing.T) {
	db := setupAuthSubjectTestDB(t)
	entry := userEntry("google", "1234567890", "")
	err := EnrichAuthorizationEntry(context.Background(), db, &entry)

	var reqErr *RequestError
	require.True(t, errors.As(err, &reqErr), "got %v", err)
	assert.Equal(t, http.StatusBadRequest, reqErr.Status)
	var count int64
	require.NoError(t, db.Model(&models.User{}).Count(&count).Error)
	assert.Zero(t, count)
}

// An email address names the account holding that email, not an account whose
// provider_user_id merely has the same text.
func TestUserReference_EmailShapedIDResolvesByEmail(t *testing.T) {
	db := setupAuthSubjectTestDB(t)
	addUser(t, db, "google", "bob@example.com", "carol@example.com")
	bob := addUser(t, db, "google", "google-bob", "bob@example.com")

	entry := userEntry("google", "bob@example.com", "")
	assert.Equal(t, bob, grantedUser(t, db, entry), "store")
	require.NoError(t, EnrichAuthorizationEntry(context.Background(), db, &entry))
	assert.Equal(t, "google-bob", entry.ProviderId, "enrichment")
}

// A provider may use an address other than the user's email as its ID. The
// entry the API returned for that user must still resolve to them.
func TestUserReference_EmailShapedIDWithMatchingEmail(t *testing.T) {
	db := setupAuthSubjectTestDB(t)
	dana := addUser(t, db, "saml", "dana@corp.example.com", "dana@example.com")
	assert.Equal(t, dana, grantedUser(t, db, userEntry("saml", "dana@corp.example.com", "dana@example.com")))
}

// Shares made before #1375 left rows holding an email as provider_user_id and
// no email. They must keep resolving until the person has an account.
func TestUserReference_RowWithoutEmail(t *testing.T) {
	db := setupAuthSubjectTestDB(t)
	old := addUser(t, db, "google", "bob@example.com", "")
	entry := userEntry("google", "bob@example.com", "")
	assert.Equal(t, old, grantedUser(t, db, entry))

	bob := addUser(t, db, "google", "google-bob", "bob@example.com")
	assert.Equal(t, bob, grantedUser(t, db, entry))
}

func TestUserReference_IsScopedToProvider(t *testing.T) {
	db := setupAuthSubjectTestDB(t)
	addUser(t, db, "github", "42", "other@example.com")
	addUser(t, db, "github", "gh-bob", "bob@example.com")
	want := addUser(t, db, "google", "42", "bob@example.com")

	assert.Equal(t, want, grantedUser(t, db, userEntry("google", "42", "")), "by provider_id")
	assert.Equal(t, want, grantedUser(t, db, userEntry("google", "bob@example.com", "")), "by email")
}

// Email lookups must match regardless of letter case (#1379).
func TestUserReference_EmailLookupIsCaseInsensitive(t *testing.T) {
	db := setupAuthSubjectTestDB(t)
	alice := addUser(t, db, "google", "google-alice", "Alice@Example.com")
	bob := addUser(t, db, "google", "", "bob@example.com")

	assert.Equal(t, alice, grantedUser(t, db, userEntry("google", "", "alice@example.com")), "lowercase email matches mixed-case row")
	assert.Equal(t, alice, grantedUser(t, db, userEntry("google", "ALICE@EXAMPLE.COM", "")), "uppercase email-shaped provider_id matches mixed-case row")

	entry := userEntry("google", "", "BOB@EXAMPLE.COM")
	require.NoError(t, EnrichAuthorizationEntry(context.Background(), db, &entry))
	assert.Equal(t, "bob@example.com", entry.ProviderId)
	assert.Equal(t, bob, grantedUser(t, db, entry))

	var userCount int64
	require.NoError(t, db.Model(&models.User{}).Count(&userCount).Error)
	assert.Equal(t, int64(2), userCount, "case-different email must reuse the existing pending user rather than creating a duplicate")

	assert.True(t, SamePrincipal(
		ResolvedUser{Provider: "google", ProviderID: "Bob@Example.com", Email: "Bob@Example.com", IDIsEmail: true},
		ResolvedUser{Provider: "google", ProviderID: "bob@example.com", Email: "bob@example.com", IDIsEmail: true},
	))
}

// A user who has not signed in yet has no provider_user_id. The API must
// return a usable provider_id for them and accept that entry back (#1375).
func TestAuthorization_PendingUserRoundTrips(t *testing.T) {
	db := setupAuthSubjectTestDB(t)
	bob := addUser(t, db, "google", "", "bob@example.com")
	store := NewGormThreatModelStore(db)
	tmID := uuid.New().String()
	require.NoError(t, store.saveAuthorizationTx(db, tmID, []Authorization{userEntry("google", "", "bob@example.com")}))

	got, err := store.loadAuthorization(tmID)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "bob@example.com", got[0].ProviderId)

	require.NoError(t, EnrichAuthorizationEntry(context.Background(), db, &got[0]))
	assert.Equal(t, "bob@example.com", got[0].ProviderId)
	assert.Equal(t, bob, grantedUser(t, db, got[0]))
}

// Someone else may hold an account whose provider_user_id is a pending user's
// email. A share with, or a threat model owned by, the pending user is not
// theirs.
func TestPendingUserGrant_IsNotUsableByMatchingProviderID(t *testing.T) {
	db := setupAuthSubjectTestDB(t)
	addUser(t, db, "google", "bob@example.com", "carol@example.com")
	carol := ResolvedUser{Provider: "google", ProviderID: "bob@example.com", Email: "carol@example.com"}
	entry := userEntry("google", "bob@example.com", "")
	entry.Role = AuthorizationRoleOwner
	require.NoError(t, EnrichAuthorizationEntry(context.Background(), db, &entry))

	store := NewGormThreatModelStore(db)
	tmID := uuid.New().String()
	require.NoError(t, store.saveAuthorizationTx(db, tmID, []Authorization{entry}))
	acl, err := store.loadAuthorization(tmID)
	require.NoError(t, err)
	other := User{Provider: "google", ProviderId: "google-dan", Email: "dan@example.com"}
	pending := User{Provider: "google", ProviderId: "bob@example.com", Email: "bob@example.com"}
	assert.False(t, AccessCheckWithGroups(carol, nil, RoleReader, AuthorizationData{Type: AuthTypeTMI10, Owner: other, Authorization: acl}), "shared")
	assert.False(t, AccessCheckWithGroups(carol, nil, RoleReader, AuthorizationData{Type: AuthTypeTMI10, Owner: pending}), "owner")

	require.NoError(t, db.AutoMigrate(&models.SurveyResponseAccess{}))
	pendingID := grantedUser(t, db, entry)
	responseID := uuid.New().String()
	require.NoError(t, db.Create(&models.SurveyResponseAccess{
		SurveyResponseID: models.DBVarchar(responseID), SubjectType: "user",
		UserInternalUUID: models.NewNullableDBVarchar(&pendingID), Role: "owner",
	}).Error)
	surveyACL, err := (&GormSurveyResponseStore{db: db}).loadAuthorization(context.Background(), responseID)
	require.NoError(t, err)
	require.Len(t, surveyACL, 1)
	assert.False(t, AccessCheckWithGroups(carol, nil, RoleReader, AuthorizationData{Type: AuthTypeTMI10, Owner: other, Authorization: surveyACL}), "survey response")
}

// Entries the server builds itself must name the same account the user has,
// even when the provider's ID for them is an address other than their email.
func TestServerBuiltEntries_ResolveToTheSameUser(t *testing.T) {
	db := setupAuthSubjectTestDB(t)
	dana := addUser(t, db, "saml", "dana@corp.example.com", "dana@example.com")
	user := User{Provider: "saml", ProviderId: "dana@corp.example.com", Email: "dana@example.com"}

	assert.Equal(t, dana, grantedUser(t, db, ownerAuthorization(user)), "owner")
	assert.Equal(t, dana, grantedUser(t, db, ApplySecurityReviewerRule(nil, &user)[0]), "security reviewer")
	assert.Equal(t, dana, grantedUser(t, db, ApplyOwnershipTransferRule(nil, user, User{ProviderId: "new-owner"})[0]), "previous owner")
}

// A writer may send the ACL back but not change whom it names. Entries from
// before #1375 must not make their request look like an ACL change.
func TestWriterUpdate_KeepsStoredGrants(t *testing.T) {
	tmStore, ds, owner, tmID := setupStampedStores(t)
	origTM, origDiagram := ThreatModelStore, DiagramStore
	defer func() { ThreatModelStore, DiagramStore = origTM, origDiagram }()
	ThreatModelStore, DiagramStore = tmStore, ds
	provider := string(owner.Provider)
	addUser(t, ds.db, provider, "old@example.com", "")
	addUser(t, ds.db, provider, "", "bob@example.com")
	addUser(t, ds.db, provider, "wendy", "wendy@example.com")
	require.NoError(t, tmStore.saveAuthorizationTx(ds.db, tmID, []Authorization{
		userEntry(provider, "old@example.com", ""),
		userEntry(provider, "bob@example.com", ""),
		{PrincipalType: AuthorizationPrincipalTypeUser, Provider: provider, ProviderId: "wendy", Role: RoleWriter},
	}))
	addUser(t, ds.db, provider, "real-old", "old@example.com")
	addUser(t, ds.db, provider, "bob@example.com", "wendy2@example.com")

	wendy := models.User{Provider: owner.Provider, Email: "wendy@example.com"}
	id := "wendy"
	wendy.ProviderUserID = models.NewNullableDBVarchar(&id)
	r := ginWithUser(&wendy)
	r.Use(func(c *gin.Context) { c.Set("userRole", RoleWriter) })
	h := NewThreatModelHandler(NewWebSocketHubForTests())
	r.PATCH("/threat_models/:threat_model_id", h.PatchThreatModel)
	r.PUT("/threat_models/:threat_model_id", h.UpdateThreatModel)

	send := func(method, contentType string, body any) (*httptest.ResponseRecorder, []Authorization) {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(method, "/threat_models/"+tmID, bytes.NewReader(data))
		req.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		stored, err := tmStore.loadAuthorization(tmID)
		require.NoError(t, err)
		return w, stored
	}

	w, stored := send("PATCH", "application/json-patch+json", []map[string]any{{"op": "replace", "path": "/name", "value": "n"}})
	assert.Len(t, stored, 3)
	var patched ThreatModel
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &patched))
	for _, a := range derefAuthSlice(patched.Authorization) {
		assert.NotNil(t, a.DisplayName, "display_name of %s", a.ProviderId)
	}

	edited := stored
	for i := range edited {
		edited[i].DisplayName = nil
		if edited[i].ProviderId == "bob@example.com" {
			e := openapi_types.Email("wendy2@example.com")
			edited[i].Email = &e
		}
	}
	_, stored = send("PUT", "application/json", map[string]any{"name": "n", "threat_model_framework": "STRIDE", "authorization": edited})
	assert.Len(t, stored, 3)
	for _, a := range stored {
		assert.NotEqual(t, "wendy2@example.com", authorizationEmail(a))
	}
}
