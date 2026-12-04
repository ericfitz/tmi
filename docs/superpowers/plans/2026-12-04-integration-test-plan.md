# TMI integration test plan (Phase 6 synthesis)

Generated 2026-12-04 for ericfitz/tmi, branch feature/user-journeys, from the confirmed journeys in docs/journeys.md (J1 to J17) and the discovery contracts (stack, docs, topology, conventions, critique, state). Discovery and synthesis were read-only: nothing was built, run, or tested, so every statement about behavior is a reading of code and documents, not an observation.

Scope: 59 scenarios, 55 across 17 journeys and 4 cross-cutting (R34, R40). R41 is mapped to J9. R42 was dropped at the gate. Machine-readable form: 2026-12-04-integration-scenarios.json in the same directory.

Gate decisions carried in unchanged: cross-cutting requirements R34 and R40 approved; J5 prioritization is unsupported (no priority field, GitHub issue #1300) and only reviewer reassignment is planned (the promoter is the default reviewer).

## 1. Boundary selection

**Chosen boundary.** The integration boundary is the tmiserver container image, driven over HTTP and WebSocket by the test/integration/workflows module against the isolated test PostgreSQL, TLS Redis, and NATS containers that `make test-integration` stands up, with external identity providers replaced by the built-in tmi provider plus the host OAuth callback stub, webhook and addon receivers replaced by framework.WebhookReceiver, and delegated content providers and the LLM/embedding provider stubbed; scenarios whose stub or state cannot be reached over HTTP drop one level to `Integration`-named in-package tests in api/ against the same real PostgreSQL, and the workflow layer re-runs unchanged against Oracle ADB with `make test-integration-oci`.

**Rationale.** scripts/run-integration-tests.py (--target pg) already builds the server image and starts it as a container bound to an isolated PostgreSQL (tmi-postgresql-test, db tmi_test), a TLS Redis (tmi-redis-test) and a NATS container (tmi-nats-itest), with the OAuth callback stub and webhook receiver on the host; it states that it does not need `make dev-up` and never touches the dev database. tmi-server is the only component topology marks externally reachable, and every confirmed journey enters through its REST or WebSocket surface, so outcomes are observable there. conventions.integration_separation gives two layers (HTTP workflow tests in a separate module; in-package DB tests selected by `-run Integration`), and state reports transaction-rollback as unavailable because the API runs in a separate process, so isolation is by unique users plus delete-via-API. The worker components (controller, extractor, chunk-embed) are rated hard to stand up and no confirmed journey has them as its actor, so they stay outside. Oracle ADB is a production target with its own runner, so the workflow layer is written once and exercised on both databases; the four in-package scenarios are PostgreSQL only as planned.

**Real**
- tmi-server (container image built by the integration runner; REST + WebSocket on one listener)
- PostgreSQL (isolated test container tmi-postgresql-test, db tmi_test; schema from GORM AutoMigrate)
- Redis (isolated TLS test container tmi-redis-test: sessions, refresh tokens, WebSocket tickets, rate limits)
- NATS JetStream (test container tmi-nats-itest; used by the api/ NATS tests and the worker-probe contract test)
- JWT, step-up, authorization and OpenAPI-validation middleware inside tmi-server
- Oracle ADB (only under `make test-integration-oci`, against the live `make dev-up DB=oracle` server)

**Stubbed**
- External OAuth/SAML identity providers -> built-in tmi provider (login_hint) + scripts/oauth-client-callback-stub.py
- Webhook and addon receivers -> framework.WebhookReceiver on the host (advertised as host.docker.internal)
- Delegated content providers (Google Workspace, Microsoft, Confluence) -> in-process stub provider in api/ tests
- LLM / embedding provider (Timmy) -> not configured in the PG test server; stub or env-gated

**Outside the boundary**
- tmi-component-controller, tmi-extractor, tmi-chunk-embed (exercised by test/e2e/platform and internal/worker tests, which this plan does not extend)
- tmi-rotator CronJob
- Kubernetes, cert-manager/PKI, KEDA, Calico, AWS (EKS, Secrets Manager, Route 53, CloudFront)
- tmi-ux client

**Two layers, one boundary.** 55 scenarios run over HTTP or WebSocket from test/integration/workflows. 4 drop to in-package api/ tests (J1-S5, J9-S1, J9-S2, X-S4) because the thing under test needs a stubbed third party the workflow server does not configure, or a forced transaction retry that HTTP cannot produce.

**Runner facts that shape placement** (scripts/run-integration-tests.py, read not run)
- `make test-integration` (PG): phase 1 runs `go test -tags=test ./api/... ./internal/dbschema/... -run Integration`; phase 2 runs `go test -p 1 ./workflows/...` unfiltered in the test/integration module with INTEGRATION_TESTS=true. A skipped workflows phase is reported as a failure.
- The `Integration` name filter gates only phase 1. Every new test name in this plan contains `Integration` anyway, so a test moved between layers is never silently dropped. Three scenarios keep existing workflow tests whose names lack it (J3-S2 TestSurveyResponseWorkflow, J10-S3 TestFirstUserAdminPromotion, J11-S2 TestStepUpRoundTrip); they run because phase 2 is unfiltered.
- Workflow tests carry no build tag; their marker is the INTEGRATION_TESTS=true gate the runner sets, in package workflows of the separate test/integration module. In-package tests carry `//go:build dev || test || integration`.
- `TMI_TEST_WORKFLOW_RUN='<regex>' make test-integration` narrows phase 2 and skips phase 1 (the help text says OCI only, but run_pg reads the variable). There is no per-test filter for phase 1 on PG.
- `make test-integration-oci`: same workflow suite, built with `-tags oracle`, against the live `make dev-up DB=oracle` server; the ADB keeps state between runs. Filters: TMI_TEST_HTTP_RUN, TMI_TEST_ORACLE_RUN, TMI_TEST_WORKFLOW_RUN.
- CI runs unit tests only (`go test -race -short ./...`); nothing in this plan runs in CI today.

**Policy consequences for assertions**
- Zero 500s: every operation in the spec documents 500 and 503, so spec validation can never flag a 500. Each scenario that makes HTTP calls carries an explicit no-500 negative assertion (503 is asserted only in J14-S3, where dependency unavailability is the behavior under test).
- Documented statuses only: the framework client validates response bodies against the spec, but kin-openapi allows undocumented statuses unless IncludeResponseStatus is set, and the validator does not set it; non-JSON responses are skipped. A new helper, framework.AssertDocumentedStatus, is required and is listed in every scenario that makes HTTP calls (assumption N1).
- Oracle: every workflow scenario is expected to run under both targets; the four in-package scenarios are planned for PostgreSQL only (N3). Isolation therefore does not use truncate or a fresh database; it uses unique users and names plus delete-via-API. The one exception is J10-S3, which drains two group memberships and restores them.

## 2. Scenario expansion

One happy path per journey plus the failure scenarios that qualify under the tier rule (dependency unavailable or slow, partial failure, concurrent access, authorization and tenancy, serialization boundary, rollback and retry, configuration mismatch). `Existing` (covered, weak, or missing at this boundary, per scenario) is this synthesis's inference from file and subtest names, because critique.covers[] is empty for every file.

| Journey | Rank / criticality | Scenarios | Tier-qualifying failures |
|---|---|---|---|
| J1 Sign in, keep the session, and link identities | 1 / critical | 6 | Tier-qualifying failures: replay (S2), account boundaries (S3), step-up and service-account denial (S4), second-IdP collision (S5), time-aged session (S6). |
| J2 Administer intake surveys | 2 / high | 2 | One tier-qualifying failure (S2: referential integrity across survey and responses, with Oracle cascade divergence). Admin-only access is covered once, in J10-S2. |
| J3 Requester completes and submits a survey response | 3 / critical | 3 | Tier-qualifying failures: the intake/triage authorization boundary (S2) and role boundaries (S3). |
| J4 First triage: promote a response to security review | 4 / critical | 3 | Tier-qualifying failures: reviewer-group tenancy (S2) and at-most-once creation (S3). Mid-sequence rollback is unobservable at this boundary. |
| J5 Second triage: prioritize the review and reassign the reviewer | 5 / high | 2 | Prioritization is unsupported (no priority field; GitHub issue #1300). No scenario is planned for it; only reviewer reassignment is tested. One tier-qualifying failure (S2: the reviewer authorization rule). |
| J6 Security reviewer reviews, adds, and edits the threat model | 6 / critical | 5 | Tier-qualifying failures: concurrent stale write (S2), role and owner-precedence boundaries (S3), ownership transfer (S4), restore/rollback across the audit snapshot boundary (S5). |
| J7 First triage: return a response for revision | 7 / high | 2 | One tier-qualifying failure (S2: requester/triage boundary). The missing-revision_notes case is validation and is pushed down. |
| J8 Edit a diagram collaboratively in real time | 8 / high | 4 | Tier-qualifying failures: ticket replay, expiry and access (S2), concurrent conflict and resync (S3), reader authorization (S4). The 90 s idle close (R31) is unobservable at acceptable cost. |
| J9 Attach a document from a delegated content provider | 9 / medium | 3 | Tier-qualifying failures: provider refresh failure (S2, dependency unavailable) and unconfigured provider (S3, configuration mismatch). S1 and S2 are placed in-package because the provider is a stubbed third party the workflow server does not configure. |
| J10 Administer users, groups, quotas, and access | 10 / high | 4 | Tier-qualifying failures: admin-surface authorization (S2), first-user promotion against configuration and database state (S3), cross-store revocation on user deletion (S4). |
| J11 Administer system settings, audit logs, and monitoring | 11 / medium | 3 | Tier-qualifying failures: step-up freshness (S2) and configuration precedence for static keys (S3). No requirement in the corpus maps to this journey; scenarios are journey-provenance. |
| J12 Provision automation credentials and obtain a token | 12 / high | 3 | Tier-qualifying failures: privilege stripping on administrator-owned credentials (S2) and direct_write refusal and withholding (S3). |
| J13 Automation reads and writes threat models with direct_write | 13 / high | 4 | Tier-qualifying failures: write denial without direct_write (S2), role limits with it (S3), self-event suppression across credential, event bus and webhook delivery (S4). |
| J14 Automation pushes pre-computed embeddings | 14 / low | 3 | Tier-qualifying failures: group authorization (S2) and dependency unavailable (S3). The happy path (S1) needs a Timmy-configured server and cannot run on the default PG test server. |
| J15 Maintain teams and projects | 15 / low | 3 | Tier-qualifying failures: referential integrity (S2) and tenancy (S3). Low rank; all p2. |
| J16 Register and operate a webhook subscription | 16 / low | 2 | One tier-qualifying failure (S2: receiver failure and retry). URL and deny-list rules are validation and are pushed down. |
| J17 Invoke an addon | 17 / low | 3 | Tier-qualifying failures: object access (S2) and addon service unavailable (S3). object_type and range checks are validation and are pushed down. |
| Cross-cutting (R34, R40) | - | 4 | See section 2b. |

Every journey has at least one tier-qualifying failure scenario; none is happy-path only.

### Pushed down to unit tests (disqualified by the tier rule)

| Requirement | Rule | Why it is not an integration scenario |
|---|---|---|
| R7 | PKCE S256 is mandatory | Rejecting a missing or plain code_challenge is input validation inside the authorization handler. The happy path (J1-S1) exercises S256. |
| R16 | needs_revision requires revision_notes; unknown status values return 400 | Input-validation permutations on one PATCH handler. J7-S1 supplies revision_notes on the positive path. |
| R15 | submit only from draft or needs_revision | The full state-by-state matrix is a pure logic branch; one cross-journey case (re-submit from review_created) is kept in J4-S3 because that state is only reachable through triage. |
| R19 | is_confidential is read-only after creation | Field immutability is validation; kept only as a negative assertion in J3-S1. |
| R26 | duplicate principals in the authorization list return 400 | Input validation on one payload. |
| R27 | attempts to change created_at or modified_at are rejected | Input validation; server-controlled fields are kept as a negative assertion in J6-S1. |
| R36 | severity canonical values; none becomes informational; unknown retired | Canonicalization is pure logic; one round-trip assertion is kept in J6-S1. |
| R37 | threat_model_framework enum on create, PUT and PATCH | Enum validation permutations. |
| R38 | webhook URL requirements and deny list; secret length 16-128 | URL and length validation permutations. The secret-returned-once outcome is kept in J16-S1. |
| R39 | object_type must be in the addon's objects list; status and status_percent ranges | Validation permutations; the positive callback sequence is kept in J17-S1. |
| R18 | the server does not enforce transition order beyond the listed checks | A statement of non-enforcement (modality may). Used as a guard: scenarios assert only the listed checks and never an ordering the server does not promise. |

### Real but unobservable at this boundary

| Item | Statement | Why |
|---|---|---|
| R31 | The server pings every 30 s and closes the WebSocket if no message or pong arrives within 90 s | Observable only by holding an idle connection for 90 s of wall-clock time; the boundary offers no clock control for the server's heartbeat. Left to a unit test with an injected clock. |
| R33 (428 half) | A missing If-Match returns 428 if_match_required | The test server runs with server.require_if_match at its default (false), and the key is classified static, so it cannot be flipped through /admin/settings during a run. See conflict C1. |
| R40 (retry half, over HTTP) | Retried transaction closures are idempotent | A retry cannot be forced or observed through HTTP; only its consequence (exactly-once effects under concurrency) is visible. The forced retry is planned in-package (X-S4). |
| J4 partial failure | create_threat_model writes the threat model, its metadata and the response status | A failure between those writes cannot be induced from outside the process; rollback of the sequence is not observable at this boundary. X-S2 covers the concurrent case only. |

### Scenario index

Action: `keep` means the existing test already is the scenario (assess it, do not rewrite it); `extend` means add the named assertions or the new function beside the existing test without rewriting a test critique rated sound; `add` means new.

| Id | Title | Priority | Cost | Provenance | Requirements | Existing | Action |
|---|---|---|---|---|---|---|---|
| J1-S1 | Sign in with PKCE, refresh, and revoke; the session identifies the user by provider_user_id only | p0 | low | both | R6, R7, R28 | covered | extend |
| J1-S2 | Linking a second identity succeeds once: the pending-link token cannot be replayed and the link is audited | p0 | medium | both | R10, R13 | weak | extend |
| J1-S3 | Identity linking respects account boundaries: another user's pending link, a mismatched confirmer, and an already-bound identity are all refused | p0 | medium | both | R10, R11 | weak | extend |
| J1-S4 | Link and unlink demand a step-up-fresh interactive token: stale sessions get 401, service accounts 403 | p1 | medium | both | R9, R12 | weak | extend |
| J1-S5 | A second-IdP login with the same email and no linked identity is rejected with 409 and creates no account | p1 | high | both | R8 | missing | add |
| J1-S6 | Refreshing after the absolute session lifetime fails even with an unexpired refresh token | p1 | medium | both | R6 | missing | add |
| J2-S1 | An administrator publishes a survey to intake, withdraws it, and archives it | p1 | low | both | R20 | weak | extend |
| J2-S2 | A survey that has responses cannot be deleted, and the responses survive the attempt | p1 | low | both | R20 | covered | extend |
| J3-S1 | A requester drafts, resumes, and submits a survey response; the reviewer group gains access | p0 | low | both | R14, R15, R19 | covered | extend |
| J3-S2 | A requester cannot move their own response past submitted through intake | p0 | low | both | R14 | covered | keep |
| J3-S3 | Survey-response roles hold across users: writer edits and submits, reader only views, a stranger sees nothing, only the owner deletes | p1 | medium | both | R22 | missing | add |
| J4-S1 | First triage promotes a submitted response: a threat model is created for the requester and the response becomes review_created | p0 | medium | both | R17, R21 | missing | add |
| J4-S2 | Triage is closed to everyone outside the matching reviewer group, administrators included | p0 | medium | both | R21 | covered | extend |
| J4-S3 | create_threat_model refuses a response that is not ready and refuses a second call, leaving one threat model | p0 | medium | both | R17, R15 | missing | add |
| J5-S1 | Second triage reassigns the security reviewer: the promoter is the default reviewer, and the new reviewer gains owner access | p0 | medium | both | R33 | missing | add |
| J5-S2 | The assigned security reviewer cannot be dropped from the authorization list, and reassignment re-applies the rule | p1 | medium | journey | - | missing | add |
| J6-S1 | A reviewer builds out a threat model end to end and reads back exactly what was written | p0 | high | both | R23, R27, R36 | weak | extend |
| J6-S2 | A write with a stale version is rejected and loses nothing | p0 | low | both | R33 | missing | add |
| J6-S3 | Roles on a threat model hold: the owner field outranks the authorization list, writers cannot re-share or delete, readers cannot write | p0 | medium | both | R23, R24 | covered | extend |
| J6-S4 | Transferring ownership keeps the previous owner as an owner in the authorization list | p1 | low | both | R25 | weak | extend |
| J6-S5 | A deleted child can be restored and a threat model can be rolled back to an earlier audit entry | p1 | medium | journey | - | weak | extend |
| J7-S1 | A reviewer returns a response for revision; the requester sees why, revises, and resubmits into the queue | p1 | medium | both | R15, R16, R21 | missing | add |
| J7-S2 | During revision the requester may read triage notes but cannot write them or act through triage, and other users see nothing | p1 | medium | both | R21, R14 | missing | add |
| J8-S1 | Two collaborators edit a diagram over WebSocket and the result is persisted | p1 | high | both | R29, R30 | missing | add |
| J8-S2 | A WebSocket ticket works once, expires, and is refused to a user without read access | p1 | medium | both | R29 | missing | add |
| J8-S3 | Conflicting concurrent edits are rejected with a resync, and the collaborators converge | p1 | high | both | R30 | missing | add |
| J8-S4 | A reader can start and join a collaboration session but cannot change the diagram | p1 | medium | both | R32 | missing | add |
| J9-S1 | A user links a delegated content provider and attaches a document that the server can access | p1 | medium | both | R41 | covered | keep |
| J9-S2 | When the provider refuses a token refresh, the content token becomes failed_refresh and re-linking restores access | p1 | medium | both | R41 | missing | add |
| J9-S3 | With no content provider configured, linking is refused cleanly and plain-URL documents still work | p2 | low | both | R41 | weak | extend |
| J10-S1 | An administrator makes a user a security reviewer and takes it away again; triage access follows membership | p1 | medium | both | R21 | weak | extend |
| J10-S2 | Every /admin area rejects non-administrators and rejects service-account tokens even when the credential belongs to an administrator | p0 | medium | both | R1 | covered | extend |
| J10-S3 | First-user promotion grants Administrators only, not Security Reviewers | p1 | medium | both | R35 | covered | keep |
| J10-S4 | Deleting a user ends that user's access everywhere: sessions, client-credential tokens, and group membership | p1 | medium | journey | - | covered | extend |
| J11-S1 | An administrator changes an operational setting; it takes effect, is audited, and reverts when the row is deleted | p1 | medium | journey | - | weak | extend |
| J11-S2 | High-blast-radius admin writes require a fresh step-up; a stale session is refused, then succeeds after step-up | p1 | medium | journey | - | covered | keep |
| J11-S3 | Static and bootstrap settings cannot be overridden through the API | p2 | low | journey | - | missing | add |
| J12-S1 | An automation account is provisioned, its secret is shown once, and it obtains a one-hour non-administrator token | p0 | low | both | R2, R5 | weak | extend |
| J12-S2 | A token minted from an administrator's own credential carries no administrator privilege but keeps other groups | p0 | medium | both | R1, R2 | weak | extend |
| J12-S3 | direct_write is refused for administrator-owned credentials and withheld if the owner later becomes an administrator | p0 | medium | both | R4, R3 | weak | extend |
| J13-S1 | A bot with a direct_write credential writes analysis results into a threat model and the writes are attributed to the credential | p0 | medium | both | R3, R2 | weak | extend |
| J13-S2 | Without direct_write every threat-model write by a service token is refused and nothing changes | p0 | low | both | R3 | covered | extend |
| J13-S3 | direct_write does not widen access: the bot is limited to its owner's role on each threat model and never reaches /admin | p1 | medium | both | R3, R1 | weak | extend |
| J13-S4 | Writes made with an addon-linked credential are not echoed to that addon's own subscription but still reach other subscribers | p1 | high | journey | - | missing | add |
| J14-S1 | An embedding automation fetches the provider configuration, ingests embeddings, and deletes them | p2 | high | journey | - | missing | add |
| J14-S2 | Embedding endpoints are closed to service accounts and users outside embedding-automation | p1 | low | journey | - | missing | add |
| J14-S3 | With Timmy not configured, embedding endpoints answer 503 for an authorized automation, never 500 | p2 | low | journey | - | missing | add |
| J15-S1 | A user organizes a review under a team and project | p2 | low | journey | - | weak | extend |
| J15-S2 | A team that still has a project cannot be deleted | p2 | low | journey | - | weak | extend |
| J15-S3 | Teams and projects are private to their members | p2 | low | journey | - | missing | add |
| J16-S1 | An administrator registers a webhook, the receiver is challenged, and an event is delivered and recorded | p1 | medium | both | R38 | weak | extend |
| J16-S2 | A receiver that fails is retried and the delivery record tells the truth | p1 | high | journey | - | weak | extend |
| J17-S1 | A user invokes an addon on a threat model object and the addon reports progress to completion | p1 | medium | both | R39 | weak | extend |
| J17-S2 | An addon cannot be invoked on a threat model the invoker cannot access | p1 | low | journey | - | weak | extend |
| J17-S3 | When the addon service is unreachable the invocation fails visibly instead of hanging or returning 500 | p2 | medium | journey | - | missing | add |
| X-S1 | Every REST error uses the closed error vocabulary with a status that agrees with its code; protocol routes use OAuthError | p0 | medium | requirement | R34 | weak | extend |
| X-S2 | Concurrent identical promotions of one survey response create exactly one threat model | p0 | medium | requirement | R40, R17 | missing | add |
| X-S3 | Concurrent writes with the same expected version apply exactly once | p1 | medium | requirement | R40, R33 | missing | add |
| X-S4 | A transaction closure that is retried after a serialization conflict applies its effect once (PostgreSQL) | p1 | medium | requirement | R40 | missing | add |

## 2b. Cross-cutting expansion

Only the two requirements approved at the gate are expanded; both have `provenance: requirement` and no journey.

- R34 (closed error vocabulary; status agrees with code): X-S1. The status-to-code table is transcribed from the wiki's API Error Codes page so the test does not use the system's own table to check itself.
- R40 (retried transaction closures idempotent; cross-row invariants protected): X-S2 and X-S3 observe the only consequence visible over HTTP, exactly-once effects under concurrency; X-S4 forces a retry in-package on PostgreSQL, beside the existing Oracle test. R40 has no documented acceptance criteria and a descriptive source (wiki Transaction Isolation), so its assertions are derived from the statement and the domain invariants.

## 3. Precondition design

### Dependency DAG (confirmed `depends_on` edges)

```
J1 ─┬─> J2 ──> J3 ─┬─> J4 ──> J5 ──┐
    │              │    └──────────┴─> J6 ─┬─> J8
    │              └─> J7                  ├─> J9   (also J1)
    ├─> J10                                ├─> J13  (also J12)
    ├─> J11                                └─> J17  (also J16)
    ├─> J12 ─┬─> J13
    │        └─> J14
    ├─> J15
    └─> J16 ──> J17
```

### Edge resolution

| Edge | State needed | Method | Via | Rationale |
|---|---|---|---|---|
| J1 -> every journey | authenticated session | compose | framework.AuthenticateUser with a unique login_hint | J1 is under test; namespacing for free. |
| J1 -> admin journeys (J2, J10, J11, J12, J16) | interactive administrator | inject | framework.AuthenticateAdmin (promoteToAdmin writes membership directly) | Unreachable through the public interface once any administrator exists; the same helper the suite already uses. |
| J10 -> J4, J5, J7 (reviewer membership) | Security Reviewers / Confidential Project Reviewers membership | compose | POST /admin/groups/{id}/members as administrator | J10 is under test. Existing tests inject by SQL (newReviewerClient); kept as fallback (N4). |
| J2 -> J3 | active survey | compose | POST /admin/surveys (active) | Server-generated id; J2 under test. |
| J3 -> J4, J7 | submitted response | compose | POST + PATCH /intake/survey_responses | J3 under test. |
| R17 preconditions_stated -> J4-S1, X-S2 | response ready_for_review | compose | PATCH /triage/survey_responses/{id} | First step of J4. |
| J4 -> J5 | threat model created from a response | compose | POST .../create_threat_model | J4 under test; J5's queue filter is only meaningful on such a model. |
| J4, J5 -> J6 | threat model with assigned reviewer | compose (J6-S1 only); direct POST /threat_models elsewhere | full pipeline once; POST /threat_models for J6-S2..S5 | One scenario pays the depth-5 chain to cover the seam; the others use the documented alternate entry point so composition does not dominate runtime. |
| J6 -> J8, J9, J13, J17 | threat model (and diagram) | compose | POST /threat_models, POST .../diagrams | Shortest valid public path. |
| R29 preconditions_stated -> J8 | collaboration session exists | compose | POST .../collaborate | Part of J8. |
| J12 -> J13, J14 | client credential and service token | compose | POST /me/client_credentials or POST /admin/users/automation; POST /oauth2/token | J12 under test; the secret is only available at creation. |
| R3 preconditions_stated -> J13 | credential created with direct_write | compose | POST /me/client_credentials {direct_write: true} as a non-administrator | Public path. |
| J16 -> J17 | webhook subscription with verified challenge | compose | POST /admin/webhooks/subscriptions + framework.WebhookReceiver | J16 under test. |
| R35 preconditions_stated -> J10-S3 | Administrators group empty; auto-promote enabled | inject | drain memberships in the database; runner sets TMI_AUTH_AUTO_PROMOTE_FIRST_USER=true | Unreachable through the interface on a used database; restored in cleanup. |
| R10 preconditions_stated -> J1-S2, J1-S3 | pending link staged (5-min TTL) | compose | link/start + callback through the stub | Part of J1; the TTL is never waited out. |
| R41 preconditions_stated -> J9-S1, J9-S2 | token-encryption key configured | compose | in-process server config in the api/ test | The workflow server has no content provider configured. |
| time-aged state -> J1-S4, J1-S6, J11-S2, J8-S2 | stale auth_time, aged session, expired ticket | inject | write or expire Redis keys | Produced only by the passage of time; never sleep. |

### Shared precondition library

Scenarios in section 4 name these states by their first column; the full `via` and `assert_established` text is repeated per scenario in scenarios.json.

| State | Method | Via | Established when | Rationale |
|---|---|---|---|---|
| an authenticated interactive user with a unique identity | compose | framework.AuthenticateUser(framework.UniqueUserID()) (PKCE login through the tmi provider and the OAuth callback stub) | tokens are returned and GET /me answers 200 with the expected provider_user_id | Sign-in is journey J1, itself under test; a unique login_hint per test gives namespacing for free. |
| a second authenticated interactive user, unrelated to the first | compose | framework.AuthenticateUser(framework.UniqueUserID()) | GET /me answers 200 and the provider_user_id differs from the first user | Tenancy and role scenarios need an independent principal. |
| an interactive administrator | inject | framework.AuthenticateAdmin() (logs in charlie, then promoteToAdmin writes Administrators membership directly) | GET /admin/users answers 200 for the administrator client | First-user promotion only fires while the Administrators group is empty, which a shared database cannot guarantee, and adding the first administrator through /admin/* needs an administrator; the state is unreachable through the public interface. |
| a per-test administrator (a unique user, not the suite administrator) | compose | as the suite administrator, POST /admin/groups/{Administrators group id}/members for a unique user; removed in t.Cleanup | response is 201 and GET /admin/users answers 200 for the new administrator | The scenario changes or depends on this administrator's group memberships; the suite administrator (charlie) is shared, and a leaked membership would persist on the stateful Oracle database. charlie's memberships are never mutated outside J10-S3. |
| a user who is a member of Security Reviewers | compose | as administrator, POST /admin/groups/{Security Reviewers group id}/members with the user's id | response is 201 and GET /triage/survey_responses answers 200 for the user | Group administration is journey J10, under test; composing it covers the membership-to-triage seam. Fallback if the API refuses built-in groups: newReviewerClient (inject), see N4. |
| a user who is a member of Confidential Project Reviewers | compose | as administrator, POST /admin/groups/00000000-0000-0000-0000-000000000003/members with the user's id | response is 201 | Same reasoning as the Security Reviewers membership. |
| an active survey | compose | as administrator, POST /admin/surveys with framework.NewSurveyFixture().WithStatus("active") | response is 201 with a server-assigned id and GET /intake/surveys lists the survey | Survey administration is journey J2; ids are server-generated. |
| a draft survey response owned by the requester | compose | as requester, POST /intake/survey_responses with framework.NewSurveyResponseFixture(surveyID) | response is 201 and status is draft | Intake is journey J3. |
| a submitted survey response | compose | as requester, PATCH /intake/survey_responses/{id} replacing /status with submitted | response is 200 and GET reports status submitted | Submission is the outcome of journey J3. |
| a survey response in ready_for_review | compose | as reviewer, PATCH /triage/survey_responses/{id} replacing /status with ready_for_review | response is 200 and GET /triage/survey_responses/{id} reports ready_for_review | Stated precondition of R17; produced by journey J4's own first step. |
| a threat model created from a survey response | compose | as reviewer, POST /triage/survey_responses/{id}/create_threat_model | response is 201 and the response reports status review_created with created_threat_model_id | Journey J4 is the confirmed prerequisite of J5 and J6. |
| a threat model owned by the acting user | compose | POST /threat_models with framework.NewThreatModelFixture() | response is 201 with a server-assigned id | Direct creation is the documented alternate entry point of J6; it keeps the chain short where the survey pipeline is not what is under test. |
| a diagram in the threat model | compose | POST /threat_models/{id}/diagrams with framework.NewDiagramFixture() | response is 201 with a server-assigned id | Diagram creation is part of journey J6. |
| the second user holds the writer role on the threat model | compose | as owner, PATCH /threat_models/{id} adding an authorization entry (writer) | response is 200 and the second user's GET /threat_models/{id} answers 200 | Sharing is part of journey J6. |
| the second user holds the reader role on the threat model | compose | as owner, PATCH /threat_models/{id} adding an authorization entry (reader) | response is 200 and the second user's GET /threat_models/{id} answers 200 | Sharing is part of journey J6. |
| a client credential without direct_write, owned by a non-administrator | compose | POST /me/client_credentials, then POST /oauth2/token with grant_type=client_credentials | credential response is 201 with client_secret present; token response is 200 with token_type Bearer | Credential provisioning is journey J12. |
| a client credential created with direct_write=true, owned by a non-administrator | compose | POST /me/client_credentials with direct_write true, then POST /oauth2/token with grant_type=client_credentials | credential response is 201 and reports direct_write true; token response is 200 | Stated precondition of R3; journey J12 is under test. |
| a webhook receiver reachable from the test server | compose | framework.NewWebhookReceiver(...) on the host, advertised as host.docker.internal | receiver.URL() is non-empty | The receiver is a stubbed third party owned by the test. |
| an active webhook subscription pointing at the receiver | compose | as administrator, POST /admin/webhooks/subscriptions with framework.NewWebhookSubscriptionFixture().WithURL(receiver.URL()) | response is 201 and the receiver observes the challenge (WaitForChallenge) | Webhook registration is journey J16. |
| an access token whose auth_time is older than 5 minutes | inject | write a refresh token to Redis with authTimeUnix in the past, then POST /oauth2/refresh (technique of step_up_round_trip_test.go) | refresh answers 200 and the decoded JWT auth_time is more than 5 minutes old | Staleness is produced only by the passage of time; sleeping 5 minutes is not acceptable. |
| a session whose absolute lifetime (7 days) has elapsed | inject | write a refresh token to Redis with sessionCreatedAtUnix more than 7 days in the past | the key exists in Redis with the aged timestamp | The state is produced only by the passage of time and is unreachable through the public interface. |

### Isolation and cleanup

- Strategy: namespacing. Every test logs in its own users with framework.UniqueUserID and names resources with framework.UniqueName; nothing reads state it did not create. This is what state reports as available alongside delete-via-API, and it is the only strategy that also works on the stateful Oracle ADB.
- Cleanup: delete-via-API in t.Cleanup for everything composed; a direct DELETE for each injected row or Redis key (group memberships, aged refresh tokens, expired tickets). Whatever is injected is removed by the same test.
- Transaction rollback is unavailable (the API runs in a separate process). Truncate is available but is not used: its table whitelist is incomplete (state assumption S1) and it would destroy data on the shared Oracle database. The one exception is J10-S3, which must empty the Administrators group; it restores what it drains and relies on the package running with `-p 1`.
- Composed setup is asserted with a fatal helper, so a failed create is reported as a setup failure and not as a failure of the behavior under test. No subtest chains that t.Skip when an earlier subtest left an id unset (critique systemic issue 1).
- The suite administrator (charlie, via framework.AuthenticateAdmin) is the one shared principal. Its group memberships are never changed outside J10-S3; scenarios that change or depend on an administrator's memberships (J4-S2, J12-S2) create a per-test administrator and remove it in cleanup.
- Per-test setup is preferred over hoisting. The deepest chain (J6-S1) is five calls; nothing here justifies shared fixtures yet.

## 4. Assertion design

Conventions applied to every scenario:

- Assert on the response and on state read back through the interface (a second GET, another principal's view, the audit trail, a delivery at the receiver). Never on internals.
- Documented acceptance criteria are used verbatim where observable and are marked `(R.., verbatim)` in the catalog. Where a criterion conflicts with the code or spec, the assertion references the conflict id and does not pick a side.
- Domain invariants become negative assertions, quoted as `(invariant: ...)`.
- Each denial assertion names exactly one status. Accepting 403 or 404 interchangeably is a critique finding; where the status could not be determined read-only it is flagged N11 to be pinned from the spec.
- Anchoring: an assertion tagged `(R.., verbatim)`, `(invariant: ...)` or quoted from a journey narrative has a document behind it. Any other assertion (for example attempt counts in J16-S2, the document's state after a failed refresh in J9-S2, or that a pending link stays confirmable in J1-S3) is design intent derived from the scenario's purpose and must be pinned against real behavior on the first run.
- Vocabulary follows the glossary: owner field, authorization list, reviewer groups, survey response statuses (draft, submitted, needs_revision, ready_for_review, review_created), CCG, direct_write, step-up fresh, update_vector, optimistic locking.
- Determinism: no fixed sleeps (framework.PollUntil, WebhookReceiver.WaitFor*, bounded WebSocket waits); time-aged state is injected; negative checks on asynchronous delivery are bounded by a control delivery; collections are compared as sets.

### Scenario catalog

#### J1: Sign in, keep the session, and link identities

Depends on: none. Tier-qualifying failures: replay (S2), account boundaries (S3), step-up and service-account denial (S4), second-IdP collision (S5), time-aged session (S6).

**J1-S1 — Sign in with PKCE, refresh, and revoke; the session identifies the user by provider_user_id only**

- Priority p0, cost low, provenance both, requirements: R6, R7, R28
- Existing coverage: covered; action: extend. oauth_flow_test.go TestOAuthFlow (sound) covers providers, PKCE, refresh, revocation; the internal_uuid negative assertion and rotated-token replay are not confirmed present.
- Placement: `test/integration/workflows/oauth_flow_test.go` :: `TestOAuthFlow_SessionLifecycle_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestOAuthFlow_SessionLifecycle_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestOAuthFlow_SessionLifecycle_Integration$' make test-integration-oci)`
- Preconditions:
  - none beyond a running stack
- Steps:
  - GET /oauth2/providers
  - run the authorization-code flow with PKCE (S256) through GET /oauth2/authorize?idp=tmi&login_hint=<unique> and POST /oauth2/token
  - GET /me
  - POST /oauth2/refresh with the refresh token
  - POST /oauth2/refresh again with the first (rotated) refresh token
  - POST /oauth2/revoke for the current access token
  - GET /me with the revoked token
- Assertions:
  - token response is 200 with access_token, refresh_token and expires_in 3600 (access tokens live 1 hour)
  - the JWT sub claim equals the provider_user_id returned by GET /me
  - the first refresh answers 200 with a new access token and a new refresh token
  - re-using the rotated refresh token is refused with 400 and an OAuthError body (single-use rotation; auth/handlers_token.go answers refresh failures with 400)
  - GET /me with the revoked token answers 401
- Negative assertions:
  - internal_uuid appears in no response body of the scenario and is not the JWT sub (invariant: The JWT sub is provider_user_id; internal_uuid is never exposed)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: assert expires_in and claims, never wall-clock expiry
- New helpers: framework.DecodeJWTClaims(token) (unverified decode for claim assertions)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S6, N6

**J1-S2 — Linking a second identity succeeds once: the pending-link token cannot be replayed and the link is audited**

- Priority p0, cost medium, provenance both, requirements: R10, R13
- Existing coverage: weak; action: extend. TestIdentityLink and TestIdentityLink_SecondConfirmRejected (sound) cover confirm and replay; no audit-row assertion found (R13).
- Placement: `test/integration/workflows/identity_link_test.go` :: `TestIdentityLink_ConfirmOnceAndAudited_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestIdentityLink_ConfirmOnceAndAudited_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestIdentityLink_ConfirmOnceAndAudited_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [inject] an interactive administrator
- Steps:
  - POST /me/identities/link/start?idp=tmi&client_callback=<stub>
  - follow the authorization URL as a second tmi identity and capture the link_pending token
  - GET /me/identities/link/pending/{token}
  - POST /me/identities/link/confirm with the token
  - POST /me/identities/link/confirm again with the same token
  - sign in as the second identity and GET /me
  - GET /me/identities
  - as administrator, GET /admin/audit/system filtered to the user
- Assertions:
  - first confirm succeeds (see conflict C2: the wiki says 204, the OpenAPI spec and the existing test say 201; assert the spec value until the conflict is resolved)
  - second confirm answers 400 (R10: 400 on reuse)
  - signing in as the second identity resolves to the same account as the first
  - system audit contains an auth.identity_link_complete row after confirm (R13)
- Negative assertions:
  - GET /me/identities lists exactly one linked identity (invariant: A pending link token is single-use)
  - no second account was created for the second identity (invariant: accounts are never merged)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: poll the audit endpoint with framework.PollUntil instead of the fixed 2 s sleep used in admin_audit_query_test.go
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S1, S3

**J1-S3 — Identity linking respects account boundaries: another user's pending link, a mismatched confirmer, and an already-bound identity are all refused**

- Priority p0, cost medium, provenance both, requirements: R10, R11
- Existing coverage: weak; action: extend. TestIdentityLink step 8 covers identity_already_bound on the callback path; cross-user pending 404 and UUID-mismatch 403 not found.
- Placement: `test/integration/workflows/identity_link_test.go` :: `TestIdentityLink_AccountBoundaries_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestIdentityLink_AccountBoundaries_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestIdentityLink_AccountBoundaries_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
- Steps:
  - user A stages a pending link (start + callback)
  - user B: GET /me/identities/link/pending/{A's token}
  - user B: POST /me/identities/link/confirm with A's token
  - user A confirms
  - user B starts a link and drives the same second identity through the callback
- Assertions:
  - B's GET of A's pending link answers 404
  - B's confirm with A's token answers 403 (JWT UUID mismatch)
  - B's attempt to bind the already-bound identity is refused with 409, error conflict and error_code identity_already_bound (redirect error on the callback path, JSON body on the confirm path)
- Negative assertions:
  - B's GET /me/identities shows no linked identity (invariant: A (provider, provider_user_id) belongs to exactly one TMI account; accounts are never merged)
  - A's pending link is still confirmable after B's failed attempts
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S1

**J1-S4 — Link and unlink demand a step-up-fresh interactive token: stale sessions get 401, service accounts 403**

- Priority p1, cost medium, provenance both, requirements: R9, R12
- Existing coverage: weak; action: extend. step_up_round_trip_test.go (sound) proves the stale path on an admin write; the identity routes are not exercised with a stale or service-account token.
- Placement: `test/integration/workflows/identity_link_test.go` :: `TestIdentityLink_StepUpRequired_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestIdentityLink_StepUpRequired_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestIdentityLink_StepUpRequired_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [inject] an access token whose auth_time is older than 5 minutes
  - [compose] a client credential without direct_write, owned by a non-administrator
- Steps:
  - with the stale token: POST /me/identities/link/start
  - with the stale token: DELETE /me/identities/{linked id}
  - with the client-credentials token: POST /me/identities/link/start
  - with a fresh token: DELETE /me/identities/{linked id}
- Assertions:
  - stale-token calls answer 401 (R9: 401 on stale auth_time)
  - the client-credentials call answers 403 (R9: 403 for CCG)
  - the fresh-token unlink answers 204 and a later sign-in as that identity no longer resolves to the account
- Negative assertions:
  - the linked identity still exists after the stale-token DELETE
  - R12's `422 on primary` is deliberately not asserted: see conflict C3 (no 422 is documented for deleteMyIdentity and the primary identity has no id in GET /me/identities)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: inject the stale auth_time through Redis; never sleep 5 minutes
- New helpers: framework helper to mint a stale-auth_time or aged-session token by writing a refresh token to Redis (generalize step_up_round_trip_test.go)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N6

**J1-S5 — A second-IdP login with the same email and no linked identity is rejected with 409 and creates no account**

- Priority p1, cost high, provenance both, requirements: R8
- Existing coverage: missing; action: add. No test at either layer was found for this case; the PG test server enables only the tmi provider, so the scenario is placed in-package.
- Placement: `api/second_idp_same_email_integration_test.go` :: `TestSecondIdPSameEmailRejectedIntegration` (//go:build dev || test || integration)
- Run: `make test-integration   (PG api/ phase: './api/... ./internal/dbschema/... -run Integration'; no per-test filter on PG. PostgreSQL only: the OCI api/ phase passes no -tags and no TEST_DB_*, so this test is not planned there; see N3. Test: TestSecondIdPSameEmailRejectedIntegration)`
- Preconditions:
  - [compose] an account exists for email E under provider P1 via sign in through P1 (stub provider); established when GET /me answers 200 with email E
- Steps:
  - sign in through a second provider P2 that asserts the same email E with a different provider_user_id
- Assertions:
  - the login is rejected with 409 (R8)
- Negative assertions:
  - no second user with email E exists (administrator GET /admin/users filtered by email returns exactly one) (invariant: accounts are never merged)
  - no session or refresh token is issued for the P2 identity
  - plus the two policy assertions (no 500; documented status only)
- New helpers: a second stub provider registration for the in-process server, if NewStubOAuthProvider cannot serve two providers
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N5, N3, N9, S2

**J1-S6 — Refreshing after the absolute session lifetime fails even with an unexpired refresh token**

- Priority p1, cost medium, provenance both, requirements: R6
- Existing coverage: missing; action: add. No absolute-lifetime case found in the workflow suite.
- Placement: `test/integration/workflows/oauth_flow_test.go` :: `TestOAuthFlow_AbsoluteSessionLifetime_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestOAuthFlow_AbsoluteSessionLifetime_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestOAuthFlow_AbsoluteSessionLifetime_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [inject] a session whose absolute lifetime (7 days) has elapsed
- Steps:
  - POST /oauth2/refresh with the aged refresh token
- Assertions:
  - refresh after absolute lifetime fails (R6, verbatim): the response is 400 with an OAuthError body
- Negative assertions:
  - no new access or refresh token is issued
  - the user's fresh session from sign-in still refreshes normally (the failure is scoped to the aged session)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: inject sessionCreatedAtUnix through Redis; never wait
- New helpers: framework helper to mint a stale-auth_time or aged-session token by writing a refresh token to Redis (generalize step_up_round_trip_test.go)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N6

#### J2: Administer intake surveys

Depends on: J1. One tier-qualifying failure (S2: referential integrity across survey and responses, with Oracle cascade divergence). Admin-only access is covered once, in J10-S2.

**J2-S1 — An administrator publishes a survey to intake, withdraws it, and archives it**

- Priority p1, cost low, provenance both, requirements: R20
- Existing coverage: weak; action: extend. survey_crud_test.go (sound) covers create/activate/InactiveSurveyNotInIntake/delete; no archive case found.
- Placement: `test/integration/workflows/survey_crud_test.go` :: `TestSurveyLifecycle_PublishWithdrawArchive_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestSurveyLifecycle_PublishWithdrawArchive_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestSurveyLifecycle_PublishWithdrawArchive_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
- Steps:
  - POST /admin/surveys (inactive)
  - PATCH /admin/surveys/{id} to active
  - as requester, GET /intake/surveys
  - PATCH to inactive; requester lists again
  - PATCH to archived; attempt PUT /admin/surveys/{id}
  - DELETE /admin/surveys/{id}
- Assertions:
  - only active surveys appear in intake: listed while active, absent while inactive or archived
  - a write to the archived survey is refused and GET shows it unchanged (archived surveys are read-only)
  - DELETE of the response-free survey answers 204 and GET answers 404
- Negative assertions:
  - no other survey's status changed
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N11

**J2-S2 — A survey that has responses cannot be deleted, and the responses survive the attempt**

- Priority p1, cost low, provenance both, requirements: R20
- Existing coverage: covered; action: extend. survey_response_workflow_test.go subtest Cleanup_DeleteSurvey asserts 409, but under a cleanup name and without the survives-the-attempt read-back.
- Placement: `test/integration/workflows/survey_crud_test.go` :: `TestSurveyDeleteWithResponsesRefused_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestSurveyDeleteWithResponsesRefused_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestSurveyDeleteWithResponsesRefused_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] an active survey
  - [compose] a draft survey response owned by the requester
- Steps:
  - as administrator, DELETE /admin/surveys/{id}
  - as requester, GET /intake/survey_responses/{response id}
  - as administrator, GET /admin/surveys/{id}
- Assertions:
  - DELETE answers 409 (R20: 409 on delete with responses)
- Negative assertions:
  - the survey still exists and the response is unchanged (no cascade delete; Oracle and PostgreSQL cascade semantics differ, so run on both)
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

#### J3: Requester completes and submits a survey response

Depends on: J1, J2. Tier-qualifying failures: the intake/triage authorization boundary (S2) and role boundaries (S3).

**J3-S1 — A requester drafts, resumes, and submits a survey response; the reviewer group gains access**

- Priority p0, cost low, provenance both, requirements: R14, R15, R19
- Existing coverage: covered; action: extend. TestSurveyResponseWorkflow (sound) covers create/update/patch/submit; the is_confidential immutability and ACL assertions were not found.
- Placement: `test/integration/workflows/survey_response_workflow_test.go` :: `TestSurveyResponse_DraftResumeSubmit_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestSurveyResponse_DraftResumeSubmit_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestSurveyResponse_DraftResumeSubmit_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] an active survey
- Steps:
  - GET /intake/surveys
  - POST /intake/survey_responses with is_confidential false
  - PATCH answers (draft save)
  - GET the response (resume)
  - PATCH /is_confidential to true
  - PATCH /status to submitted
  - GET the response
- Assertions:
  - create answers 201 with status draft
  - saved answers are returned unchanged on resume
  - after submission status is submitted and the authorization list contains the Security Reviewers group
- Negative assertions:
  - is_confidential is still false after the attempted change (invariant: A survey response's is_confidential never changes after creation)
  - the Confidential Project Reviewers group was not added to a non-confidential response
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

**J3-S2 — A requester cannot move their own response past submitted through intake**

- Priority p0, cost low, provenance both, requirements: R14
- Existing coverage: covered; action: keep. TestSurveyResponseWorkflow/SubmitterCannotSelfApproveViaIntake (sound).
- Placement: `test/integration/workflows/survey_response_workflow_test.go` :: `TestSurveyResponseWorkflow/SubmitterCannotSelfApproveViaIntake`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestSurveyResponseWorkflow$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestSurveyResponseWorkflow$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] an active survey
  - [compose] a draft survey response owned by the requester
  - [compose] a submitted survey response
- Steps:
  - as requester, PATCH /intake/survey_responses/{id} replacing /status with ready_for_review
  - repeat with review_created
  - GET the response
- Assertions:
  - each attempt answers 400 invalid_input (R14: 400 invalid_input for ready_for_review)
- Negative assertions:
  - status is still submitted (invariant: A requester cannot move their own response past submitted)
  - no threat model was created
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

**J3-S3 — Survey-response roles hold across users: writer edits and submits, reader only views, a stranger sees nothing, only the owner deletes**

- Priority p1, cost medium, provenance both, requirements: R22
- Existing coverage: missing; action: add. No writer/reader role subtests were found for survey responses.
- Placement: `test/integration/workflows/survey_response_roles_test.go` :: `TestSurveyResponseRoles_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestSurveyResponseRoles_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestSurveyResponseRoles_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] an active survey
  - [compose] a draft response shared with a writer and a reader via POST /intake/survey_responses with framework.NewSurveyResponseFixture(...).WithAuthorization(writer, reader); established when response is 201 and both grantees can GET it
  - [compose] a third user with no entry on the response via framework.AuthenticateUser(framework.UniqueUserID()); established when GET /me answers 200
- Steps:
  - reader: PATCH answers
  - reader: DELETE
  - writer: PATCH answers
  - writer: DELETE
  - stranger: GET and list
  - writer: PATCH /status submitted
  - owner: DELETE a second draft
- Assertions:
  - reader write and delete are refused with 403
  - writer edit answers 200; writer delete is refused with 403
  - writer submit answers 200
  - owner delete of a draft answers 204
- Negative assertions:
  - the stranger's GET does not return the response and the stranger's list does not contain it
  - answers after the reader's refused PATCH equal the answers before it
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N11

#### J4: First triage: promote a response to security review

Depends on: J3. Tier-qualifying failures: reviewer-group tenancy (S2) and at-most-once creation (S3). Mid-sequence rollback is unobservable at this boundary.

**J4-S1 — First triage promotes a submitted response: a threat model is created for the requester and the response becomes review_created**

- Priority p0, cost medium, provenance both, requirements: R17, R21
- Existing coverage: missing; action: add. No workflow test calls create_threat_model; api/create_threat_model_from_survey_test.go and api/survey_triage_access_test.go exist at the unit tier (not assessed by critique).
- Placement: `test/integration/workflows/triage_promote_workflow_test.go` :: `TestTriagePromote_CreatesThreatModel_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestTriagePromote_CreatesThreatModel_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestTriagePromote_CreatesThreatModel_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a user who is a member of Security Reviewers
  - [compose] an active survey
  - [compose] a draft survey response owned by the requester
  - [compose] a submitted survey response
- Steps:
  - as reviewer, GET /triage/survey_responses
  - GET /triage/survey_responses/{id}
  - POST .../triage_notes
  - PATCH /status to ready_for_review
  - POST /triage/survey_responses/{id}/create_threat_model
  - GET the response
  - as requester, GET /threat_models/{created id}
- Assertions:
  - the submitted response appears in the reviewer's triage queue
  - create_threat_model answers 201 with the new threat model
  - the response reports status review_created and created_threat_model_id equal to the new id (R17: status review_created)
  - the response owner owns the threat model: the requester's GET answers 200 and owner is the requester
  - the threat model copies is_confidential, has status not_started, and carries the mapped answers as fields and metadata
  - security_reviewer on the new threat model: assert the promoting triager (the caller) is the security_reviewer and holds the owner role in authorization (conflict C4, resolved per #1301); do not use the response's ReviewedBy
- Negative assertions:
  - exactly one threat model exists for the response (invariant: A threat model is created at most once per survey response)
  - the `owner` field stays the requester; the promoter's owner role comes from the authorization (ACL) entry, not the owner field
  - plus the two policy assertions (no 500; documented status only)
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4, S3, S4

**J4-S2 — Triage is closed to everyone outside the matching reviewer group, administrators included**

- Priority p0, cost medium, provenance both, requirements: R21
- Existing coverage: covered; action: extend. TestSurveyResponseWorkflow/TriageDeniedToSubmitter and ConfidentialResponse_TriageByCPROnly (sound); the administrator-without-group case is not confirmed.
- Placement: `test/integration/workflows/triage_promote_workflow_test.go` :: `TestTriageAccess_ReviewerGroupsOnly_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestTriageAccess_ReviewerGroupsOnly_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestTriageAccess_ReviewerGroupsOnly_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] a per-test administrator (a unique user, not the suite administrator)
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a user who is a member of Security Reviewers
  - [compose] an active survey
  - [compose] a submitted non-confidential response and a submitted confidential response via two POST /intake/survey_responses (WithConfidential(false/true)) then submit each; established when both report status submitted
  - [compose] a user who is a member of Confidential Project Reviewers
- Steps:
  - requester, the per-test administrator (member of no reviewer group), Security Reviewer and Confidential Project Reviewer each: GET /triage/survey_responses and GET /triage/survey_responses/{id} for both responses
  - requester and the per-test administrator: PATCH /triage/survey_responses/{id} /status ready_for_review
- Assertions:
  - Security Reviewer sees the non-confidential response only; Confidential Project Reviewer sees the confidential response only
  - requester and the per-test administrator get 404 on per-response triage endpoints and an empty list from GET /triage/survey_responses (R21, verbatim: 404 for non-members; empty list)
- Negative assertions:
  - both responses still report status submitted after the refused PATCHes (no administrator bypass)
  - the confidential response never appears in any list returned to the Security Reviewer
  - plus the two policy assertions (no 500; documented status only)
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4, S3

**J4-S3 — create_threat_model refuses a response that is not ready and refuses a second call, leaving one threat model**

- Priority p0, cost medium, provenance both, requirements: R17, R15
- Existing coverage: missing; action: add. Not present at this boundary.
- Placement: `test/integration/workflows/triage_promote_workflow_test.go` :: `TestTriagePromote_AtMostOnce_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestTriagePromote_AtMostOnce_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestTriagePromote_AtMostOnce_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a user who is a member of Security Reviewers
  - [compose] an active survey
  - [compose] a draft survey response owned by the requester
  - [compose] a submitted survey response
- Steps:
  - as reviewer, POST create_threat_model while status is submitted
  - PATCH /status ready_for_review
  - POST create_threat_model
  - POST create_threat_model again
  - as requester, PATCH /intake/survey_responses/{id} /status submitted
- Assertions:
  - first call answers 409 (R17: 409 not ready)
  - second call answers 201
  - third call answers 409 (R17: 409 duplicate)
  - the requester's re-submit from review_created answers 409 (R15: 409 on submit from other states)
- Negative assertions:
  - created_threat_model_id is unchanged by the refused duplicate
  - the requester's threat model list contains exactly one threat model for this response
  - the response status is still review_created
  - plus the two policy assertions (no 500; documented status only)
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4, S4

#### J5: Second triage: prioritize the review and reassign the reviewer

Depends on: J4. Prioritization is unsupported (no priority field; GitHub issue #1300). No scenario is planned for it; only reviewer reassignment is tested. One tier-qualifying failure (S2: the reviewer authorization rule).

**J5-S1 — Second triage reassigns the security reviewer: the promoter is the default reviewer, and the new reviewer gains owner access**

- Priority p0, cost medium, provenance both, requirements: R33
- Existing coverage: missing; action: add. No workflow test references security_reviewer.
- Placement: `test/integration/workflows/security_reviewer_assignment_test.go` :: `TestSecurityReviewerAssignment_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestSecurityReviewerAssignment_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestSecurityReviewerAssignment_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a user who is a member of Security Reviewers
  - [compose] a second user who is a member of Security Reviewers (the new reviewer), added the same way
  - [compose] an active survey
  - [compose] a draft survey response owned by the requester
  - [compose] a submitted survey response
  - [compose] a survey response in ready_for_review
  - [compose] a threat model created from a survey response
- Steps:
  - as the promoting reviewer, GET /threat_models/{id} (security_reviewer is the promoter)
  - PATCH /threat_models/{id} setting /security_reviewer to a second Security Reviewers member and /status, with If-Match set to the current version
  - GET /threat_models/{id}
  - GET /threat_models?security_reviewer=is:null after the PATCH
- Assertions:
  - before the PATCH the security reviewer is the promoting triager, who holds the owner role
  - PATCH answers 200 and the ETag version advances
  - security_reviewer is the newly assigned user and the authorization list contains that user with the owner role
  - status_updated is later than before the PATCH
- Negative assertions:
  - the threat model is absent from the security_reviewer=is:null list after reassignment
  - the requester is still the owner (reassignment does not transfer ownership)
  - prioritization is not asserted: there is no priority field (GitHub issue #1300); only reviewer reassignment is testable
  - plus the two policy assertions (no 500; documented status only)
- Determinism: compare status_updated values returned by the server; do not sleep to separate timestamps
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4, S4

**J5-S2 — The assigned security reviewer cannot be dropped from the authorization list, and reassignment re-applies the rule**

- Priority p1, cost medium, provenance journey, requirements: none
- Existing coverage: missing; action: add. Not present at this boundary; whether the removal attempt is rejected or silently corrected must be pinned from the code at build time.
- Placement: `test/integration/workflows/security_reviewer_assignment_test.go` :: `TestSecurityReviewerRule_ProtectedAndReapplied_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestSecurityReviewerRule_ProtectedAndReapplied_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestSecurityReviewerRule_ProtectedAndReapplied_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a user who is a member of Security Reviewers
  - [compose] a threat model owned by the acting user
  - [compose] the threat model has a security reviewer assigned via PATCH /threat_models/{id} setting /security_reviewer; established when GET shows security_reviewer set and the reviewer in authorization as owner
- Steps:
  - as owner, PATCH /threat_models/{id} removing the reviewer's authorization entry
  - GET /threat_models/{id}
  - PATCH /security_reviewer to a different reviewer
  - PATCH /security_reviewer to null
- Assertions:
  - after the removal attempt the reviewer is still present with the owner role (protected from removal)
  - after reassignment the new reviewer is present with the owner role
  - after clearing, the threat model reappears under security_reviewer=is:null
- Negative assertions:
  - the owner field never changes across the three writes
  - plus the two policy assertions (no 500; documented status only)
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4, N11

#### J6: Security reviewer reviews, adds, and edits the threat model

Depends on: J4, J5. Tier-qualifying failures: concurrent stale write (S2), role and owner-precedence boundaries (S3), ownership transfer (S4), restore/rollback across the audit snapshot boundary (S5).

**J6-S1 — A reviewer builds out a threat model end to end and reads back exactly what was written**

- Priority p0, cost high, provenance both, requirements: R23, R27, R36
- Existing coverage: weak; action: extend. threat_model_crud_test.go, diagram_crud_test.go (sound) and asset_crud_test.go, document_crud_test.go (weak) cover the pieces from a directly created model; none starts from a survey-created model with an assigned reviewer.
- Placement: `test/integration/workflows/threat_model_review_workflow_test.go` :: `TestThreatModelReview_EndToEnd_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestThreatModelReview_EndToEnd_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestThreatModelReview_EndToEnd_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a user who is a member of Security Reviewers
  - [compose] an active survey
  - [compose] a draft survey response owned by the requester
  - [compose] a submitted survey response
  - [compose] a survey response in ready_for_review
  - [compose] a threat model created from a survey response
  - [compose] the reviewer is the assigned security reviewer via PATCH /threat_models/{id} setting /security_reviewer; established when authorization lists the reviewer as owner
- Steps:
  - PATCH description, threat_model_framework STRIDE and status
  - POST threats (one with severity none), POST /threats/bulk
  - POST asset, document, repository, note
  - POST diagram, then PUT the diagram with nodes of every shape and an edge
  - POST metadata on the threat model and on one child of each type
  - GET /threat_models/{id}, each collection, the diagram, and /audit_trail
- Assertions:
  - every created child is returned by its collection GET with the values written
  - the threat written with severity none reads back as informational (R36)
  - each diagram node reads back with the shape it was written with and the edge with its endpoints (data crossing the cell-union serialization boundary)
  - the audit trail contains one entry per write, attributed to the reviewer
  - count fields on the threat model equal the number of children created
- Negative assertions:
  - id, created_at, created_by and count fields are unchanged by the PATCHes (invariant: Server-controlled fields are not user-writable)
  - no node's shape was rewritten to another shape
  - the requester remains owner
  - plus the two policy assertions (no 500; documented status only)
- Determinism: compare collections as sets keyed by id; never rely on list order
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4, S4

**J6-S2 — A write with a stale version is rejected and loses nothing**

- Priority p0, cost low, provenance both, requirements: R33
- Existing coverage: missing; action: add. No workflow test sends If-Match or expects version_mismatch.
- Placement: `test/integration/workflows/optimistic_locking_test.go` :: `TestOptimisticLocking_StaleVersionRejected_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestOptimisticLocking_StaleVersionRejected_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestOptimisticLocking_StaleVersionRejected_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a threat model owned by the acting user
  - [compose] the second user holds the writer role on the threat model
- Steps:
  - both users GET the threat model and note the ETag
  - user 1: PATCH description with If-Match <v>
  - user 2: PATCH description with If-Match <v> (now stale)
  - user 2: GET, then PATCH with the new ETag
  - repeat the stale-write pair on a diagram (PUT)
- Assertions:
  - user 1's write answers 200 and the ETag advances by one
  - user 2's stale write answers 409 version_mismatch (R33: 409 version_mismatch)
  - user 2's retry with the fresh version answers 200
- Negative assertions:
  - after the 409 the description is user 1's value (no lost update)
  - `428 if_match_required` is not asserted here: see conflict C1 (the wiki states it unconditionally; code and spec gate it on server.require_if_match, which the test server leaves at its default)
  - plus the two policy assertions (no 500; documented status only)
- New helpers: request option to set If-Match from a prior response's ETag
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N2

**J6-S3 — Roles on a threat model hold: the owner field outranks the authorization list, writers cannot re-share or delete, readers cannot write**

- Priority p0, cost medium, provenance both, requirements: R23, R24
- Existing coverage: covered; action: extend. tier2_features/cross_user_authorization_test.go (sound): TestRoleBasedAccessControl, TestRoleEscalationPrevention. The owner-listed-as-reader precedence case (R24) was not found.
- Placement: `test/integration/workflows/tier2_features/cross_user_authorization_test.go` :: `TestOwnerPrecedenceAndRoleLimits_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestOwnerPrecedenceAndRoleLimits_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestOwnerPrecedenceAndRoleLimits_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a threat model owned by the acting user
  - [compose] the second user holds the writer role on the threat model
  - [compose] a third user holds the reader role, and a group entry grants the writer a lower role as well via PATCH /threat_models/{id} authorization; established when 200 and each grantee can GET
- Steps:
  - owner: PATCH authorization adding an entry that lists the owner as reader
  - owner: PATCH description
  - writer: PATCH description; PATCH authorization; PATCH owner; DELETE
  - reader: GET; PATCH description; POST threat
- Assertions:
  - the owner's write still answers 200 (owner field takes absolute precedence over the authorization list)
  - the writer's content edit answers 200 (highest matching role wins)
  - the writer's authorization change, owner change and delete are each refused with 403
  - the reader's GET answers 200; the reader's writes are refused with 403
- Negative assertions:
  - owner and authorization are unchanged after the writer's refused calls
  - the threat model still exists after the writer's DELETE
  - no threat was created by the reader
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N11

**J6-S4 — Transferring ownership keeps the previous owner as an owner in the authorization list**

- Priority p1, cost low, provenance both, requirements: R25
- Existing coverage: weak; action: extend. ownership_transfer_test.go (sound) covers POST /me/transfer and the admin transfer; the previous-owner retention assertion on a threat-model owner change was not found.
- Placement: `test/integration/workflows/ownership_transfer_test.go` :: `TestOwnerChangeKeepsPreviousOwner_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestOwnerChangeKeepsPreviousOwner_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestOwnerChangeKeepsPreviousOwner_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a threat model owned by the acting user
- Steps:
  - owner: PATCH /threat_models/{id} replacing /owner with user 2
  - GET as both users
  - previous owner: PATCH description
- Assertions:
  - owner is user 2
  - the authorization list contains the previous owner with the owner role (R25)
  - the previous owner's write answers 200
- Negative assertions:
  - no other authorization entry was added or removed
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

**J6-S5 — A deleted child can be restored and a threat model can be rolled back to an earlier audit entry**

- Priority p1, cost medium, provenance journey, requirements: none
- Existing coverage: weak; action: extend. subresource_tenancy_test.go/SoftDeleteAuditExemptionAndRestore (sound) touches restore; no rollbackToVersion workflow test found.
- Placement: `test/integration/workflows/restore_rollback_test.go` :: `TestRestoreAndRollback_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestRestoreAndRollback_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestRestoreAndRollback_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
  - [compose] the threat model has a threat with metadata and two recorded description versions via POST threat + metadata; two PATCHes of description; established when audit trail lists the entries
- Steps:
  - DELETE the threat
  - GET the threat
  - POST /threat_models/{id}/threats/{threat_id}/restore
  - GET the threat and its metadata
  - POST /threat_models/{id}/audit_trail/{entry_id}/rollback to the first description
  - GET the threat model
- Assertions:
  - after delete the threat GET answers 404
  - restore answers 200 and the threat and its metadata read back as before the delete
  - rollback answers 200 and the description equals the first version
  - the audit trail records the restore and the rollback as new entries
- Negative assertions:
  - rollback did not delete or alter the restored threat
  - restoring did not create a second threat (same id)
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S4

#### J7: First triage: return a response for revision

Depends on: J3. One tier-qualifying failure (S2: requester/triage boundary). The missing-revision_notes case is validation and is pushed down.

**J7-S1 — A reviewer returns a response for revision; the requester sees why, revises, and resubmits into the queue**

- Priority p1, cost medium, provenance both, requirements: R15, R16, R21
- Existing coverage: missing; action: add. No workflow test references needs_revision or revision_notes.
- Placement: `test/integration/workflows/triage_revision_workflow_test.go` :: `TestTriageReturnForRevision_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestTriageReturnForRevision_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestTriageReturnForRevision_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a user who is a member of Security Reviewers
  - [compose] an active survey
  - [compose] a draft survey response owned by the requester
  - [compose] a submitted survey response
- Steps:
  - as reviewer, POST a triage note
  - PATCH /triage/survey_responses/{id} /status needs_revision with revision_notes
  - as requester, GET /intake/survey_responses/{id} and GET .../triage_notes
  - PATCH answers
  - PATCH /status submitted
  - as reviewer, GET /triage/survey_responses
- Assertions:
  - the triage PATCH answers 200 and status is needs_revision
  - the requester reads the revision_notes text and the triage note through intake
  - resubmission from needs_revision answers 200 and status is submitted
  - the response is again in the reviewer's triage queue with the revised answers
- Negative assertions:
  - no threat model was created
  - the response id is unchanged across the round trip (no duplicate response)
  - plus the two policy assertions (no 500; documented status only)
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4

**J7-S2 — During revision the requester may read triage notes but cannot write them or act through triage, and other users see nothing**

- Priority p1, cost medium, provenance both, requirements: R21, R14
- Existing coverage: missing; action: add. Not present at this boundary.
- Placement: `test/integration/workflows/triage_revision_workflow_test.go` :: `TestTriageRevision_RequesterBoundaries_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestTriageRevision_RequesterBoundaries_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestTriageRevision_RequesterBoundaries_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a user who is a member of Security Reviewers
  - [compose] an active survey
  - [compose] a draft survey response owned by the requester
  - [compose] a submitted survey response
  - [compose] the response is in needs_revision with one triage note via reviewer POST triage note; PATCH /status needs_revision with revision_notes; established when GET reports needs_revision
- Steps:
  - as requester, POST /triage/survey_responses/{id}/triage_notes
  - as requester, PATCH /triage/survey_responses/{id} /status ready_for_review
  - as requester, PATCH /intake/survey_responses/{id} /status ready_for_review
  - as the unrelated user, GET the response and its triage notes through intake
- Assertions:
  - the requester's triage calls answer 404 (R21: 404 for non-members)
  - the requester's intake attempt answers 400 invalid_input (R14)
  - the unrelated user cannot read the response or its triage notes
- Negative assertions:
  - the triage note count is unchanged
  - status is still needs_revision
  - plus the two policy assertions (no 500; documented status only)
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4, N11

#### J8: Edit a diagram collaboratively in real time

Depends on: J6. Tier-qualifying failures: ticket replay, expiry and access (S2), concurrent conflict and resync (S3), reader authorization (S4). The 90 s idle close (R31) is unobservable at acceptable cost.

**J8-S1 — Two collaborators edit a diagram over WebSocket and the result is persisted**

- Priority p1, cost high, provenance both, requirements: R29, R30
- Existing coverage: missing; action: add. diagram_crud_test.go covers the REST session endpoints (Start/Get/End) only; no workflow test requests a ticket or opens a WebSocket. wstest/ is a manual harness.
- Placement: `test/integration/workflows/diagram_collaboration_ws_test.go` :: `TestDiagramCollaboration_TwoWriters_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestDiagramCollaboration_TwoWriters_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestDiagramCollaboration_TwoWriters_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a threat model owned by the acting user
  - [compose] a diagram in the threat model
  - [compose] the second user holds the writer role on the threat model
- Steps:
  - user 1: POST .../diagrams/{id}/collaborate
  - user 2: POST .../collaborate
  - each: GET /ws/ticket?session_id=<id>
  - each: open the WebSocket with the ticket
  - user 1 sends a diagram_operation adding a node
  - user 2 waits for the operation
  - user 2 sends a diagram_operation adding an edge
  - both close; GET the diagram over REST
- Assertions:
  - the first collaborate answers 201 and the second 200 for the same session
  - each ticket request answers 200
  - user 2 receives user 1's operation and user 1 receives user 2's, each with an increasing update_vector
  - the REST GET returns both cells (edits made over WebSocket are durable in the database)
- Negative assertions:
  - no operation_rejected or state_correction message is received on the happy path
  - the diagram contains exactly the two added cells
  - plus the two policy assertions (no 500; documented status only)
- Determinism: wait on message arrival with a bounded timeout; never sleep; serialize the two sends (second after first is observed) so the expected update_vector sequence is deterministic
- New helpers: framework WebSocket client (gorilla/websocket is already an indirect dependency of the test module): Dial with ticket, Send, WaitForMessage(type, timeout)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N7, N10, S4

**J8-S2 — A WebSocket ticket works once, expires, and is refused to a user without read access**

- Priority p1, cost medium, provenance both, requirements: R29
- Existing coverage: missing; action: add. Unit tests exist (api/ws_ticket_handler_test.go, api/ticket_store_test.go); nothing at this boundary.
- Placement: `test/integration/workflows/diagram_collaboration_ws_test.go` :: `TestWsTicket_SingleUseExpiryAndAccess_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestWsTicket_SingleUseExpiryAndAccess_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestWsTicket_SingleUseExpiryAndAccess_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a threat model owned by the acting user
  - [compose] a diagram in the threat model
  - [compose] an active collaboration session via POST .../collaborate; established when response is 201
  - [inject] an expired ticket via obtain a ticket, then delete or expire its ws_ticket:{ticket} key in Redis; established when the key is absent
- Steps:
  - connect with a fresh ticket, then close
  - connect again with the same ticket
  - connect with the expired ticket
  - as the user with no access to the threat model, GET /ws/ticket?session_id=<id>
  - connect with no ticket
- Assertions:
  - the first connection upgrades (101)
  - the reused ticket is rejected: the handshake does not upgrade (R29: expired or reused ticket rejected)
  - the expired ticket is rejected the same way
  - the ticket request from the user without read access is refused (404 per spec)
- Negative assertions:
  - no session participant list ever contains the user without access (invariant: WebSocket tickets are single-use and expire in 30 seconds)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: inject expiry through Redis rather than waiting 30 s
- New helpers: framework WebSocket client (gorilla/websocket is already an indirect dependency of the test module): Dial with ticket, Send, WaitForMessage(type, timeout); framework helper to expire a ws_ticket key
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N7, N11

**J8-S3 — Conflicting concurrent edits are rejected with a resync, and the collaborators converge**

- Priority p1, cost high, provenance both, requirements: R30
- Existing coverage: missing; action: add. Not present at this boundary.
- Placement: `test/integration/workflows/diagram_collaboration_ws_test.go` :: `TestDiagramCollaboration_ConflictAndResync_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestDiagramCollaboration_ConflictAndResync_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestDiagramCollaboration_ConflictAndResync_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a threat model owned by the acting user
  - [compose] a diagram in the threat model
  - [compose] the second user holds the writer role on the threat model
  - [compose] both users are connected to the same session via collaborate + ticket + WebSocket open for each; established when both connections are upgraded
- Steps:
  - user 1 adds node N
  - user 2, after observing it, sends an add for the same cell id N
  - user 2 sends an update for a cell id that does not exist
  - user 2 sends an operation carrying an old update_vector
  - user 2 requests resync and both GET the diagram over REST
- Assertions:
  - adding an existing cell yields operation_rejected with requires_resync (R30)
  - updating a missing cell yields operation_rejected
  - the stale update_vector yields state_correction or a resync instruction
  - after resync both clients and the REST GET agree on the cell set
- Negative assertions:
  - the diagram contains exactly one cell N (no duplicate)
  - user 1 received no rejection for its own valid operation
  - plus the two policy assertions (no 500; documented status only)
- Determinism: drive conflicts sequentially from observed state, not by racing goroutines; bounded waits on message type
- New helpers: framework WebSocket client (gorilla/websocket is already an indirect dependency of the test module): Dial with ticket, Send, WaitForMessage(type, timeout)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N10, S4

**J8-S4 — A reader can start and join a collaboration session but cannot change the diagram**

- Priority p1, cost medium, provenance both, requirements: R32
- Existing coverage: missing; action: add. diagram_crud_test.go starts a session as the owner only.
- Placement: `test/integration/workflows/diagram_collaboration_ws_test.go` :: `TestDiagramCollaboration_ReaderCannotModify_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestDiagramCollaboration_ReaderCannotModify_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestDiagramCollaboration_ReaderCannotModify_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a threat model owned by the acting user
  - [compose] a diagram in the threat model
  - [compose] the second user holds the reader role on the threat model
- Steps:
  - reader: POST .../collaborate
  - reader: POST .../collaborate again
  - reader: ticket + WebSocket open
  - reader sends a diagram_operation adding a node
  - owner: GET the diagram over REST
- Assertions:
  - the reader's first collaborate answers 201 and the second 200 (R32: 201/200 for reader on /collaborate)
  - the reader's connection upgrades
  - the reader's operation is rejected
- Negative assertions:
  - the diagram has no cells after the reader's attempt
  - the owner, connected to the same session, receives no diagram_operation from the reader
  - plus the two policy assertions (no 500; documented status only)
- Determinism: bounded wait for the rejection message; assert absence on the owner's side only after the rejection has been observed
- New helpers: framework WebSocket client (gorilla/websocket is already an indirect dependency of the test module): Dial with ticket, Send, WaitForMessage(type, timeout)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N10

#### J9: Attach a document from a delegated content provider

Depends on: J1, J6. Tier-qualifying failures: provider refresh failure (S2, dependency unavailable) and unconfigured provider (S3, configuration mismatch). S1 and S2 are placed in-package because the provider is a stubbed third party the workflow server does not configure.

**J9-S1 — A user links a delegated content provider and attaches a document that the server can access**

- Priority p1, cost medium, provenance both, requirements: R41
- Existing coverage: covered; action: keep. api/content_oauth_integration_test.go TestDelegatedContentProvider_EndToEnd_Integration and the api/*_delegated_integration_test.go files exist but were NOT assessed by critique; at the workflow layer content_provider_test.go is weak (11 skip guards, 4 assertions).
- Placement: `api/content_oauth_integration_test.go` :: `TestDelegatedContentProvider_EndToEnd_Integration` (//go:build dev || test || integration)
- Run: `make test-integration   (PG api/ phase: './api/... ./internal/dbschema/... -run Integration'; no per-test filter on PG. PostgreSQL only: the OCI api/ phase passes no -tags and no TEST_DB_*, so this test is not planned there; see N3. Test: TestDelegatedContentProvider_EndToEnd_Integration)`
- Preconditions:
  - [inject] a user and a threat model exist in the test database via direct GORM insert through the in-package helpers (as content_oauth_integration_test.go does); established when rows read back
  - [compose] a stub content provider and a token-encryption key are configured via in-process stub provider + config with the encryption key; established when provider is listed as available
- Steps:
  - POST /me/content_tokens/{provider_id}/authorize
  - complete the provider callback against the stub
  - GET /me/content_tokens
  - POST /threat_models/{id}/documents with a provider URL the stub reports as accessible
  - GET the document
- Assertions:
  - authorize answers 200 with an authorization URL
  - the content token is listed as linked for the provider
  - the document's access_status is accessible
- Negative assertions:
  - the provider's access and refresh tokens appear in no API response
  - the stored token is not the plaintext the stub issued (it is encrypted at rest)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: stub provider returns fixed tokens and fixed file metadata
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, T2, T5, S2, S3, N3, N9

**J9-S2 — When the provider refuses a token refresh, the content token becomes failed_refresh and re-linking restores access**

- Priority p1, cost medium, provenance both, requirements: R41
- Existing coverage: missing; action: add. failed_refresh does not appear in the workflow suite; in-package coverage was not assessed by critique and was not read.
- Placement: `api/content_oauth_integration_test.go` :: `TestDelegatedContentProvider_FailedRefreshRelink_Integration` (//go:build dev || test || integration)
- Run: `make test-integration   (PG api/ phase: './api/... ./internal/dbschema/... -run Integration'; no per-test filter on PG. PostgreSQL only: the OCI api/ phase passes no -tags and no TEST_DB_*, so this test is not planned there; see N3. Test: TestDelegatedContentProvider_FailedRefreshRelink_Integration)`
- Preconditions:
  - [compose] a linked content token whose access token has expired via link through the stub with a short-lived token, then have the stub mark it expired; established when token listed as linked
  - [compose] the stub provider rejects refresh requests via configure the stub to answer the refresh call with invalid_grant; established when stub records the configuration
- Steps:
  - GET a provider-backed document (forces a refresh)
  - GET /me/content_tokens
  - re-link: authorize + callback with the stub accepting again
  - GET the document again
- Assertions:
  - the content token status is failed_refresh (R41)
  - the document reports that authorization is required rather than failing the request
  - after re-linking the token is linked and the document is accessible
- Negative assertions:
  - the failed refresh is not retried in a loop (the stub saw a bounded number of refresh calls)
  - the threat model and document rows are unchanged by the failure
  - plus the two policy assertions (no 500; documented status only)
- Determinism: no real clock: expiry and refusal are stub-controlled
- New helpers: stub provider switch for refresh failure, if not already present
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S2, N3, N9

**J9-S3 — With no content provider configured, linking is refused cleanly and plain-URL documents still work**

- Priority p2, cost low, provenance both, requirements: R41
- Existing coverage: weak; action: extend. content_provider_test.go (weak) covers access_status and request_access (409 cases) on the unconfigured server, through skip-chained subtests.
- Placement: `test/integration/workflows/content_provider_test.go` :: `TestContentProvider_NotConfigured_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestContentProvider_NotConfigured_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestContentProvider_NotConfigured_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
- Steps:
  - POST /me/content_tokens/{provider_id}/authorize
  - POST /me/picker_tokens/{provider_id}
  - POST /threat_models/{id}/documents with a plain https URL
  - GET the document
- Assertions:
  - authorize and picker-token requests are refused with the documented client error carrying detail code content_token_provider_not_configured
  - the plain-URL document is created and its access fields are populated
- Negative assertions:
  - GET /me/content_tokens is empty
  - no request returns 500 or an undocumented status (configuration mismatch must degrade to a documented 4xx)
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, T2, N11

#### J10: Administer users, groups, quotas, and access

Depends on: J1. Tier-qualifying failures: admin-surface authorization (S2), first-user promotion against configuration and database state (S3), cross-store revocation on user deletion (S4).

**J10-S1 — An administrator makes a user a security reviewer and takes it away again; triage access follows membership**

- Priority p1, cost medium, provenance both, requirements: R21
- Existing coverage: weak; action: extend. user_operations_test.go and admin_promotion_test.go (sound) touch users and groups; no test ties a membership change made through the API to triage access.
- Placement: `test/integration/workflows/admin_groups_access_test.go` :: `TestAdminGroupMembershipControlsTriage_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestAdminGroupMembershipControlsTriage_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestAdminGroupMembershipControlsTriage_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] an active survey
  - [compose] a submitted response from another requester via POST /intake/survey_responses then submit; established when status submitted
- Steps:
  - GET /admin/users filtered to the user
  - POST /admin/groups/{Security Reviewers}/members
  - as the user, GET /me/groups and GET /triage/survey_responses
  - PUT /admin/quotas/users/{id}; GET the quota
  - DELETE the group membership
  - as the user, GET /triage/survey_responses and GET /triage/survey_responses/{id}
- Assertions:
  - membership add answers 201 and the user's own group list shows Security Reviewers
  - the user now sees the submitted response in triage
  - the quota reads back as set
  - after removal the triage list is empty and the per-response GET answers 404
- Negative assertions:
  - the user is not an administrator at any point (GET /admin/users as the user answers 403)
  - no other user's membership changed
  - plus the two policy assertions (no 500; documented status only)
- Determinism: group membership is resolved per request (no re-login needed); if that proves false, re-authenticate rather than sleep
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4, S3

**J10-S2 — Every /admin area rejects non-administrators and rejects service-account tokens even when the credential belongs to an administrator**

- Priority p0, cost medium, provenance both, requirements: R1
- Existing coverage: covered; action: extend. client_credentials_test.go TestClientCredentialsDeniedOnAdminRoutes (sound); breadth across every sub-area not confirmed.
- Placement: `test/integration/workflows/client_credentials_test.go` :: `TestAdminRoutesDenyNonAdminAndServiceAccounts_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestAdminRoutesDenyNonAdminAndServiceAccounts_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestAdminRoutesDenyNonAdminAndServiceAccounts_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a client-credentials token minted from an administrator-owned credential via as administrator, POST /me/client_credentials; POST /oauth2/token; established when 201 then 200
- Steps:
  - with the ordinary user's token and with the service-account token: one read and one write in each admin sub-area (users, groups, quotas, surveys, settings, audit, webhooks)
- Assertions:
  - 403 on every admin sub-area with a CC token minted from an administrator-owned credential (R1, verbatim)
  - 403 for the ordinary user on every sub-area
- Negative assertions:
  - no admin write took effect (the administrator re-reads each target and finds it unchanged)
  - the table of sub-areas is derived from the OpenAPI paths under /admin/ so a new sub-area cannot be missed silently
  - plus the two policy assertions (no 500; documented status only)
- New helpers: helper enumerating /admin/* operations from the loaded OpenAPI spec
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

**J10-S3 — First-user promotion grants Administrators only, not Security Reviewers**

- Priority p1, cost medium, provenance both, requirements: R35
- Existing coverage: covered; action: keep. admin_promotion_test.go (sound). The runner help text says these cases are skipped on Oracle while a non-test administrator is present.
- Placement: `test/integration/workflows/admin_promotion_test.go` :: `TestFirstUserAdminPromotion`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestFirstUserAdminPromotion$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestFirstUserAdminPromotion$' make test-integration-oci)`
- Preconditions:
  - [inject] auth.auto_promote_first_user enabled; Administrators group empty via drain Administrators and Security Reviewers membership directly in the database (as admin_promotion_test.go does); the runner sets TMI_AUTH_AUTO_PROMOTE_FIRST_USER=true; established when both groups have zero members
- Steps:
  - sign in as a new user
  - GET /admin/users
  - GET /triage/survey_responses
  - sign in as a second new user and GET /admin/users
- Assertions:
  - the first user is an administrator (200 on /admin/users)
  - first user not a reviewer on fresh DB (R35, verbatim): the triage list is empty and Security Reviewers has no members
  - the second user is not promoted (403)
- Negative assertions:
  - exactly one member was added to Administrators and none to Security Reviewers
  - plus the two policy assertions (no 500; documented status only)
- Determinism: must not run in parallel with other tests (it empties the Administrators group); the workflows package already runs with -p 1; restore the drained memberships in t.Cleanup
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S3, S1

**J10-S4 — Deleting a user ends that user's access everywhere: sessions, client-credential tokens, and group membership**

- Priority p1, cost medium, provenance journey, requirements: none
- Existing coverage: covered; action: extend. client_credentials_test.go TestAdminUserDeleteRevokesClientCredentialTokens_Integration (sound) covers the credential half.
- Placement: `test/integration/workflows/client_credentials_test.go` :: `TestAdminUserDeleteEndsAllAccess_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestAdminUserDeleteEndsAllAccess_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestAdminUserDeleteEndsAllAccess_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a client credential without direct_write, owned by a non-administrator
  - [compose] a threat model owned by the acting user
  - [compose] the user's threat model has been transferred to another owner via POST /admin/users/{id}/transfer; established when 200 and the new owner can GET the threat model
- Steps:
  - DELETE /admin/users/{id}
  - with the deleted user's access token: GET /me
  - with the deleted user's client-credentials token: GET /threat_models
  - POST /oauth2/token with the deleted user's client credential
  - new owner: GET the transferred threat model
- Assertions:
  - delete answers 204
  - the interactive token and the service token are both refused with 401
  - a new client-credentials exchange is refused
  - the transferred threat model is intact and owned by the new owner
- Negative assertions:
  - no content owned by other users was deleted
  - GET /admin/users no longer lists the user
  - plus the two policy assertions (no 500; documented status only)
- Determinism: token revocation crosses PostgreSQL and Redis: poll the 401 with a bounded timeout if revocation is asynchronous
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S4

#### J11: Administer system settings, audit logs, and monitoring

Depends on: J1. Tier-qualifying failures: step-up freshness (S2) and configuration precedence for static keys (S3). No requirement in the corpus maps to this journey; scenarios are journey-provenance.

**J11-S1 — An administrator changes an operational setting; it takes effect, is audited, and reverts when the row is deleted**

- Priority p1, cost medium, provenance journey, requirements: none
- Existing coverage: weak; action: extend. settings_crud_test.go (sound) and admin_audit_query_test.go (weak: fixed 2 s sleep) cover the halves separately.
- Placement: `test/integration/workflows/settings_crud_test.go` :: `TestSettingsChangeIsAuditedAndReverts_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestSettingsChangeIsAuditedAndReverts_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestSettingsChangeIsAuditedAndReverts_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
- Steps:
  - GET /admin/settings
  - PUT /admin/settings/{key} for an operational key
  - GET /admin/settings/{key}
  - GET /admin/audit/system filtered by path prefix /admin/settings
  - DELETE /admin/settings/{key}
  - GET /admin/settings/{key}
- Assertions:
  - PUT answers 200 and GET returns the new value (the admin-set row wins)
  - the system audit log contains one entry for the PUT and one for the DELETE, attributed to the administrator
  - after DELETE the admin-set row no longer wins: GET no longer returns the value written by the PUT
- Negative assertions:
  - no other setting changed
  - secret-classified settings never return their value in the list or in audit entries
  - plus the two policy assertions (no 500; documented status only)
- Determinism: poll the audit endpoint with framework.PollUntil; replace the fixed 2 s sleep at admin_audit_query_test.go:335; use a key no other test reads
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S1

**J11-S2 — High-blast-radius admin writes require a fresh step-up; a stale session is refused, then succeeds after step-up**

- Priority p1, cost medium, provenance journey, requirements: none
- Existing coverage: covered; action: keep. step_up_round_trip_test.go and step_up_oauth_round_trip_test.go (sound).
- Placement: `test/integration/workflows/step_up_round_trip_test.go` :: `TestStepUpRoundTrip`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestStepUpRoundTrip$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestStepUpRoundTrip$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [inject] an access token whose auth_time is older than 5 minutes
- Steps:
  - with the stale administrator token: the step-up-gated admin write
  - GET the target
  - complete GET /oauth2/step_up and retry the write with the fresh token
  - GET /admin/audit/system
- Assertions:
  - the stale write answers 401 (auth_time older than 5 minutes)
  - the retry answers its documented success status
  - the audit log records the successful write
- Negative assertions:
  - the target is unchanged after the refused write
  - the refused attempt did not produce a success-shaped audit entry
  - plus the two policy assertions (no 500; documented status only)
- Determinism: inject staleness through Redis; never sleep
- New helpers: framework helper to mint a stale-auth_time or aged-session token by writing a refresh token to Redis (generalize step_up_round_trip_test.go)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N6

**J11-S3 — Static and bootstrap settings cannot be overridden through the API**

- Priority p2, cost low, provenance journey, requirements: none
- Existing coverage: missing; action: add. No static/bootstrap refusal case found in the workflow suite.
- Placement: `test/integration/workflows/settings_crud_test.go` :: `TestSettingsStaticAndBootstrapKeysRefused_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestSettingsStaticAndBootstrapKeysRefused_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestSettingsStaticAndBootstrapKeysRefused_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
- Steps:
  - PUT /admin/settings/server.require_if_match (classified static)
  - PUT a bootstrap key
  - GET each key
- Assertions:
  - each PUT answers 409 (static and bootstrap keys return 409)
- Negative assertions:
  - each key still reports its configured value
  - no settings row was created for either key (GET /admin/settings does not list an admin-set row)
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N2

#### J12: Provision automation credentials and obtain a token

Depends on: J1. Tier-qualifying failures: privilege stripping on administrator-owned credentials (S2) and direct_write refusal and withholding (S3).

**J12-S1 — An automation account is provisioned, its secret is shown once, and it obtains a one-hour non-administrator token**

- Priority p0, cost low, provenance both, requirements: R2, R5
- Existing coverage: weak; action: extend. client_credentials_test.go (sound) covers CRUD, deletion revoking tokens; no test decodes the token's claims (tmi_is_administrator, groups).
- Placement: `test/integration/workflows/client_credentials_test.go` :: `TestAutomationAccountProvisionAndToken_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestAutomationAccountProvisionAndToken_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestAutomationAccountProvisionAndToken_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
- Steps:
  - POST /admin/users/automation (spec path; see conflict C5 for the ADR's different path)
  - GET the credential list for the automation user
  - POST /oauth2/token with grant_type=client_credentials
  - decode the token
  - GET /threat_models with the token
  - DELETE the credential; GET /threat_models with the token again
- Assertions:
  - creation answers 201 with client_id starting tmi_cc_ and a client_secret
  - list endpoint never returns secrets (R5, verbatim)
  - token response is 200 with token_type Bearer, expires_in 3600 and no refresh_token
  - sub is sa:{credential id}:{owner}
  - claim false; administrators absent from groups claim (R2, verbatim)
  - after the credential is deleted the token is refused with 401
- Negative assertions:
  - the client_secret appears in no response after creation
  - the automation user is not a member of Administrators (invariant: CCG tokens never carry administrator privileges)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: poll the post-delete 401 with a bounded timeout if revocation is asynchronous
- New helpers: framework.DecodeJWTClaims(token) (unverified decode for claim assertions)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

**J12-S2 — A token minted from an administrator's own credential carries no administrator privilege but keeps other groups**

- Priority p0, cost medium, provenance both, requirements: R1, R2
- Existing coverage: weak; action: extend. TestClientCredentialsDeniedOnAdminRoutes (sound) covers the 403; the claim content and group preservation are not asserted.
- Placement: `test/integration/workflows/client_credentials_test.go` :: `TestAdminOwnedCredentialTokenIsNotAdministrator_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestAdminOwnedCredentialTokenIsNotAdministrator_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestAdminOwnedCredentialTokenIsNotAdministrator_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] a per-test administrator (a unique user, not the suite administrator)
  - [compose] the per-test administrator is also a Security Reviewer via as the suite administrator, POST /admin/groups/{Security Reviewers}/members for the per-test administrator; established when 201
  - [compose] a submitted survey response exists via survey + response + submit; established when status submitted
- Steps:
  - as the per-test administrator, POST /me/client_credentials; POST /oauth2/token
  - decode the token
  - with the token: GET /admin/users
  - with the token: GET /triage/survey_responses
- Assertions:
  - tmi_is_administrator is false and the administrators group is absent from the groups claim (R2, verbatim: claim false; administrators absent from groups claim)
  - the Security Reviewers group is still present in the groups claim
  - GET /admin/users answers 403 (R1)
- Negative assertions:
  - the per-test administrator's interactive token still reaches /admin/users (the restriction is on the service token, not the account)
  - plus the two policy assertions (no 500; documented status only)
- New helpers: framework.DecodeJWTClaims(token) (unverified decode for claim assertions); framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4

**J12-S3 — direct_write is refused for administrator-owned credentials and withheld if the owner later becomes an administrator**

- Priority p0, cost medium, provenance both, requirements: R4, R3
- Existing coverage: weak; action: extend. client_credentials_direct_write_test.go/AdministratorCannotCreateDirectWriteCredential (sound) covers the 400; the later-promotion half was not found.
- Placement: `test/integration/workflows/client_credentials_direct_write_test.go` :: `TestDirectWriteWithheldFromAdministrators_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestDirectWriteWithheldFromAdministrators_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestDirectWriteWithheldFromAdministrators_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
  - [compose] a client credential created with direct_write=true, owned by a non-administrator
- Steps:
  - as administrator, POST /me/client_credentials with direct_write true
  - as administrator, POST /admin/groups/{Administrators}/members for the ordinary user
  - POST /oauth2/token with the user's direct_write credential
  - decode the token
  - with the token: POST /threat_models/{id}/threats
- Assertions:
  - the administrator's request answers 400 (R4: 400 on creation)
  - the token minted after promotion does not carry tmi_direct_write=true (withheld at token issue)
  - the write with that token answers 403
- Negative assertions:
  - no credential was created for the administrator (GET /me/client_credentials shows none with direct_write)
  - the threat model has no new threat
  - plus the two policy assertions (no 500; documented status only)
- New helpers: framework.DecodeJWTClaims(token) (unverified decode for claim assertions); framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4, S3

#### J13: Automation reads and writes threat models with direct_write

Depends on: J12, J6. Tier-qualifying failures: write denial without direct_write (S2), role limits with it (S3), self-event suppression across credential, event bus and webhook delivery (S4).

**J13-S1 — A bot with a direct_write credential writes analysis results into a threat model and the writes are attributed to the credential**

- Priority p0, cost medium, provenance both, requirements: R3, R2
- Existing coverage: weak; action: extend. TestClientCredentialsDirectWrite_Integration/DirectWriteTokenCanWriteSubResource (sound) covers one sub-resource write; bulk writes and audit attribution were not found.
- Placement: `test/integration/workflows/client_credentials_direct_write_test.go` :: `TestDirectWriteAutomationWritesThreatModel_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestDirectWriteAutomationWritesThreatModel_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestDirectWriteAutomationWritesThreatModel_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
  - [compose] a client credential created with direct_write=true, owned by a non-administrator
- Steps:
  - decode the token
  - with the token: GET /threat_models and GET /threat_models/{id}
  - POST /threat_models/{id}/threats/bulk
  - PATCH /threat_models/{id}/metadata/bulk
  - POST a note and an asset
  - as the owning user: GET the collections and GET /threat_models/{id}/audit_trail
- Assertions:
  - tokens from direct_write credentials carry tmi_direct_write=true (R3, verbatim)
  - each write answers its documented success status
  - the owning user reads back every threat, note, asset and metadata key the bot wrote
  - the audit entries for those writes name the service account and carry the credential id (direct_write credential_id=...)
- Negative assertions:
  - the bot's writes are not attributed to the interactive user alone
  - tmi_is_administrator is false in the token
  - plus the two policy assertions (no 500; documented status only)
- Determinism: compare bulk results as sets keyed by id
- New helpers: framework.DecodeJWTClaims(token) (unverified decode for claim assertions)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S4

**J13-S2 — Without direct_write every threat-model write by a service token is refused and nothing changes**

- Priority p0, cost low, provenance both, requirements: R3
- Existing coverage: covered; action: extend. TestClientCredentialsDirectWrite_Integration/PlainTokenStillRejectedByT18 (sound); breadth across write routes not confirmed.
- Placement: `test/integration/workflows/client_credentials_direct_write_test.go` :: `TestPlainServiceTokenCannotWriteThreatModels_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestPlainServiceTokenCannotWriteThreatModels_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestPlainServiceTokenCannotWriteThreatModels_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
  - [compose] a client credential without direct_write, owned by a non-administrator
- Steps:
  - with the plain token: GET /threat_models/{id}
  - POST a threat, POST /threats/bulk, PATCH /metadata/bulk, POST a note, PATCH the threat model
  - as the owning user: GET the threat model and collections
- Assertions:
  - the read answers 200 (the token acts as the creating user for reads)
  - every write answers 403 (R3)
- Negative assertions:
  - the threat model, its collections and its metadata are identical before and after
  - the audit trail has no entry from the service account
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

**J13-S3 — direct_write does not widen access: the bot is limited to its owner's role on each threat model and never reaches /admin**

- Priority p1, cost medium, provenance both, requirements: R3, R1
- Existing coverage: weak; action: extend. DirectWriteDoesNotUnlockAdminRoutes (sound) covers /admin; the per-threat-model role limit was not found.
- Placement: `test/integration/workflows/client_credentials_direct_write_test.go` :: `TestDirectWriteLimitedToOwnerRoles_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestDirectWriteLimitedToOwnerRoles_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestDirectWriteLimitedToOwnerRoles_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a client credential created with direct_write=true, owned by a non-administrator
  - [compose] threat model A where the credential owner is reader, and threat model B the owner cannot access, both owned by the second user via second user: POST /threat_models twice; PATCH A's authorization (reader); established when owner GET A is 200
- Steps:
  - with the direct_write token: GET A; POST a threat to A
  - POST a threat to B; GET B
  - GET /admin/users
- Assertions:
  - GET A answers 200; the write to A answers 403 (writer or owner role still required on each threat model)
  - B is not readable or writable by the bot
  - GET /admin/users answers 403
- Negative assertions:
  - A and B have no new threats (second user reads both back)
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N11

**J13-S4 — Writes made with an addon-linked credential are not echoed to that addon's own subscription but still reach other subscribers**

- Priority p1, cost high, provenance journey, requirements: none
- Existing coverage: missing; action: add. Not found at this boundary. Source is the 2026-09-16 ADR (not in the requirements corpus).
- Placement: `test/integration/workflows/client_credentials_direct_write_test.go` :: `TestAddonLinkedCredentialSuppressesSelfEvents_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestAddonLinkedCredentialSuppressesSelfEvents_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestAddonLinkedCredentialSuppressesSelfEvents_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
  - [compose] a webhook receiver reachable from the test server
  - [compose] an addon with its own webhook subscription (receiver 1) and an unrelated subscription (receiver 2) for the same events via POST /admin/webhooks/subscriptions twice; POST /addons linked to subscription 1; established when both challenges observed
  - [compose] a direct_write credential linked to the addon via addon_id via POST /me/client_credentials with direct_write true and addon_id; established when 201 and the response reports addon_id
- Steps:
  - with the linked credential's token: POST a threat to the threat model
  - wait for receiver 2's delivery
  - as the interactive owner: POST another threat
  - wait for one delivery on each receiver
- Assertions:
  - receiver 2 receives the event for the bot's write
  - both receivers receive the event for the interactive write
- Negative assertions:
  - receiver 1 received no delivery for the bot's write (checked after receiver 2's delivery for the same event has arrived, so absence is not a race)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: framework.WebhookReceiver.WaitForDeliveries with a bounded timeout; the control delivery bounds the negative check; no fixed sleeps
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

#### J14: Automation pushes pre-computed embeddings

Depends on: J12. Tier-qualifying failures: group authorization (S2) and dependency unavailable (S3). The happy path (S1) needs a Timmy-configured server and cannot run on the default PG test server.

**J14-S1 — An embedding automation fetches the provider configuration, ingests embeddings, and deletes them**

- Priority p2, cost high, provenance journey, requirements: none
- Existing coverage: missing; action: add. No workflow test calls /automation/embeddings. An env-gated test must fail, not skip, when the gate is on (a skip in the workflows package is treated as failure by the runner).
- Placement: `test/integration/workflows/embedding_automation_test.go` :: `TestEmbeddingAutomation_Integration/TimmyConfigured`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestEmbeddingAutomation_Integration$' make test-integration-oci   (needs a server with Timmy configured; the default PG test server has none. The test probes GET /automation/embeddings/{id}/config once and runs exactly one of TimmyConfigured (J14-S1) or TimmyUnavailable (J14-S3); it never skips. On `make test-integration` the TimmyUnavailable branch runs.)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
  - [compose] a service account that is a member of embedding-automation via POST /admin/users/automation; POST /admin/groups/{embedding-automation}/members; POST /oauth2/token; established when token response is 200
  - [compose] Timmy and the embedding store are configured on the server under test via run only where the server has Timmy configured (same env gate as timmy_crud_test.go: TIMMY_INTEGRATION_TESTS); established when GET /automation/embeddings/{id}/config answers 200
- Steps:
  - GET /automation/embeddings/{threat_model_id}/config
  - POST /automation/embeddings/{threat_model_id} with vectors of the configured dimension
  - DELETE /automation/embeddings/{threat_model_id}
- Assertions:
  - config answers 200 with model and dimension
  - ingest answers 201
  - delete answers 200
- Negative assertions:
  - the provider API key appears in no response
  - embeddings for other threat models are untouched
  - plus the two policy assertions (no 500; documented status only)
- Determinism: fixed vectors; no call to a live embedding model
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, T2, T4, T5, N8, N4

**J14-S2 — Embedding endpoints are closed to service accounts and users outside embedding-automation**

- Priority p1, cost low, provenance journey, requirements: none
- Existing coverage: missing; action: add. Unit coverage exists in api/authz_middleware_automation_test.go; nothing at this boundary.
- Placement: `test/integration/workflows/embedding_automation_test.go` :: `TestEmbeddingAutomation_GroupRequired_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestEmbeddingAutomation_GroupRequired_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestEmbeddingAutomation_GroupRequired_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
  - [compose] a client credential created with direct_write=true, owned by a non-administrator
- Steps:
  - with the interactive owner's token and with a direct_write service token that is not in embedding-automation: GET config, POST embeddings, DELETE embeddings
- Assertions:
  - every call answers 403
- Negative assertions:
  - no call reaches the Timmy-not-configured path (a 503 here would mean authorization ran after the handler)
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N8

**J14-S3 — With Timmy not configured, embedding endpoints answer 503 for an authorized automation, never 500**

- Priority p2, cost low, provenance journey, requirements: none
- Existing coverage: missing; action: add. Not present at this boundary.
- Placement: `test/integration/workflows/embedding_automation_test.go` :: `TestEmbeddingAutomation_Integration/TimmyUnavailable`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestEmbeddingAutomation_Integration$' make test-integration   (default PG test server, Timmy not configured. Same top-level test as J14-S1: exactly one of the two branches runs per server and neither skips.)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
  - [compose] a service account that is a member of embedding-automation via POST /admin/users/automation; add to embedding-automation; POST /oauth2/token; established when token response is 200
- Steps:
  - GET /automation/embeddings/{threat_model_id}/config
  - POST /automation/embeddings/{threat_model_id}
- Assertions:
  - each call answers 503 service_unavailable with an Error body (dependency unavailable is reported as such)
- Negative assertions:
  - no embedding rows were written
  - plus the two policy assertions (no 500; documented status only)
- New helpers: framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N8, T4, N4

#### J15: Maintain teams and projects

Depends on: J1. Tier-qualifying failures: referential integrity (S2) and tenancy (S3). Low rank; all p2.

**J15-S1 — A user organizes a review under a team and project**

- Priority p2, cost low, provenance journey, requirements: none
- Existing coverage: weak; action: extend. team_crud_test.go (sound), project_crud_test.go (weak: conditional 409 check at :241 can pass vacuously); linking a threat model by project_id was not found.
- Placement: `test/integration/workflows/project_crud_test.go` :: `TestTeamProjectOrganizesThreatModel_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestTeamProjectOrganizesThreatModel_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestTeamProjectOrganizesThreatModel_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
- Steps:
  - POST /teams
  - POST /projects with the team id
  - POST a project note and project metadata
  - PATCH /threat_models/{id} setting project_id
  - GET the project, the team, and the threat model
- Assertions:
  - team and project are created (201) and read back
  - the threat model reports the project_id
  - the note and metadata read back as written
- Negative assertions:
  - the team's other projects (none) and the user's other threat models are unchanged
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S4

**J15-S2 — A team that still has a project cannot be deleted**

- Priority p2, cost low, provenance journey, requirements: none
- Existing coverage: weak; action: extend. project_crud_test.go:241 checks the 409 only conditionally.
- Placement: `test/integration/workflows/project_crud_test.go` :: `TestTeamDeleteWithProjectsRefused_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestTeamDeleteWithProjectsRefused_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestTeamDeleteWithProjectsRefused_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a team with one project via POST /teams; POST /projects; established when both 201
- Steps:
  - DELETE /teams/{id}
  - GET the team and the project
  - DELETE the project, then DELETE the team
- Assertions:
  - the first DELETE answers 409
  - after the project is deleted the team DELETE answers 204
- Negative assertions:
  - team and project are both intact after the refused delete (no cascade; run on Oracle as well, where cascade semantics differ)
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

**J15-S3 — Teams and projects are private to their members**

- Priority p2, cost low, provenance journey, requirements: none
- Existing coverage: missing; action: add. No cross-user case found for teams or projects.
- Placement: `test/integration/workflows/project_crud_test.go` :: `TestTeamProjectTenancy_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestTeamProjectTenancy_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestTeamProjectTenancy_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a team with one project owned by the first user via POST /teams; POST /projects; established when both 201
- Steps:
  - as the second user: GET, PATCH and DELETE the team and the project; list teams and projects
- Assertions:
  - each direct call is refused
  - the second user's lists do not contain the team or the project
- Negative assertions:
  - team and project are unchanged when the owner reads them back
  - plus the two policy assertions (no 500; documented status only)
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N11

#### J16: Register and operate a webhook subscription

Depends on: J1. One tier-qualifying failure (S2: receiver failure and retry). URL and deny-list rules are validation and are pushed down.

**J16-S1 — An administrator registers a webhook, the receiver is challenged, and an event is delivered and recorded**

- Priority p1, cost medium, provenance both, requirements: R38
- Existing coverage: weak; action: extend. webhook_crud_test.go (weak: 11 skip-chained guards) and webhook_delivery_test.go (weak: high-severity fixed sleeps).
- Placement: `test/integration/workflows/webhook_delivery_test.go` :: `TestWebhookRegisterChallengeDeliver_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestWebhookRegisterChallengeDeliver_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestWebhookRegisterChallengeDeliver_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a webhook receiver reachable from the test server
- Steps:
  - POST /admin/webhooks/subscriptions
  - wait for the challenge
  - GET the subscription
  - POST .../test
  - as a user, POST /threat_models
  - wait for the delivery
  - GET /admin/webhooks/deliveries
- Assertions:
  - creation answers 201 and returns a secret
  - secret absent from later reads (R38, verbatim)
  - the receiver gets the challenge and the subscription becomes active
  - the receiver gets one delivery for the threat-model event with a signature that verifies against the secret
  - the delivery is listed as delivered
- Negative assertions:
  - exactly one delivery per event is received (no duplicate)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: WaitForChallenge / WaitForDeliveries with bounded timeouts; replace the fixed 5-10 s sleeps at webhook_delivery_test.go:1026,1066,1083,1179
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

**J16-S2 — A receiver that fails is retried and the delivery record tells the truth**

- Priority p1, cost high, provenance journey, requirements: none
- Existing coverage: weak; action: extend. webhook_delivery_test.go (weak) exercises failure modes with fixed sleeps; retry timing in the test server was not read.
- Placement: `test/integration/workflows/webhook_delivery_test.go` :: `TestWebhookDeliveryRetriesAfterReceiverFailure_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestWebhookDeliveryRetriesAfterReceiverFailure_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestWebhookDeliveryRetriesAfterReceiverFailure_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] an active webhook subscription pointing at the receiver
  - [compose] the receiver fails the next two deliveries with 500 via receiver.SetFailCount(2); established when configuration recorded
- Steps:
  - as a user, POST /threat_models
  - wait until the receiver has seen three attempts
  - GET /admin/webhooks/deliveries/{id}
- Assertions:
  - the third attempt is accepted and the delivery is recorded as delivered with its attempt count
  - the two failed attempts are visible in the delivery record
- Negative assertions:
  - the event payload is identical across attempts (same delivery id)
  - the API call that triggered the event answered 201 regardless of receiver failure
  - plus the two policy assertions (no 500; documented status only)
- Determinism: bounded WaitForDeliveries; the retry backoff must fit the timeout or be configured down for the test server
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

#### J17: Invoke an addon

Depends on: J6, J16. Tier-qualifying failures: object access (S2) and addon service unavailable (S3). object_type and range checks are validation and are pushed down.

**J17-S1 — A user invokes an addon on a threat model object and the addon reports progress to completion**

- Priority p1, cost medium, provenance both, requirements: R39
- Existing coverage: weak; action: extend. webhook_addon_invoke_test.go (weak: fixed 5 s sleep, 9 skip guards) covers end-to-end, async callback and deduplication.
- Placement: `test/integration/workflows/webhook_addon_invoke_test.go` :: `TestAddonInvokeProgressToCompletion_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestAddonInvokeProgressToCompletion_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestAddonInvokeProgressToCompletion_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
  - [compose] a webhook receiver reachable from the test server
  - [compose] an active webhook subscription pointing at the receiver
  - [compose] an addon registered against the subscription, accepting threat_model objects via as administrator, POST /addons with framework.NewAddonFixture(); established when 201
- Steps:
  - as the user, POST /addons/{id}/invoke for the threat model
  - wait for the invocation delivery at the receiver
  - as the addon, POST /webhook-deliveries/{delivery_id}/status with in_progress and status_percent 50, then completed and 100
  - GET the delivery status
- Assertions:
  - invoke answers 202
  - the receiver gets the invocation for the right object
  - each callback answers 200
  - the delivery reports completed with status_percent 100
- Negative assertions:
  - a second identical invoke while the first is in progress does not produce a second delivery (deduplication)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: WaitForDelivery with a bounded timeout; replace the fixed 5 s sleep at webhook_addon_invoke_test.go:124
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S4

**J17-S2 — An addon cannot be invoked on a threat model the invoker cannot access**

- Priority p1, cost low, provenance journey, requirements: none
- Existing coverage: weak; action: extend. TestAddonInvocation_Unauthorized exists in a weak file; what it asserts was not read.
- Placement: `test/integration/workflows/webhook_addon_invoke_test.go` :: `TestAddonInvokeRequiresAccessToObject_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestAddonInvokeRequiresAccessToObject_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestAddonInvokeRequiresAccessToObject_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a threat model owned by the acting user
  - [compose] a webhook receiver reachable from the test server
  - [compose] an active webhook subscription pointing at the receiver
  - [compose] an addon registered against the subscription via as administrator, POST /addons; established when 201
- Steps:
  - as the second user (no access to the threat model), POST /addons/{id}/invoke for it
  - wait for a control delivery triggered by the owner's own invoke
- Assertions:
  - the second user's invoke is refused
  - the owner's invoke answers 202 and is delivered
- Negative assertions:
  - the receiver saw exactly one invocation, the owner's (the control delivery bounds the negative check)
  - plus the two policy assertions (no 500; documented status only)
- Determinism: bounded waits only
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N11

**J17-S3 — When the addon service is unreachable the invocation fails visibly instead of hanging or returning 500**

- Priority p2, cost medium, provenance journey, requirements: none
- Existing coverage: missing; action: add. Not found; the failure threshold and timing in the test server were not read.
- Placement: `test/integration/workflows/webhook_addon_invoke_test.go` :: `TestAddonInvokeReceiverDown_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestAddonInvokeReceiverDown_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestAddonInvokeReceiverDown_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
  - [compose] a webhook receiver reachable from the test server
  - [compose] an active webhook subscription pointing at the receiver
  - [compose] an addon registered against the subscription via as administrator, POST /addons; established when 201
  - [compose] the addon service is down via receiver.Close() after the challenge has completed; established when connection refused on the receiver URL
- Steps:
  - as the user, POST /addons/{id}/invoke
  - poll the delivery status
- Assertions:
  - invoke still answers 202 (acceptance is decoupled from delivery)
  - the delivery status eventually reports failure with its attempts
- Negative assertions:
  - the threat model object is unchanged
  - the subscription is not silently deleted by a single failed invocation
  - plus the two policy assertions (no 500; documented status only)
- Determinism: framework.PollUntil on delivery status with a bounded timeout
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1

#### X: Cross-cutting requirements

**X-S1 — Every REST error uses the closed error vocabulary with a status that agrees with its code; protocol routes use OAuthError**

- Priority p0, cost medium, provenance requirement, requirements: R34
- Existing coverage: weak; action: extend. Individual tests assert individual statuses; no test checks vocabulary membership or status/code agreement as a property. The client's schema validation covers JSON bodies only and lets undocumented statuses through (N1).
- Placement: `test/integration/workflows/error_vocabulary_test.go` :: `TestErrorVocabularyAndStatusAgreement_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestErrorVocabularyAndStatusAgreement_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestErrorVocabularyAndStatusAgreement_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a second authenticated interactive user, unrelated to the first
  - [compose] a threat model owned by the acting user
  - [compose] a client credential without direct_write, owned by a non-administrator
- Steps:
  - provoke one error of each kind on REST routes across domains (threat models, intake, triage, admin, /me): no token (401), wrong role (403), missing resource (404), malformed body (400), malformed id (400), stale version (409), service token on /admin (403), unsupported media type (415), unknown method (405)
  - provoke errors on protocol routes: POST /oauth2/token with a bad grant, POST /oauth2/refresh with an unknown token, POST /oauth2/token with unknown client credentials
- Assertions:
  - error enum membership (R34, verbatim): every REST error body has error and error_description, and error is a member of the closed vocabulary
  - status/code agreement (R34, verbatim): the HTTP status equals the status the API Error Codes page assigns to that code (table transcribed into the test from the wiki, not derived from internal/errcode)
  - every protocol-route error body is an OAuthError, not the REST Error shape
- Negative assertions:
  - no REST route returns an OAuthError body and no protocol route returns a REST Error body (invariant: The REST error code and HTTP status always agree with the documented vocabulary)
  - no error body leaks internal_uuid, SQL text, or a stack trace
  - plus the two policy assertions (no 500; documented status only)
- Determinism: table-driven; each row names operationId, request, expected status, expected code
- New helpers: status-to-code table transcribed from wiki API-Error-Codes.md; raw (non-validating) request helper for malformed bodies and methods
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N2, N11

**X-S2 — Concurrent identical promotions of one survey response create exactly one threat model**

- Priority p0, cost medium, provenance requirement, requirements: R40, R17
- Existing coverage: missing; action: add. Not present. Must run on Oracle too: retry and isolation behavior differ (make test-integration-oci).
- Placement: `test/integration/workflows/concurrency_idempotence_test.go` :: `TestConcurrentCreateThreatModelFromResponse_ExactlyOnce_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestConcurrentCreateThreatModelFromResponse_ExactlyOnce_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestConcurrentCreateThreatModelFromResponse_ExactlyOnce_Integration$' make test-integration-oci)`
- Preconditions:
  - [inject] an interactive administrator
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a user who is a member of Security Reviewers
  - [compose] an active survey
  - [compose] a draft survey response owned by the requester
  - [compose] a submitted survey response
  - [compose] a survey response in ready_for_review
- Steps:
  - fire 8 concurrent POST /triage/survey_responses/{id}/create_threat_model from the reviewer behind a start barrier
  - GET the response
  - as the requester, list threat models
- Assertions:
  - exactly one call answers 201 and the other seven answer 409
  - the response reports review_created with the id returned by the single 201
- Negative assertions:
  - exactly one threat model exists for the response (invariant: A threat model is created at most once per survey response)
  - no call answers 500 or 503 (a retried transaction closure must not surface a serialization failure)
  - no orphan threat model without a linked response exists for the requester
  - plus the two policy assertions (no 500; documented status only)
- Determinism: start barrier so all requests are in flight together; assert on the multiset of statuses, not on which goroutine won
- New helpers: framework.RunConcurrently(n, fn) with a start barrier, collecting status codes; framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N4, S4

**X-S3 — Concurrent writes with the same expected version apply exactly once**

- Priority p1, cost medium, provenance requirement, requirements: R40, R33
- Existing coverage: missing; action: add. Not present. Must run on Oracle too.
- Placement: `test/integration/workflows/concurrency_idempotence_test.go` :: `TestConcurrentVersionedWritesAndLinkConfirm_ExactlyOnce_Integration`
- Run: `TMI_TEST_WORKFLOW_RUN='^TestConcurrentVersionedWritesAndLinkConfirm_ExactlyOnce_Integration$' make test-integration   (Oracle: TMI_TEST_WORKFLOW_RUN='^TestConcurrentVersionedWritesAndLinkConfirm_ExactlyOnce_Integration$' make test-integration-oci)`
- Preconditions:
  - [compose] an authenticated interactive user with a unique identity
  - [compose] a threat model owned by the acting user
- Steps:
  - GET the threat model and note the ETag v
  - fire 8 concurrent PATCHes, each appending a distinct marker to the description, all with If-Match v
  - GET the threat model
  - repeat with 8 concurrent POST /me/identities/link/confirm for one pending-link token
- Assertions:
  - exactly one PATCH answers 200 and seven answer 409 version_mismatch
  - the final version is v+1 and the description holds exactly one marker
  - exactly one confirm succeeds; every other response is 400 (token already consumed) or 409 with error_code identity_already_bound, depending on interleaving, and nothing else
- Negative assertions:
  - no lost update and no double application: the version advanced by exactly one
  - exactly one linked identity exists
  - no call answers 500 or 503
  - plus the two policy assertions (no 500; documented status only)
- Determinism: start barrier; assert on the multiset of statuses
- New helpers: framework.RunConcurrently(n, fn) with a start barrier, collecting status codes; request option to set If-Match
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, N2, S1

**X-S4 — A transaction closure that is retried after a serialization conflict applies its effect once (PostgreSQL)**

- Priority p1, cost medium, provenance requirement, requirements: R40
- Existing coverage: missing; action: add. Oracle twin exists (api/serializable_retry_oracle_test.go, //go:build oracle, run by `TMI_TEST_ORACLE_RUN` / -run OracleIntegration); no PostgreSQL counterpart was found. internal/dbschema/postgres_isolation_integration_test.go (TestInstallPostgresDefaultIsolation_Integration) concerns the default isolation level, judging by its name; it was not read.
- Placement: `api/serializable_retry_integration_test.go` :: `TestSerializableRetryClosureIdempotentIntegration` (//go:build dev || test || integration)
- Run: `make test-integration   (PG api/ phase, selected by '-run Integration'; no per-test filter on PG. Oracle counterpart is the existing test: TMI_TEST_ORACLE_RUN='^TestSerializableRetryOnConflictOracleIntegration$' make test-integration-oci)`
- Preconditions:
  - [inject] a scratch row the test owns via direct GORM insert with a unique name prefix; established when row reads back
  - [compose] two transactions that conflict under SERIALIZABLE via run two WithRetryableGormTransaction closures that read then write the same row, coordinated by channels so the first attempt of one must fail; established when the losing closure's attempt counter exceeds 1
- Steps:
  - run both closures to completion
  - read the row back
- Assertions:
  - both closures return nil
  - the losing closure ran more than once
  - the row reflects each logical operation exactly once (for example a counter incremented by exactly 2)
- Negative assertions:
  - no side effect performed inside a closure (row insert, counter bump) is duplicated by the retry
  - the cross-row invariant checked by the closure holds after both commit
- Determinism: channel barriers, not sleeps, to order the conflicting statements; bounded retry config so a logic error fails fast
- Open assumptions: T1, T3, T6, T7, T8, S5, S7, N1, S2, S3, N3, N9

## 5. Gap map

Both axes describe coverage **at the chosen boundary** (HTTP/WebSocket workflow tests), using the verdicts critique gave to the files it assessed. critique.covers[] is empty, so the mapping of files to journeys and requirements is inferred here from file names, subtest names and term searches; a requirement marked untested may still have unit-tier or unassessed in-package coverage, and the notes say where that is known.

### Journey coverage

| Journey | Status | Existing tests (critique verdict) | Gap |
|---|---|---|---|
| J1 | covered | oauth_flow_test.go, identity_link_test.go, step_up_round_trip_test.go, step_up_oauth_round_trip_test.go (all sound) | R6 absolute lifetime, R8, R13 audit row, cross-user pending link not found. |
| J2 | covered | survey_crud_test.go (sound) | Archive not found; the delete-with-responses 409 lives in a subtest named Cleanup_DeleteSurvey. |
| J3 | covered | survey_response_workflow_test.go (sound) | Role boundaries (R22) and is_confidential immutability (R19) not found. |
| J4 | missing | survey_response_workflow_test.go covers triage list/get/ready_for_review and reviewer-group access | create_threat_model, the journey's outcome, is never called at this boundary. |
| J5 | missing | none | security_reviewer does not appear in the workflow suite. |
| J6 | covered | threat_model_crud_test.go, diagram_crud_test.go, tier2_features/cross_user_authorization_test.go, subresource_tenancy_test.go, alias_test.go (sound); asset_crud_test.go, document_crud_test.go, tier3_edge_cases/cascade_deletion_test.go, note/subresource timestamp tests (weak) | No If-Match, rollback, owner-precedence or previous-owner cases. |
| J7 | missing | none | needs_revision and revision_notes do not appear in the workflow suite. |
| J8 | missing | diagram_crud_test.go covers the REST session endpoints only | No ticket request and no WebSocket connection anywhere in the suite; wstest/ is manual. |
| J9 | weak | content_provider_test.go (weak: 11 skip guards, 4 assertions) | By the conventions reading it is covered-but-unassessed: api/content_oauth_integration_test.go and three api/*_delegated_integration_test.go files exist and critique did not assess them. |
| J10 | covered | user_operations_test.go, admin_promotion_test.go, client_credentials_test.go, ownership_transfer_test.go (sound) | Membership-to-triage effect not found; quota coverage incidental. |
| J11 | covered | settings_crud_test.go, step_up_round_trip_test.go, secret_rotation_test.go (sound); admin_audit_query_test.go, audit_alert_sink_test.go (weak: fixed sleeps) | Static/bootstrap 409 not found. |
| J12 | covered | client_credentials_test.go, client_credentials_direct_write_test.go (sound) | Token claims are never decoded. |
| J13 | covered | client_credentials_direct_write_test.go (sound) | Bulk writes, audit attribution, per-model role limit, self-event suppression not found. |
| J14 | missing | none | No /automation/embeddings call in the suite; unit coverage in api/authz_middleware_automation_test.go. |
| J15 | weak | team_crud_test.go (sound); project_crud_test.go (weak: vacuous 409 check) | No tenancy case. |
| J16 | weak | webhook_crud_test.go (weak: skip chains); webhook_delivery_test.go (weak: fixed 5-10 s sleeps, high severity) |  |
| J17 | weak | addon_crud_test.go (sound); webhook_addon_invoke_test.go (weak: fixed 5 s sleep, 9 skip guards) |  |

Suite-level finding outside the journey set: `test/integration/workflows/timmy_query_pipeline_test.go` is the one file critique rated **misleading** (unconditional t.Skip at line 64). Timmy chat is among the 16 operations no approved journey covers, so it has no row above, but it outranks every absence below.

### Requirements coverage

| Requirement | Status | Planned scenarios | Note |
|---|---|---|---|
| R1 | covered | J10-S2, J12-S2, J13-S3 | TestClientCredentialsDeniedOnAdminRoutes; breadth over every sub-area unconfirmed. |
| R2 | untested | J12-S1, J12-S2, J13-S1 | No workflow test inspects tmi_is_administrator or the groups claim. |
| R3 | covered | J13-S1, J13-S2, J13-S3, J12-S3 | DirectWriteTokenCanWriteSubResource, PlainTokenStillRejectedByT18. |
| R4 | weak | J12-S3 | 400 on creation covered; withholding after later promotion not found. |
| R5 | weak | J12-S1 | List subtests exist; a secret-absence assertion was not confirmed. |
| R6 | untested | J1-S1, J1-S6 | Refresh covered; absolute lifetime not found. |
| R7 | covered | J1-S1 (positive only) | Rejection cases pushed down to unit tier. |
| R8 | untested | J1-S5 | Needs a second provider; none in the test server. |
| R9 | weak | J1-S4 | Stale path proven on an admin write only; identity routes and the CCG 403 not exercised. |
| R10 | contradicted | J1-S2, J1-S3 | Conflict C2 (204 versus 201). Reuse 400 is covered; cross-user 404 and UUID-mismatch 403 not found. |
| R11 | covered | J1-S3, X-S3 | Callback-path rejection covered; note the identifier is in error_code, with error = conflict. |
| R12 | contradicted | J1-S4 | Conflict C3 (422 on primary unlink has no handler branch and no documented response). |
| R13 | untested | J1-S2 | No audit-row assertion in identity_link_test.go. |
| R14 | covered | J3-S2, J7-S2 | SubmitterCannotSelfApproveViaIntake. |
| R15 | untested | J4-S3, J7-S1 | No submit-from-wrong-state case found; matrix pushed down. |
| R16 | untested | J7-S1 (positive only) | Validation; pushed down to unit tier. |
| R17 | untested | J4-S1, J4-S3, X-S2 | create_threat_model is never called in the workflow suite; unit tests exist in api/. |
| R18 | untested | none (guard only) | Non-enforcement statement; nothing to assert. |
| R19 | untested | J3-S1 (negative assertion) | No mutation attempt found. |
| R20 | weak | J2-S1, J2-S2 | 409 on delete asserted inside a cleanup-named subtest; archive not found. |
| R21 | covered | J4-S2, J7-S2, J10-S1 | TriageDeniedToSubmitter, ConfidentialResponse_TriageByCPROnly; administrator no-bypass unconfirmed. |
| R22 | untested | J3-S3 | No writer/reader subtests for survey responses. |
| R23 | covered | J6-S1, J6-S3 | tier2_features/cross_user_authorization_test.go. |
| R24 | untested | J6-S3 | Owner-precedence case not found. |
| R25 | weak | J6-S4 | Transfer endpoints covered; previous-owner retention on owner change not found. |
| R26 | untested | none (unit tier) | Validation; pushed down. |
| R27 | weak | J6-S1 (negative assertion) | TestProhibitedFieldRejection and TestTimestampIntegrity live in a weak file (1100 ms sleeps). |
| R28 | untested | J1-S1 | internal_uuid is used for DB lookups in tests; no assertion that it is absent from API responses. |
| R29 | untested | J8-S1, J8-S2 | No ticket request in the suite. |
| R30 | untested | J8-S1, J8-S3 | No WebSocket traffic in the suite. |
| R31 | unobservable | none | 90 s idle close; no clock control at the boundary. |
| R32 | untested | J8-S4 | Sessions are started by the owner only. |
| R33 | contradicted | J6-S2, J5-S1, X-S3 | Conflict C1 (428 half). The 409 half is untested: no If-Match in the suite. |
| R34 | weak | X-S1 | Per-test status checks only; no vocabulary or agreement property; client validation passes undocumented statuses. |
| R35 | covered | J10-S3 | admin_promotion_test.go; skipped on Oracle while a non-test administrator exists. |
| R36 | untested | J6-S1 (one round trip) | Canonicalization pushed down. |
| R37 | untested | none (unit tier) | Enum validation pushed down. |
| R38 | weak | J16-S1 | webhook_crud_test.go is weak; URL rules pushed down. |
| R39 | weak | J17-S1 | webhook_addon_invoke_test.go is weak; range rules pushed down. |
| R40 | untested | X-S2, X-S3, X-S4 | No PostgreSQL retry test; Oracle twin exists but was not assessed by critique. Retry itself is unobservable over HTTP. |
| R41 | weak | J9-S1, J9-S2, J9-S3 | Workflow file weak and failed_refresh absent; in-package tests exist but were not assessed. |
| R42 | dropped | none | Dropped at the gate. |

### Priority order (contradicted > misleading > untested > missing > weak)

| Rank | Class | Item | Detail |
|---|---|---|---|
| 1 | contradicted | R33 / C1 | Wiki says a missing If-Match returns 428; code and spec return it only when server.require_if_match is true (default false). Touches J6-S2, J5-S1, X-S1, X-S3. |
| 2 | contradicted | R10 / C2 | Wiki says the first confirm returns 204; the spec documents 201 and identity_link_test.go asserts 201. Touches J1-S2, X-S3. |
| 3 | contradicted | R12 / C3 | Wiki says unlinking the primary identity returns 422; deleteMyIdentity documents no 422 and the handler has no primary branch. Touches J1-S4. |
| 4 | contradicted | (no R) / C4 | 2026-03-14 design says ReviewedBy becomes the threat model's security reviewer; api/survey_handlers.go:1437 set SecurityReviewer nil; resolved per #1301 (promoter is the default reviewer). Touches J4-S1, J5-S1. |
| 5 | contradicted | (no R) / C5 | 2026-09-16 ADR names POST /admin/automation_accounts; the spec path is POST /admin/users/automation. Touches J12-S1, J14-S1, J14-S3. |
| 6 | misleading | timmy_query_pipeline_test.go | Unconditional t.Skip at :64 (TestDecomposerIntegration can never fail). Maps to no approved journey; suite-level finding. |
| 7 | untested | R6, R8, R13, R28 (J1, critical) | Absolute session lifetime, second-IdP 409, link audit row, internal_uuid never exposed. |
| 8 | untested | R17 (J4, critical) | create_threat_model 409-not-ready, 409-duplicate, review_created: never called at the boundary. |
| 9 | untested | R40 (cross-cutting, approved) | No exactly-once-under-concurrency test and no PostgreSQL forced-retry test. |
| 10 | untested | R29, R30, R32 (J8) | WebSocket ticket single-use and expiry, update_vector conflict handling, reader cannot modify. |
| 11 | untested | R2 (J12) | Service-token claims are never inspected. |
| 12 | untested | R22, R19, R15 (J3/J4) | Survey-response roles, is_confidential immutability, re-submit from review_created. |
| 13 | untested | R24 (J6) | Owner field precedence over the authorization list. |
| 14 | missing | J4 | Outcome step (create_threat_model) absent. |
| 15 | missing | J5 | Reviewer assignment absent. |
| 16 | missing | J7 | Return-for-revision absent. |
| 17 | missing | J8 | Real-time exchange absent. |
| 18 | missing | J14 | Embedding automation absent. |
| 19 | weak | R34 / X-S1 | No vocabulary or status-agreement property; client validation allows undocumented statuses. |
| 20 | weak | J16, J17, J9, J15 | Fixed sleeps and skip-chained subtests (webhook_delivery, webhook_addon_invoke, webhook_crud, content_provider, project_crud). |
| 21 | weak | R4, R5, R9, R20, R25, R27, R38, R39, R41 | Partial coverage as noted in the requirements table. |

### conventions versus critique: which tests are integration tests

conventions and critique disagree about which tests are integration tests. conventions classifies in-package tests as integration tests when the file is `*_integration_test.go` with `//go:build dev || test || integration` and the function name contains `Integration`, in api/, internal/dbschema and internal/worker (the task brief says about 40; a read-only count found 19 files named `*_integration_test.go` in those three directories and 39 test files under api/, internal/, auth/ and cmd/ that declare a `Test...Integration` function), plus the HTTP workflow tests. critique assessed only test/integration/workflows/** and test/e2e/platform/** (57 files, one of them under test/integration/manual). Neither side is adopted here. Consequences are shown both ways: under the critique reading J9 is weak and R40 and R41 have no assessed coverage; under the conventions reading J9 and R41 have unassessed in-package coverage (api/content_oauth_integration_test.go, api/*_delegated_integration_test.go) and R40 has an Oracle-only in-package test (api/serializable_retry_oracle_test.go). Two further facts bear on it: the PG runner's package list is `./api/... ./internal/dbschema/...`, so internal/worker's `Integration` tests are not run by `make test-integration` at all; and the `-run Integration` filter applies only to that in-package phase, while the workflows package runs unfiltered.

## 6. Risks and assumptions

Discovery was read-only, so none of these was proven. Each rides in the `open_assumptions` of the scenarios it bears on, to be confirmed on the build phase's first run. T and S entries are the topology and state contracts' own assumptions, verbatim; N entries were found during synthesis.

| Id | Source | Claim | Why unconfirmed / what was found | Scenarios |
|---|---|---|---|---|
| T1 | topology | Local integration runs go through make dev-up CLUSTER=docker-desktop, which builds images and applies platform and overlay manifests via scripts/devenv.py | Runner docstring (scripts/run-integration-tests.py:15-26) says the opposite for the PG target: it is self-contained and does not require `make dev-up`. Only the OCI target needs `make dev-up DB=oracle`. Confirm on first run. | 59 |
| T2 | topology | Extractor and chunk-embed are deployed only through the controller from TMIComponent resources, not directly | Not read in full; outside the chosen boundary. | 3 |
| T3 | topology | Server does not require NATS to boot (wireExtractionNATS opens it only when TMI_NATS_URL is set) | The test server's visible `docker run` arguments do not pass TMI_NATS_URL; secrets.env was not read. Whether the test server talks to NATS is undetermined. | 59 |
| T4 | topology | Embedding/LLM provider is an external OpenAI-compatible API configured via settings | Provider config keys were not located. | 2 |
| T5 | topology | Component ports for controller, extractor, chunk-embed are not externally listened on | Listener code not verified. | 2 |
| T6 | topology | Docker Compose is not used; Kubernetes is the only multi-service stack | The PG integration runner uses plain `docker run` containers, not Kubernetes; no compose file either. | 59 |
| T7 | topology | Oracle path requires an external ADB and wallet and is out of scope for local standup | scripts/oci-env.sh not inspected. | 59 |
| T8 | topology | Exact line numbers in evidence are approximate for files only partially read | Targeted excerpts only. | 59 |
| S1 | state | Truncate is limited to the whitelisted tables in framework validTableNames, which omits some tables (settings, audit, timmy, linked identities) | List compared with models by name only. | 5 |
| S2 | state | No SQL migrations exist; GORM AutoMigrate is the only schema source | No migrations directory found; not exhaustively searched. | 4 |
| S3 | state | Direct-written rows must satisfy domain invariants (owner role, single identity per provider_user_id) that the DB does not enforce | Derived from the docs contract, not tested. | 8 |
| S4 | state | DELETE is supported for threat models via the REST API | Not verified in the OpenAPI spec for every entity. | 12 |
| S5 | state | testdb and framework run against Oracle too, with dialect differences handled | Only database_oracle.go and the dialect field were seen; not run. | 59 |
| S6 | state | dbtool seed import is idempotent on rerun | Only idempotency helpers were seen. No scenario in this plan relies on dbtool seed import; carried so it is not lost. | 1 |
| S7 | state | Redis and NATS state is not cleaned between tests automatically | Cleanup helpers not fully read. | 59 |
| N1 | synthesis | The framework client's OpenAPI response validation does not reject undocumented status codes | test/integration/spec/openapi_validator.go builds no openapi3filter.Options, and kin-openapi v0.153.0 validate_response.go:53-55 returns nil for an undocumented status unless IncludeResponseStatus is set; non-JSON responses are skipped entirely. A new AssertDocumentedStatus helper is required. | 59 |
| N2 | synthesis | The PG test server runs with server.require_if_match unset (default false) | config-test.yml has no such key and the runner's visible env does not set TMI_REQUIRE_IF_MATCH; secrets.env was not read. If true, 428 if_match_required is unobservable at this boundary. | 4 |
| N3 | synthesis | On the OCI target the api/ phase runs `go test ./api/...` without -tags=test | scripts/run-integration-tests.py run_oci builds the command without -tags; files tagged `//go:build dev || test || integration` may not be compiled into that phase unless oci-env.sh sets GOFLAGS. Undetermined. | 4 |
| N4 | synthesis | POST /admin/groups/{group_id}/members accepts the built-in reviewer groups | Existing tests add reviewers by direct SQL (newReviewerClient). If the API refuses built-in groups, fall back to that helper (inject). | 14 |
| N5 | synthesis | A second identity provider can be made available to produce a same-email login under a different (provider, provider_user_id) | The test server enables only the tmi provider; api/testhelpers.NewStubOAuthProvider exists for in-package tests. Whether it can drive this case was not determined. | 1 |
| N6 | synthesis | Refresh tokens live in Redis with value userID|sessionCreatedAtUnix|authTimeUnix, so an aged session or a stale auth_time can be injected | Read from auth/service.go:376 and :448 (key refresh_token:{token}) and the technique in step_up_round_trip_test.go; not executed. | 4 |
| N7 | synthesis | WebSocket tickets are stored in Redis under ws_ticket:{ticket} with a 30 s TTL and consumed with GETDEL | Read from api/ticket_store_redis.go and api/ws_ticket_handler.go; the test server is assumed to use the Redis store, not the in-memory one. | 2 |
| N8 | synthesis | Timmy is not configured in the PG test server, so /automation/embeddings handlers answer 503 | Handler code returns ServiceUnavailable when the Timmy runtime is nil; the authorization gate is assumed to run before the handler. | 3 |
| N9 | synthesis | The PG target has no per-test filter for the api/ phase | TMI_TEST_WORKFLOW_RUN narrows the workflow phase (and skips api/) on PG; TMI_TEST_HTTP_RUN and TMI_TEST_ORACLE_RUN are read only by the OCI target. | 4 |
| N10 | synthesis | WebSocket message names and fields follow api-schema/tmi-asyncapi.yml (diagram_operation, state_correction, operation_rejected, requires_resync, update_vector) | Names taken from requirement R30 and a term search of the AsyncAPI file; payload shapes not read. | 3 |
| N11 | synthesis | Exact denial status (403 versus 404) for a principal with no access is pinned from the OpenAPI spec at build time | Each assertion must name exactly one status; the existing suite's habit of accepting 403 or 404 interchangeably is a critique finding. | 11 |

### Doc/code conflicts (listed, not adjudicated)

Nothing was executed, so each conflict is stated with both readings and `verdict: undetermined`. Disposition (step 8, maintainer decision 2026-12-04): all five are tracked in one grouped issue, #1301.

**C1** (requirement: R33; authority: normative (wiki API Error Codes, corpus D13); verdict: undetermined)

- Document: wiki API-Error-Codes.md:62 lists `if_match_required | 428 | The If-Match header is missing` with no condition; R33 restates it as `a missing header 428 if_match_required`.
- Code: api/optimistic_locking.go:132-142 returns 428 only when RequireIfMatch() is true, otherwise sets Deprecation/Warning headers and lets the write proceed; config-reference.md:139 gives server.require_if_match default false (static); api-schema/tmi-openapi.json:13153 says 428 is returned only when the flag is flipped (planned for a future release).
- Reading A (document stale): The wiki describes the end state of a staged rollout and omits the flag.
- Reading B (code defect): The rollout was meant to have completed and the flag default was never flipped.
- Touches: J6-S2, J5-S1, X-S1, X-S3

**C2** (requirement: R10; authority: normative (wiki Identity Linking, corpus D3); verdict: undetermined)

- Document: wiki Identity-Linking.md:100 says the confirm step `Returns 204 No Content`; R10's acceptance criterion is `204 on first confirm`.
- Code: api-schema/tmi-openapi.json documents 201 (and no 204) for confirmIdentityLink; test/integration/workflows/identity_link_test.go:188 asserts 201.
- Reading A (document stale): The endpoint was changed to return the created link and the wiki was not updated.
- Reading B (code defect): The specified contract is 204 and the implementation, spec and test drifted together.
- Touches: J1-S2, X-S3

**C3** (requirement: R12; authority: normative (wiki Identity Linking, corpus D3); verdict: undetermined)

- Document: wiki Identity-Linking.md:150 and :163 say the primary identity cannot be unlinked and the attempt returns 422.
- Code: api/my_identities_handlers.go:119-197 (DeleteMyIdentity) has no primary-identity branch and no 422; it deletes from the linked-identity store and maps not-found to 404. GET /me/identities returns the primary identity without an id (:107), and deleteMyIdentity documents no 422 in the spec.
- Reading A (document stale): The primary identity is not addressable by DELETE /me/identities/{id}, so the 422 case cannot arise and the wiki describes an earlier design.
- Reading B (code defect): A guard and a documented 422 were intended and are missing; an id that resolves to the primary identity would get 404 instead.
- Touches: J1-S4

**C4** (requirement: none in corpus; authority: unrated (design spec not in the requirements corpus); verdict: resolved per #1301, Reading B)

- Document: docs/superpowers/specs/2026-03-14-create-threat-model-from-survey-design.md (Step 5, line 147): `if ReviewedBy is set on the response, set as TM SecurityReviewer`, then apply the security reviewer rule.
- Code: api/survey_handlers.go:1437 builds the threat model with `SecurityReviewer: nil`. Resolved per #1301: promotion now defaults the security reviewer to the promoting triager (the caller), not ReviewedBy.
- Reading A (document stale): Assignment was deliberately moved to second triage (J5) and the design document predates that.
- Reading B (code defect): The reviewer who promotes the response should become the security reviewer and the mapping was dropped.
- Touches: J4-S1, J5-S1

**C5** (requirement: none in corpus; authority: unrated (ADR not in the requirements corpus); verdict: undetermined)

- Document: docs/superpowers/specs/2026-09-16-adr-client-credential-addon-link.md:39 refers to `POST /admin/automation_accounts`.
- Code: api-schema/tmi-openapi.json:61193 defines the path as `/admin/users/automation` (operationId createAutomationAccount).
- Reading A (document stale): The ADR used a working name for the endpoint.
- Reading B (code defect): The ADR records the decided path and the spec diverged.
- Touches: J12-S1, J14-S1, J14-S3

### Could not be determined

- Whether the PG test server sets server.require_if_match (secrets.env not read); assumed default false (N2).
- Whether a second identity provider can be driven for R8 (N5).
- Whether the OCI api/ phase compiles `dev || test || integration`-tagged files (no -tags in the command) (N3).
- Whether POST /admin/groups/{id}/members accepts built-in reviewer groups (N4).
- Whether the test server connects to NATS (TMI_NATS_URL not in the visible docker arguments) (T3).
- Exact 403-versus-404 denial status for several tenancy assertions; to be pinned from the spec, one status each (N11).
- Whether removing the assigned security reviewer from the authorization list is rejected or silently corrected (J5-S2).
- WebSocket message payload shapes and how a refused upgrade is signaled (N10).
- Webhook retry backoff and addon failure threshold in the test server (J16-S2, J17-S3).
- How to get a Timmy-configured server under a make target for J14-S1; on the default PG test server only J14-S3 can run, and the two are mutually exclusive on any one server.
- What the unassessed in-package integration tests actually assert (not read); critique.covers[] is empty, so every journey-to-test mapping in the gap map is this synthesis's inference from file and subtest names.

## 7. Emission

- Scenario set: docs/superpowers/plans/2026-12-04-integration-scenarios.json (contract_version 1.0.0; conforms structurally to scenario.schema.json; extra top-level keys doc_code_conflicts, gap_map, assumptions, pushed_down, unobservable, outside_boundary, conventions_critique_disagreement, undetermined, unsupported; extra per-scenario key existing_coverage).
- This document: docs/superpowers/plans/2026-12-04-integration-test-plan.md.
- Both were generated from one data source (gen/phase6_build.py in the same directory), so counts and ids agree by construction.
- The maintainer chose to commit this plan under docs/superpowers/plans/ and to track the conflicts in #1301 (2026-12-04).

### Files the build phase would touch

- `api/content_oauth_integration_test.go`
- `api/second_idp_same_email_integration_test.go`
- `api/serializable_retry_integration_test.go`
- `test/integration/workflows/admin_groups_access_test.go`
- `test/integration/workflows/admin_promotion_test.go`
- `test/integration/workflows/client_credentials_direct_write_test.go`
- `test/integration/workflows/client_credentials_test.go`
- `test/integration/workflows/concurrency_idempotence_test.go`
- `test/integration/workflows/content_provider_test.go`
- `test/integration/workflows/diagram_collaboration_ws_test.go`
- `test/integration/workflows/embedding_automation_test.go`
- `test/integration/workflows/error_vocabulary_test.go`
- `test/integration/workflows/identity_link_test.go`
- `test/integration/workflows/oauth_flow_test.go`
- `test/integration/workflows/optimistic_locking_test.go`
- `test/integration/workflows/ownership_transfer_test.go`
- `test/integration/workflows/project_crud_test.go`
- `test/integration/workflows/restore_rollback_test.go`
- `test/integration/workflows/security_reviewer_assignment_test.go`
- `test/integration/workflows/settings_crud_test.go`
- `test/integration/workflows/step_up_round_trip_test.go`
- `test/integration/workflows/survey_crud_test.go`
- `test/integration/workflows/survey_response_roles_test.go`
- `test/integration/workflows/survey_response_workflow_test.go`
- `test/integration/workflows/threat_model_review_workflow_test.go`
- `test/integration/workflows/tier2_features/cross_user_authorization_test.go`
- `test/integration/workflows/triage_promote_workflow_test.go`
- `test/integration/workflows/triage_revision_workflow_test.go`
- `test/integration/workflows/webhook_addon_invoke_test.go`
- `test/integration/workflows/webhook_delivery_test.go`

### New helpers needed

- a second stub provider registration for the in-process server, if NewStubOAuthProvider cannot serve two providers
- framework WebSocket client (gorilla/websocket is already an indirect dependency of the test module): Dial with ticket, Send, WaitForMessage(type, timeout)
- framework helper to expire a ws_ticket key
- framework helper to mint a stale-auth_time or aged-session token by writing a refresh token to Redis (generalize step_up_round_trip_test.go)
- framework.AddGroupMemberViaAPI(adminClient, groupID, userID) with t.Cleanup removal
- framework.AssertDocumentedStatus (N1)
- framework.DecodeJWTClaims(token) (unverified decode for claim assertions)
- framework.RunConcurrently(n, fn) with a start barrier, collecting status codes
- helper enumerating /admin/* operations from the loaded OpenAPI spec
- raw (non-validating) request helper for malformed bodies and methods
- request option to set If-Match
- request option to set If-Match from a prior response's ETag
- status-to-code table transcribed from wiki API-Error-Codes.md
- stub provider switch for refresh failure, if not already present

