package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ericfitz/tmi/api/validation"
	"github.com/ericfitz/tmi/internal/dberrors"
	"github.com/ericfitz/tmi/internal/errcode"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePatchRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name        string
		body        string
		expected    []PatchOperation
		expectError bool
		errorCode   string
	}{
		{
			name: "valid patch operations",
			body: `[
				{"op": "replace", "path": "/name", "value": "new name"},
				{"op": "add", "path": "/description", "value": "new description"}
			]`,
			expected: []PatchOperation{
				{Op: "replace", Path: "/name", Value: "new name"},
				{Op: "add", Path: "/description", Value: "new description"},
			},
			expectError: false,
		},
		{
			name:        "empty body",
			body:        "",
			expectError: true,
			errorCode:   "invalid_input",
		},
		{
			name:        "invalid JSON",
			body:        `{"invalid": json}`,
			expectError: true,
			errorCode:   "invalid_input",
		},
		{
			name:        "not an array",
			body:        `{"op": "replace", "path": "/name", "value": "test"}`,
			expectError: true,
			errorCode:   "invalid_input",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create test context
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("PATCH", "/test", strings.NewReader(tt.body))
			c.Request.Header.Set("Content-Type", "application/json")

			// Test the function
			operations, err := ParsePatchRequest(c)

			if tt.expectError {
				require.Error(t, err)
				var reqErr *RequestError
				require.True(t, errors.As(err, &reqErr), "Expected RequestError")
				assert.Equal(t, tt.errorCode, string(reqErr.Code))
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expected, operations)
			}
		})
	}
}

func TestParseRequestBody(t *testing.T) {
	gin.SetMode(gin.TestMode)

	type TestStruct struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Count       int    `json:"count"`
	}

	tests := []struct {
		name        string
		body        string
		expected    TestStruct
		expectError bool
		errorCode   string
	}{
		{
			name: "valid JSON",
			body: `{"name": "test", "description": "test desc", "count": 42}`,
			expected: TestStruct{
				Name:        "test",
				Description: "test desc",
				Count:       42,
			},
			expectError: false,
		},
		{
			name:        "empty body",
			body:        "",
			expectError: true,
			errorCode:   "invalid_input",
		},
		{
			name:        "invalid JSON",
			body:        `{"name": invalid}`,
			expectError: true,
			errorCode:   "invalid_input",
		},
		{
			name: "partial JSON",
			body: `{"name": "test"}`,
			expected: TestStruct{
				Name:        "test",
				Description: "",
				Count:       0,
			},
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create test context
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/test", strings.NewReader(tt.body))
			c.Request.Header.Set("Content-Type", "application/json")

			// Test the function
			result, err := ParseRequestBody[TestStruct](c)

			if tt.expectError {
				require.Error(t, err)
				var reqErr *RequestError
				require.True(t, errors.As(err, &reqErr), "Expected RequestError")
				assert.Equal(t, tt.errorCode, string(reqErr.Code))
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expected, result)
			}
		})
	}
}

