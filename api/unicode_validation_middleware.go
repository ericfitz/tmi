package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ericfitz/tmi/internal/errcode"
	"github.com/ericfitz/tmi/internal/slogging"
	"github.com/ericfitz/tmi/internal/unicodecheck"
	"github.com/gin-gonic/gin"
	"golang.org/x/text/unicode/norm"
)

// UnicodeNormalizationMiddleware normalizes Unicode in request bodies and rejects problematic characters
func UnicodeNormalizationMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		logger := slogging.Get().WithContext(c)

		// Only process JSON requests with a body
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodDelete || c.Request.Method == http.MethodHead {
			c.Next()
			return
		}

		contentType := c.GetHeader("Content-Type")
		if !strings.Contains(contentType, "application/json") {
			c.Next()
			return
		}

		// Read the request body
		bodyBytes, err := io.ReadAll(c.Request.Body)
		if err != nil {
			logger.Error("Failed to read request body: %v", err)
			c.Next()
			return
		}

		// Close the original body
		_ = c.Request.Body.Close()

		// Normalize Unicode to NFC form first, so decomposed legitimate text
		// (e.g., e + combining acute) is composed before validation.
		// NFC does not strip zero-width chars, BiDi overrides, or control chars.
		normalizedStr, ok := normalizeAndCheckUnicode(string(bodyBytes))
		if !ok {
			logger.Warn("Request contains problematic Unicode characters")
			c.JSON(http.StatusBadRequest, Error{
				Error:            ErrorError(unicodeErrorCode(c)),
				ErrorDescription: "Request contains unsupported Unicode characters (zero-width, bidirectional overrides, excessive combining marks, or control characters)",
			})
			c.Abort()
			return
		}

		c.Request.Body = io.NopCloser(bytes.NewBufferString(normalizedStr))
		c.Request.ContentLength = int64(len(normalizedStr))

		c.Next()
	}
}

// normalizeAndCheckUnicode NFC-normalizes each JSON string literal in text and
// reports whether text is free of the characters the service refuses, written
// literally or as JSON escapes. Normalizing decoded string values rather than
// raw JSON text prevents combining marks after escapes such as \n, \r, \t, or
// \uXXXX from composing with the escape letter and breaking JSON syntax.
func normalizeAndCheckUnicode(text string) (string, bool) {
	return scanAndNormalizeJSONStrings(text, true)
}

// normalizeJSONStrings applies Unicode NFC normalization to each valid JSON
// string literal in text without altering JSON syntax, escape sequences,
// duplicate keys, numeric formatting, or invalid UTF-8/syntax tokens.
func normalizeJSONStrings(text string) string {
	normalized, _ := scanAndNormalizeJSONStrings(text, false)
	return normalized
}

func scanAndNormalizeJSONStrings(text string, checkUnicode bool) (string, bool) {
	var out strings.Builder
	var wrote bool
	pos := 0
	n := len(text)

	writePending := func(upTo int) {
		if !wrote {
			out.Grow(n)
			out.WriteString(text[:upTo])
			wrote = true
		}
	}

	appendSpan := func(span string) bool {
		if checkUnicode && hasProblematicUnicode(span) {
			return false
		}
		if wrote {
			out.WriteString(span)
		}
		return true
	}

	for pos < n {
		quoteIdx := strings.IndexByte(text[pos:], '"')
		if quoteIdx < 0 {
			if !appendSpan(text[pos:]) {
				return "", false
			}
			break
		}

		start := pos + quoteIdx
		if start > pos && !appendSpan(text[pos:start]) {
			return "", false
		}

		end := findJSONStringEnd(text, start)
		if end < 0 {
			// Unterminated string literal (malformed JSON): preserve verbatim so
			// ordinary JSON validation reports the syntax error, while still
			// rejecting problematic Unicode in the raw remainder.
			if !appendSpan(text[start:]) {
				return "", false
			}
			break
		}

		rawLit := text[start : end+1]
		replacement, ok := normalizeJSONStringLiteral(rawLit, checkUnicode)
		if !ok {
			return "", false
		}
		if replacement != rawLit {
			writePending(start)
		}
		if wrote {
			out.WriteString(replacement)
		}
		pos = end + 1
	}

	if wrote {
		return out.String(), true
	}
	return text, true
}

