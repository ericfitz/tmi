package api

import (
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/ericfitz/tmi/internal/dberrors"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestResourceMetadataAtomic(t *testing.T) {
	ctx := t.Context()
	md := []Metadata{{Key: "stage", Value: "initial"}}
	failMetadata := func(db *gorm.DB) {
		require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:fail_metadata", func(tx *gorm.DB) {
			if tx.Statement.Table == (models.Metadata{}).TableName() {
				_ = tx.AddError(dberrors.ErrConstraint)
			}
		}))
	}
	t.Run("document", func(t *testing.T) {
		db, _, tm := setupDocumentAliasTestDB(t)
		repo := NewGormDocumentRepository(db, nil, nil)
		docs := []Document{{Name: "Initial", Uri: "https://example.com/doc", Metadata: &md}}
		require.NoError(t, repo.BulkCreate(ctx, docs, string(tm.ID)))
		id := docs[0].Id.String()
		got, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, &md, got.Metadata)
		failMetadata(db)
		got.Name = "Changed"
		require.Error(t, repo.Update(ctx, got, string(tm.ID)))
		got, err = repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, "Initial", got.Name)
		require.Equal(t, &md, got.Metadata)
		require.Error(t, repo.Create(ctx, &Document{Name: "New", Uri: "https://example.com/new", Metadata: &md}, string(tm.ID)))
	})
	t.Run("repository", func(t *testing.T) {
		db, _, tm := setupRepositoryTestDB(t)
		repo := NewGormRepositoryRepository(db, nil, nil)
		name := "Initial"
		repos := []Repository{{Name: &name, Uri: "https://example.com/repo", Metadata: &md}}
		require.NoError(t, repo.BulkCreate(ctx, repos, string(tm.ID)))
		id := repos[0].Id.String()
		got, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, &md, got.Metadata)
		failMetadata(db)
		changed := "Changed"
		got.Name = &changed
		require.Error(t, repo.Update(ctx, got, string(tm.ID)))
		got, err = repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, &name, got.Name)
		require.Equal(t, &md, got.Metadata)
		require.Error(t, repo.Create(ctx, &Repository{Name: &name, Uri: "https://example.com/new", Metadata: &md}, string(tm.ID)))
	})
}