func TestGetAuthenticatedUser(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name         string
		userName     any
		userRole     any
		expectedUser string
		expectedRole Role
		expectError  bool
		errorCode    string
	}{
		{
			name:         "valid user with role",
			userName:     "testuser",
			userRole:     RoleOwner,
			expectedUser: "testuser",
			expectedRole: RoleOwner,
			expectError:  false,
		},
		{
			name:         "valid user without role",
			userName:     "testuser",
			userRole:     nil, // Not set in context
			expectedUser: "testuser",
			expectedRole: "",
			expectError:  false,
		},
		{
			name:         "no username",
			userName:     nil,
			userRole:     RoleOwner,
			expectedUser: "",
			expectedRole: "",
			expectError:  true,
			errorCode:    "unauthorized",
		},
		{
			name:         "empty username",
			userName:     "",
			userRole:     RoleOwner,
			expectedUser: "",
			expectedRole: "",
			expectError:  true,
			errorCode:    "unauthorized",
		},
		{
			name:         "invalid username type",
			userName:     123,
			userRole:     RoleOwner,
			expectedUser: "",
			expectedRole: "",
			expectError:  true,
			errorCode:    "unauthorized",
		},
		{
			name:         "invalid role type",
			userName:     "testuser",
			userRole:     "invalid-role-type",
			expectedUser: "testuser",
			expectedRole: "",
			expectError:  true,
			errorCode:    "server_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create test context
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)

			// Set context values
			if tt.userName != nil {
				c.Set("userEmail", tt.userName)
				// Only set userID if userName is a string (for valid test cases)
				if userNameStr, ok := tt.userName.(string); ok {
					c.Set("userID", userNameStr+"-provider-id") // Provider ID for testing
				} else {
					// For invalid type tests, set an invalid userID too
					c.Set("userID", tt.userName)
				}
			}
			if tt.userRole != nil {
				c.Set("userRole", tt.userRole)
			}

			// Test GetAuthenticatedUser
			user, err := GetAuthenticatedUser(c)

			if tt.expectError {
				// For role-type errors, GetAuthenticatedUser succeeds but GetResourceRole fails
				if tt.errorCode == "server_error" {
					require.NoError(t, err)
					assert.Equal(t, tt.expectedUser, user.Email)
					// Test that GetResourceRole returns the expected error
					_, roleErr := GetResourceRole(c)
					require.Error(t, roleErr)
					var reqErr *RequestError
					require.True(t, errors.As(roleErr, &reqErr), "Expected RequestError")
					assert.Equal(t, tt.errorCode, string(reqErr.Code))
				} else {
					require.Error(t, err)
					var reqErr *RequestError
					require.True(t, errors.As(err, &reqErr), "Expected RequestError")
					assert.Equal(t, tt.errorCode, string(reqErr.Code))
				}
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expectedUser, user.Email)
				// Test GetResourceRole separately
				role, roleErr := GetResourceRole(c)
				require.NoError(t, roleErr)
				assert.Equal(t, tt.expectedRole, role)
			}
		})
	}
}

func TestHandleRequestError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name           string
		err            error
		expectedStatus int
		expectedCode   string
	}{
		{
			name: "RequestError",
			err: &RequestError{
				Status:  http.StatusBadRequest,
				Code:    "invalid_input",
				Message: "Test error message",
			},
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "invalid_input",
		},
		{
			name:           "Generic error",
			err:            assert.AnError,
			expectedStatus: http.StatusInternalServerError,
			expectedCode:   "server_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create test context
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)

			// Test the function
			HandleRequestError(c, tt.err)

			// Check response
			assert.Equal(t, tt.expectedStatus, w.Code)

			var response Error
			err := json.Unmarshal(w.Body.Bytes(), &response)
			require.NoError(t, err)
			assert.Equal(t, tt.expectedCode, string(response.Error))
		})
	}
}

func TestRequestError(t *testing.T) {
	err := &RequestError{
		Status:  http.StatusBadRequest,
		Code:    "test_code",
		Message: "test message",
	}

	assert.Equal(t, "test message", err.Error())
}

// TestParsePatchRequestBodyReuse tests that the request body can be read multiple times
func TestParsePatchRequestBodyReuse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `[{"op": "replace", "path": "/name", "value": "test"}]`

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PATCH", "/test", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	// Parse patch request first
	operations, err := ParsePatchRequest(c)
	require.NoError(t, err)
	assert.Len(t, operations, 1)

	// Try to read body again using gin's ShouldBindJSON
	var operations2 []PatchOperation
	err = c.ShouldBindJSON(&operations2)
	require.NoError(t, err)
	assert.Equal(t, operations, operations2)
}

// TestParseRequestBodyReuse tests that the request body can be read multiple times
func TestParseRequestBodyReuse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	type TestStruct struct {
		Name string `json:"name"`
	}

	body := `{"name": "test"}`

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/test", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	// Parse request body first
	result1, err := ParseRequestBody[TestStruct](c)
	require.NoError(t, err)
	assert.Equal(t, "test", result1.Name)

	// Try to read body again using gin's ShouldBindJSON
	var result2 TestStruct
	err = c.ShouldBindJSON(&result2)
	require.NoError(t, err)
	assert.Equal(t, result1, result2)
}

