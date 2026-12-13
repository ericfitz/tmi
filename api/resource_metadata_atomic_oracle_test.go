//go:build oracle

package api

import (
	"context"
	"strings"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/ericfitz/tmi/internal/dberrors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// TestResourceMetadataAtomicOracleIntegration is the live-Oracle counterpart
// to TestResourceMetadataAtomic (#1352, #1355): metadata is written in the
// same transaction as the document or repository row, so a metadata failure
// must roll back the whole update and the whole create. Two failures are
// used: one the database raises itself (a value longer than the column, which
// on Oracle rolls back only that statement and leaves the transaction open),
// and one injected before any SQL is sent.
//
// Run via `make test-integration-oci`.
func TestResourceMetadataAtomicOracleIntegration(t *testing.T) {
	ctx := context.Background()
	fixtures := openAuditAppendOnlyOracleDB(t)

	suffix := uuid.NewString()
	user := &models.User{
		InternalUUID:   models.DBVarchar(uuid.NewString()),
		Provider:       "test",
		ProviderUserID: models.NewNullableDBVarchar(strPtr("md-atomic-" + suffix)),
		Email:          models.DBVarchar("md-atomic-" + suffix + "@example.com"),
		Name:           models.DBVarchar("Metadata Atomic Oracle Test"),
	}
	require.NoError(t, fixtures.Create(user).Error)
	oracleFixtureCleanup(t, "user", func() *gorm.DB {
		return fixtures.Where("internal_uuid = ?", string(user.InternalUUID)).Delete(&models.User{})
	})

	// threat_models.alias is unique, so the fixture cannot take the default 0.
	var alias int32
	require.NoError(t, fixtures.Transaction(func(tx *gorm.DB) error {
		var err error
		alias, err = AllocateNextAlias(ctx, tx, "__global__", "threat_model")
		return err
	}))
	tm := &models.ThreatModel{
		ID:                    models.DBVarchar(uuid.NewString()),
		OwnerInternalUUID:     user.InternalUUID,
		CreatedByInternalUUID: user.InternalUUID,
		Name:                  models.DBVarchar("Metadata Atomic " + suffix),
		Alias:                 alias,
	}
	require.NoError(t, fixtures.Create(tm).Error)
	tmID := string(tm.ID)

	oracleFixtureCleanup(t, "threat model", func() *gorm.DB {
		return fixtures.Unscoped().Where("id = ?", tmID).Delete(&models.ThreatModel{})
	})
	oracleFixtureCleanup(t, "alias counters", func() *gorm.DB {
		return fixtures.Where("parent_id = ?", tmID).Delete(&models.AliasCounter{})
	})
	oracleFixtureCleanup(t, "repositories", func() *gorm.DB {
		return fixtures.Unscoped().Where("threat_model_id = ?", tmID).Delete(&models.Repository{})
	})
	oracleFixtureCleanup(t, "documents", func() *gorm.DB {
		return fixtures.Unscoped().Where("threat_model_id = ?", tmID).Delete(&models.Document{})
	})
	var entityIDs []string
	oracleFixtureCleanup(t, "metadata", func() *gorm.DB {
		if len(entityIDs) == 0 {
			return fixtures
		}
		return fixtures.Where("entity_id IN ?", entityIDs).Delete(&models.Metadata{})
	})

	md := []Metadata{{Key: "stage", Value: "initial"}}
	// Longer than the metadata value column, so the database rejects it.
	oversize := []Metadata{{Key: "stage", Value: strings.Repeat("x", 5000)}}
	// failMetadata makes every later metadata insert on this handle fail, so
	// each subtest opens its own connection.
	failMetadata := func(db *gorm.DB) {
		require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:fail_metadata", func(tx *gorm.DB) {
			if tx.Statement.Table == (models.Metadata{}).TableName() {
				_ = tx.AddError(dberrors.ErrConstraint)
			}
		}))
	}

	t.Run("document", func(t *testing.T) {
		db := openAuditAppendOnlyOracleDB(t)
		repo := NewGormDocumentRepository(db, nil, nil)
		docs := []Document{{Name: "Initial", Uri: "https://example.com/doc", Metadata: &md}}
		require.NoError(t, repo.BulkCreate(ctx, docs, tmID))
		id := docs[0].Id.String()
		entityIDs = append(entityIDs, id)

		got, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, &md, got.Metadata)

		// A successful update replaces the metadata with the row.
		next := []Metadata{{Key: "stage", Value: "reviewed"}, {Key: "owner", Value: "team"}}
		got.Name = "Renamed"
		got.Metadata = &next
		require.NoError(t, repo.Update(ctx, got, tmID))
		got, err = repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, "Renamed", got.Name)
		require.Equal(t, map[string]string{"stage": "reviewed", "owner": "team"}, metadataKeys(got.Metadata))

		// The database rejects the metadata row; the rename must not commit.
		got.Name = "Oversize"
		got.Metadata = &oversize
		require.Error(t, repo.Update(ctx, got, tmID))
		got, err = repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, "Renamed", got.Name, "a rejected metadata row must roll back the document update")
		require.Equal(t, map[string]string{"stage": "reviewed", "owner": "team"}, metadataKeys(got.Metadata))

		failMetadata(db)
		got.Name = "Changed"
		require.Error(t, repo.Update(ctx, got, tmID))
		after, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, "Renamed", after.Name, "a metadata failure must roll back the document update")
		require.Equal(t, map[string]string{"stage": "reviewed", "owner": "team"}, metadataKeys(after.Metadata))

		newID := uuid.New()
		require.Error(t, repo.Create(ctx, &Document{Id: &newID, Name: "New", Uri: "https://example.com/new", Metadata: &md}, tmID))
		var count int64
		require.NoError(t, fixtures.Model(&models.Document{}).Where("id = ?", newID.String()).Count(&count).Error)
		require.Zero(t, count, "a metadata failure must roll back the document create")
	})

	t.Run("repository", func(t *testing.T) {
		db := openAuditAppendOnlyOracleDB(t)
		repo := NewGormRepositoryRepository(db, nil, nil)
		name := "Initial"
		repos := []Repository{{Name: &name, Uri: "https://example.com/repo", Metadata: &md}}
		require.NoError(t, repo.BulkCreate(ctx, repos, tmID))
		id := repos[0].Id.String()
		entityIDs = append(entityIDs, id)

		got, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, &md, got.Metadata)

		next := []Metadata{{Key: "stage", Value: "reviewed"}}
		renamed := "Renamed"
		got.Name = &renamed
		got.Metadata = &next
		require.NoError(t, repo.Update(ctx, got, tmID))
		got, err = repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, &renamed, got.Name)
		require.Equal(t, map[string]string{"stage": "reviewed"}, metadataKeys(got.Metadata))

		oversized := "Oversize"
		got.Name = &oversized
		got.Metadata = &oversize
		require.Error(t, repo.Update(ctx, got, tmID))
		got, err = repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, &renamed, got.Name, "a rejected metadata row must roll back the repository update")
		require.Equal(t, map[string]string{"stage": "reviewed"}, metadataKeys(got.Metadata))

		failMetadata(db)
		changed := "Changed"
		got.Name = &changed
		require.Error(t, repo.Update(ctx, got, tmID))
		after, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, &renamed, after.Name, "a metadata failure must roll back the repository update")
		require.Equal(t, map[string]string{"stage": "reviewed"}, metadataKeys(after.Metadata))

		newID := uuid.New()
		require.Error(t, repo.Create(ctx, &Repository{Id: &newID, Name: &name, Uri: "https://example.com/new", Metadata: &md}, tmID))
		var count int64
		require.NoError(t, fixtures.Model(&models.Repository{}).Where("id = ?", newID.String()).Count(&count).Error)
		require.Zero(t, count, "a metadata failure must roll back the repository create")
	})
}
