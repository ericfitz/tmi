package api

import (
	"context"
	"fmt"
	"testing"

	"github.com/ericfitz/tmi/api/models"
	"github.com/ericfitz/tmi/internal/dberrors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestGormThreatRepository_CreatePersistsMetadata(t *testing.T) {
	db, tm := setupThreatAliasTestDB(t)
	repo := NewGormThreatRepository(db, nil, nil)
	ctx := context.Background()

	tmUUID, err := uuid.Parse(string(tm.ID))
	require.NoError(t, err)

	newThreat := func(name, key, value string) Threat {
		md := []Metadata{{Key: key, Value: value}}
		return Threat{Name: name, ThreatType: []string{"spoofing"}, ThreatModelId: &tmUUID, Metadata: &md}
	}
	assertMetadata := func(id *uuid.UUID, key, value string) {
		t.Helper()
		stored, err := repo.Get(ctx, id.String())
		require.NoError(t, err)
		require.NotNil(t, stored.Metadata)
		assert.Equal(t, []Metadata{{Key: key, Value: value}}, *stored.Metadata)
	}

	single := newThreat("Single", "source", "tmi-tf-wh")
	require.NoError(t, repo.Create(ctx, &single))
	assertMetadata(single.Id, "source", "tmi-tf-wh")

	bulk := []Threat{newThreat("Bulk A", "run", "1"), newThreat("Bulk B", "run", "2")}
	require.NoError(t, repo.BulkCreate(ctx, bulk))
	assertMetadata(bulk[0].Id, "run", "1")
	assertMetadata(bulk[1].Id, "run", "2")
}

func TestGormThreatRepository_CreateRejectedMetadataIsInvalidInput(t *testing.T) {
	db, tm := setupThreatAliasTestDB(t)
	repo := NewGormThreatRepository(db, nil, nil)

	tmUUID, err := uuid.Parse(string(tm.ID))
	require.NoError(t, err)
	md := []Metadata{{Key: "source", Value: "   "}}
	threat := &Threat{Name: "Bad metadata", ThreatType: []string{"spoofing"}, ThreatModelId: &tmUUID, Metadata: &md}

	err = repo.Create(context.Background(), threat)
	require.Error(t, err)
	assert.Equal(t, 400, WriteErrorToRequestError(err, "Failed to create threat").Status)
}

// newMetadataThreat builds a threat with one metadata entry under tm.
func newMetadataThreat(tmUUID *uuid.UUID, name, key, value string) Threat {
	md := []Metadata{{Key: key, Value: value}}
	return Threat{Name: name, ThreatType: []string{"spoofing"}, ThreatModelId: tmUUID, Metadata: &md}
}

// TestGormThreatRepository_ListIncludesMetadata is a regression test for
// tmi-ux#1076: List returned metadata: [] for every threat because it never
// loaded the metadata table, unlike Get and the other sub-resource stores.
func TestGormThreatRepository_ListIncludesMetadata(t *testing.T) {
	db, tm := setupThreatAliasTestDB(t)
	repo := NewGormThreatRepository(db, nil, nil)
	ctx := context.Background()

	tmUUID, err := uuid.Parse(string(tm.ID))
	require.NoError(t, err)

	a := newMetadataThreat(&tmUUID, "A", "run_id", "1")
	b := newMetadataThreat(&tmUUID, "B", "run_id", "2")
	require.NoError(t, repo.Create(ctx, &a))
	require.NoError(t, repo.Create(ctx, &b))

	threats, total, err := repo.List(ctx, string(tm.ID), ThreatFilter{Limit: 50})
	require.NoError(t, err)
	require.Equal(t, 2, total)
	require.Len(t, threats, 2)

	got := map[string][]Metadata{}
	for _, th := range threats {
		require.NotNil(t, th.Metadata, "threat %s has nil metadata", th.Name)
		got[th.Name] = *th.Metadata
	}
	assert.Equal(t, []Metadata{{Key: "run_id", Value: "1"}}, got["A"])
	assert.Equal(t, []Metadata{{Key: "run_id", Value: "2"}}, got["B"])
}