// normalizeJSONStringLiteral decodes a single JSON string literal, applies NFC
// normalization to the decoded value, checks problematic Unicode when requested,
// and re-encodes only when NFC changes the decoded string.
func normalizeJSONStringLiteral(rawLit string, checkUnicode bool) (string, bool) {
	if !utf8.ValidString(rawLit) {
		if checkUnicode && hasProblematicUnicode(rawLit) {
			return "", false
		}
		return rawLit, true
	}

	var decoded string
	if err := json.Unmarshal([]byte(rawLit), &decoded); err != nil {
		if checkUnicode && hasProblematicUnicode(rawLit) {
			return "", false
		}
		return rawLit, true
	}

	nfc := norm.NFC.String(decoded)
	if checkUnicode && hasProblematicUnicode(nfc) {
		return "", false
	}
	if nfc == decoded {
		return rawLit, true
	}
	encoded, err := marshalJSONString(nfc)
	if err != nil {
		return rawLit, true
	}
	return encoded, true
}

// findJSONStringEnd returns the index of the closing '"' for a JSON string
// literal starting at start (where text[start] == '"'), or -1 if unterminated.
func findJSONStringEnd(text string, start int) int {
	escaped := false
	for i := start + 1; i < len(text); i++ {
		if escaped {
			escaped = false
			continue
		}
		switch text[i] {
		case '\\':
			escaped = true
		case '"':
			return i
		}
	}
	return -1
}

// marshalJSONString encodes s as a JSON string literal without HTML-escaping
// '<', '>', or '&'.
func marshalJSONString(s string) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// hasProblematicUnicode checks for zero-width characters, bidirectional overrides, and other problematic Unicode.
// Delegates to the consolidated unicodecheck package.
// Zero-width checking is context-aware: joiners and direction marks pass where
// Indic, Arabic, Hebrew and emoji text needs them.
func hasProblematicUnicode(s string) bool {
	return unicodecheck.ContainsDangerousZeroWidthChars(s) ||
		unicodecheck.ContainsBidiOverrides(s) ||
		unicodecheck.ContainsHangulFillers(s) ||
		unicodecheck.ContainsFullwidthStructuralChars(s) ||
		unicodecheck.ContainsControlChars(s) ||
		unicodecheck.HasExcessiveCombiningMarks(s, unicodecheck.RefusedCombiningMarkRun)
}

// hasProblematicUnicodeDeep walks a decoded JSON value and reports whether any
// object key or string value contains problematic Unicode. Keys matter as much
// as values: a zero-width character inside a field name makes the field
// unrecognized, so it is silently dropped and the request still succeeds.
func hasProblematicUnicodeDeep(v any) bool {
	switch t := v.(type) {
	case string:
		return hasProblematicUnicode(t)
	case map[string]any:
		for key, val := range t {
			if hasProblematicUnicode(key) || hasProblematicUnicodeDeep(val) {
				return true
			}
		}
	case []any:
		for _, val := range t {
			if hasProblematicUnicodeDeep(val) {
				return true
			}
		}
	}
	return false
}

