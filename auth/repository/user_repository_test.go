package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/ericfitz/tmi/internal/dberrors"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ericfitz/tmi/api/models"
	"github.com/ericfitz/tmi/auth/db"
)

func TestGormUserRepository_Create_Success(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
		EmailVerified:  true,
	}

	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	assert.NotEmpty(t, created.InternalUUID)
	_, err = uuid.Parse(created.InternalUUID)
	assert.NoError(t, err, "InternalUUID should be valid UUID")
	assert.Equal(t, user.Email, created.Email)
	assert.Equal(t, user.Name, created.Name)
	assert.Equal(t, user.Provider, created.Provider)
	assert.True(t, created.EmailVerified)
	assert.False(t, created.CreatedAt.IsZero())
	assert.False(t, created.ModifiedAt.IsZero())
}

func TestGormUserRepository_Create_WithExistingUUID(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	existingUUID := uuid.New().String()
	user := &User{
		InternalUUID:   existingUUID,
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
	}

	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	assert.Equal(t, existingUUID, created.InternalUUID)
}

func TestGormUserRepository_Create_SetsTimestamps(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	before := time.Now().Add(-time.Second)
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
	}

	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)
	after := time.Now().Add(time.Second)

	assert.True(t, created.CreatedAt.After(before))
	assert.True(t, created.CreatedAt.Before(after))
	assert.True(t, created.ModifiedAt.After(before))
	assert.True(t, created.ModifiedAt.Before(after))
}

func TestGormUserRepository_GetByEmail_Found(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user first
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
		EmailVerified:  true,
	}
	_, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Retrieve by email
	found, err := repo.GetByEmail(context.Background(), "test@example.com")
	require.NoError(t, err)

	assert.Equal(t, "test@example.com", found.Email)
	assert.Equal(t, "Test User", found.Name)
	assert.True(t, found.EmailVerified)
}

func TestGormUserRepository_GetByEmail_CaseInsensitive(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	user := &User{
		Provider:       "google",
		ProviderUserID: "google-mixed",
		Email:          "Mixed.Case@Example.COM",
		Name:           "Mixed Case",
	}
	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	found, err := repo.GetByEmail(context.Background(), "mixed.case@example.com")
	require.NoError(t, err)
	assert.Equal(t, created.InternalUUID, found.InternalUUID)

	foundByProvider, err := repo.GetByProviderAndEmail(context.Background(), "google", "MIXED.CASE@example.com")
	require.NoError(t, err)
	assert.Equal(t, created.InternalUUID, foundByProvider.InternalUUID)
}

func TestGormUserRepository_GetByEmail_NotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	found, err := repo.GetByEmail(context.Background(), "nonexistent@example.com")

	assert.Nil(t, found)
	assert.ErrorIs(t, err, ErrUserNotFound)
}

func TestGormUserRepository_GetByID_Found(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user first
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
	}
	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Retrieve by ID
	found, err := repo.GetByID(context.Background(), created.InternalUUID)
	require.NoError(t, err)

	assert.Equal(t, created.InternalUUID, found.InternalUUID)
	assert.Equal(t, "test@example.com", found.Email)
}

func TestGormUserRepository_GetByID_NotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	found, err := repo.GetByID(context.Background(), uuid.New().String())

	assert.Nil(t, found)
	assert.ErrorIs(t, err, ErrUserNotFound)
}

func TestGormUserRepository_GetByProviderID_Found(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user first
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
	}
	_, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Retrieve by provider ID
	found, err := repo.GetByProviderID(context.Background(), "google", "google-123")
	require.NoError(t, err)

	assert.Equal(t, "google", found.Provider)
	assert.Equal(t, "google-123", found.ProviderUserID)
}

func TestGormUserRepository_GetByProviderID_WrongProvider(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user with Google provider
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
	}
	_, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Try to find with different provider
	found, err := repo.GetByProviderID(context.Background(), "github", "google-123")

	assert.Nil(t, found)
	assert.ErrorIs(t, err, ErrUserNotFound)
}

func TestGormUserRepository_GetByProviderID_NotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	found, err := repo.GetByProviderID(context.Background(), "google", "nonexistent")

	assert.Nil(t, found)
	assert.ErrorIs(t, err, ErrUserNotFound)
}

func TestGormUserRepository_GetByProviderAndEmail_Found(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user first
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
	}
	_, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Retrieve by provider and email
	found, err := repo.GetByProviderAndEmail(context.Background(), "google", "test@example.com")
	require.NoError(t, err)

	assert.Equal(t, "google", found.Provider)
	assert.Equal(t, "test@example.com", found.Email)
}

