package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateDuplicateSubjects(t *testing.T) {
	tests := []struct {
		name        string
		authList    []Authorization
		expectError bool
		duplicate   string
	}{
		{
			name: "no duplicates",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user3", Role: RoleOwner},
			},
			expectError: false,
		},
		{
			name:        "empty list",
			authList:    []Authorization{},
			expectError: false,
		},
		{
			name: "single entry",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
			},
			expectError: false,
		},
		{
			name: "duplicate subjects",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleOwner}, // Duplicate
			},
			expectError: true,
			duplicate:   "user1",
		},
		{
			name: "multiple duplicates - first found",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleOwner}, // First duplicate
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleReader}, // Second duplicate
			},
			expectError: true,
			duplicate:   "user1", // Should find first duplicate
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateDuplicateSubjects(tt.authList)

			if tt.expectError {
				require.Error(t, err)
				var reqErr *RequestError
				require.True(t, errors.As(err, &reqErr), "Expected RequestError")
				assert.Equal(t, http.StatusBadRequest, reqErr.Status)
				assert.Equal(t, "invalid_input", string(reqErr.Code))
				assert.Contains(t, reqErr.Message, tt.duplicate)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestApplyOwnershipTransferRule(t *testing.T) {
	tests := []struct {
		name          string
		authList      []Authorization
		originalOwner string
		newOwner      string
		expected      []Authorization
	}{
		{
			name: "no ownership change",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
			},
			originalOwner: "owner1",
			newOwner:      "owner1", // Same owner
			expected: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
			},
		},
		{
			name: "ownership change - original owner not in list",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
			},
			originalOwner: "oldowner",
			newOwner:      "newowner",
			expected: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "oldowner", Role: RoleOwner}, // Added
			},
		},
		{
			name: "ownership change - original owner in list with different role",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "oldowner", Role: RoleWriter}, // Will be updated
			},
			originalOwner: "oldowner",
			newOwner:      "newowner",
			expected: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "oldowner", Role: RoleOwner}, // Role updated
			},
		},
		{
			name: "ownership change - original owner already has owner role",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "oldowner", Role: RoleOwner}, // Already owner
			},
			originalOwner: "oldowner",
			newOwner:      "newowner",
			expected: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "oldowner", Role: RoleOwner}, // Unchanged
			},
		},
		{
			name:          "empty auth list",
			authList:      []Authorization{},
			originalOwner: "oldowner",
			newOwner:      "newowner",
			expected: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "oldowner", Role: RoleOwner}, // Added
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ApplyOwnershipTransferRule(tt.authList,
				User{Provider: "tmi", ProviderId: tt.originalOwner}, User{Provider: "tmi", ProviderId: tt.newOwner})
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestExtractOwnershipChangesFromOperations(t *testing.T) {
	tests := []struct {
		name            string
		operations      []PatchOperation
		expectedOwner   string
		expectedAuth    []Authorization
		expectedOwnerCh bool
		expectedAuthCh  bool
	}{
		{
			name: "no ownership operations",
			operations: []PatchOperation{
				{Op: "replace", Path: "/name", Value: "new name"},
				{Op: "add", Path: "/description", Value: "new description"},
			},
			expectedOwner:   "",
			expectedAuth:    nil,
			expectedOwnerCh: false,
			expectedAuthCh:  false,
		},
		{
			name: "owner change only",
			operations: []PatchOperation{
				{Op: "replace", Path: "/owner", Value: "newowner"},
				{Op: "replace", Path: "/name", Value: "new name"},
			},
			expectedOwner:   "newowner",
			expectedAuth:    nil,
			expectedOwnerCh: true,
			expectedAuthCh:  false,
		},
		{
			name: "authorization change only",
			operations: []PatchOperation{
				{Op: "replace", Path: "/authorization", Value: []any{
					map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": "user1", "role": "reader"},
					map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": "user2", "role": "writer"},
				}},
			},
			expectedOwner: "",
			expectedAuth: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
			},
			expectedOwnerCh: false,
			expectedAuthCh:  true,
		},
		{
			name: "both owner and authorization changes",
			operations: []PatchOperation{
				{Op: "replace", Path: "/owner", Value: "newowner"},
				{Op: "replace", Path: "/authorization", Value: []any{
					map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": "user1", "role": "reader"},
				}},
			},
			expectedOwner: "newowner",
			expectedAuth: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
			},
			expectedOwnerCh: true,
			expectedAuthCh:  true,
		},
		{
			name: "add operations",
			operations: []PatchOperation{
				{Op: "add", Path: "/owner", Value: "addedowner"},
				{Op: "add", Path: "/authorization", Value: []any{
					map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": "user1", "role": "owner"},
				}},
			},
			expectedOwner: "addedowner",
			expectedAuth: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleOwner},
			},
			expectedOwnerCh: true,
			expectedAuthCh:  true,
		},
		{
			name: "empty owner value ignored",
			operations: []PatchOperation{
				{Op: "replace", Path: "/owner", Value: ""},
			},
			expectedOwner:   "",
			expectedAuth:    nil,
			expectedOwnerCh: false,
			expectedAuthCh:  false,
		},
		{
			name: "invalid owner type ignored",
			operations: []PatchOperation{
				{Op: "replace", Path: "/owner", Value: 123},
			},
			expectedOwner:   "",
			expectedAuth:    nil,
			expectedOwnerCh: false,
			expectedAuthCh:  false,
		},
		{
			name: "invalid authorization type ignored",
			operations: []PatchOperation{
				{Op: "replace", Path: "/authorization", Value: "invalid"},
			},
			expectedOwner:   "",
			expectedAuth:    nil,
			expectedOwnerCh: false,
			expectedAuthCh:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner, auth, hasOwnerCh, hasAuthCh := ExtractOwnershipChangesFromOperations(tt.operations)

			assert.Equal(t, tt.expectedOwner, owner)
			assert.Equal(t, tt.expectedAuth, auth)
			assert.Equal(t, tt.expectedOwnerCh, hasOwnerCh)
			assert.Equal(t, tt.expectedAuthCh, hasAuthCh)
		})
	}
}

