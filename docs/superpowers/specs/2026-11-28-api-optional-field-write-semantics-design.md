# API write semantics for optional fields (POST, PUT, PATCH, bulk)

Status: approved by Eric, 2026-11-28. Tracking issue: #1267.

## Intent

TMI artifacts are written by humans (tmi-ux) and by machines (tmi-tf, addons, webhooks, automation) interchangeably. When different writers disagree on what an omitted, `null`, or empty field means, data silently disappears. tmi-ux#1076 was the trigger: threat PUT deleted metadata that tmi-tf had written whenever the UI omitted it (fixed in #1264). The store layer currently implements at least three different behaviors, so a client cannot predict the outcome without reading server code.

This document sets one rule for every write endpoint, so that clients can rely on it and an audit can measure each endpoint against it.

## Goals

- One documented, predictable meaning for omitted, `null`, `""`, `[]`, read-only, and unknown fields on every write operation.
- No silent data loss: a typo, or an older client, produces a loud error, not a cleared field.
- Rules that can be enforced in one central place (request parsing / schema), not handler by handler.

## Non-goals

- Changing which fields exist or which are required (that stays in the OpenAPI spec).
- Version negotiation between clients and servers.
- Collaborative WebSocket diagram edits (AsyncAPI); this covers the REST API only.

## Anti-goals

- A rule that needs per-handler exceptions to state. Exceptions are listed here or they don't exist.
- Merge-style PUT: it makes PUT and PATCH near-duplicates and hides client bugs.

## Decisions

Decisions marked **(human decision, Eric 2026-11-28)** were made by Eric during brainstorming. The others were proposed by Claude and approved by Eric as part of the whole standard on the same date.

### All writes (POST, PUT, PATCH, bulk variants)

1. **Server-managed fields are rejected.** `id`, `created_at`, `modified_at`, `alias`, `created_by`, `version`, and any other field the spec marks `readOnly` (or the server owns) in a request body cause a 400 that names the field. The URL id is authoritative. **(human decision, Eric 2026-11-28; option B "Reject", which keeps today's threat behavior)**
2. **Unknown fields are rejected.** A property that is not in the operation's request schema causes a 400 that names the field. Under replacement semantics a misspelled field would otherwise silently clear the real one. **(human decision, Eric 2026-11-28)**
3. **An empty optional string means null.** For an optional string field, `""` is treated exactly as `null` and stored as `null`, so "empty" has one representation. A required string must be non-empty (400 otherwise).
4. **`null` is only valid where the spec says `nullable`.** `null` on a required field, or on an optional field that is not nullable, is a 400.

### PUT and POST (create and full replacement)

5. **PUT is a full replacement.** An omitted optional field gets its spec `default` when one is declared, and otherwise `null`. Booleans take their spec default, which is not necessarily `false`. Arrays with a spec default of `[]` become `[]`. PATCH is the only partial update. Clients are expected to GET, modify, then PUT, with `If-Match` for concurrency. **(human decision, Eric 2026-11-28; option A "Replace")**
6. **An explicit `null` on a nullable field means the same as omitting it.**
7. **POST follows the same field rules as PUT.** An omitted field gets its default; rules 1 to 4 apply.
8. **A child collection that has its own endpoints is kept when omitted.** This covers `metadata` today (`/{entity}/{id}/metadata`) and any future collection with its own sub-resource endpoints. If it is omitted or `null` in a parent PUT, it is unchanged. If it is present, it replaces the whole set, and `[]` clears it. This is the only exception to rule 5. **(human decision, Eric 2026-11-28; option A "Omit keeps")**

### PATCH (JSON Patch, RFC 6902)

9. **Optional fields can always be addressed.** `add` and `replace` both set an optional field even while it is unset. This is deliberately looser than RFC 6902, under which `replace` requires the target to exist.
10. **`remove` on an optional field clears it** to its default (rule 5). `remove` on a required field is a 400.
11. **A path to a server-managed or unknown field is a 400**, consistent with rules 1 and 2.
12. **Collection paths are allowed.** `/metadata` (replace or remove the set) and `/metadata/-` (append) are valid.
13. **After patching, the entity must satisfy the same validation as a PUT body** (required fields, formats, lengths).

### Bulk variants

14. **Each item follows the single-item rules** for its operation (bulk POST as rule 7, bulk PUT as rules 5 to 8, bulk PATCH as rules 9 to 13).
15. **Validation is all-or-nothing.** If any item is invalid, the whole request is a 400 and nothing is written.

### Responses

16. **PUT, PATCH, and POST return the full stored entity**, including preserved child collections (rule 8) and server-applied defaults, as a later GET would return it.

### Open question (record, do not decide here)

- **Bulk items whose id belongs to another parent.** Today such an item is silently skipped and the request returns 200 (an intentional IDOR mitigation in threat BulkUpdate). The standard should probably return a 404 or 400 instead, but that needs its own decision. The audit records the current behavior.

## Approaches considered

For the core PUT rule:

- **Replace (chosen).** Matches RFC 9110 and most of today's stores (map-based `Updates` that write NULL/defaults). If-Match makes GET-modify-PUT safe.
- **Merge.** Forgiving to narrow clients, but it duplicates PATCH, would change most stores in ways clients can see, and cannot express "clear this field" without null-means-clear semantics.
- **Replace, keeping fields the client doesn't know.** Needs version negotiation that the API does not have.

For child collections in PUT: omitted keeps (chosen), pure replace (re-creates tmi-ux#1076), or read-only in PUT (breaks clients that already send metadata, and makes create and update asymmetric).

For read-only fields in the body: reject (chosen), ignore (round-trip friendly but silent), or must-match (overlaps with If-Match and gives confusing 400s after concurrent edits).

## Enforcement (left to the builder)

- `ValidateAndParseRequest` (`api/validation.go`) parses the raw JSON map before decoding into a typed struct. That makes it the natural central point for rules 1 to 4 and for telling omitted apart from `null` (rules 6 and 8).
- The OpenAPI spec should carry the rules: `readOnly` on server-managed fields, `additionalProperties: false` on request schemas, explicit `default` values, and `nullable` only where null is meaningful. Every changed status code must be documented per operation (TMI policy).
- Store update paths must write exactly what the parsed request means. A GORM struct `Updates` without an explicit `Select` silently skips zero values, which violates rule 5.

## Audit

The audit of every write endpoint against rules 1 to 16 is tracked in the issue. Each deviation found is filed as its own issue that references the tracking issue.

### Applied decisions

- **Threat model `project_id` (#1269).** It belongs in `ThreatModelInput`, so POST sets it and PUT replaces it under rule 5: omitted, `null` or `""` unlinks the threat model from its project, and PATCH `/project_id` is unchanged. It is not a rule 8 child collection and not a rule 5 exception. **(human decision, Eric 2026-12-05; option A "Add to input")**
- **Project links need project access (#1269).** Every write that sets a `project_id` (threat model POST/PUT/PATCH; survey response intake POST/PUT/PATCH and triage PATCH) runs one shared check, `ValidateProjectLink`: clearing the link or keeping the stored value needs nothing, and any other value requires membership in the project's team or administrator, the same rule as `/projects/*`. A project that does not exist gets the same 403 as one the caller cannot access. Converting a survey response copies its project link, and uses the project name as a fallback title, only when the converting reviewer passes the same check. **(human decision, Eric 2026-12-06; option A "Shared check, all paths")**