func TestGormUserRepository_GetByProviderAndEmail_NotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	found, err := repo.GetByProviderAndEmail(context.Background(), "google", "nonexistent@example.com")

	assert.Nil(t, found)
	assert.ErrorIs(t, err, ErrUserNotFound)
}

func TestGormUserRepository_GetByAnyProviderID_Found(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create users with different providers but same provider user ID
	user := &User{
		Provider:       "google",
		ProviderUserID: "shared-id-123",
		Email:          "test@example.com",
		Name:           "Test User",
	}
	_, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Retrieve by provider user ID (any provider)
	found, err := repo.GetByAnyProviderID(context.Background(), "shared-id-123")
	require.NoError(t, err)

	assert.Equal(t, "shared-id-123", found.ProviderUserID)
}

func TestGormUserRepository_GetByAnyProviderID_NotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	found, err := repo.GetByAnyProviderID(context.Background(), "nonexistent-id")

	assert.Nil(t, found)
	assert.ErrorIs(t, err, ErrUserNotFound)
}

func TestGormUserRepository_GetProviders_Found(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user
	now := time.Now()
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
		LastLogin:      &now,
	}
	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Get providers
	providers, err := repo.GetProviders(context.Background(), created.InternalUUID)
	require.NoError(t, err)

	require.Len(t, providers, 1)
	assert.Equal(t, "google", providers[0].Provider)
	assert.Equal(t, "google-123", providers[0].ProviderUserID)
	assert.True(t, providers[0].IsPrimary)
}

func TestGormUserRepository_GetProviders_NilLastLogin(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user without LastLogin
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
	}
	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Get providers - should not panic on nil LastLogin
	providers, err := repo.GetProviders(context.Background(), created.InternalUUID)
	require.NoError(t, err)

	require.Len(t, providers, 1)
	assert.True(t, providers[0].LastLogin.IsZero())
}

func TestGormUserRepository_GetProviders_UserNotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	providers, err := repo.GetProviders(context.Background(), uuid.New().String())
	require.NoError(t, err)

	assert.Empty(t, providers)
}

func TestGormUserRepository_GetPrimaryProviderID_Found(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
	}
	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Get primary provider ID
	providerID, err := repo.GetPrimaryProviderID(context.Background(), created.InternalUUID)
	require.NoError(t, err)

	assert.Equal(t, "google-123", providerID)
}

func TestGormUserRepository_GetPrimaryProviderID_NilProviderUserID(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user without ProviderUserID
	user := &User{
		Provider: "google",
		Email:    "test@example.com",
		Name:     "Test User",
	}
	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Get primary provider ID
	providerID, err := repo.GetPrimaryProviderID(context.Background(), created.InternalUUID)
	require.NoError(t, err)

	assert.Empty(t, providerID)
}

func TestGormUserRepository_GetPrimaryProviderID_NotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	providerID, err := repo.GetPrimaryProviderID(context.Background(), uuid.New().String())
	require.NoError(t, err)

	assert.Empty(t, providerID)
}

func TestGormUserRepository_Update_Success(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
		EmailVerified:  false,
	}
	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Update the user
	created.Name = "Updated User"
	created.EmailVerified = true

	err = repo.Update(context.Background(), created)
	require.NoError(t, err)

	// Verify changes
	updated, err := repo.GetByID(context.Background(), created.InternalUUID)
	require.NoError(t, err)

	assert.Equal(t, "Updated User", updated.Name)
	assert.True(t, updated.EmailVerified)
}

func TestGormUserRepository_Update_NotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	user := &User{
		InternalUUID: uuid.New().String(),
		Email:        "nonexistent@example.com",
		Name:         "Nonexistent User",
	}

	err := repo.Update(context.Background(), user)

	assert.ErrorIs(t, err, ErrUserNotFound)
}

func TestGormUserRepository_Delete_Success(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	// Create a user
	user := &User{
		Provider:       "google",
		ProviderUserID: "google-123",
		Email:          "test@example.com",
		Name:           "Test User",
	}
	created, err := repo.Create(context.Background(), user)
	require.NoError(t, err)

	// Delete the user
	err = repo.Delete(context.Background(), created.InternalUUID)
	require.NoError(t, err)

	// Verify deletion
	_, err = repo.GetByID(context.Background(), created.InternalUUID)
	assert.ErrorIs(t, err, ErrUserNotFound)
}

func TestGormUserRepository_Delete_NotFound(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	repo := NewGormUserRepository(tdb.DB)

	err := repo.Delete(context.Background(), uuid.New().String())

	assert.ErrorIs(t, err, ErrUserNotFound)
}

