//go:build oracle

package api

import (
	"context"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// oracleFixtureCleanup registers the removal of one fixture on the shared ADB.
// Register it right after the fixture is created: cleanups run last-in
// first-out, so children go before their parents and a failed assertion in
// between leaks nothing. A failed removal is logged, not fatal.
func oracleFixtureCleanup(t *testing.T, what string, remove func() *gorm.DB) {
	t.Helper()
	t.Cleanup(func() {
		if err := remove().Error; err != nil {
			t.Logf("cleanup of %s failed: %v", what, err)
		}
	})
}

// TestProjectUpdateAuthorizedOracleIntegration is the live-Oracle counterpart
// to TestProjectMoveRejectsStaleAccess. GormProjectStore.update is the only
// UPDATE in the tree guarded by `EXISTS (subquery)` membership predicates
// (#1284); the oracle-db-admin review of #1354 found the generated SQL correct
// by reading gorm-oracle, with nothing exercising it against ADB.
//
// It checks, against the server-migrated schema:
//   - a caller who is in neither team is refused (403) and nothing changes;
//   - a caller in the source team only is refused (403);
//   - a caller in both teams moves the project and the version becomes 2;
//   - an administrator who is in neither team may move it back.
//
// Run via `make test-integration-oci`.
func TestProjectUpdateAuthorizedOracleIntegration(t *testing.T) {
	db := openAuditAppendOnlyOracleDB(t)
	ctx := context.Background()
	store := NewGormProjectStore(db)

	suffix := uuid.NewString()
	user := &models.User{
		InternalUUID:   models.DBVarchar(uuid.NewString()),
		Provider:       "test",
		ProviderUserID: models.NewNullableDBVarchar(strPtr("project-authz-" + suffix)),
		Email:          models.DBVarchar("project-authz-" + suffix + "@example.com"),
		Name:           models.DBVarchar("Project Authz Oracle Test"),
	}
	require.NoError(t, db.Create(user).Error)
	caller := string(user.InternalUUID)
	oracleFixtureCleanup(t, "user", func() *gorm.DB {
		return db.Where("internal_uuid = ?", caller).Delete(&models.User{})
	})

	newTeam := func(name string) string {
		team := &models.TeamRecord{
			ID:                    models.DBVarchar(uuid.NewString()),
			Name:                  models.DBVarchar(name + " " + suffix),
			CreatedByInternalUUID: user.InternalUUID,
		}
		require.NoError(t, db.Create(team).Error)
		id := string(team.ID)
		oracleFixtureCleanup(t, "team", func() *gorm.DB {
			return db.Where("id = ?", id).Delete(&models.TeamRecord{})
		})
		oracleFixtureCleanup(t, "team members", func() *gorm.DB {
			return db.Where("team_id = ?", id).Delete(&models.TeamMemberRecord{})
		})
		return id
	}
	source := newTeam("Authz Source")
	dest := newTeam("Authz Destination")

	created, err := store.Create(ctx, &Project{Name: "Authz Oracle " + suffix, TeamId: uuid.MustParse(source)}, caller)
	require.NoError(t, err)
	id := created.Id.String()

	t.Cleanup(func() {
		if err := store.Delete(context.Background(), id); err != nil {
			t.Logf("cleanup of project failed: %v", err)
		}
	})

	join := func(team string) {
		require.NoError(t, db.Create(&models.TeamMemberRecord{
			ID:               models.DBVarchar(uuid.NewString()),
			TeamID:           models.DBVarchar(team),
			UserInternalUUID: user.InternalUUID,
			Role:             "engineer",
		}).Error)
	}
	requireForbidden := func(err error) {
		t.Helper()
		var denied *RequestError
		require.ErrorAs(t, err, &denied)
		require.Equal(t, 403, denied.Status)
	}
	requireTeam := func(team string, version int) {
		t.Helper()
		var row models.ProjectRecord
		require.NoError(t, db.First(&row, "id = ?", id).Error)
		require.Equal(t, team, string(row.TeamID))
		require.Equal(t, version, row.Version)
	}

	move := &Project{Name: "Authz Oracle moved " + suffix, TeamId: uuid.MustParse(dest)}
	access := projectWriteAccess{source: source}

	// Member of neither team.
	_, _, err = store.UpdateAuthorized(ctx, id, move, caller, 1, access)
	requireForbidden(err)
	requireTeam(source, 1)

	// Member of the source team only.
	join(source)
	_, _, err = store.UpdateAuthorized(ctx, id, move, caller, 1, access)
	requireForbidden(err)
	requireTeam(source, 1)

	// Member of both teams.
	join(dest)
	got, version, err := store.UpdateAuthorized(ctx, id, move, caller, 1, access)
	require.NoError(t, err)
	require.Equal(t, 2, version)
	require.Equal(t, dest, got.TeamId.String())
	requireTeam(dest, 2)

	// An administrator needs no membership: remove both, then move it back.
	require.NoError(t, db.Where("user_internal_uuid = ?", caller).Delete(&models.TeamMemberRecord{}).Error)
	back := &Project{Name: "Authz Oracle back " + suffix, TeamId: uuid.MustParse(source)}
	got, version, err = store.UpdateAuthorized(ctx, id, back, caller, 2, projectWriteAccess{source: dest, admin: true})
	require.NoError(t, err)
	require.Equal(t, 3, version)
	require.Equal(t, source, got.TeamId.String())
	requireTeam(source, 3)
}
