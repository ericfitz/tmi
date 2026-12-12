package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Extends wsj040303's unauthorized PUT regression in #1290 to both write methods.
func TestProjectMoveAuthorization(t *testing.T) {
	for _, method := range []string{"PUT", "PATCH"} {
		for _, tc := range []struct {
			name                string
			source, dest, admin bool
			status              int
		}{
			{"source only", true, false, false, 403}, {"destination only", false, true, false, 403}, {"both", true, true, false, 200}, {"admin", false, false, true, 200},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				store := newMockProjectStore()
				seedProjectInStore(store, testProjectID, "Original", testTeamID)
				saveTeamProjectStores(t, nil, store)
				db := setupTestTeamAuthDB(t)
				other := uuid.NewString()
				member := func(ok bool) string {
					if ok {
						return testUserUUID
					}
					return other
				}
				dest := uuid.New()
				seedTeamAuthData(t, db, testTeamID, member(tc.source))
				seedTeamAuthData(t, db, dest.String(), member(tc.dest))
				seedProjectAuthData(t, db, testProjectID, testTeamID)
				old := GlobalGroupMemberRepository
				GlobalGroupMemberRepository = &mockGroupMemberStoreForAdmin{isAdminResult: tc.admin}
				t.Cleanup(func() { GlobalGroupMemberRepository = old })
				var input any = ProjectInput{Name: "Moved", TeamId: dest}
				content := "application/json"
				if method == "PATCH" {
					content = "application/json-patch+json"
					input = []PatchOperation{{Op: "replace", Path: "/team_id", Value: dest.String()}}
				}
				b, err := json.Marshal(input)
				require.NoError(t, err)
				c, w := CreateTestGinContextWithBody(method, "/projects/"+testProjectID, content, b)
				TestUsers.Owner.SetContext(c)
				if tc.admin {
					c.Set("userInternalUUID", uuid.NewString())
				}
				server := &Server{}
				id := uuid.MustParse(testProjectID)
				if method == "PUT" {
					server.UpdateProject(c, id, UpdateProjectParams{})
				} else {
					server.PatchProject(c, id, PatchProjectParams{})
				}
				require.Equal(t, tc.status, w.Code, w.Body.String())
				got := store.projects[testProjectID]
				if tc.status == http.StatusForbidden {
					require.Equal(t, testTeamID, got.TeamId.String())
					require.Equal(t, "Original", got.Name)
				} else {
					require.Equal(t, dest, got.TeamId)
				}
			})
		}
	}
}

func TestProjectMoveRejectsStaleAccess(t *testing.T) {
	db, user, team := setupProjectTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.TeamMemberRecord{}))
	caller := string(user.InternalUUID)
	store := NewGormProjectStore(db)
	ctx := t.Context()
	src := string(team.ID)
	created, err := store.Create(ctx, &Project{Name: "Before", TeamId: uuid.MustParse(src)}, caller)
	require.NoError(t, err)
	dest := uuid.New()
	seedTeamAuthData(t, db, dest.String(), caller)
	id := created.Id.String()
	change := &Project{Name: "After", TeamId: dest}
	access := projectWriteAccess{source: src}
	// Source membership has disappeared since the handler's check.
	_, _, err = store.UpdateAuthorized(ctx, id, change, caller, 1, access)
	var denied *RequestError
	require.ErrorAs(t, err, &denied)
	require.Equal(t, 403, denied.Status)
	require.NoError(t, db.Create(&models.TeamMemberRecord{ID: models.DBVarchar(uuid.NewString()), TeamID: team.ID, UserInternalUUID: user.InternalUUID, Role: "engineer"}).Error)
	got, v, err := store.UpdateAuthorized(ctx, id, change, caller, 1, access)
	require.NoError(t, err)
	require.Equal(t, 2, v)
	require.Equal(t, dest, got.TeamId)
	_, _, err = store.UpdateAuthorized(ctx, id, created, caller, VersionWildcard, access)
	require.ErrorAs(t, err, &denied)
	got, err = store.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, dest, got.TeamId)
}
