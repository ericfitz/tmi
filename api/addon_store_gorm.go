package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/ericfitz/tmi/api/models"
	authdb "github.com/ericfitz/tmi/auth/db"
	"github.com/ericfitz/tmi/internal/dberrors"
	"github.com/ericfitz/tmi/internal/slogging"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// GormAddonStore implements AddonStore using GORM
type GormAddonStore struct {
	db *gorm.DB
}

// NewGormAddonStore creates a new GORM-backed add-on store
func NewGormAddonStore(db *gorm.DB) *GormAddonStore {
	return &GormAddonStore{db: db}
}

// Create creates a new add-on
func (s *GormAddonStore) Create(ctx context.Context, addon *Addon) error {
	logger := slogging.Get()

	// Generate ID if not provided
	if addon.ID == uuid.Nil {
		addon.ID = uuid.New()
	}

	// Set creation time if not set
	if addon.CreatedAt.IsZero() {
		addon.CreatedAt = time.Now().UTC().Truncate(time.Microsecond)
	}

	model := s.apiToModel(*addon)
	if model.Version <= 0 {
		model.Version = 1
	}

	// READ COMMITTED: insert-only on freshly keyed rows, so SERIALIZABLE only adds false ORA-08177 (#906, ADR 2026-09-17).
	err := authdb.WithRetryableGormTransaction(ctx, s.db, authdb.DefaultRetryConfig(), func(tx *gorm.DB) error {
		if err := tx.Create(&model).Error; err != nil {
			logger.Error("Failed to create add-on: name=%s, webhook_id=%s, error=%v",
				addon.Name, addon.WebhookID, err)
			return dberrors.Classify(err)
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}

	// Update addon with values from the database
	addon.CreatedAt = model.CreatedAt
	addon.Version = model.Version

	logger.Info("Add-on created: id=%s, name=%s, webhook_id=%s",
		addon.ID, addon.Name, addon.WebhookID)

	return nil
}

// Get retrieves an add-on by ID
func (s *GormAddonStore) Get(ctx context.Context, id uuid.UUID) (*Addon, error) {
	logger := slogging.Get()

	var model models.Addon
	result := s.db.WithContext(ctx).First(&model, "id = ?", id.String())

	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			logger.Debug("Add-on not found: id=%s", id)
			return nil, ErrAddonNotFound
		}
		logger.Error("Failed to get add-on: id=%s, error=%v", id, result.Error)
		return nil, dberrors.Classify(result.Error)
	}

	addon := s.modelToAPI(model)
	logger.Debug("Retrieved add-on: id=%s, name=%s", addon.ID, addon.Name)

	return &addon, nil
}