func TestErrorUtilities(t *testing.T) {
	tests := []struct {
		name           string
		errFunc        func(string) *RequestError
		message        string
		expectedCode   string
		expectedStatus int
	}{
		{
			name:           "InvalidInputError",
			errFunc:        InvalidInputError,
			message:        "Test validation error",
			expectedCode:   "invalid_input",
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:           "InvalidIDError",
			errFunc:        InvalidIDError,
			message:        "Test ID error",
			expectedCode:   "invalid_id",
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:           "NotFoundError",
			errFunc:        NotFoundError,
			message:        "Test not found error",
			expectedCode:   "not_found",
			expectedStatus: http.StatusNotFound,
		},
		{
			name:           "ServerError",
			errFunc:        ServerError,
			message:        "Test server error",
			expectedCode:   "server_error",
			expectedStatus: http.StatusInternalServerError,
		},
		{
			name:           "ForbiddenError",
			errFunc:        ForbiddenError,
			message:        "Test forbidden error",
			expectedCode:   "forbidden",
			expectedStatus: http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.errFunc(tt.message)

			assert.Equal(t, tt.expectedStatus, err.Status)
			assert.Equal(t, tt.expectedCode, string(err.Code))
			assert.Equal(t, tt.message, err.Message)
			assert.Equal(t, tt.message, err.Error())
		})
	}
}

// ===========================================================================
// CATS Fuzzer Test Cases - Testing fixes for security vulnerabilities
// These tests validate that malformed JSON patterns from CATS fuzzers
// return 400 Bad Request instead of causing 500 Internal Server Error panics
// ===========================================================================