// TestGormThreatRepository_UpdateWithoutMetadataPreservesIt is a regression
// test for tmi-ux#1076: a PUT whose body omitted metadata deleted the
// threat's stored metadata. Omitted (nil) metadata must leave it untouched,
// and the updated threat must report the preserved metadata.
func TestGormThreatRepository_UpdateWithoutMetadataPreservesIt(t *testing.T) {
	db, tm := setupThreatAliasTestDB(t)
	repo := NewGormThreatRepository(db, nil, nil)
	ctx := context.Background()

	tmUUID, err := uuid.Parse(string(tm.ID))
	require.NoError(t, err)

	threat := newMetadataThreat(&tmUUID, "Original", "creation-agent", "tmi-tf")
	require.NoError(t, repo.Create(ctx, &threat))

	update := Threat{Id: threat.Id, ThreatModelId: &tmUUID, Name: "Renamed", ThreatType: []string{"spoofing"}}
	require.NoError(t, repo.Update(ctx, &update))

	want := []Metadata{{Key: "creation-agent", Value: "tmi-tf"}}
	require.NotNil(t, update.Metadata, "updated threat should carry the preserved metadata")
	assert.Equal(t, want, *update.Metadata)

	stored, err := repo.Get(ctx, threat.Id.String())
	require.NoError(t, err)
	assert.Equal(t, "Renamed", stored.Name)
	require.NotNil(t, stored.Metadata)
	assert.Equal(t, want, *stored.Metadata)
}

// TestGormThreatRepository_UpdateWithMetadataReplacesIt: metadata present in
// the body (including an explicit empty array) replaces the stored set.
func TestGormThreatRepository_UpdateWithMetadataReplacesIt(t *testing.T) {
	db, tm := setupThreatAliasTestDB(t)
	repo := NewGormThreatRepository(db, nil, nil)
	ctx := context.Background()

	tmUUID, err := uuid.Parse(string(tm.ID))
	require.NoError(t, err)

	threat := newMetadataThreat(&tmUUID, "T", "old", "1")
	require.NoError(t, repo.Create(ctx, &threat))

	replaced := newMetadataThreat(&tmUUID, "T", "new", "2")
	replaced.Id = threat.Id
	require.NoError(t, repo.Update(ctx, &replaced))
	stored, err := repo.Get(ctx, threat.Id.String())
	require.NoError(t, err)
	require.NotNil(t, stored.Metadata)
	assert.Equal(t, []Metadata{{Key: "new", Value: "2"}}, *stored.Metadata)

	empty := []Metadata{}
	cleared := Threat{Id: threat.Id, ThreatModelId: &tmUUID, Name: "T", ThreatType: []string{"spoofing"}, Metadata: &empty}
	require.NoError(t, repo.Update(ctx, &cleared))
	stored, err = repo.Get(ctx, threat.Id.String())
	require.NoError(t, err)
	require.NotNil(t, stored.Metadata)
	assert.Empty(t, *stored.Metadata)
}

// TestGormThreatRepository_BulkUpdateWithoutMetadataPreservesIt: the bulk PUT
// path had the same wipe-on-omit bug as the single-threat PUT.
func TestGormThreatRepository_BulkUpdateWithoutMetadataPreservesIt(t *testing.T) {
	db, tm := setupThreatAliasTestDB(t)
	repo := NewGormThreatRepository(db, nil, nil)
	ctx := context.Background()

	tmUUID, err := uuid.Parse(string(tm.ID))
	require.NoError(t, err)

	keep := newMetadataThreat(&tmUUID, "Keep", "run_id", "keep")
	replace := newMetadataThreat(&tmUUID, "Replace", "run_id", "old")
	require.NoError(t, repo.Create(ctx, &keep))
	require.NoError(t, repo.Create(ctx, &replace))

	newMD := []Metadata{{Key: "run_id", Value: "new"}}
	updates := []Threat{
		{Id: keep.Id, ThreatModelId: &tmUUID, Name: "Keep 2", ThreatType: []string{"spoofing"}},
		{Id: replace.Id, ThreatModelId: &tmUUID, Name: "Replace 2", ThreatType: []string{"spoofing"}, Metadata: &newMD},
	}
	require.NoError(t, repo.BulkUpdate(ctx, updates))

	require.NotNil(t, updates[0].Metadata, "bulk-updated threat should carry the preserved metadata")
	assert.Equal(t, []Metadata{{Key: "run_id", Value: "keep"}}, *updates[0].Metadata)

	for id, want := range map[string]string{keep.Id.String(): "keep", replace.Id.String(): "new"} {
		stored, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.NotNil(t, stored.Metadata)
		assert.Equal(t, []Metadata{{Key: "run_id", Value: want}}, *stored.Metadata)
	}
}