// List retrieves add-ons with pagination, optionally filtered by threat model
func (s *GormAddonStore) List(ctx context.Context, limit, offset int, threatModelID *uuid.UUID) ([]Addon, int, error) {
	logger := slogging.Get()

	// Build query with optional threat model filter
	query := s.db.WithContext(ctx).Model(&models.Addon{})

	if threatModelID != nil {
		// Include add-ons that are either for this threat model or global (no threat model)
		query = query.Where("threat_model_id = ? OR threat_model_id IS NULL", threatModelID.String())
	}

	// Get total count
	var total int64
	if err := query.Count(&total).Error; err != nil {
		logger.Error("Failed to count add-ons: error=%v", err)
		return nil, 0, dberrors.Classify(err)
	}

	// Get add-ons with pagination
	var modelList []models.Addon
	result := query.Order("created_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&modelList)

	if result.Error != nil {
		logger.Error("Failed to list add-ons: error=%v", result.Error)
		return nil, 0, dberrors.Classify(result.Error)
	}

	addons := make([]Addon, len(modelList))
	for i, model := range modelList {
		addons[i] = s.modelToAPI(model)
	}

	logger.Debug("Listed %d add-ons (total: %d, limit: %d, offset: %d)",
		len(addons), total, limit, offset)

	return addons, int(total), nil
}

// addonUpdatableFields are the add-on fields a caller may rewrite. They are
// selected explicitly because struct-based Updates skips zero values, so a
// cleared description, icon or threat_model_id would otherwise not be written.
// Struct (not map) Updates keeps the custom StringArray / JSONRaw types
// serializing through their Value() methods. These are struct FIELD names, not
// column names: GORM resolves a Select entry through LookUpField, which on
// Oracle holds UPPERCASE DBNames, so a lowercase column literal would match
// nothing and silently drop the column from the UPDATE.
var addonUpdatableFields = []string{
	"Name", "Description", "Icon", "Objects", "Parameters", "ThreatModelID",
}

var addonPatchFieldByPrefix = []struct {
	prefix string
	field  string
}{
	{"/name", "Name"},
	{"/description", "Description"},
	{"/icon", "Icon"},
	{"/objects", "Objects"},
	{"/parameters", "Parameters"},
	{"/threat_model_id", "ThreatModelID"},
}

// touchedAddonStructFields returns the Go struct field names on models.Addon
// that the given JSON Patch operations mutate. Scoping Select() to only the
// touched fields keeps concurrent disjoint-field patches from overwriting
// untouched columns (#1283), while keeping struct-based Updates so custom
// column types serialize through Value() and Oracle LookUpField matches
// uppercase DBNames.
func touchedAddonStructFields(operations []PatchOperation) []string {
	touched := make(map[string]bool, len(addonPatchFieldByPrefix))
	markPath := func(path string) {
		for _, entry := range addonPatchFieldByPrefix {
			if pathMatchesPrefix(path, entry.prefix) {
				touched[entry.field] = true
				return
			}
		}
	}
	for _, op := range operations {
		switch JsonPatchDocumentOp(op.Op) {
		case Test:
			continue
		case Move:
			markPath(op.Path)
			markPath(op.From)
		default:
			markPath(op.Path)
		}
	}
	if len(touched) == 0 {
		return nil
	}
	fields := make([]string, 0, len(touched))
	for _, entry := range addonPatchFieldByPrefix {
		if touched[entry.field] {
			fields = append(fields, entry.field)
		}
	}
	return fields
}

// Update writes the mutable fields of an existing add-on
func (s *GormAddonStore) Update(ctx context.Context, addon *Addon) error {
	newVersion, err := s.update(ctx, addon, VersionWildcard)
	if err != nil {
		if errors.Is(err, dberrors.ErrNotFound) {
			return ErrAddonNotFound
		}
		return err
	}
	addon.Version = newVersion
	return nil
}

// UpdateWithVersion writes the mutable fields of an existing add-on guarded by
// a same-transaction optimistic-lock CAS (#594, #1283).
func (s *GormAddonStore) UpdateWithVersion(ctx context.Context, addon *Addon, expectedVersion int) (int, error) {
	newVersion, err := s.update(ctx, addon, expectedVersion)
	if err != nil {
		return 0, err
	}
	addon.Version = newVersion
	return newVersion, nil
}

func (s *GormAddonStore) update(ctx context.Context, addon *Addon, expectedVersion int) (int, error) {
	logger := slogging.Get()

	model := s.apiToModel(*addon)
	var newVersion int

	err := authdb.WithRetryableGormTransaction(ctx, s.db, authdb.DefaultRetryConfig(), func(tx *gorm.DB) error {
		v, casErr := CheckAndBumpVersion(ctx, tx, models.Addon{}.TableName(), addon.ID.String(), expectedVersion)
		if casErr != nil {
			return casErr
		}

		result := tx.Model(&models.Addon{}).
			Where("id = ?", addon.ID.String()).
			Select(addonUpdatableFields).
			Updates(model)
		if result.Error != nil {
			logger.Error("Failed to update add-on: id=%s, error=%v", addon.ID, result.Error)
			return dberrors.Classify(result.Error)
		}
		if result.RowsAffected == 0 {
			logger.Debug("Add-on not found for update: id=%s", addon.ID)
			return dberrors.ErrNotFound
		}
		newVersion = v
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, err
	}

	logger.Info("Add-on updated: id=%s, name=%s, version=%d", addon.ID, addon.Name, newVersion)
	return newVersion, nil
}

// Patch applies JSON Patch operations to an add-on inside a single transaction,
// writing only the columns touched by the patch operations (#1283).
func (s *GormAddonStore) Patch(ctx context.Context, id uuid.UUID, operations []PatchOperation, validate func(patched, existing *Addon) error) (*Addon, int, error) {
	return s.patch(ctx, id, operations, VersionWildcard, validate)
}

// PatchWithVersion applies JSON Patch operations to an add-on guarded by a
// same-transaction optimistic-lock CAS (#594, #1283).
func (s *GormAddonStore) PatchWithVersion(ctx context.Context, id uuid.UUID, operations []PatchOperation, expectedVersion int, validate func(patched, existing *Addon) error) (*Addon, int, error) {
	return s.patch(ctx, id, operations, expectedVersion, validate)
}

func (s *GormAddonStore) patch(ctx context.Context, id uuid.UUID, operations []PatchOperation, expectedVersion int, validate func(patched, existing *Addon) error) (*Addon, int, error) {
	logger := slogging.Get()
	selectFields := touchedAddonStructFields(operations)

	var out *Addon
	var newVersion int

	err := authdb.WithRetryableGormTransaction(ctx, s.db, authdb.DefaultRetryConfig(), func(tx *gorm.DB) error {
		// Run CAS first so the row lock on addons serializes concurrent writers
		// before reading the base snapshot (#594, #1283).
		v, casErr := CheckAndBumpVersion(ctx, tx, models.Addon{}.TableName(), id.String(), expectedVersion)
		if casErr != nil {
			return casErr
		}

		var existingModel models.Addon
		if err := tx.First(&existingModel, "id = ?", id.String()).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return dberrors.ErrNotFound
			}
			return dberrors.Classify(err)
		}
		existing := s.modelToAPI(existingModel)

		patched, applyErr := applyAddonPatch(existing, operations)
		if applyErr != nil {
			return applyErr
		}
		patched.Version = v

		if err := s.validatePatchedInTx(tx, &patched, &existing, validate); err != nil {
			return err
		}

		if len(selectFields) > 0 {
			model := s.apiToModel(patched)
			result := tx.Model(&models.Addon{}).
				Where("id = ?", id.String()).
				Select(selectFields).
				Updates(model)
			if result.Error != nil {
				logger.Error("Failed to patch add-on: id=%s, error=%v", id, result.Error)
				return dberrors.Classify(result.Error)
			}
			if result.RowsAffected == 0 {
				return dberrors.ErrNotFound
			}
		}

		var updatedModel models.Addon
		if err := tx.First(&updatedModel, "id = ?", id.String()).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return dberrors.ErrNotFound
			}
			return dberrors.Classify(err)
		}
		updated := s.modelToAPI(updatedModel)
		updated.Version = v
		out = &updated
		newVersion = v
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, 0, err
	}

	return out, newVersion, nil
}

