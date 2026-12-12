package api

import (
	"context"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gormlogger "gorm.io/gorm/logger"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// setupAssetTestDB creates an in-memory SQLite DB with all tables needed for AssetRepository tests.
func setupAssetTestDB(t *testing.T) (*gorm.DB, *models.User, *models.ThreatModel) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:                                   gormlogger.Discard,
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&models.User{},
		&models.ThreatModel{},
		&models.Asset{},
		&models.Metadata{},
		&models.AliasCounter{},
	))

	user := &models.User{
		InternalUUID:   models.DBVarchar(uuid.New().String()),
		Provider:       "test",
		ProviderUserID: models.NewNullableDBVarchar(strPtr("asset-test-user")),
		Email:          models.DBVarchar("alice@example.com"),
		Name:           models.DBVarchar("Alice"),
	}
	require.NoError(t, db.Create(user).Error)

	tm := &models.ThreatModel{
		ID:                    models.DBVarchar(uuid.New().String()),
		OwnerInternalUUID:     user.InternalUUID,
		CreatedByInternalUUID: user.InternalUUID,
		Name:                  models.DBVarchar("Test TM for Assets"),
	}
	require.NoError(t, db.Create(tm).Error)

	return db, user, tm
}

func TestGormAssetRepository_CreateAssignsAlias(t *testing.T) {
	db, _, tm := setupAssetTestDB(t)
	repo := NewGormAssetRepository(db, nil, nil)
	ctx := context.Background()

	assetID := uuid.New()
	asset := &Asset{
		Id:   &assetID,
		Name: "Test Asset",
		Type: AssetTypeSoftware,
	}

	require.NoError(t, repo.Create(ctx, asset, string(tm.ID)))

	stored, err := repo.Get(ctx, assetID.String())
	require.NoError(t, err)
	require.NotNil(t, stored.Alias)
	assert.GreaterOrEqual(t, *stored.Alias, int32(1))
}

func TestAssetMetadataReplacePreserveAndClear(t *testing.T) {
	db, _, tm := setupAssetTestDB(t)
	repo := NewGormAssetRepository(db, nil, nil)
	ctx := t.Context()
	parent := string(tm.ID)
	id := uuid.New()
	md := []Metadata{{Key: "tag", Value: "original"}}
	asset := &Asset{Id: &id, Name: "Initial", Type: AssetTypeSoftware, Metadata: &md}
	require.NoError(t, repo.Create(ctx, asset, parent))
	asset.Metadata = nil
	asset.Name = "Changed"
	require.NoError(t, repo.Update(ctx, asset, parent))
	require.Equal(t, &md, asset.Metadata)
	asset.Metadata = &[]Metadata{}
	require.NoError(t, repo.Update(ctx, asset, parent))
	got, err := repo.Get(ctx, id.String())
	require.NoError(t, err)
	require.NotNil(t, got.Metadata)
	require.Empty(t, *got.Metadata)
	second := uuid.New()
	rows := []Asset{{Id: &second, Name: "Bulk", Type: AssetTypeSoftware, Metadata: &md}}
	require.NoError(t, repo.BulkCreate(ctx, rows, parent))
	got, err = repo.Get(ctx, second.String())
	require.NoError(t, err)
	require.Equal(t, &md, got.Metadata)
}
