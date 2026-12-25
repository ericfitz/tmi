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
		if err := createPendingUser(ctx, db, auth.Provider, email); err != nil {
			return err
		}
		user, err = findUserByReference(tx, auth.Provider, "", email)
		if errors.Is(err, ErrUserNotFound) {
			// The insert hit a unique index other than idx_users_sparse_email.
			logger.Error("Pending user missing after create: provider=%s", auth.Provider)
			return ServerError("Failed to create user record")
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

// createPendingUser creates a user known only by provider and email. Their
// first login binds provider_user_id. Call it outside a transaction: PostgreSQL
// aborts the transaction on a duplicate, so the caller could not read the row.
func createPendingUser(ctx context.Context, db *gorm.DB, provider, email string) error {
	logger := slogging.Get()
	user := models.User{
		Provider: models.DBVarchar(provider),
		Email:    models.DBVarchar(email),
		Name:     models.DBVarchar(email),
	}
	err := dberrors.Classify(db.WithContext(ctx).Create(&user).Error)
	if errors.Is(err, dberrors.ErrDuplicate) {
		// A concurrent request created the same pending user
		// (idx_users_sparse_email, #720). The caller reads the user back.
		logger.Debug("Pending user already created by a concurrent request: provider=%s", provider)
		return nil
	}
	if err != nil {
		logger.Error("Failed to create pending user: %v", err)
		return StoreErrorToRequestError(err, "User not found", "Failed to create user record")
	}
	logger.Info("Created pending user: provider=%s, internal_uuid=%s", provider, user.InternalUUID)
	return nil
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
