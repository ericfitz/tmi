//go:build test || integration || dev

package api

import (
	"fmt"
	"os"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Exercise a populated pre-version table without altering the shared schema.
func TestAddonUpgradePostgresIntegration(t *testing.T) {
	if os.Getenv("TEST_DB_HOST") == "" || os.Getenv("TEST_DB_NAME") == "" {
		t.Skip("requires PostgreSQL test database")
	}
	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable", os.Getenv("TEST_DB_HOST"), os.Getenv("TEST_DB_PORT"), os.Getenv("TEST_DB_USER"), os.Getenv("TEST_DB_PASSWORD"), os.Getenv("TEST_DB_NAME"))
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	defer func() { require.NoError(t, pool.Close()) }()
	tx := db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	require.NoError(t, tx.Exec("CREATE TEMP TABLE addons (LIKE public.addons INCLUDING DEFAULTS) ON COMMIT DROP").Error)
	require.NoError(t, tx.Exec("SET LOCAL search_path = pg_temp").Error)
	require.NoError(t, tx.Exec("ALTER TABLE pg_temp.addons DROP COLUMN version").Error)
	id := uuid.New()
	require.NoError(t, tx.Exec("INSERT INTO pg_temp.addons (id, name, webhook_id, created_at, objects) VALUES (?, ?, ?, CURRENT_TIMESTAMP, ?)", id.String(), "Scanner", uuid.NewString(), `["threat_model"]`).Error)
	require.NoError(t, tx.Migrator().AddColumn(&models.Addon{}, "Version"))
	store := NewGormAddonStore(tx)
	before, err := store.Get(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, 1, before.Version)
	ops := []PatchOperation{{Op: "replace", Path: "/name", Value: "Updated"}}
	got, v, err := store.Patch(t.Context(), id, ops, 1)
	require.NoError(t, err)
	require.Equal(t, 2, v)
	require.Equal(t, "Updated", got.Name)
	require.Equal(t, before.WebhookID, got.WebhookID)
	_, _, err = store.Patch(t.Context(), id, ops, 1)
	require.ErrorIs(t, err, ErrVersionMismatch)
}