func TestConvertInterfaceToAuthList(t *testing.T) {
	tests := []struct {
		name     string
		input    []any
		expected []Authorization
	}{
		{
			name:     "empty list",
			input:    []any{},
			expected: []Authorization{},
		},
		{
			name: "valid authorization entries",
			input: []any{
				map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": "user1", "role": "reader"},
				map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": "user2", "role": "writer"},
				map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": "user3", "role": "owner"},
			},
			expected: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user3", Role: RoleOwner},
			},
		},
		{
			name: "partial entries",
			input: []any{
				map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": "user1"}, // No role
				map[string]any{"role": "reader"}, // No principal_type, provider, or provider_id
			},
			expected: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: ""},
				{
					PrincipalType: "",
					Provider:      "",
					ProviderId:    "", Role: RoleReader},
			},
		},
		{
			name: "invalid entries ignored",
			input: []any{
				"invalid string", // Will be ignored
				123,              // Will be ignored
				map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": "user1", "role": "reader"}, // Valid
			},
			expected: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader}, // Only valid map processed
			},
		},
		{
			name: "invalid subject/role types",
			input: []any{
				map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": 123, "role": "reader"}, // Invalid subject type -> empty subject
				map[string]any{"principal_type": "user", "provider": "tmi", "provider_id": "user1", "role": 456},  // Invalid role type -> empty role
			},
			expected: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "", Role: RoleReader}, // Subject was not string, role was
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: ""}, // Subject was string, role was not
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertInterfaceToAuthList(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestValidateAuthorizationEntries(t *testing.T) {
	tests := []struct {
		name        string
		authList    []Authorization
		expectError bool
	}{
		{
			name: "valid entries",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
			},
			expectError: false,
		},
		{
			name:        "empty list",
			authList:    []Authorization{},
			expectError: false,
		},
		{
			name: "empty subject",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "", Role: RoleWriter}, // Empty subject
			},
			expectError: true,
		},
		{
			name: "multiple empty subjects",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "", Role: RoleReader}, // First empty
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleWriter},
			},
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateAuthorizationEntries(tt.authList)

			if tt.expectError {
				require.Error(t, err)
				var reqErr *RequestError
				require.True(t, errors.As(err, &reqErr), "Expected RequestError")
				assert.Equal(t, http.StatusBadRequest, reqErr.Status)
				assert.Equal(t, "invalid_input", string(reqErr.Code))
				assert.Contains(t, reqErr.Message, "subject cannot be empty")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateAuthorizationEntriesWithFormat(t *testing.T) {
	tests := []struct {
		name        string
		authList    []Authorization
		expectError bool
		errorMsg    string
	}{
		{
			name: "valid entries",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user3", Role: RoleOwner},
			},
			expectError: false,
		},
		{
			name:        "empty list",
			authList:    []Authorization{},
			expectError: false,
		},
		{
			name: "empty subject",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "", Role: RoleWriter}, // Empty subject
			},
			expectError: true,
			errorMsg:    "Authorization subject at index 1 cannot be empty",
		},
		{
			name: "320-char email provider_id accepted",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    strings.Repeat("a", 64) + "@" + strings.Repeat("b", 251) + ".com", // 320 chars
					Role:          RoleReader,
				},
			},
			expectError: false,
		},
		{
			name: "500-char provider_id accepted",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    strings.Repeat("x", maxAuthorizationProviderIDLen),
					Role:          RoleReader,
				},
			},
			expectError: false,
		},
		{
			name: "subject too long",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    strings.Repeat("x", maxAuthorizationProviderIDLen+1), Role: RoleWriter}, // 501 chars
			},
			expectError: true,
			errorMsg:    "exceeds maximum length of 500 characters",
		},
		{
			name: "invalid role",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: "invalid_role"}, // Invalid role
			},
			expectError: true,
			errorMsg:    "Invalid role 'invalid_role' for subject 'user2'",
		},
		{
			name: "first entry has error",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "", Role: RoleReader}, // First entry error
			},
			expectError: true,
			errorMsg:    "Authorization subject at index 0 cannot be empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateAuthorizationEntriesWithFormat(tt.authList)

			if tt.expectError {
				require.Error(t, err)
				var reqErr *RequestError
				require.True(t, errors.As(err, &reqErr), "Expected RequestError")
				assert.Equal(t, http.StatusBadRequest, reqErr.Status)
				assert.Equal(t, "invalid_input", string(reqErr.Code))
				assert.Contains(t, reqErr.Message, tt.errorMsg)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestAccessCheck(t *testing.T) {
	// Helper User objects for tests
	owner1 := User{
		PrincipalType: UserPrincipalTypeUser,
		Provider:      "tmi",
		ProviderId:    "owner1",
		DisplayName:   "Owner One",
		Email:         "owner1@tmi.local",
	}

	tests := []struct {
		name         string
		principal    string
		requiredRole Role
		authData     AuthorizationData
		expected     bool
	}{
		{
			name:         "valid type - owner has access",
			principal:    "owner1",
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: owner1,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user1", Role: RoleReader},
				},
			},
			expected: true,
		},
		{
			name:         "valid type - owner has access for any required role",
			principal:    "owner1",
			requiredRole: RoleOwner,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: owner1,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user1", Role: RoleReader},
				},
			},
			expected: true,
		},
		{
			name:         "valid type - user has exact required role",
			principal:    "user1",
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: owner1,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user1", Role: RoleReader},
				},
			},
			expected: true,
		},
		{
			name:         "valid type - user has higher role than required",
			principal:    "user1",
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: owner1,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user1", Role: RoleWriter},
				},
			},
			expected: true,
		},
		{
			name:         "valid type - user has lower role than required",
			principal:    "user1",
			requiredRole: RoleWriter,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: owner1,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user1", Role: RoleReader},
				},
			},
			expected: false,
		},
		{
			name:         "valid type - principal not in authorization list",
			principal:    "user2",
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: owner1,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user1", Role: RoleReader},
				},
			},
			expected: false,
		},
		{
			name:         "invalid authorization type",
			principal:    "owner1",
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:  "invalid-type",
				Owner: owner1,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user1", Role: RoleReader},
				},
			},
			expected: false,
		},
		{
			name:         "empty authorization list",
			principal:    "user1",
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:          AuthTypeTMI10,
				Owner:         owner1,
				Authorization: []Authorization{},
			},
			expected: false,
		},
		{
			name:         "multiple users in authorization list",
			principal:    "user2",
			requiredRole: RoleWriter,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: owner1,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user1", Role: RoleReader},
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user2", Role: RoleWriter},
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user3", Role: RoleOwner},
				},
			},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := AccessCheck(tt.principal, tt.requiredRole, tt.authData)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestHasRequiredRole(t *testing.T) {
	tests := []struct {
		name         string
		userRole     Role
		requiredRole Role
		expected     bool
	}{
		{
			name:         "reader has reader access",
			userRole:     RoleReader,
			requiredRole: RoleReader,
			expected:     true,
		},
		{
			name:         "writer has reader access",
			userRole:     RoleWriter,
			requiredRole: RoleReader,
			expected:     true,
		},
		{
			name:         "owner has reader access",
			userRole:     RoleOwner,
			requiredRole: RoleReader,
			expected:     true,
		},
		{
			name:         "reader lacks writer access",
			userRole:     RoleReader,
			requiredRole: RoleWriter,
			expected:     false,
		},
		{
			name:         "writer has writer access",
			userRole:     RoleWriter,
			requiredRole: RoleWriter,
			expected:     true,
		},
		{
			name:         "owner has writer access",
			userRole:     RoleOwner,
			requiredRole: RoleWriter,
			expected:     true,
		},
		{
			name:         "reader lacks owner access",
			userRole:     RoleReader,
			requiredRole: RoleOwner,
			expected:     false,
		},
		{
			name:         "writer lacks owner access",
			userRole:     RoleWriter,
			requiredRole: RoleOwner,
			expected:     false,
		},
		{
			name:         "owner has owner access",
			userRole:     RoleOwner,
			requiredRole: RoleOwner,
			expected:     true,
		},
		{
			name:         "invalid user role",
			userRole:     "invalid",
			requiredRole: RoleReader,
			expected:     false,
		},
		{
			name:         "invalid required role",
			userRole:     RoleReader,
			requiredRole: "invalid",
			expected:     false,
		},
		{
			name:         "both roles invalid",
			userRole:     "invalid1",
			requiredRole: "invalid2",
			expected:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := hasRequiredRole(tt.userRole, tt.requiredRole)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestExtractAuthData(t *testing.T) {
	// Helper User object for tests
	testOwner := User{
		PrincipalType: UserPrincipalTypeUser,
		Provider:      "tmi",
		ProviderId:    "testowner",
		DisplayName:   "Test Owner",
		Email:         openapi_types.Email("testowner@tmi.local"),
	}

	// Save original test fixtures
	originalOwner := TestFixtures.Owner
	originalAuth := TestFixtures.ThreatModel.Authorization

	// Restore after test
	defer func() {
		TestFixtures.Owner = originalOwner
		TestFixtures.ThreatModel.Authorization = originalAuth
	}()

	tests := []struct {
		name          string
		setupFixtures func()
		resource      any
		expectedOwner string
		expectedAuth  []Authorization
		expectedType  string
		expectError   bool
	}{
		{
			name: "valid threat model",
			setupFixtures: func() {
				// No fixtures needed for typed resources
			},
			resource: &ThreatModel{
				Owner: testOwner,
				Authorization: &[]Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user1", Role: RoleReader},
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "user2", Role: RoleWriter},
				},
			},
			expectedOwner: testOwner.ProviderId,
			expectedAuth: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleWriter},
			},
			expectedType: AuthTypeTMI10,
			expectError:  false,
		},
		{
			name: "invalid resource type",
			setupFixtures: func() {
				// No fixtures needed
			},
			resource:    "dummy",
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Setup test fixtures
			tt.setupFixtures()

			// Test the function
			authData, err := ExtractAuthData(tt.resource)

			if tt.expectError {
				require.Error(t, err)
				var reqErr *RequestError
				require.True(t, errors.As(err, &reqErr), "Expected RequestError")
				assert.Equal(t, http.StatusInternalServerError, reqErr.Status)
				assert.Equal(t, "server_error", string(reqErr.Code))
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expectedType, authData.Type)
				assert.Equal(t, tt.expectedOwner, authData.Owner.ProviderId)
				assert.Equal(t, tt.expectedAuth, authData.Authorization)
			}
		})
	}
}