// ContentTypeValidationMiddleware validates Content-Type header and rejects unsupported types
func ContentTypeValidationMiddleware() gin.HandlerFunc {
	// Global fallback for endpoints not found in the OpenAPI spec.
	globalSupportedContentTypes := map[string]bool{
		"application/json":            true,
		"application/json-patch+json": true,
	}

	return func(c *gin.Context) {
		logger := slogging.Get().WithContext(c)

		// Only check POST, PUT, PATCH, DELETE requests with a body
		if c.Request.Method != http.MethodPost &&
			c.Request.Method != http.MethodPut &&
			c.Request.Method != http.MethodPatch &&
			c.Request.Method != http.MethodDelete {
			c.Next()
			return
		}

		contentType := c.GetHeader("Content-Type")
		if contentType == "" {
			// Allow empty Content-Type for requests without a body
			if c.Request.ContentLength == 0 {
				c.Next()
				return
			}

			logger.Warn("Missing Content-Type header for request with body")
			c.JSON(http.StatusBadRequest, Error{
				Error:            ErrorError(unicodeErrorCode(c)),
				ErrorDescription: "Content-Type header is required for requests with a body",
			})
			c.Abort()
			return
		}

		// Extract base content type (without parameters like charset, boundary)
		baseContentType := strings.Split(contentType, ";")[0]
		baseContentType = strings.TrimSpace(baseContentType)

		// Use per-endpoint accepted content types from the OpenAPI spec when available.
		// This ensures endpoints that only accept application/json reject
		// application/x-www-form-urlencoded and multipart/form-data.
		accepted := getAcceptedContentTypes(c.Request.URL.Path, c.Request.Method)
		if accepted == nil {
			// Path/method not in spec. If the path exists but this method isn't
			// defined, skip content-type validation and let the OpenAPI validator
			// return a proper 405 Method Not Allowed.
			if findPathItem(c.Request.URL.Path) != nil {
				c.Next()
				return
			}
			// Path not in spec at all — fall back to global whitelist
			accepted = globalSupportedContentTypes
		}

		if !accepted[baseContentType] {
			logger.Warn("Unsupported Content-Type: %s for %s %s", contentType, c.Request.Method, c.Request.URL.Path)
			c.Header("Accept", "application/json")
			c.JSON(http.StatusUnsupportedMediaType, Error{
				Error:            ErrorError(errcode.UnsupportedMediaType),
				ErrorDescription: "The Content-Type header specifies an unsupported media type",
			})
			c.Abort()
			return
		}

		// JSON bodies are decoded as UTF-8 only (RFC 8259). A declared charset
		// other than utf-8 (e.g. UTF-7, ISO-8859-1) would let the body bypass
		// Unicode validation, so reject it. A JSON media type with an
		// unparseable parameter list is treated the same way (415), matching
		// how an unsupported media type is already handled above.
		if isJSONMediaType(baseContentType) && !jsonCharsetAllowed(contentType) {
			logger.Warn("Unsupported charset in Content-Type: %s for %s %s", contentType, c.Request.Method, c.Request.URL.Path)
			c.Header("Accept", "application/json")
			c.JSON(http.StatusUnsupportedMediaType, Error{
				Error:            ErrorError(errcode.UnsupportedMediaType),
				ErrorDescription: "JSON request bodies must be UTF-8; the Content-Type charset parameter is unsupported or malformed",
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// isJSONMediaType reports whether the media type is JSON or a +json variant.
func isJSONMediaType(mediaType string) bool {
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

// jsonCharsetAllowed reports whether the Content-Type header parses and either
// has no charset parameter or declares utf-8 (case-insensitive).
func jsonCharsetAllowed(contentType string) bool {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	charset, ok := params["charset"]
	return !ok || strings.EqualFold(charset, "utf-8")
}

// DuplicateHeaderValidationMiddleware rejects requests with duplicate critical security headers
// Per RFC 7230 Section 3.2.2, duplicate headers are only allowed if the header is defined
// as a comma-separated list or is a known exception (like Set-Cookie).
// Duplicate security-critical headers can enable various attacks including request smuggling,
// authentication bypass, and cache poisoning.
func DuplicateHeaderValidationMiddleware() gin.HandlerFunc {
	// Headers that MUST NOT appear multiple times per RFC 7230 and security best practices
	criticalHeaders := []string{
		"Authorization",  // Multiple auth tokens could cause confusion about which identity to use
		"Host",           // Ambiguous host routing can lead to cache poisoning
		"Content-Type",   // Ambiguous content type can bypass validation
		"Content-Length", // Multiple Content-Length headers enable HTTP request smuggling (Go already rejects these)
	}

	return func(c *gin.Context) {
		logger := slogging.Get().WithContext(c)

		for _, header := range criticalHeaders {
			values := c.Request.Header.Values(header)
			if len(values) > 1 {
				logger.Warn("Rejected request with duplicate %s header: %d instances found", header, len(values))
				HandleRequestError(c, WithDetailCode(InvalidInputError(fmt.Sprintf("Multiple %s headers not allowed", header)), errcode.DetailDuplicateHeader))
				return
			}
		}

		c.Next()
	}
}

// AcceptLanguageMiddleware handles Accept-Language headers gracefully
func AcceptLanguageMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		acceptLanguage := c.GetHeader("Accept-Language")

		// Set default language if not specified
		if acceptLanguage == "" {
			c.Set("language", "en")
		} else {
			// Parse and use first language preference
			langs := strings.Split(acceptLanguage, ",")
			if len(langs) > 0 {
				// Extract language code (before quality value)
				lang := strings.Split(langs[0], ";")[0]
				lang = strings.TrimSpace(lang)
				c.Set("language", lang)
			} else {
				c.Set("language", "en")
			}
		}

		// Never fail requests due to language preferences
		c.Next()
	}
}

// BoundaryValueValidationMiddleware enhances validation of boundary values in JSON
func BoundaryValueValidationMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		logger := slogging.Get().WithContext(c)

		// Only process JSON requests with a body
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodDelete || c.Request.Method == http.MethodHead {
			c.Next()
			return
		}

		contentType := c.GetHeader("Content-Type")
		if !strings.Contains(contentType, "application/json") {
			c.Next()
			return
		}

		// Read the request body
		bodyBytes, err := io.ReadAll(c.Request.Body)
		if err != nil {
			logger.Error("Failed to read request body: %v", err)
			c.Next()
			return
		}

		// Close the original body
		_ = c.Request.Body.Close()

		// Parse JSON to check for null values and empty strings in required fields
		var data map[string]any
		if err := json.Unmarshal(bodyBytes, &data); err != nil {
			// Not valid JSON, let OpenAPI validation handle it
			c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
			c.Next()
			return
		}

		// Check for explicit null values in string fields
		for key, value := range data {
			if value == nil {
				// Null values will be handled by OpenAPI validation
				continue
			}

			// Check for empty strings in fields that likely shouldn't be empty
			if str, ok := value.(string); ok {
				if str == "" && isLikelyRequiredField(key) {
					logger.Warn("Empty string in likely required field: %s", key)
					// Let it pass - OpenAPI validation will handle required field validation
				}
			}
		}

		// Reset the request body
		c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))

		c.Next()
	}
}

