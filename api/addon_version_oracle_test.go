//go:build oracle

package api

import (
	"context"
	"strings"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// TestAddonVersionUpgradeOracleIntegration is the live-Oracle counterpart to
// TestAddonUpgradePostgresIntegration (#1283, #1355): adding the NOT NULL
// DEFAULT 1 `version` column to a populated add-ons table through the GORM
// migrator, then a version check that succeeds and one that is stale.
//
// Oracle has no transaction-scoped temporary copy of a table and DDL commits,
// so the test works on a scratch copy of the add-ons table (same columns, no
// rows) and drops it afterwards. The shared ADDONS table is never altered.
//
// Run via `make test-integration-oci`.
func TestAddonVersionUpgradeOracleIntegration(t *testing.T) {
	db := openAuditAppendOnlyOracleDB(t)
	ctx := context.Background()

	scratch := "ADDONS_UPG_" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:12])
	require.NoError(t, db.Exec("CREATE TABLE "+scratch+" AS SELECT * FROM "+models.Addon{}.TableName()+" WHERE 1 = 0").Error)
	t.Cleanup(func() {
		require.NoError(t, db.Exec("DROP TABLE "+scratch+" PURGE").Error)
	})

	// Recreate the pre-#1283 shape and populate it.
	require.NoError(t, db.Exec("ALTER TABLE "+scratch+" DROP COLUMN version").Error)
	id := uuid.NewString()
	require.NoError(t, db.Exec(
		"INSERT INTO "+scratch+" (id, name, webhook_id, created_at, objects) VALUES (?, ?, ?, CURRENT_TIMESTAMP, ?)",
		id, "Scanner", uuid.NewString(), `["threat_model"]`,
	).Error)

	// The upgrade: the same AddColumn AutoMigrate issues for the new field.
	require.NoError(t, db.Table(scratch).Migrator().AddColumn(&models.Addon{}, "Version"))

	readVersion := func() int {
		t.Helper()
		var version int
		require.NoError(t, db.Raw("SELECT version FROM "+scratch+" WHERE id = ?", id).Scan(&version).Error)
		return version
	}
	require.Equal(t, 1, readVersion(), "the existing row must read the column default after the upgrade")

	// A row inserted without the column still gets the default (NOT NULL holds).
	second := uuid.NewString()
	require.NoError(t, db.Exec(
		"INSERT INTO "+scratch+" (id, name, webhook_id, created_at, objects) VALUES (?, ?, ?, CURRENT_TIMESTAMP, ?)",
		second, "Second", uuid.NewString(), `["threat_model"]`,
	).Error)

	v, err := CheckAndBumpVersion(ctx, db, scratch, id, 1)
	require.NoError(t, err)
	require.Equal(t, 2, v)
	require.Equal(t, 2, readVersion())

	_, err = CheckAndBumpVersion(ctx, db, scratch, id, 1)
	require.ErrorIs(t, err, ErrVersionMismatch, "a stale expected version must conflict")
	require.Equal(t, 2, readVersion(), "a stale check must not bump the version")
}

// TestAddonPatchVersionOracleIntegration drives GormAddonStore.Patch against
// the server-migrated ADDONS table on Oracle: a versioned PATCH that succeeds
// and writes only the touched column, then the same PATCH with the now-stale
// version, which must conflict and change nothing (#1283, #1355). Patch runs
// at READ COMMITTED (ADR 2026-09-17, rule 4).
//
// Run via `make test-integration-oci`.
func TestAddonPatchVersionOracleIntegration(t *testing.T) {
	db := openAuditAppendOnlyOracleDB(t)
	ctx := context.Background()
	store := NewGormAddonStore(db)

	suffix := uuid.NewString()
	owner := &models.User{
		InternalUUID:   models.DBVarchar(uuid.NewString()),
		Provider:       "test",
		ProviderUserID: models.NewNullableDBVarchar(strPtr("addon-patch-" + suffix)),
		Email:          models.DBVarchar("addon-patch-" + suffix + "@example.com"),
		Name:           models.DBVarchar("Addon Patch Oracle Test"),
	}
	require.NoError(t, db.Create(owner).Error)
	oracleFixtureCleanup(t, "user", func() *gorm.DB {
		return db.Where("internal_uuid = ?", string(owner.InternalUUID)).Delete(&models.User{})
	})
	webhook := &models.WebhookSubscription{
		ID:                models.DBVarchar(uuid.NewString()),
		OwnerInternalUUID: owner.InternalUUID,
		Name:              models.DBVarchar("addon-patch-" + suffix),
		URL:               models.DBText("https://example.com/hook"),
		Events:            models.StringArray{"addon.invoked"},
	}
	require.NoError(t, db.Create(webhook).Error)
	oracleFixtureCleanup(t, "webhook", func() *gorm.DB {
		return db.Where("id = ?", string(webhook.ID)).Delete(&models.WebhookSubscription{})
	})

	addon := &Addon{
		Name:        "Patch Oracle " + suffix,
		WebhookID:   uuid.MustParse(string(webhook.ID)),
		Description: "before",
		Objects:     []string{"threat_model"},
	}
	require.NoError(t, store.Create(ctx, addon))
	t.Cleanup(func() {
		if err := store.Delete(context.Background(), addon.ID); err != nil {
			t.Logf("cleanup of add-on failed: %v", err)
		}
	})

	// ADR rule 4 lets Patch validate threat_model_id with a plain read only
	// because a foreign key also enforces it.
	require.True(t, db.Migrator().HasConstraint(&models.Addon{}, "ThreatModel"),
		"addons.threat_model_id must be backed by a foreign key")

	created, err := store.Get(ctx, addon.ID)
	require.NoError(t, err)
	require.Equal(t, 1, created.Version)

	ops := []PatchOperation{{Op: "replace", Path: "/name", Value: "Patched " + suffix}}
	got, version, err := store.Patch(ctx, addon.ID, ops, 1)
	require.NoError(t, err)
	require.Equal(t, 2, version)
	require.Equal(t, "Patched "+suffix, got.Name)
	require.Equal(t, "before", got.Description, "an untouched column must survive the patch")
	require.Equal(t, created.WebhookID, got.WebhookID)

	stale := []PatchOperation{{Op: "replace", Path: "/name", Value: "Stale " + suffix}}
	_, _, err = store.Patch(ctx, addon.ID, stale, 1)
	require.ErrorIs(t, err, ErrVersionMismatch)

	after, err := store.Get(ctx, addon.ID)
	require.NoError(t, err)
	require.Equal(t, 2, after.Version)
	require.Equal(t, "Patched "+suffix, after.Name, "a stale patch must not write")
}
