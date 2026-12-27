package api

import (
	"context"
	"errors"

	"github.com/ericfitz/tmi/api/models"
	"github.com/ericfitz/tmi/internal/dberrors"
	"github.com/ericfitz/tmi/internal/errcode"
	"github.com/ericfitz/tmi/internal/slogging"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"gorm.io/gorm"
)

// EnrichAuthorizationEntry completes a user entry from the users table. The
// caller must provide provider and at least one of provider_id and email.
//
// For someone who has no account yet, it creates a user known only by email,
// which their first login completes. provider_user_id is never taken from the
// entry: only a login proves who holds it.
//
// Group principals are skipped (no enrichment needed).
func EnrichAuthorizationEntry(ctx context.Context, db *gorm.DB, auth *Authorization) error {
	logger := slogging.Get()

	// Skip enrichment for group principals - they don't have user records
	if auth.PrincipalType == AuthorizationPrincipalTypeGroup {
		logger.Debug("Skipping enrichment for group principal: provider=%s, provider_id=%s",
			auth.Provider, auth.ProviderId)
		return nil
	}

	// Validate required fields — reject empty and legacy wildcard provider
	if auth.Provider == "" || auth.Provider == "*" {
		return &RequestError{
			Status:  400,
			Code:    errcode.InvalidInput,
			Message: "provider must be a valid identity provider name (e.g., \"tmi\", \"google\", \"github\")",
		}
	}

	// Validate that an identifier is provided
	hasProviderID := auth.ProviderId != ""
	email := authorizationEmail(*auth)

	if !hasProviderID && email == "" {
		return &RequestError{
			Status:  400,
			Code:    errcode.InvalidInput,
			Message: "either provider_id or email must be provided for authorization entries",
		}
	}

	tx := db.WithContext(ctx)
	user, err := findUserByReference(tx, auth.Provider, auth.ProviderId, email)
	if errors.Is(err, ErrUserNotFound) {
		if email == "" && isEmailAddress(auth.ProviderId) {
			email = auth.ProviderId
		}
		if email == "" {
			return &RequestError{
				Status:  400,
				Code:    errcode.InvalidInput,
				Message: "provider_id does not match a known user; provide the user's email to add someone who has not signed in",
			}
		}
		user, err = createPendingUser(ctx, db, auth.Provider, email)
		if err != nil {
			return err
		}
	}
	if err != nil {
		logger.Error("Failed to look up user for authorization entry: %v", err)
		return StoreErrorToRequestError(err, "User not found", "Failed to lookup user")
	}

	// Enrich the Authorization entry with database values.
	auth.Provider = string(user.Provider)
	auth.ProviderId = principalProviderID(user)
	if (auth.Email == nil || string(*auth.Email) == "") && user.Email != "" {
		emailAddr := openapi_types.Email(user.Email)
		auth.Email = &emailAddr
	}
	if (auth.DisplayName == nil || *auth.DisplayName == "") && user.Name != "" {
		nameStr := string(user.Name)
		auth.DisplayName = &nameStr
	}

	logger.Debug("Enriched authorization entry: provider=%s, internal_uuid=%s", user.Provider, user.InternalUUID)

	return nil
}

// createPendingUser creates a user known only by provider and email and
// returns the persisted row. Their first login binds provider_user_id. Call it
// outside a transaction: PostgreSQL aborts the transaction on a duplicate, so
// the duplicate recovery read could not run inside one.
func createPendingUser(ctx context.Context, db *gorm.DB, provider, email string) (*models.User, error) {
	logger := slogging.Get()
	user := models.User{
		Provider: models.DBVarchar(provider),
		Email:    models.DBVarchar(email),
		Name:     models.DBVarchar(email),
	}
	tx := db.WithContext(ctx)
	insertErr := tx.Create(&user).Error
	err := dberrors.Classify(insertErr)
	if errors.Is(err, dberrors.ErrDuplicate) {
		// A concurrent request created the same pending user
		// (idx_users_sparse_email, #720). Read that row back.
		logger.Debug("Pending user already created by a concurrent request: provider=%s", provider)
		existing, lookupErr := findUserByReference(tx, provider, "", email)
		if lookupErr == nil {
			return existing, nil
		}
		if errors.Is(lookupErr, ErrUserNotFound) {
			// The insert hit another unique constraint (or the competing row
			// vanished before the read). Surface the duplicate as 409 rather
			// than a 500.
			logger.Warn("Pending user duplicate could not be read back: provider=%s, err=%v", provider, insertErr)
			return nil, StoreErrorToRequestError(err, "User not found", "Failed to create user record")
		}
		logger.Error("Failed to look up pending user after duplicate: %v", lookupErr)
		return nil, StoreErrorToRequestError(lookupErr, "User not found", "Failed to lookup user")
	}
	if err != nil {
		logger.Error("Failed to create pending user: %v", err)
		return nil, StoreErrorToRequestError(err, "User not found", "Failed to create user record")
	}
	logger.Info("Created pending user: provider=%s, internal_uuid=%s", provider, user.InternalUUID)
	return &user, nil
}

// EnrichAuthorizationList enriches all authorization entries in a list
func EnrichAuthorizationList(ctx context.Context, db *gorm.DB, authList []Authorization) error {
	for i := range authList {
		if err := EnrichAuthorizationEntry(ctx, db, &authList[i]); err != nil {
			return err
		}
	}
	return nil
}
