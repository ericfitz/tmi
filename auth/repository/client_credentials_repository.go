package repository

import (
	"context"
	"errors"
	"time"

	"github.com/ericfitz/tmi/api/models"
	"github.com/ericfitz/tmi/internal/dberrors"
	"github.com/ericfitz/tmi/internal/slogging"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// GormClientCredentialRepository implements ClientCredentialRepository using GORM
type GormClientCredentialRepository struct {
	db     *gorm.DB
	logger *slogging.Logger
}

// NewGormClientCredentialRepository creates a new GORM-backed client credential repository
func NewGormClientCredentialRepository(db *gorm.DB) *GormClientCredentialRepository {
	return &GormClientCredentialRepository{
		db:     db,
		logger: slogging.Get(),
	}
}

// Create creates a new client credential
func (r *GormClientCredentialRepository) Create(ctx context.Context, params ClientCredentialCreateParams) (*ClientCredential, error) {
	now := time.Now().UTC().Truncate(time.Microsecond)

	gormCred := &models.ClientCredential{
		ID:               models.DBVarchar(uuid.New().String()),
		OwnerUUID:        models.DBVarchar(params.OwnerUUID.String()),
		ClientID:         models.DBVarchar(params.ClientID),
		ClientSecretHash: models.DBText(params.ClientSecretHash),
		Name:             models.DBVarchar(params.Name),
		Description:      models.NewNullableDBText(&params.Description),
		IsActive:         models.DBBool(true),
		DirectWrite:      models.DBBool(params.DirectWrite),
		AddonID:          models.NewNullableDBVarchar(&params.AddonID),
		CreatedAt:        now,
		ModifiedAt:       now,
		ExpiresAt:        params.ExpiresAt,
	}

	result := r.db.WithContext(ctx).Create(gormCred)
	if result.Error != nil {
		return nil, dberrors.Classify(result.Error)
	}

	return convertModelToClientCredential(gormCred), nil
}

// GetByClientID retrieves an active client credential by client ID
func (r *GormClientCredentialRepository) GetByClientID(ctx context.Context, clientID string) (*ClientCredential, error) {
	var gormCred models.ClientCredential
	result := r.db.WithContext(ctx).
		Where("client_id = ? AND is_active = ?", clientID, true).
		First(&gormCred)

	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return nil, ErrClientCredentialNotFound
		}
		return nil, dberrors.Classify(result.Error)
	}

	return convertModelToClientCredential(&gormCred), nil
}

// ListByOwner retrieves all client credentials owned by a user
func (r *GormClientCredentialRepository) ListByOwner(ctx context.Context, ownerUUID uuid.UUID) ([]*ClientCredential, error) {
	var gormCreds []models.ClientCredential
	result := r.db.WithContext(ctx).
		Where("owner_uuid = ?", ownerUUID.String()).
		Order("created_at DESC, id ASC").
		Find(&gormCreds)

	if result.Error != nil {
		return nil, dberrors.Classify(result.Error)
	}

	credentials := make([]*ClientCredential, 0, len(gormCreds))
	for i := range gormCreds {
		credentials = append(credentials, convertModelToClientCredential(&gormCreds[i]))
	}

	return credentials, nil
}

// UpdateLastUsed updates the last_used_at timestamp for a client credential
func (r *GormClientCredentialRepository) UpdateLastUsed(ctx context.Context, id uuid.UUID) error {
	result := r.db.WithContext(ctx).Model(&models.ClientCredential{}).
		Where("id = ?", id.String()).
		Update("last_used_at", time.Now().UTC().Truncate(time.Microsecond))

	if result.Error != nil {
		return dberrors.Classify(result.Error)
	}

	if result.RowsAffected == 0 {
		return ErrClientCredentialNotFound
	}

	return nil
}

// Deactivate deactivates a client credential (soft delete)
func (r *GormClientCredentialRepository) Deactivate(ctx context.Context, id, ownerUUID uuid.UUID) error {
	result := r.db.WithContext(ctx).Model(&models.ClientCredential{}).
		Where("id = ? AND owner_uuid = ?", id.String(), ownerUUID.String()).
		// modified_at omitted: ClientCredential.ModifiedAt has autoUpdateTime and
		// hooks are enabled, so GORM sets it under the schema DBName. A manual
		// lowercase key defeats the injector's dedup on Oracle and duplicates the
		// column assignment (ORA-00957), while PostgreSQL stays green (#615).
		Updates(map[string]any{
			"is_active": false,
		})

	if result.Error != nil {
		return dberrors.Classify(result.Error)
	}

	if result.RowsAffected == 0 {
		return ErrClientCredentialNotFound
	}

	return nil
}

// Delete permanently deletes a client credential
func (r *GormClientCredentialRepository) Delete(ctx context.Context, id, ownerUUID uuid.UUID) error {
	result := r.db.WithContext(ctx).
		Where("id = ? AND owner_uuid = ?", id.String(), ownerUUID.String()).
		Delete(&models.ClientCredential{})

	if result.Error != nil {
		return dberrors.Classify(result.Error)
	}

	if result.RowsAffected == 0 {
		return ErrClientCredentialNotFound
	}

	return nil
}

// convertModelToClientCredential converts a GORM ClientCredential model to a repository ClientCredential
func convertModelToClientCredential(m *models.ClientCredential) *ClientCredential {
	id, _ := uuid.Parse(string(m.ID))
	ownerUUID, _ := uuid.Parse(string(m.OwnerUUID))

	description := m.Description.String

	return &ClientCredential{
		ID:               id,
		OwnerUUID:        ownerUUID,
		ClientID:         string(m.ClientID),
		ClientSecretHash: string(m.ClientSecretHash), // Convert DBText to string
		Name:             string(m.Name),
		Description:      description,
		IsActive:         m.IsActive.Bool(), // Convert DBBool to bool
		DirectWrite:      m.DirectWrite.Bool(),
		AddonID:          m.AddonID.String,
		LastUsedAt:       m.LastUsedAt,
		CreatedAt:        m.CreatedAt,
		ModifiedAt:       m.ModifiedAt,
		ExpiresAt:        m.ExpiresAt,
	}
}