func (s *GormAddonStore) validatePatchedInTx(tx *gorm.DB, patched, existing *Addon, validate func(patched, existing *Addon) error) error {
	// If ThreatModelStore is backed by the same *gorm.DB, check threat model
	// existence on tx rather than opening a second connection while tx holds a
	// write lock (prevents single-connection SQLite pool deadlocks in tests).
	if gtm, ok := ThreatModelStore.(*GormThreatModelStore); ok && gtm != nil && gtm.db == s.db {
		if err := validateAddonFields(patched); err != nil {
			return err
		}
		if patched.ThreatModelID != nil {
			changed := existing.ThreatModelID == nil || *existing.ThreatModelID != *patched.ThreatModelID
			if changed {
				var count int64
				if err := tx.Model(&models.ThreatModel{}).
					Where("id = ?", patched.ThreatModelID.String()).
					Where(map[string]any{ColumnName(tx.Name(), "deleted_at"): nil}).
					Count(&count).Error; err != nil {
					return dberrors.Classify(err)
				}
				if count == 0 {
					return InvalidInputError("threat_model_id does not refer to an existing threat model")
				}
			}
		}
		return nil
	}
	if validate != nil {
		return validate(patched, existing)
	}
	return nil
}

// Delete removes an add-on by ID
func (s *GormAddonStore) Delete(ctx context.Context, id uuid.UUID) error {
	logger := slogging.Get()

	err := authdb.WithRetryableGormTransaction(ctx, s.db, authdb.DefaultRetryConfig(), func(tx *gorm.DB) error {
		result := tx.Delete(&models.Addon{}, "id = ?", id.String())
		if result.Error != nil {
			logger.Error("Failed to delete add-on: id=%s, error=%v", id, result.Error)
			return dberrors.Classify(result.Error)
		}
		if result.RowsAffected == 0 {
			logger.Debug("Add-on not found for delete: id=%s", id)
			return ErrAddonNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}

	logger.Info("Add-on deleted: id=%s", id)

	return nil
}

// GetByWebhookID retrieves all add-ons associated with a webhook
func (s *GormAddonStore) GetByWebhookID(ctx context.Context, webhookID uuid.UUID) ([]Addon, error) {
	logger := slogging.Get()

	var modelList []models.Addon
	result := s.db.WithContext(ctx).
		Where("webhook_id = ?", webhookID.String()).
		Order("created_at DESC").
		Find(&modelList)

	if result.Error != nil {
		logger.Error("Failed to get add-ons by webhook_id=%s: %v", webhookID, result.Error)
		return nil, dberrors.Classify(result.Error)
	}

	addons := make([]Addon, len(modelList))
	for i, model := range modelList {
		addons[i] = s.modelToAPI(model)
	}

	logger.Debug("Found %d add-ons for webhook_id=%s", len(addons), webhookID)

	return addons, nil
}

// CountActiveInvocations counts pending/in_progress invocations for an add-on
func (s *GormAddonStore) CountActiveInvocations(ctx context.Context, addonID uuid.UUID) (int, error) {
	logger := slogging.Get()

	// Use the unified webhook delivery store to count active invocations
	if GlobalWebhookDeliveryRedisStore == nil {
		logger.Warn("GlobalWebhookDeliveryRedisStore not initialized, cannot count active invocations")
		return 0, nil // Allow deletion if store not available
	}

	// CountActiveByAddon scans the full delivery keyspace, so the result is
	// correct regardless of the in-flight delivery count. The previous
	// ListAll(ctx, 1000, 0) implementation undercounted at scale.
	count, err := GlobalWebhookDeliveryRedisStore.CountActiveByAddon(ctx, addonID)
	if err != nil {
		logger.Error("Failed to count active invocations for addon_id=%s: %v", addonID, err)
		return 0, err
	}

	logger.Debug("Counted %d active invocations for addon_id=%s", count, addonID)

	return count, nil
}

// DeleteByWebhookID deletes all add-ons associated with a webhook
func (s *GormAddonStore) DeleteByWebhookID(ctx context.Context, webhookID uuid.UUID) (int, error) {
	logger := slogging.Get()

	var count int
	err := authdb.WithRetryableGormTransaction(ctx, s.db, authdb.DefaultRetryConfig(), func(tx *gorm.DB) error {
		result := tx.Where("webhook_id = ?", webhookID.String()).Delete(&models.Addon{})
		if result.Error != nil {
			logger.Error("Failed to delete add-ons by webhook_id=%s: %v", webhookID, result.Error)
			return dberrors.Classify(result.Error)
		}
		count = int(result.RowsAffected)
		return nil
	})
	if err != nil {
		return 0, err
	}

	if count > 0 {
		logger.Info("Deleted %d add-ons for webhook_id=%s", count, webhookID)
	} else {
		logger.Debug("No add-ons found for webhook_id=%s", webhookID)
	}

	return count, nil
}

// modelToAPI converts a GORM model to the API type
func (s *GormAddonStore) modelToAPI(model models.Addon) Addon {
	addon := Addon{
		Name:      string(model.Name),
		CreatedAt: model.CreatedAt,
		Version:   model.Version,
	}

	if id, err := uuid.Parse(string(model.ID)); err == nil {
		addon.ID = id
	}

	if webhookID, err := uuid.Parse(string(model.WebhookID)); err == nil {
		addon.WebhookID = webhookID
	}

	if model.Description.Valid {
		addon.Description = model.Description.String
	}

	if model.Icon.Valid {
		addon.Icon = model.Icon.String
	}

	if model.ThreatModelID.Valid {
		if tmID, err := uuid.Parse(model.ThreatModelID.String); err == nil {
			addon.ThreatModelID = &tmID
		}
	}

	// Convert StringArray to []string
	if model.Objects != nil {
		addon.Objects = []string(model.Objects)
	}

	// Convert JSONRaw to []AddonParameter
	if len(model.Parameters) > 0 {
		var params []AddonParameter
		if err := json.Unmarshal(model.Parameters, &params); err == nil {
			addon.Parameters = params
		}
	}

	return addon
}

// apiToModel converts an API type to a GORM model
func (s *GormAddonStore) apiToModel(addon Addon) models.Addon {
	model := models.Addon{
		ID:        models.DBVarchar(addon.ID.String()),
		CreatedAt: addon.CreatedAt,
		Name:      models.DBVarchar(addon.Name),
		WebhookID: models.DBVarchar(addon.WebhookID.String()),
		Version:   addon.Version,
	}

	if addon.Description != "" {
		model.Description = models.NullableDBText{String: addon.Description, Valid: true}
	}

	if addon.Icon != "" {
		model.Icon = models.NewNullableDBVarchar(&addon.Icon)
	}

	if addon.ThreatModelID != nil {
		tmIDStr := addon.ThreatModelID.String()
		model.ThreatModelID = models.NewNullableDBVarchar(&tmIDStr)
	}

	// Convert []string to StringArray
	if addon.Objects != nil {
		model.Objects = models.StringArray(addon.Objects)
	}

	// Convert []AddonParameter to JSONRaw
	if len(addon.Parameters) > 0 {
		if data, err := json.Marshal(addon.Parameters); err == nil {
			model.Parameters = models.JSONRaw(data)
		}
	}

	return model
}