// TestParseRequestBody_ZeroWidthChars tests handling of zero-width Unicode characters
// This tests the fix for CATS fuzzer: ZeroWidthCharsInNamesFields, ZeroWidthCharsInValuesFields
func TestParseRequestBody_ZeroWidthChars(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		body string
	}{
		{
			name: "zero-width space in field name",
			body: `{"name\u200B":"test"}`, // U+200B is zero-width space
		},
		{
			name: "zero-width non-joiner in value",
			body: `{"name":"test\u200C"}`, // U+200C is zero-width non-joiner
		},
		{
			name: "zero-width joiner in field name",
			body: `{"na\u200Dme":"test"}`, // U+200D is zero-width joiner
		},
		{
			name: "multiple zero-width characters",
			body: `{"name\u200B\u200C":"test\u200D"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/test", strings.NewReader(tt.body))
			c.Request.Header.Set("Content-Type", "application/json")

			type TestStruct struct {
				Name string `json:"name"`
			}

			// Zero-width characters in field names make the JSON valid but potentially problematic
			// Our fix ensures we handle these gracefully without panicking
			_, err := ParseRequestBody[TestStruct](c)

			// These should either parse successfully (if json.Valid accepts them)
			// or return a proper 400 error (not panic with 500)
			if err != nil {
				var reqErr *RequestError
				require.True(t, errors.As(err, &reqErr), "Error should be RequestError type")
				assert.Equal(t, http.StatusBadRequest, reqErr.Status, "Should return 400, not 500")
			}
		})
	}
}

// TestParseRequestBody_FullwidthBrackets tests handling of fullwidth Unicode brackets
// This tests the fix for CATS fuzzer: FullwidthBracketsFields
func TestParseRequestBody_FullwidthBrackets(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		body string
	}{
		{
			name: "fullwidth left curly bracket",
			body: `｛"name":"test"}`, // U+FF5B fullwidth left curly bracket
		},
		{
			name: "fullwidth right curly bracket",
			body: `{"name":"test"｝`, // U+FF5D fullwidth right curly bracket
		},
		// Note: Fullwidth brackets WITHIN string values are valid JSON
		// They only cause errors when used as JSON structure characters
		{
			name: "mix of normal and fullwidth brackets",
			body: `｛"name":"test"｝`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/test", strings.NewReader(tt.body))
			c.Request.Header.Set("Content-Type", "application/json")

			type TestStruct struct {
				Name string `json:"name"`
			}

			_, err := ParseRequestBody[TestStruct](c)

			// Fullwidth brackets are invalid JSON - should return 400, not panic with 500
			require.Error(t, err, "Fullwidth brackets should be rejected")
			var reqErr *RequestError
			require.True(t, errors.As(err, &reqErr), "Error should be RequestError type")
			assert.Equal(t, http.StatusBadRequest, reqErr.Status, "Should return 400 Bad Request")
			assert.Equal(t, "invalid_input", string(reqErr.Code))
		})
	}
}

// TestParseRequestBody_MalformedJSONPatterns tests handling of various malformed JSON patterns
// This tests the fix for CATS fuzzers: RandomDummyInvalidJsonBody, NewFields
func TestParseRequestBody_MalformedJSONPatterns(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		body string
	}{
		{
			name: "missing closing brace",
			body: `{"name":"test"`,
		},
		{
			name: "missing opening brace",
			body: `"name":"test"}`,
		},
		{
			name: "trailing comma",
			body: `{"name":"test",}`,
		},
		{
			name: "unquoted field name",
			body: `{name:"test"}`,
		},
		{
			name: "single quotes instead of double",
			body: `{'name':'test'}`,
		},
		{
			name: "completely invalid",
			body: `not json at all`,
		},
		{
			name: "null bytes",
			body: "{\"name\":\"test\x00\"}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/test", strings.NewReader(tt.body))
			c.Request.Header.Set("Content-Type", "application/json")

			type TestStruct struct {
				Name string `json:"name"`
			}

			_, err := ParseRequestBody[TestStruct](c)

			// All malformed JSON should return 400, not panic with 500
			require.Error(t, err, "Malformed JSON should be rejected")
			var reqErr *RequestError
			require.True(t, errors.As(err, &reqErr), "Error should be RequestError type")
			assert.Equal(t, http.StatusBadRequest, reqErr.Status, "Should return 400 Bad Request")
			assert.Equal(t, "invalid_input", string(reqErr.Code))
			assert.Contains(t, reqErr.Message, "invalid JSON", "Error message should mention invalid JSON")
		})
	}
}

// TestParseRequestBody_BidirectionalOverride tests handling of bidirectional override characters
// This tests the fix for CATS fuzzer: BidirectionalOverrideFields
func TestParseRequestBody_BidirectionalOverride(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		body string
	}{
		{
			name: "left-to-right override in value",
			body: `{"name":"test\u202Evalue"}`, // U+202E right-to-left override
		},
		{
			name: "right-to-left override in field",
			body: `{"name\u202E":"test"}`,
		},
		{
			name: "left-to-right mark",
			body: `{"name":"test\u200E"}`, // U+200E left-to-right mark
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/test", strings.NewReader(tt.body))
			c.Request.Header.Set("Content-Type", "application/json")

			type TestStruct struct {
				Name string `json:"name"`
			}

			// Bidirectional override characters are valid in JSON strings
			// Our fix ensures we handle them without panicking
			_, err := ParseRequestBody[TestStruct](c)

			// Should either parse successfully or return proper 400 (not panic with 500)
			if err != nil {
				var reqErr *RequestError
				require.True(t, errors.As(err, &reqErr), "Error should be RequestError type")
				assert.Equal(t, http.StatusBadRequest, reqErr.Status, "Should return 400, not 500")
			}
		})
	}
}

// TestParseRequestBody_ZalgoText tests handling of combining diacritical marks (Zalgo text)
// This tests the fix for CATS fuzzer: ZalgoTextInFields
func TestParseRequestBody_ZalgoText(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Zalgo text with multiple combining marks
	zalgoText := "t\u0308\u0308\u0308e\u0308\u0308s\u0308\u0308t\u0308"

	tests := []struct {
		name string
		body string
	}{
		{
			name: "zalgo text in value",
			body: `{"name":"` + zalgoText + `"}`,
		},
		{
			name: "zalgo text in field name",
			body: `{"nam` + zalgoText + `":"test"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/test", strings.NewReader(tt.body))
			c.Request.Header.Set("Content-Type", "application/json")

			type TestStruct struct {
				Name string `json:"name"`
			}

			// Combining marks are valid Unicode in JSON strings
			// Our fix ensures we handle them without panicking
			_, err := ParseRequestBody[TestStruct](c)

			// Should either parse successfully or return proper 400 (not panic with 500)
			if err != nil {
				var reqErr *RequestError
				require.True(t, errors.As(err, &reqErr), "Error should be RequestError type")
				assert.Equal(t, http.StatusBadRequest, reqErr.Status, "Should return 400, not 500")
			}
		})
	}
}