func TestCheckResourceAccess(t *testing.T) {
	// Helper User object for tests
	owner1 := User{
		PrincipalType: UserPrincipalTypeUser,
		Provider:      "tmi",
		ProviderId:    "owner1",
		DisplayName:   "Owner One",
		Email:         "owner1@tmi.local",
	}

	// Save original test fixtures
	originalOwner := TestFixtures.Owner
	originalAuth := TestFixtures.ThreatModel.Authorization

	// Restore after test
	defer func() {
		TestFixtures.Owner = originalOwner
		TestFixtures.ThreatModel.Authorization = originalAuth
	}()

	tests := []struct {
		name           string
		setupFixtures  func() any
		userName       string
		requiredRole   Role
		expectedAccess bool
		expectError    bool
	}{
		{
			name: "owner has access",
			setupFixtures: func() any {
				tm := ThreatModel{
					Owner: owner1,
					Authorization: &[]Authorization{
						{
							PrincipalType: AuthorizationPrincipalTypeUser,
							Provider:      "tmi",
							ProviderId:    "user1", Role: RoleReader},
					},
				}
				return tm
			},
			userName:       "owner1",
			requiredRole:   RoleReader,
			expectedAccess: true,
			expectError:    false,
		},
		{
			name: "user has sufficient role",
			setupFixtures: func() any {
				tm := ThreatModel{
					Owner: owner1,
					Authorization: &[]Authorization{
						{
							PrincipalType: AuthorizationPrincipalTypeUser,
							Provider:      "tmi",
							ProviderId:    "user1", Role: RoleWriter},
					},
				}
				return tm
			},
			userName:       "user1",
			requiredRole:   RoleReader,
			expectedAccess: true,
			expectError:    false,
		},
		{
			name: "user lacks sufficient role",
			setupFixtures: func() any {
				tm := ThreatModel{
					Owner: owner1,
					Authorization: &[]Authorization{
						{
							PrincipalType: AuthorizationPrincipalTypeUser,
							Provider:      "tmi",
							ProviderId:    "user1", Role: RoleReader},
					},
				}
				return tm
			},
			userName:       "user1",
			requiredRole:   RoleWriter,
			expectedAccess: false,
			expectError:    false,
		},
		{
			name: "user not in authorization list",
			setupFixtures: func() any {
				tm := ThreatModel{
					Owner: owner1,
					Authorization: &[]Authorization{
						{
							PrincipalType: AuthorizationPrincipalTypeUser,
							Provider:      "tmi",
							ProviderId:    "user1", Role: RoleReader},
					},
				}
				return tm
			},
			userName:       "user2",
			requiredRole:   RoleReader,
			expectedAccess: false,
			expectError:    false,
		},
		{
			name: "extraction error",
			setupFixtures: func() any {
				// Return a string to trigger extraction error
				return "invalid_resource"
			},
			userName:     "user1",
			requiredRole: RoleReader,
			expectError:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Setup test fixtures and get resource
			resource := tt.setupFixtures()

			// Test the function
			hasAccess, err := CheckResourceAccess(tt.userName, resource, tt.requiredRole)

			if tt.expectError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expectedAccess, hasAccess)
			}
		})
	}
}

