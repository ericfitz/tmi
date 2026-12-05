package errcode

// Body is the JSON error body written by handlers outside the generated api
// package (auth, middleware, startup code). Its fields mirror the OpenAPI
// Error and OAuthError schemas exactly, so a handler cannot emit a key the
// spec does not document; TestBodyMatchesSpec enforces the correspondence.
// Code handlers use the generated api.Error and api.RespondWithError instead.
//
// A domain-specific reason a client can act on goes in Details.Code, never in
// an extra top-level key. scripts/check-error-codes rejects ad-hoc gin.H error
// bodies so that every error is written through this type.
type Body struct {
	// Error is the machine-readable code: a REST code, or on protocol routes
	// (see IsProtocolRoute) an RFC 6749 or TMI protocol code.
	Error Code `json:"error"`
	// ErrorDescription is the human-readable description. Always emitted.
	ErrorDescription string `json:"error_description"`
	// ErrorURI optionally links to documentation about the error.
	ErrorURI string `json:"error_uri,omitempty"`
	// Details optionally carries a domain reason, context and a suggestion.
	Details *BodyDetails `json:"details,omitempty"`
}

// BodyDetails is the optional details object of an error Body.
type BodyDetails struct {
	// Code is a domain-specific reason (a Detail* constant).
	Code Code `json:"code,omitempty"`
	// Context is contextual information about the error.
	Context map[string]any `json:"context,omitempty"`
	// Suggestion is a human-readable suggestion for resolving the error.
	Suggestion string `json:"suggestion,omitempty"`
}

// DetailsWithCode returns details that carry only a domain reason code.
func DetailsWithCode(c Code) *BodyDetails { return &BodyDetails{Code: c} }
