# ADR: One error body shape, written through a typed struct

Status: accepted (human decisions, Eric, 2026-12-04; recorded on #1302)

## Context

Specific error codes were reported two ways: most handlers put a domain code in `details.code`, while the identity-link confirm 409 sent a top-level `error_code`. About 130 `auth/` and `api/` error bodies were ad-hoc `gin.H` maps, and a few did not match the spec's `Error` schema at all.

## Decisions

1. The error body is the spec's `Error` schema (and `OAuthError` on protocol routes, which has the same keys): `error` is a code from `internal/errcode`, `error_description` is required, `error_uri` is optional, and `details` holds `code`, `context` and `suggestion`. A domain-specific code goes only in `details.code`. There is no top-level `error_code`.
2. Every error body is written through a typed struct (`errcode.Body`, or the generated `Error` in `api/`), so the shape is checked at compile time. `scripts/check-error-codes` (part of `make lint`) fails on ad-hoc `gin.H` error bodies. Hardening the rule is tracked in #1311.
3. The wiki pages (`API-Error-Codes.md`, `Identity-Linking.md`) are updated together with the change.