func TestPermissionResolution(t *testing.T) {
	tests := []struct {
		name                 string
		principal            string
		owner                string
		authList             []Authorization
		expectedReaderAccess bool
		expectedWriterAccess bool
		expectedOwnerAccess  bool
		description          string
	}{
		{
			name:      "owner in auth list with reader role - owner field wins",
			principal: "owner1",
			owner:     "owner1",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "owner1", Role: RoleReader}, // Lower permission in auth list
			},
			expectedReaderAccess: true, // Owner always has reader access
			expectedWriterAccess: true, // Owner always has writer access
			expectedOwnerAccess:  true, // Owner always has owner access
			description:          "Owner field takes absolute precedence over auth list",
		},
		{
			name:      "user in auth list with multiple roles - highest permission wins",
			principal: "user1",
			owner:     "owner",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader}, // Lower permission
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleWriter}, // Higher permission should win
			},
			expectedReaderAccess: true,  // Writer includes reader access
			expectedWriterAccess: true,  // User should get writer access
			expectedOwnerAccess:  false, // User is not owner
			description:          "Multiple roles: RoleWriter > RoleReader, so user gets RoleWriter",
		},
		{
			name:      "user with reader then owner roles - owner wins",
			principal: "user1",
			owner:     "owner",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader}, // Lower permission
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleOwner}, // Higher permission should win
			},
			expectedReaderAccess: true, // Owner includes reader access
			expectedWriterAccess: true, // Owner includes writer access
			expectedOwnerAccess:  true, // User should get owner access
			description:          "Multiple roles: RoleOwner > RoleReader, so user gets RoleOwner",
		},
		{
			name:      "user with writer then owner roles - owner wins",
			principal: "user1",
			owner:     "owner",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleWriter}, // Lower permission
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleOwner}, // Higher permission should win
			},
			expectedReaderAccess: true, // Owner includes reader access
			expectedWriterAccess: true, // Owner includes writer access
			expectedOwnerAccess:  true, // User should get owner access
			description:          "Multiple roles: RoleOwner > RoleWriter, so user gets RoleOwner",
		},
		{
			name:      "user with single writer role",
			principal: "user1",
			owner:     "owner",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleWriter},
			},
			expectedReaderAccess: true,  // Writer includes reader access
			expectedWriterAccess: true,  // Writer can write
			expectedOwnerAccess:  false, // Writer cannot own
			description:          "Single role: writer includes reader permissions",
		},
		{
			name:      "user with single reader role",
			principal: "user1",
			owner:     "owner",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user1", Role: RoleReader},
			},
			expectedReaderAccess: true,  // Reader can read
			expectedWriterAccess: false, // Reader cannot write
			expectedOwnerAccess:  false, // Reader cannot own
			description:          "Single role: reader has most limited permissions",
		},
		{
			name:      "user not in auth list has no permissions",
			principal: "user1",
			owner:     "owner",
			authList: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "user2", Role: RoleOwner},
			},
			expectedReaderAccess: false, // Not found in auth list
			expectedWriterAccess: false, // Not found in auth list
			expectedOwnerAccess:  false, // Not found in auth list
			description:          "Users not in auth list have no access",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Convert owner string to User object
			ownerUser := User{
				PrincipalType: UserPrincipalTypeUser,
				Provider:      "tmi",
				ProviderId:    tt.owner,
				DisplayName:   tt.owner,
				Email:         openapi_types.Email(tt.owner + "@tmi.local"),
			}

			authData := AuthorizationData{
				Type:          AuthTypeTMI10,
				Owner:         ownerUser,
				Authorization: tt.authList,
			}

			// Test reader access
			readerAccess := AccessCheck(tt.principal, RoleReader, authData)
			assert.Equal(t, tt.expectedReaderAccess, readerAccess,
				"Reader access mismatch: %s", tt.description)

			// Test writer access
			writerAccess := AccessCheck(tt.principal, RoleWriter, authData)
			assert.Equal(t, tt.expectedWriterAccess, writerAccess,
				"Writer access mismatch: %s", tt.description)

			// Test owner access
			ownerAccess := AccessCheck(tt.principal, RoleOwner, authData)
			assert.Equal(t, tt.expectedOwnerAccess, ownerAccess,
				"Owner access mismatch: %s", tt.description)
		})
	}
}

