//go:build oracle

package api

import (
	"context"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// The Oracle counterpart to TestDiagramStaleVersion_Integration (#1388).
//
// Run via `make test-integration-oci`.
func TestDiagramVersionOracleIntegration(t *testing.T) {
	db := openAuditAppendOnlyOracleDB(t)
	ctx := context.Background()

	providerID := "diagram-version-" + uuid.NewString()
	owner := &models.User{
		InternalUUID:   models.DBVarchar(uuid.NewString()),
		Provider:       "test",
		ProviderUserID: models.NewNullableDBVarchar(&providerID),
		Email:          models.DBVarchar(providerID + "@example.com"),
		Name:           "Diagram Version Oracle Test",
	}
	require.NoError(t, db.Create(owner).Error)
	oracleFixtureCleanup(t, "user", func() *gorm.DB {
		return db.Where("internal_uuid = ?", string(owner.InternalUUID)).Delete(&models.User{})
	})

	tmStore := NewGormThreatModelStore(db)
	tm, err := tmStore.Create(ctx, newWriteTimestampThreatModel(owner), tmIDSetter)
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := tmStore.HardDelete(tm.Id.String()); err != nil {
			t.Logf("cleanup of threat model failed: %v", err)
		}
	})

	ds := NewGormDiagramStore(db)
	d := createStampedDiagram(t, ds, tm.Id.String())
	id := d.Id.String()

	require.NoError(t, ds.Update(ctx, id, d))
	got, err := ds.Get(id)
	require.NoError(t, err)
	assert.EqualValues(t, 2, *got.Version)

	_, err = ds.UpdateWithVersion(ctx, id, d, 1)
	require.ErrorIs(t, err, ErrVersionMismatch)

	require.ErrorIs(t, ds.Update(ctx, uuid.NewString(), d), ErrDiagramNotFound)
}
