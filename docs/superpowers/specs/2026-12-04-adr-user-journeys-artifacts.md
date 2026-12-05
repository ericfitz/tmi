# ADR: User journeys and journey-based Arazzo artifacts

Status: accepted (human decisions, Eric, 2026-12-04)

## Context

The estack `test-integration:integration-test-plan` workflow produced TMI's first confirmed user-journey set. The `test-api-workflows:arazzo` skill then produced a journey-based Arazzo spec. The repo already had a scripted Arazzo spec, `api-schema/tmi.arazzo.yaml`. The repo also deprecates `docs/`, except for `docs/superpowers/`.

## Decisions

1. The confirmed journeys live at `docs/journeys.md`, the estack default path. This is an explicit exception to the `docs/` deprecation, so that downstream tools find the file without configuration.
2. The journey set is organized around the security review process. Intake survey, first triage (promote, or return for revision), second triage (prioritize, assign a reviewer), and the reviewer's work on the threat model are separate journeys. Automation is a cluster of journeys. Administration has its own journeys. Identity linking is a feature folded into sign-in, not a journey. Webhooks and addons are low priority.
3. Review prioritization is part of the intended process, but the API does not support it yet (#1300). Journey 5 tests reviewer assignment only.
4. The journey-based Arazzo spec is a new file, `api-schema/tmi-journeys.arazzo.yaml`, alongside the scripted `tmi.arazzo.yaml`. The scripted file is unchanged. The two will be compared before either is retired.
5. The Arazzo workflows include documented failure paths. They assert only status codes the OpenAPI spec declares for each operation.
6. Steps keep `Authorization: Bearer` header parameters, so the workflows can execute. vacuum's `arazzo-parameter` rule is suppressed only on those header nodes, via a generated ignore file; no rule is disabled.
7. Doc/code conflicts found during planning are tracked in one grouped issue (#1301), for adjudication by the maintainer.
8. The integration test plan is saved under `docs/superpowers/plans/`.

## Amendment (human decision, Eric, 2026-12-04)

Decision 2 is amended by the adjudication of #1301 C4. Promoting a survey sets the threat model's security reviewer to the promoting triager by default. Second triage can still reassign the reviewer, and will prioritize once #1300 lands. Journey 5 and its Arazzo workflow test reassignment, and assert the default reviewer after promotion.

## Amendment: Arazzo comparison (2026-12-04)

Decision 4 called for comparing the two Arazzo files before either is retired. Eric's rule for the outcome (human decision, 2026-12-04): retire the scripted file only if the journeys file covers everything it is used for; if coverage is partial, record the comparison instead. Coverage is partial, so both files stay for now. Retirement is tracked in #1310.

Comparison, against `api-schema/tmi-openapi.json` (335 operationIds):

| | Workflows | Steps | Distinct operationIds | Stale operationIds |
|---|---|---|---|---|
| Scripted `tmi.arazzo.yaml` (generated Jun 27) | 316 | 462 | 300 | 1 (`migrateSystemSettings`) |
| Journeys `tmi-journeys.arazzo.yaml` | 28 | 171 | 105 | 0 (enforced by `scripts/check-arazzo-journeys.py`) |

- **Scripted:** 300 of its 316 workflows are generated one-operation scaffolds with template success criteria; only 16 are composite. It is missing 36 current operations: the identity-link, content-token, feedback, embeddings and system-audit families. Its `sourceDescriptions` URL (`../../tmi-openapi.json`) does not resolve from `api-schema/`. Nothing in CI, `make verify` or the test code reads it. Its only consumers are its own generator and lint targets (`make generate-arazzo`/`validate-arazzo`, `pnpm arazzo:lint`, `scripts/manage-arazzo.py` and the scripts it calls).
- **Journeys:** real data flow between steps, failure paths that assert only declared status codes, and workflows that can actually execute. It covers 17 operations the scripted file lacks.
- **Gap:** 212 operations appear only in the scripted file. They are mostly the per-resource CRUD and metadata matrix (bulk and by-key metadata, restore, audit trail), discovery endpoints (OIDC, JWKS, SAML, `getApiInfo`, `getClientConfig`), Timmy chat, quotas, ownership transfer, and team and project get/update/delete. 19 spec operations appear in neither file.

Recommendation: retire the scripted file and its generators. Its breadth is single-step scaffolding with no consumer, and it is already drifting from the spec. Before retiring it, either accept the 212-operation gap or add journeys for the operations that matter (#1310).

## Amendment: full coverage, then retirement (human decisions, Eric, 2026-12-05; #1310)

`docs/journeys.md` already assigns 319 of the 335 operations to J1–J17. The Arazzo gap exists because each journey's workflow takes one representative path through its operations. The decisions:

1. **Critical journeys stay critical.** The J1–J17 journey set is unchanged. Operations already assigned to a journey are covered by more Arazzo sub-flow workflows under that journey in `api-schema/tmi-journeys.arazzo.yaml`, as J6 already does.
2. **Additional journeys.** The 16 operations no journey owns (Timmy chat, content and usability feedback, user preferences) become journeys A1–A3 in `docs/additional-journeys.md` (same format and JSON contract as `docs/journeys.md`), with workflows in `api-schema/tmi-additional-journeys.arazzo.yaml`. Like `docs/journeys.md`, this file is an explicit exception to the `docs/` deprecation.
3. **No scaffolds.** Every workflow except a `*-failure-paths` workflow has at least three steps and feeds an earlier step's output into a later step. Single-operation journeys are not journeys.
4. **Exempt list.** Seven operations whose success path needs a browser redirect or a live third-party service are exempt from coverage, with reasons, in `api-schema/arazzo-coverage-exempt.yaml`: `handleOAuthCallback`, `contentOAuthCallback`, `initiateSAMLLogin`, `processSAMLResponse`, `processSAMLLogout`, `processSAMLLogoutPost`, `grantMicrosoftFilePermission`.
5. **Coverage lint.** `scripts/check-arazzo-journeys.py` fails unless the two Arazzo files plus the exempt list cover every spec operation, and on stale or unexplained exempt entries. It runs through `scripts/lint-arazzo-journeys.sh` in `make lint` and in CI, so every new endpoint needs a journey step.
6. **Retirement.** The scripted `tmi.arazzo.{yaml,json}` and `api-schema/arazzo/scaffolds` are deleted. The generator scripts are kept for historical interest in `scripts/archive/arazzo/` (unmaintained, no Make or npm targets). This replaces #1310's "delete the scripts" criterion.

### Amendment: success-path coverage (human decision, Eric, 2026-12-05; #1310 final review)

An operation counts as covered only if at least one step calls it and asserts a success (2xx or 3xx) status. A step that only asserts a 4xx no longer counts. `confirmIdentityLink` and `getPendingIdentityLink` are added to the exempt list, because their success path needs a real second identity-provider login that a workflow can't drive. The exempt list now has nine operations, and this supersedes the count of seven in decision 4 above.