func TestIsHigherRole(t *testing.T) {
	tests := []struct {
		name     string
		role1    Role
		role2    Role
		expected bool
	}{
		{
			name:     "owner higher than writer",
			role1:    RoleOwner,
			role2:    RoleWriter,
			expected: true,
		},
		{
			name:     "owner higher than reader",
			role1:    RoleOwner,
			role2:    RoleReader,
			expected: true,
		},
		{
			name:     "writer higher than reader",
			role1:    RoleWriter,
			role2:    RoleReader,
			expected: true,
		},
		{
			name:     "writer not higher than owner",
			role1:    RoleWriter,
			role2:    RoleOwner,
			expected: false,
		},
		{
			name:     "reader not higher than writer",
			role1:    RoleReader,
			role2:    RoleWriter,
			expected: false,
		},
		{
			name:     "reader not higher than owner",
			role1:    RoleReader,
			role2:    RoleOwner,
			expected: false,
		},
		{
			name:     "same role not higher",
			role1:    RoleWriter,
			role2:    RoleWriter,
			expected: false,
		},
		{
			name:     "invalid role1",
			role1:    "invalid",
			role2:    RoleReader,
			expected: false,
		},
		{
			name:     "invalid role2",
			role1:    RoleReader,
			role2:    "invalid",
			expected: false,
		},
		{
			name:     "both roles invalid",
			role1:    "invalid1",
			role2:    "invalid2",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isHigherRole(tt.role1, tt.role2)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestEveryonePseudoGroup tests the "everyone" pseudo-group functionality
func TestEveryonePseudoGroup(t *testing.T) {
	// Helper User objects for tests
	ownerUser := User{
		PrincipalType: UserPrincipalTypeUser,
		Provider:      "tmi",
		ProviderId:    "owner@example.com",
		DisplayName:   "Owner",
		Email:         openapi_types.Email("owner@example.com"),
	}

	tests := []struct {
		name         string
		principal    string
		principalIdP string
		groups       []string
		requiredRole Role
		authData     AuthorizationData
		expected     bool
		description  string
	}{
		{
			name:         "everyone grants reader access to any user",
			principal:    "alice@example.com",
			principalIdP: "tmi",
			groups:       []string{},
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleReader,
					},
				},
			},
			expected:    true,
			description: "User with no groups should get reader access via everyone",
		},
		{
			name:         "everyone grants writer access to any user",
			principal:    "bob@example.com",
			principalIdP: "google",
			groups:       []string{"some-group"},
			requiredRole: RoleWriter,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleWriter,
					},
				},
			},
			expected:    true,
			description: "User from different IdP should get writer access via everyone",
		},
		{
			name:         "everyone grants owner access to any user",
			principal:    "charlie@example.com",
			principalIdP: "saml",
			groups:       []string{},
			requiredRole: RoleOwner,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleOwner,
					},
				},
			},
			expected:    true,
			description: "User from SAML IdP should get owner access via everyone",
		},
		{
			name:         "everyone works with nil IdP field",
			principal:    "dave@example.com",
			principalIdP: "tmi",
			groups:       []string{},
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleReader,
					},
				},
			},
			expected:    true,
			description: "Everyone pseudo-group should work with nil IdP",
		},
		{
			name:         "everyone works even when IdP is specified (ignored)",
			principal:    "eve@example.com",
			principalIdP: "google",
			groups:       []string{},
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleReader,
					},
				},
			},
			expected:    true,
			description: "Everyone should match even if IdP field is set (it's ignored)",
		},
		{
			name:         "specific user role overrides everyone (higher role)",
			principal:    "alice@example.com",
			principalIdP: "tmi",
			groups:       []string{},
			requiredRole: RoleOwner,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleReader,
					},
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "alice@example.com",
						Role:          RoleOwner,
					},
				},
			},
			expected:    true,
			description: "Specific user with owner role should override everyone reader role",
		},
		{
			name:         "everyone provides fallback when user has no specific grant",
			principal:    "bob@example.com",
			principalIdP: "tmi",
			groups:       []string{},
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleReader,
					},
					{
						PrincipalType: AuthorizationPrincipalTypeUser,
						Provider:      "tmi",
						ProviderId:    "alice@example.com",
						Role:          RoleOwner,
					},
				},
			},
			expected:    true,
			description: "User without specific grant should get reader access via everyone",
		},
		{
			name:         "specific group role combines with everyone (highest wins)",
			principal:    "carol@example.com",
			principalIdP: "google",
			groups:       []string{"editors"},
			requiredRole: RoleWriter,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleReader,
					},
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "editors",
						Role:          RoleWriter,
					},
				},
			},
			expected:    true,
			description: "User in editors group should get writer role (higher than everyone reader)",
		},
		{
			name:         "everyone reader cannot access writer-required resource",
			principal:    "frank@example.com",
			principalIdP: "tmi",
			groups:       []string{},
			requiredRole: RoleWriter,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleReader,
					},
				},
			},
			expected:    false,
			description: "Everyone with reader role should not grant writer access",
		},
		{
			name:         "everyone works across different IdPs",
			principal:    "grace@example.com",
			principalIdP: "okta",
			groups:       []string{},
			requiredRole: RoleReader,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleReader,
					},
				},
			},
			expected:    true,
			description: "Everyone should work for users from any IdP (okta in this case)",
		},
		{
			name:         "owner field still takes precedence over everyone",
			principal:    "owner@example.com",
			principalIdP: "tmi",
			groups:       []string{},
			requiredRole: RoleOwner,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleReader,
					},
				},
			},
			expected:    true,
			description: "Owner field should grant owner permissions regardless of everyone",
		},
		{
			name:         "multiple everyone entries - highest role wins",
			principal:    "harry@example.com",
			principalIdP: "tmi",
			groups:       []string{},
			requiredRole: RoleWriter,
			authData: AuthorizationData{
				Type:  AuthTypeTMI10,
				Owner: ownerUser,
				Authorization: []Authorization{
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleReader,
					},
					{
						PrincipalType: AuthorizationPrincipalTypeGroup,
						Provider:      BuiltInProvider,
						ProviderId:    "everyone",
						Role:          RoleWriter,
					},
				},
			},
			expected:    true,
			description: "Multiple everyone entries should result in highest role (writer)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := ResolvedUser{
				Provider:   tt.principalIdP,
				ProviderID: tt.principal,
				Email:      tt.principal,
			}
			result := AccessCheckWithGroups(user, tt.groups, tt.requiredRole, tt.authData)
			assert.Equal(t, tt.expected, result, tt.description)
		})
	}
}