// isLikelyRequiredField checks if a field name suggests it's required
func isLikelyRequiredField(fieldName string) bool {
	requiredFieldNames := []string{"name", "title", "id", "type", "email"}
	return slices.Contains(requiredFieldNames, fieldName)
}

// StrictJSONValidationMiddleware validates JSON syntax strictly, rejecting:
// - Trailing garbage after valid JSON (e.g., `{"name":"test"}bla`)
// - Duplicate keys in objects (RFC 8259 recommends unique keys)
// This ensures all handlers receive well-formed JSON regardless of which
// binding method they use (ShouldBindJSON vs ParseRequestBody).
func StrictJSONValidationMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		logger := slogging.Get().WithContext(c)

		// Only process JSON requests with a body
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodDelete || c.Request.Method == http.MethodHead {
			c.Next()
			return
		}

		contentType := c.GetHeader("Content-Type")
		if !strings.Contains(contentType, "application/json") {
			c.Next()
			return
		}

		// Read the request body
		bodyBytes, err := io.ReadAll(c.Request.Body)
		if err != nil {
			logger.Error("Failed to read request body: %v", err)
			c.Next()
			return
		}

		// Close the original body
		_ = c.Request.Body.Close()

		// Skip validation for empty bodies (will be handled by handlers)
		if len(bodyBytes) == 0 {
			c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
			c.Next()
			return
		}

		// Use json.Decoder with DisallowUnknownFields equivalent for strict parsing
		// and check for trailing garbage by ensuring we're at EOF after decoding
		decoder := json.NewDecoder(bytes.NewReader(bodyBytes))

		// Decode to validate the JSON is well-formed
		var temp any
		if err := decoder.Decode(&temp); err != nil {
			logger.Warn("Invalid JSON syntax: %v", err)
			c.JSON(http.StatusBadRequest, Error{
				Error:            ErrorError(errcode.InvalidInput),
				ErrorDescription: "Request body contains invalid JSON syntax",
			})
			c.Abort()
			return
		}

		// Check for trailing garbage after the JSON value
		// If we can read another token, there's extra content
		if decoder.More() {
			logger.Warn("JSON contains trailing garbage after valid value")
			c.JSON(http.StatusBadRequest, Error{
				Error:            ErrorError(errcode.InvalidInput),
				ErrorDescription: "Request body contains invalid JSON: unexpected content after JSON value",
			})
			c.Abort()
			return
		}

		// Also check if there's any non-whitespace content remaining
		remaining, _ := io.ReadAll(decoder.Buffered())
		if len(bytes.TrimSpace(remaining)) > 0 {
			logger.Warn("JSON contains trailing content: %q", remaining)
			c.JSON(http.StatusBadRequest, Error{
				Error:            ErrorError(errcode.InvalidInput),
				ErrorDescription: "Request body contains invalid JSON: unexpected content after JSON value",
			})
			c.Abort()
			return
		}

		// Check for duplicate keys in the JSON object
		if err := validateNoDuplicateKeys(bodyBytes); err != nil {
			logger.Warn("JSON contains duplicate keys: %v", err)
			c.JSON(http.StatusBadRequest, Error{
				Error:            ErrorError(errcode.InvalidInput),
				ErrorDescription: err.Error(),
			})
			c.Abort()
			return
		}

		// Reset the request body for handlers
		c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))

		c.Next()
	}
}

