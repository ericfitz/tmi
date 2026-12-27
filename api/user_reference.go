package api

import (
	"errors"
	"strings"

	"github.com/ericfitz/tmi/api/models"
	"github.com/ericfitz/tmi/internal/dberrors"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// principalProviderID returns the provider_id the API reports for a user. A
// user who has not signed in yet has no provider_user_id, so they are
// identified by email until a login binds one (#1375).
func principalProviderID(u *models.User) string {
	if id := u.ProviderUserID.Ptr(); id != nil && *id != "" {
		return *id
	}
	return string(u.Email)
}

// isEmailAddress applies the check that serializing an API email applies, so
// an address it accepts can always be returned to a client.
func isEmailAddress(s string) bool {
	_, err := openapi_types.Email(s).MarshalJSON()
	return err == nil
}

// findUserByReference resolves a client-supplied user reference (provider,
// provider_id, email) to a user of that provider, or returns ErrUserNotFound.
//
// A provider_id that is an email address names the holder of that address. A
// user whose provider_user_id has the same text but who has another email is
// accepted only when the reference carries that email too: some providers
// issue such IDs, but the text alone does not prove whose it is. A row with no
// email is the last resort: before #1375, shares with people who had not
// signed in created such rows.
func findUserByReference(tx *gorm.DB, provider, providerID, email string) (*models.User, error) {
	lookupByProviderUserID := func(value string) (*models.User, error) {
		var user models.User
		// ColumnMap: Oracle needs uppercase column names in map conditions.
		err := tx.Where(ColumnMap(tx.Name(), map[string]any{"provider": provider, "provider_user_id": value})).First(&user).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		if err != nil {
			return nil, dberrors.Classify(err)
		}
		return &user, nil
	}

	lookupByEmail := func(value string) (*models.User, error) {
		var user models.User
		// ColumnMap + Col: Oracle needs uppercase column names in map and expression conditions.
		err := tx.
			Where(ColumnMap(tx.Name(), map[string]any{"provider": provider})).
			Where(clause.Expr{SQL: "LOWER(?) = LOWER(?)", Vars: []any{Col(tx.Name(), "email"), value}}).
			First(&user).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		if err != nil {
			return nil, dberrors.Classify(err)
		}
		return &user, nil
	}

	if providerID != "" {
		byEmail := isEmailAddress(providerID)
		user, err := lookupByProviderUserID(providerID)
		if err != nil && !errors.Is(err, ErrUserNotFound) {
			return nil, err
		}
		held := ""
		if user != nil {
			held = string(user.Email)
			if !byEmail || (held != "" && (strings.EqualFold(held, providerID) || strings.EqualFold(held, email))) {
				return user, nil
			}
		}
		if byEmail {
			if holder, err := lookupByEmail(providerID); !errors.Is(err, ErrUserNotFound) {
				return holder, err
			}
			if user != nil && held == "" {
				return user, nil
			}
		}
	}
	if email != "" {
		return lookupByEmail(email)
	}
	return nil, ErrUserNotFound
}

// authorizationEmail returns the entry's email, or empty if it has none.
func authorizationEmail(auth Authorization) string {
	if auth.Email == nil {
		return ""
	}
	return string(*auth.Email)
}