// TestGormThreatRepository_BulkUpdateRetryKeepsOmittedMetadataReadOnly: the
// BulkUpdate closure may run more than once (WithRetryableGormTransaction).
// An item that omitted metadata must stay on the read-only path on every
// attempt; an earlier version set threat.Metadata inside the closure, so a
// retry took the replace path and deleted/rewrote the stored metadata.
func TestGormThreatRepository_BulkUpdateRetryKeepsOmittedMetadataReadOnly(t *testing.T) {
	db, tm := setupThreatAliasTestDB(t)
	repo := NewGormThreatRepository(db, nil, nil)
	ctx := context.Background()

	tmUUID, err := uuid.Parse(string(tm.ID))
	require.NoError(t, err)

	first := newMetadataThreat(&tmUUID, "First", "run_id", "first")
	second := newMetadataThreat(&tmUUID, "Second", "run_id", "second")
	require.NoError(t, repo.Create(ctx, &first))
	require.NoError(t, repo.Create(ctx, &second))

	// Fail the first attempt's second threat UPDATE with a transient error,
	// after the first item's metadata step has already run, forcing a retry.
	threatTable := models.Threat{}.TableName()
	metadataTable := models.Metadata{}.TableName()
	threatUpdates, metadataDeletes := 0, 0
	require.NoError(t, db.Callback().Update().After("gorm:update").Register("test:fail_once", func(tx *gorm.DB) {
		if tx.Statement.Table != threatTable {
			return
		}
		threatUpdates++
		if threatUpdates == 2 {
			_ = tx.AddError(dberrors.Wrap(fmt.Errorf("injected serialization failure"), dberrors.ErrTransient))
		}
	}))
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register("test:count_metadata_deletes", func(tx *gorm.DB) {
		if tx.Statement.Table == metadataTable {
			metadataDeletes++
		}
	}))

	updates := []Threat{
		{Id: first.Id, ThreatModelId: &tmUUID, Name: "First 2", ThreatType: []string{"spoofing"}},
		{Id: second.Id, ThreatModelId: &tmUUID, Name: "Second 2", ThreatType: []string{"spoofing"}},
	}
	require.NoError(t, repo.BulkUpdate(ctx, updates))

	assert.Greater(t, threatUpdates, 2, "the injected failure should have forced a retry")
	assert.Zero(t, metadataDeletes, "omitted metadata must never be deleted, even on retry")
	for i, want := range []string{"first", "second"} {
		require.NotNil(t, updates[i].Metadata)
		assert.Equal(t, []Metadata{{Key: "run_id", Value: want}}, *updates[i].Metadata)
	}
}

// TestGormThreatRepository_BulkUpdateForeignParentGetsNoMetadata: an item
// whose threat_model_id does not own the threat is a silent no-op; reading
// back omitted metadata must not load that threat's metadata into the
// response (cross-tenant read), and must leave the stored set untouched.
func TestGormThreatRepository_BulkUpdateForeignParentGetsNoMetadata(t *testing.T) {
	db, tm := setupThreatAliasTestDB(t)
	repo := NewGormThreatRepository(db, nil, nil)
	ctx := context.Background()

	tmUUID, err := uuid.Parse(string(tm.ID))
	require.NoError(t, err)
	victim := newMetadataThreat(&tmUUID, "Victim", "secret", "value")
	require.NoError(t, repo.Create(ctx, &victim))

	foreignTM := uuid.New()
	updates := []Threat{{Id: victim.Id, ThreatModelId: &foreignTM, Name: "Hijack", ThreatType: []string{"spoofing"}}}
	require.NoError(t, repo.BulkUpdate(ctx, updates))
	assert.Nil(t, updates[0].Metadata, "a skipped foreign-parent item must not carry the victim's metadata")

	stored, err := repo.Get(ctx, victim.Id.String())
	require.NoError(t, err)
	assert.Equal(t, "Victim", stored.Name)
	require.NotNil(t, stored.Metadata)
	assert.Equal(t, []Metadata{{Key: "secret", Value: "value"}}, *stored.Metadata)
}

func TestBulkUpdateRollsBackOnMetadataFailure(t *testing.T) {
	db, tm := setupThreatAliasTestDB(t)
	repo := NewGormThreatRepository(db, nil, nil)
	parent := uuid.MustParse(string(tm.ID))
	first := newMetadataThreat(&parent, "First", "tag", "original")
	last := newMetadataThreat(&parent, "Last", "tag", "original")
	ctx := t.Context()
	require.NoError(t, repo.Create(ctx, &first))
	require.NoError(t, repo.Create(ctx, &last))
	// Fail the second metadata insert after the old values have been deleted.
	inserts := 0
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("test:reject_metadata", func(tx *gorm.DB) {
		if tx.Statement.Table == (models.Metadata{}).TableName() {
			inserts++
			if inserts == 2 {
				_ = tx.AddError(dberrors.ErrConstraint)
			}
		}
	}))
	updates := []Threat{first, last}
	for i := range updates {
		updates[i].Name = "Changed"
		updates[i].Metadata = &[]Metadata{{Key: "tag", Value: "updated"}}
	}
	err := repo.BulkUpdate(ctx, updates)
	require.Equal(t, 2, inserts)
	require.ErrorIs(t, err, dberrors.ErrConstraint)
	for _, want := range []Threat{first, last} {
		got, err := repo.Get(ctx, want.Id.String())
		require.NoError(t, err)
		require.Equal(t, want.Name, got.Name)
		require.Equal(t, *want.Metadata, *got.Metadata)
	}
}
