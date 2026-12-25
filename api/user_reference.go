package api

import (
	"errors"
	"strings"

	"github.com/ericfitz/tmi/api/models"
	"github.com/ericfitz/tmi/internal/dberrors"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"gorm.io/gorm"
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
// provider_id, email) to a user, or returns ErrUserNotFound. An empty provider
// matches any provider.
//
// A provider_id that is an email address names the holder of that address. A
// user whose provider_user_id has the same text but who has another email is
// accepted only when the reference carries that email too: some providers
// issue such IDs, but the text alone does not prove whose it is. A row with no
// email is the last resort: before #1375, shares with people who had not
// signed in created such rows.
func findUserByReference(tx *gorm.DB, provider, providerID, email string) (*models.User, error) {
	lookup := func(column, value string) (*models.User, error) {
		conditions := map[string]any{column: value}
		if provider != "" {
			conditions["provider"] = provider
		}
		var user models.User
		// ColumnMap: Oracle needs uppercase column names in map conditions.
		err := tx.Where(ColumnMap(tx.Name(), conditions)).First(&user).Error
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
		user, err := lookup("provider_user_id", providerID)
		if err != nil && !errors.Is(err, ErrUserNotFound) {
			return nil, err
		}
		held := ""
		if user != nil {
			held = string(user.Email)
			if !byEmail || strings.EqualFold(held, providerID) || (email != "" && strings.EqualFold(held, email)) {
				return user, nil
			}
		}
		if byEmail {
			if holder, err := lookup("email", providerID); !errors.Is(err, ErrUserNotFound) {
				return holder, err
			}
			if user != nil && held == "" {
				return user, nil
			}
		}
	}
	if email != "" {
		return lookup("email", email)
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
