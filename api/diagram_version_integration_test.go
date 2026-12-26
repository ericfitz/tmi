//go:build dev || test || integration

package api

import (
	"context"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #1388: on PostgreSQL, a save carrying the version from before an unversioned
// write is refused.
func TestDiagramStaleVersion_Integration(t *testing.T) {
	ctx := context.Background()
	db := openSortPaginationIntegrationDB(t)
	require.NoError(t, db.AutoMigrate(&models.Diagram{}))

	providerID := "diagram-version-" + uuid.NewString()[:8]
	owner := &models.User{
		InternalUUID:   models.DBVarchar(uuid.NewString()),
		Provider:       "test",
		ProviderUserID: models.NewNullableDBVarchar(&providerID),
		Email:          models.DBVarchar(providerID + "@example.com"),
		Name:           "Diagram Version Owner",
	}
	require.NoError(t, db.Create(owner).Error)
	t.Cleanup(func() { db.Exec("DELETE FROM users WHERE internal_uuid = ?", string(owner.InternalUUID)) })

	tm, err := NewGormThreatModelStore(db).Create(ctx, newWriteTimestampThreatModel(owner), tmIDSetter)
	require.NoError(t, err)
	t.Cleanup(func() { db.Exec("DELETE FROM threat_models WHERE id = ?", tm.Id.String()) })

	ds := NewGormDiagramStore(db)
	d := createStampedDiagram(t, ds, tm.Id.String())
	id := d.Id.String()
	t.Cleanup(func() { db.Exec("DELETE FROM diagrams WHERE id = ?", id) })

	require.NoError(t, ds.Update(ctx, id, d))
	_, err = ds.UpdateWithVersion(ctx, id, d, 1)
	require.ErrorIs(t, err, ErrVersionMismatch)

	got, err := ds.Get(id)
	require.NoError(t, err)
	assert.EqualValues(t, 2, *got.Version)
}