func TestConvertModelToUser(t *testing.T) {
	now := time.Now()
	providerUserID := "provider-123"

	model := &models.User{
		InternalUUID:   "test-uuid",
		Provider:       "google",
		ProviderUserID: models.NewNullableDBVarchar(&providerUserID),
		Email:          models.DBVarchar("test@example.com"),
		Name:           models.DBVarchar("Test User"),
		EmailVerified:  models.DBBool(true),
		CreatedAt:      now,
		ModifiedAt:     now,
		LastLogin:      &now,
	}

	user := convertModelToUser(model)

	assert.Equal(t, "test-uuid", user.InternalUUID)
	assert.Equal(t, "google", user.Provider)
	assert.Equal(t, "provider-123", user.ProviderUserID)
	assert.Equal(t, "test@example.com", user.Email)
	assert.Equal(t, "Test User", user.Name)
	assert.True(t, user.EmailVerified)
	assert.Equal(t, now, user.CreatedAt)
	assert.Equal(t, now, user.ModifiedAt)
	assert.NotNil(t, user.LastLogin)
}

func TestConvertModelToUser_NilProviderUserID(t *testing.T) {
	model := &models.User{
		InternalUUID:   "test-uuid",
		Provider:       "google",
		ProviderUserID: models.NullableDBVarchar{},
		Email:          models.DBVarchar("test@example.com"),
		Name:           models.DBVarchar("Test User"),
	}

	user := convertModelToUser(model)

	assert.Empty(t, user.ProviderUserID)
}

func TestConvertModelToUser_DBBool(t *testing.T) {
	tests := []struct {
		name           string
		emailVerified  models.DBBool
		expectedResult bool
	}{
		{"true DBBool", models.DBBool(true), true},
		{"false DBBool", models.DBBool(false), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := &models.User{
				InternalUUID:  "test-uuid",
				Provider:      "google",
				Email:         "test@example.com",
				Name:          "Test User",
				EmailVerified: tt.emailVerified,
			}

			user := convertModelToUser(model)

			assert.Equal(t, tt.expectedResult, user.EmailVerified)
		})
	}
}

func TestConvertUserToModel(t *testing.T) {
	now := time.Now()

	user := &User{
		InternalUUID:   "test-uuid",
		Provider:       "google",
		ProviderUserID: "provider-123",
		Email:          "test@example.com",
		Name:           "Test User",
		EmailVerified:  true,
		CreatedAt:      now,
		ModifiedAt:     now,
		LastLogin:      &now,
	}

	model := convertUserToModel(user)

	assert.Equal(t, "test-uuid", string(model.InternalUUID))
	assert.Equal(t, "google", string(model.Provider))
	assert.True(t, model.ProviderUserID.Valid)
	assert.Equal(t, "provider-123", model.ProviderUserID.String)
	assert.Equal(t, "test@example.com", string(model.Email))
	assert.Equal(t, "Test User", string(model.Name))
	assert.True(t, model.EmailVerified.Bool())
}

func TestConvertUserToModel_EmptyProviderUserID(t *testing.T) {
	user := &User{
		InternalUUID:   "test-uuid",
		Provider:       "google",
		ProviderUserID: "",
		Email:          "test@example.com",
		Name:           "Test User",
	}

	model := convertUserToModel(user)

	assert.False(t, model.ProviderUserID.Valid, "expected ProviderUserID to be invalid/empty")
}

// TestGormUserRepository_Create_RetriesTransientFailure covers #900: a
// serialization failure on the INSERT (ORA-08177 / SQLSTATE 40001, classified
// as transient) must be retried instead of surfacing as a 503 at login.
func TestGormUserRepository_Create_RetriesTransientFailure(t *testing.T) {
	tdb := db.MustCreateTestDB(t)
	defer tdb.Cleanup()

	failures := 0
	require.NoError(t, tdb.DB.Callback().Create().Before("gorm:create").Register("test:transient-once", func(tx *gorm.DB) {
		if tx.Statement.Table == "users" && failures == 0 {
			failures++
			_ = tx.AddError(dberrors.Wrap(errors.New("ORA-08177: can't serialize access for this transaction"), dberrors.ErrTransient))
		}
	}))

	repo := NewGormUserRepository(tdb.DB)
	created, err := repo.Create(context.Background(), &User{
		Provider: "tmi", ProviderUserID: "retry-me", Email: "retry@example.com", Name: "Retry Me",
	})
	require.NoError(t, err, "one transient failure must be absorbed by the retry")
	assert.Equal(t, 1, failures, "the first attempt must have failed")
	assert.NotEmpty(t, created.InternalUUID)
}