// validateNoDuplicateKeys checks for duplicate keys in a JSON object
// RFC 8259 recommends unique keys, and duplicate keys can cause unexpected behavior
func validateNoDuplicateKeys(jsonBytes []byte) error {
	dec := json.NewDecoder(bytes.NewReader(jsonBytes))
	return checkDuplicateKeysRecursive(dec, "")
}

// checkDuplicateKeysRecursive recursively checks for duplicate keys in JSON.
// A decoder error is returned: after one, More can stay true forever.
func checkDuplicateKeysRecursive(dec *json.Decoder, path string) error {
	// Read opening token
	t, err := dec.Token()
	if err != nil {
		return err
	}

	switch t {
	case json.Delim('{'):
		// Object - check for duplicate keys
		keys := make(map[string]bool)
		for dec.More() {
			// Read key
			keyToken, err := dec.Token()
			if err != nil {
				return err
			}

			key, ok := keyToken.(string)
			if !ok {
				continue
			}

			if keys[key] {
				return fmt.Errorf("duplicate key '%s' in JSON object", key)
			}
			keys[key] = true

			// Recursively check the value
			keyPath := key
			if path != "" {
				keyPath = path + "." + key
			}
			if err := checkDuplicateKeysRecursive(dec, keyPath); err != nil {
				return err
			}
		}
		// Read closing brace
		_, err = dec.Token()

	case json.Delim('['):
		// Array - check each element
		for dec.More() {
			if err := checkDuplicateKeysRecursive(dec, path); err != nil {
				return err
			}
		}
		// Read closing bracket
		_, err = dec.Token()

	default:
		// Primitive value - nothing to check
	}

	return err
}

// unicodeErrorCode selects the error code for a rejected request: RFC 6749
// invalid_request on protocol routes, invalid_input on REST routes.
func unicodeErrorCode(c *gin.Context) errcode.Code {
	if errcode.IsProtocolRoute(c.Request.URL.Path) {
		return errcode.InvalidRequest
	}
	return errcode.InvalidInput
}