// TestParseRequestBody_HangulFiller tests handling of Hangul Filler characters
// This tests the fix for CATS fuzzer: HangulFillerFields
func TestParseRequestBody_HangulFiller(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		body string
	}{
		{
			name: "Hangul filler in value",
			body: `{"name":"test\u3164"}`, // U+3164 Hangul filler
		},
		{
			name: "Hangul filler in field name",
			body: `{"name\u3164":"test"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/test", strings.NewReader(tt.body))
			c.Request.Header.Set("Content-Type", "application/json")

			type TestStruct struct {
				Name string `json:"name"`
			}

			// Hangul filler is valid Unicode in JSON strings
			// Our fix ensures we handle it without panicking
			_, err := ParseRequestBody[TestStruct](c)

			// Should either parse successfully or return proper 400 (not panic with 500)
			if err != nil {
				var reqErr *RequestError
				require.True(t, errors.As(err, &reqErr), "Error should be RequestError type")
				assert.Equal(t, http.StatusBadRequest, reqErr.Status, "Should return 400, not 500")
			}
		})
	}
}

// TestStoreErrorToRequestError_DuplicateUsesGenericMessage verifies that
// ErrDuplicate produces a 409 ConflictError with a generic "resource already
// exists" message rather than the not-found message. Previously the function
// passed notFoundMsg into the conflict response, which produced misleading
// error text on Oracle ORA-00001 (e.g., "User not found" appearing as the
// body of a 409 Conflict).
func TestStoreErrorToRequestError_DuplicateUsesGenericMessage(t *testing.T) {
	dupErr := fmt.Errorf("simulated duplicate: %w", dberrors.ErrDuplicate)
	reqErr := StoreErrorToRequestError(dupErr, "User not found", "Failed to create user")

	require.NotNil(t, reqErr)
	assert.Equal(t, http.StatusConflict, reqErr.Status, "duplicate should map to 409")
	assert.NotEqual(t, "User not found", reqErr.Message, "conflict message must not reuse the not-found message")
	assert.Equal(t, "resource already exists", reqErr.Message)
}

// TestStoreErrorToRequestError_ConstraintDoesNotLeakDriverText verifies that a
// constraint violation returns a fixed message rather than the raw driver
// string. This branch used to return err.Error(), which on Oracle is ORA-…
// text carrying table, constraint and column names, and on PostgreSQL the
// SQLSTATE detail — the only branch in the function that revealed anything
// about the schema (#602).
func TestStoreErrorToRequestError_ConstraintDoesNotLeakDriverText(t *testing.T) {
	driverText := "ORA-02290: check constraint (TMI.CK_THREATS_SEVERITY) violated"
	conErr := fmt.Errorf("%s: %w", driverText, dberrors.ErrConstraint)

	reqErr := StoreErrorToRequestError(conErr, "Threat not found", "Failed to update threat")

	require.NotNil(t, reqErr)
	assert.Equal(t, http.StatusBadRequest, reqErr.Status, "constraint violation is still a 400")
	assert.Equal(t, "request violates a data constraint", reqErr.Message)
	assert.NotContains(t, reqErr.Message, "ORA-02290")
	assert.NotContains(t, reqErr.Message, "CK_THREATS_SEVERITY")
	assert.NotContains(t, reqErr.Message, "TMI.")
}

// TestStoreErrorToRequestError_NotFoundUsesNotFoundMessage verifies the
// happy path still uses the supplied notFoundMsg for 404 responses.
func TestStoreErrorToRequestError_NotFoundUsesNotFoundMessage(t *testing.T) {
	nfErr := fmt.Errorf("simulated not found: %w", dberrors.ErrNotFound)
	reqErr := StoreErrorToRequestError(nfErr, "User not found", "Failed to get user")

	require.NotNil(t, reqErr)
	assert.Equal(t, http.StatusNotFound, reqErr.Status)
	assert.Equal(t, "User not found", reqErr.Message)
}

// TestStoreErrorToRequestError_HookValidationMapsTo400 verifies a model
// BeforeSave validation failure is a 400, not a 500, and that the mapping
// survives dberrors.Classify as the repositories apply it (#921).
func TestStoreErrorToRequestError_HookValidationMapsTo400(t *testing.T) {
	hookErr := dberrors.Classify(validation.NewValidationError("value", "cannot be empty"))
	reqErr := StoreErrorToRequestError(hookErr, "Metadata not found", "Failed to upsert metadata entries")

	require.NotNil(t, reqErr)
	assert.Equal(t, http.StatusBadRequest, reqErr.Status)
	assert.Equal(t, "value: cannot be empty", reqErr.Message)
}

// TestStoreErrorToRequestError_TransientMapsTo503 verifies a transient DB fault
// is surfaced as 503 (not 500), and that the mapping survives the retry
// helper's "transaction failed after N attempts: %w" wrapper so errors.Is still
// matches (#665). The 503 carries a retry_after hint so HandleRequestError emits
// Retry-After.
func TestStoreErrorToRequestError_TransientMapsTo503(t *testing.T) {
	// Mimic auth/db/retry.go exhausting its attempts and wrapping ErrTransient.
	wrapped := fmt.Errorf("transaction failed after 3 attempts: %w", dberrors.ErrTransient)
	reqErr := StoreErrorToRequestError(wrapped, "Threat not found", "Failed to update threat")

	require.NotNil(t, reqErr)
	assert.Equal(t, http.StatusServiceUnavailable, reqErr.Status, "transient DB fault should map to 503")
	assert.Equal(t, "service_unavailable", string(reqErr.Code))
	assert.NotEqual(t, "Failed to update threat", reqErr.Message, "503 should not reuse the 500 message")
}

// TestStoreErrorToRequestError_UnclassifiedStays500 verifies a genuinely
// unclassified store error still maps to 500, so the transient->503 change did
// not widen the 503 surface.
func TestStoreErrorToRequestError_UnclassifiedStays500(t *testing.T) {
	reqErr := StoreErrorToRequestError(fmt.Errorf("some unexpected failure"), "User not found", "Failed to create user")

	require.NotNil(t, reqErr)
	assert.Equal(t, http.StatusInternalServerError, reqErr.Status)
	assert.Equal(t, "server_error", string(reqErr.Code))
	assert.Equal(t, "Failed to create user", reqErr.Message)
}

// TestWriteErrorToRequestError covers #900: a transient store failure that
// exhausted its retries is the documented 503, anything else stays a 500.
func TestWriteErrorToRequestError(t *testing.T) {
	rejected := InvalidInputError("cell x: schema: bad")
	assert.Same(t, rejected, WriteErrorToRequestError(fmt.Errorf("store: %w", rejected), "Failed to create thing"))

	transient := fmt.Errorf("transaction failed after 3 attempts: %w", dberrors.ErrTransient)
	assert.Equal(t, http.StatusServiceUnavailable, WriteErrorToRequestError(transient, "Failed to create thing").Status)
	assert.Equal(t, http.StatusInternalServerError, WriteErrorToRequestError(errors.New("boom"), "Failed to create thing").Status)
}

// A classified value-too-long / bad-encoding store error is client input: 400
// with a fixed message that does not echo the driver text (CATS run 20261121).
func TestWriteErrorToRequestError_InvalidValue(t *testing.T) {
	raw := &pgconn.PgError{Code: "22001", Message: "value too long for type character varying(256)", ColumnName: "secret_col"}
	err := fmt.Errorf("transaction failed: %w", dberrors.Classify(raw))
	reqErr := WriteErrorToRequestError(err, "Failed to create thing")
	assert.Equal(t, http.StatusBadRequest, reqErr.Status)
	assert.NotContains(t, reqErr.Message, "secret_col")
	assert.NotContains(t, reqErr.Message, "256")

	store := StoreErrorToRequestError(err, "nf", "Failed")
	assert.Equal(t, http.StatusBadRequest, store.Status)
	assert.NotContains(t, store.Message, "secret_col")
}

func TestNewConstructorsUseVocabulary(t *testing.T) {
	cases := []struct {
		err    *RequestError
		status int
		code   errcode.Code
	}{
		{InvalidPatchError("x"), 400, errcode.InvalidPatch},
		{GoneError("x"), 410, errcode.Gone},
		{IfMatchRequiredError("x"), 428, errcode.IfMatchRequired},
		{UnprocessableEntityError("x"), 422, errcode.UnprocessableEntity},
		{RateLimitExceededError("x", 30), 429, errcode.RateLimitExceeded},
		{QuotaExceededError(403, "x"), 403, errcode.QuotaExceeded},
		{MethodNotAllowedError("x"), 405, errcode.MethodNotAllowed},
		{PayloadTooLargeError("x"), 413, errcode.PayloadTooLarge},
		{UnsupportedMediaTypeError("x"), 415, errcode.UnsupportedMediaType},
		{InsufficientUserAuthenticationError("x"), 401, errcode.InsufficientUserAuthentication},
		{WithDetailCode(ForbiddenError("x"), errcode.DetailProtectedGroup), 403, errcode.Forbidden},
	}
	for _, c := range cases {
		assert.Equal(t, c.status, c.err.Status)
		assert.Equal(t, c.code, c.err.Code)
	}
	e := WithDetailCode(ForbiddenError("x"), errcode.DetailProtectedGroup)
	assert.Equal(t, "protected_group", *e.Details.Code)
	assert.Equal(t, 30, RateLimitExceededError("x", 30).Details.Context["retry_after"])
}

func TestValidatePaginationParamsUsesInvalidInput(t *testing.T) {
	neg := -1
	require.NotNil(t, ValidatePaginationParams(&neg, nil))
	assert.Equal(t, errcode.InvalidInput, ValidatePaginationParams(&neg, nil).Code)
	assert.Equal(t, errcode.InvalidInput, ValidatePaginationParams(nil, &neg).Code)
}

func TestValidatePatchOperationPaths(t *testing.T) {
	tests := []struct {
		name    string
		ops     []PatchOperation
		wantErr bool
	}{
		{"normal replace", []PatchOperation{{Op: "replace", Path: "/name", Value: "x"}}, false},
		{"move with pointer from", []PatchOperation{{Op: "move", Path: "/a", From: "/b"}}, false},
		{"root path replace", []PatchOperation{{Op: "replace", Path: "", Value: map[string]any{"owner": "x"}}}, true},
		{"path without leading slash", []PatchOperation{{Op: "replace", Path: "name", Value: "x"}}, true},
		{"second op is root", []PatchOperation{{Op: "replace", Path: "/name", Value: "x"}, {Op: "add", Path: ""}}, true},
		{"move with empty from", []PatchOperation{{Op: "move", Path: "/a", From: ""}}, true},
		{"copy with bad from", []PatchOperation{{Op: "copy", Path: "/a", From: "b"}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reqErr := ValidatePatchOperationPaths(tt.ops)
			if !tt.wantErr {
				assert.Nil(t, reqErr)
				return
			}
			require.NotNil(t, reqErr)
			assert.Equal(t, http.StatusBadRequest, reqErr.Status)
			assert.Equal(t, errcode.InvalidInput, reqErr.Code)
		})
	}
}

func TestParsePatchRequestRejectsRootPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PATCH", "/test", strings.NewReader(`[{"op":"replace","path":"","value":{"owner":"x"}}]`))
	_, err := ParsePatchRequest(c)
	var reqErr *RequestError
	require.ErrorAs(t, err, &reqErr)
	assert.Equal(t, http.StatusBadRequest, reqErr.Status)
	assert.Equal(t, errcode.InvalidInput, reqErr.Code)
}

// A bodiless delete/read has no client input to blame: a constraint or
// invalid-value rejection there is a server bug (for example an incomplete
// cascade) and must stay a visible 500. A transient fault is still 503.
func TestServerSideErrorToRequestError(t *testing.T) {
	fk := fmt.Errorf("transaction failed: %w", dberrors.ErrConstraint)
	invalid := fmt.Errorf("transaction failed: %w", dberrors.ErrInvalidValue)
	transient := fmt.Errorf("transaction failed after 3 attempts: %w", dberrors.ErrTransient)

	assert.Equal(t, http.StatusInternalServerError, ServerSideErrorToRequestError(fk, "Failed to delete thing").Status)
	assert.Equal(t, http.StatusInternalServerError, ServerSideErrorToRequestError(invalid, "Failed to delete thing").Status)
	assert.Equal(t, http.StatusInternalServerError, ServerSideErrorToRequestError(errors.New("boom"), "Failed to delete thing").Status)
	assert.Equal(t, http.StatusServiceUnavailable, ServerSideErrorToRequestError(transient, "Failed to delete thing").Status)
	assert.Equal(t, "Failed to delete thing", ServerSideErrorToRequestError(fk, "Failed to delete thing").Message)

	// Write paths that take client input keep the 400 mapping.
	assert.Equal(t, http.StatusBadRequest, WriteErrorToRequestError(fk, "Failed to create thing").Status)
}