// TestEveryonePseudoGroupMixedScenarios tests complex mixed authorization scenarios
func TestEveryonePseudoGroupMixedScenarios(t *testing.T) {
	// Helper User object
	adminUser := User{
		PrincipalType: UserPrincipalTypeUser,
		Provider:      "tmi",
		ProviderId:    "admin@example.com",
		DisplayName:   "Admin",
		Email:         openapi_types.Email("admin@example.com"),
	}

	t.Run("complex authorization with everyone, groups, and users", func(t *testing.T) {
		authData := AuthorizationData{
			Type:  AuthTypeTMI10,
			Owner: adminUser,
			Authorization: []Authorization{
				{
					PrincipalType: AuthorizationPrincipalTypeGroup,
					Provider:      BuiltInProvider,
					ProviderId:    "everyone",
					Role:          RoleReader,
				},
				{
					PrincipalType: AuthorizationPrincipalTypeGroup,
					Provider:      BuiltInProvider,
					ProviderId:    "editors",
					Role:          RoleWriter,
				},
				{
					PrincipalType: AuthorizationPrincipalTypeUser,
					Provider:      "tmi",
					ProviderId:    "power-user@example.com",
					Role:          RoleOwner,
				},
			},
		}

		// Test 1: Random user gets reader via everyone
		randomUser := ResolvedUser{Provider: "tmi", ProviderID: "random@example.com", Email: "random@example.com"}
		assert.True(t, AccessCheckWithGroups(randomUser, []string{}, RoleReader, authData))
		assert.False(t, AccessCheckWithGroups(randomUser, []string{}, RoleWriter, authData))

		// Test 2: Editor from google gets writer (higher than everyone reader)
		editorGoogle := ResolvedUser{Provider: "google", ProviderID: "editor@example.com", Email: "editor@example.com"}
		assert.True(t, AccessCheckWithGroups(editorGoogle, []string{"editors"}, RoleReader, authData))
		assert.True(t, AccessCheckWithGroups(editorGoogle, []string{"editors"}, RoleWriter, authData))
		assert.False(t, AccessCheckWithGroups(editorGoogle, []string{"editors"}, RoleOwner, authData))

		// Test 3: Editor from different IdP gets writer (because editors group has Provider: BuiltInProvider)
		editorOkta := ResolvedUser{Provider: "okta", ProviderID: "editor@example.com", Email: "editor@example.com"}
		assert.True(t, AccessCheckWithGroups(editorOkta, []string{"editors"}, RoleReader, authData))
		assert.True(t, AccessCheckWithGroups(editorOkta, []string{"editors"}, RoleWriter, authData))

		// Test 4: Power user gets owner
		powerUser := ResolvedUser{Provider: "tmi", ProviderID: "power-user@example.com", Email: "power-user@example.com"}
		assert.True(t, AccessCheckWithGroups(powerUser, []string{}, RoleOwner, authData))

		// Test 5: Admin (owner) gets owner permissions
		adminUser := ResolvedUser{Provider: "tmi", ProviderID: "admin@example.com", Email: "admin@example.com"}
		assert.True(t, AccessCheckWithGroups(adminUser, []string{}, RoleOwner, authData))
	})
}
