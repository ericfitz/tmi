# TMI user journeys

Generated 2026-12-04 for `ericfitz/tmi` at commit `b3ca6566` by the estack `test-integration:integration-test-plan` workflow (`discover:journeys`), then edited and confirmed by the maintainer at the human gate.

Downstream tools (Arazzo workflow generation, integration test planning) read this file. The JSON block at the end is the machine-readable source; the sections above render it.

Surface coverage: 319 of 335 operations covered by 17 journeys.

## Summary

| Rank | Journey | Actor | Depends on | Criticality |
| ---- | ------- | ----- | ---------- | ----------- |
| 1 | J1: Sign in, keep the session, and link identities | interactive user | none | critical |
| 2 | J2: Administer intake surveys | administrator | J1 | high |
| 3 | J3: Requester completes and submits a survey response | requester | J1, J2 | critical |
| 4 | J4: First triage: promote a response to security review | security reviewer | J3 | critical |
| 5 | J5: Second triage: prioritize the review and reassign the reviewer | security reviewer | J4 | high |
| 6 | J6: Security reviewer reviews, adds, and edits the threat model | security reviewer | J4, J5 | critical |
| 7 | J7: First triage: return a response for revision | security reviewer, requester | J3 | high |
| 8 | J8: Edit a diagram collaboratively in real time | collaborator | J6 | high |
| 9 | J9: Attach a document from a delegated content provider | security reviewer, requester | J1, J6 | medium |
| 10 | J10: Administer users, groups, quotas, and access | administrator | J1 | high |
| 11 | J11: Administer system settings, audit logs, and monitoring | administrator | J1 | medium |
| 12 | J12: Provision automation credentials and obtain a token | administrator, security reviewer, automation account | J1 | high |
| 13 | J13: Automation reads and writes threat models with direct_write | automation account | J12, J6 | high |
| 14 | J14: Automation pushes pre-computed embeddings | automation account | J12 | low |
| 15 | J15: Maintain teams and projects | user | J1 | low |
| 16 | J16: Register and operate a webhook subscription | administrator | J1 | low |
| 17 | J17: Invoke an addon | user, addon service | J6, J16 | low |

## J1: Sign in, keep the session, and link identities

- **Actor:** interactive user
- **Rank:** 1 (critical)
- **Depends on:** none
- **Entry point:** `GET /oauth2/providers; GET /oauth2/authorize; POST /oauth2/token; POST /oauth2/refresh; POST /oauth2/revoke; POST /me/identities/link/start`

A user discovers providers, signs in with OAuth 2.0 PKCE (tmi provider, login_hint in dev), receives an access token and HttpOnly cookies, refreshes and revokes the session, and can step up authentication or link a second identity provider. Outcome: an authenticated session whose JWT sub is the provider user id; a second-IdP login with an unlinked same-email account is rejected with 409. Identity linking is folded in here because the user dropped it as a standalone journey.

Why it matters: Every other journey requires an authenticated session.

Requirements:

- R6: Access tokens live 1 hour, refresh tokens 7 days, and the absolute session lifetime (7 days) is enforced at refresh-token rotation; past it, refresh fails.
- R7: PKCE (S256 only) is mandatory for all OAuth authorization-code flows.
- R8: A second-IdP login with the same email but no linked identity must be rejected with 409; identity resolution is exact (provider, provider_user_id).
- R9: Starting and confirming an identity link requires an interactive JWT with auth_time within 5 minutes (step-up fresh), else 401; service-account tokens get 403.
- R10: The pending-link token is one-time: a second confirm returns 400; a pending link visible to another user returns 404; a JWT UUID mismatch on confirm returns 403.
- R11: A (provider, provider_user_id) already bound to any TMI account must be rejected with 409 identity_already_bound; accounts are never merged.
- R12: The primary identity cannot be unlinked (422); unlinking requires step-up freshness and ownership (404 otherwise).
- R13: Identity link complete/failed/rejected/unlink events must be written to system_audit_entries.
- R28: The JWT sub claim always contains provider_user_id, never internal_uuid, and internal_uuid never appears in API responses.

Operations (29): `authorizeOAuthProvider`, `confirmIdentityLink`, `deleteMyIdentity`, `exchangeOAuthCode`, `getAuthProviders`, `getCurrentUser`, `getCurrentUserProfile`, `getCurrentUserSessions`, `getJWKS`, `getOAuthAuthorizationServerMetadata`, `getOAuthProtectedResourceMetadata`, `getOpenIDConfiguration`, `getPendingIdentityLink`, `getProviderGroups`, `getSAMLMetadata`, `getSAMLProviders`, `handleOAuthCallback`, `initiateSAMLLogin`, `introspectToken`, `listMyIdentities`, `listSAMLUsers`, `logoutCurrentUser`, `processSAMLLogout`, `processSAMLLogoutPost`, `processSAMLResponse`, `refreshToken`, `revokeToken`, `startIdentityLink`, `stepUpAuthenticate`

Evidence:

- `wiki:API-Workflows.md:12`
- `wiki:Authentication.md:56`
- `wiki:Authentication.md:434`
- `wiki:Identity-Linking.md:9`
- `docs/superpowers/specs/2026-05-09-step-up-and-admin-audit-design.md#Architecture`
- `api-schema/tmi-openapi.json:16085`
- `api-schema/tmi-openapi.json:16272`
- `api-schema/tmi-openapi.json:70577`

## J2: Administer intake surveys

- **Actor:** administrator
- **Rank:** 2 (high)
- **Depends on:** J1 (Sign in, keep the session, and link identities)
- **Entry point:** `POST /admin/surveys; PATCH /admin/surveys/{survey_id}`

An administrator creates a survey (SurveyJS definition, version, settings, field mappings), activates it so it appears in intake, edits or inactivates it, archives it (read-only), and deletes it only while it has no responses (409 otherwise). Outcome: active surveys are listed to requesters.

Why it matters: No active survey means no intake; precondition of the whole survey-to-review pipeline.

Requirements:

- R20: A survey with responses cannot be deleted (409); archived surveys are read-only; only active surveys appear in intake.

Operations (14): `bulkCreateAdminSurveyMetadata`, `bulkReplaceAdminSurveyMetadata`, `bulkUpsertAdminSurveyMetadata`, `createAdminSurvey`, `createAdminSurveyMetadata`, `deleteAdminSurvey`, `deleteAdminSurveyMetadataByKey`, `getAdminSurvey`, `getAdminSurveyMetadata`, `getAdminSurveyMetadataByKey`, `listAdminSurveys`, `patchAdminSurvey`, `updateAdminSurvey`, `updateAdminSurveyMetadataByKey`

Evidence:

- `wiki:Surveys-and-Intake.md:13`
- `wiki:Surveys-and-Intake.md:55`
- `api-schema/tmi-openapi.json:45079`

## J3: Requester completes and submits a survey response

- **Actor:** requester
- **Rank:** 3 (critical)
- **Depends on:** J1 (Sign in, keep the session, and link identities), J2 (Administer intake surveys)
- **Entry point:** `GET /intake/surveys; POST /intake/survey_responses; PATCH /intake/survey_responses/{id} (/status submitted)`

A requester lists active surveys, creates a response (optionally confidential, which is fixed at creation), saves answers as a draft, resumes, and submits. Outcome: status moves draft to submitted (409 unless draft or needs_revision); intake can set status only to draft or submitted (400 otherwise); the matching reviewer group is added to the response ACL.

Why it matters: Entry point of the business process: the intake of review requests.

Requirements:

- R14: Survey response intake callers may set /status only to draft or submitted; other targets return 400 invalid_input.
- R15: Submitting a response is allowed only from draft or needs_revision; otherwise 409.
- R19: is_confidential can be set only at response creation and is read-only afterwards.
- R20: A survey with responses cannot be deleted (409); archived surveys are read-only; only active surveys appear in intake.
- R22: Survey responses use owner/writer/reader roles: owner may delete, writer may edit and submit while draft/needs_revision, reader may only view.
- R33: Optimistic locking: REST writes send If-Match; a stale version returns 409 version_mismatch, a missing header 428 if_match_required.

Operations (18): `bulkCreateIntakeSurveyResponseMetadata`, `bulkReplaceIntakeSurveyResponseMetadata`, `bulkUpsertIntakeSurveyResponseMetadata`, `createIntakeSurveyResponse`, `createIntakeSurveyResponseMetadata`, `deleteIntakeSurveyResponse`, `deleteIntakeSurveyResponseMetadataByKey`, `getIntakeSurvey`, `getIntakeSurveyResponse`, `getIntakeSurveyResponseMetadata`, `getIntakeSurveyResponseMetadataByKey`, `getIntakeSurveyResponseTriageNote`, `listIntakeSurveyResponseTriageNotes`, `listIntakeSurveyResponses`, `listIntakeSurveys`, `patchIntakeSurveyResponse`, `updateIntakeSurveyResponse`, `updateIntakeSurveyResponseMetadataByKey`

Evidence:

- `wiki:Surveys-and-Intake.md:61`
- `wiki:Surveys-and-Intake.md:67`
- `docs/superpowers/specs/2026-10-17-adr-triage-access-by-reviewer-group.md#Intake status writes (controller ruling, confirmed by Eric as a human decision, 2026-10-17)`
- `api-schema/tmi-openapi.json:46544`

## J4: First triage: promote a response to security review

- **Actor:** security reviewer
- **Rank:** 4 (critical)
- **Depends on:** J3 (Requester completes and submits a survey response)
- **Entry point:** `GET /triage/survey_responses; PATCH /triage/survey_responses/{id} (/status ready_for_review); POST /triage/survey_responses/{id}/create_threat_model`

A security reviewer (Security Reviewers for non-confidential, Confidential Project Reviewers for confidential responses; no administrator bypass) lists the triage queue, reads a submitted response and its triage notes, records notes, sets status ready_for_review, then calls create_threat_model. Outcome: a threat model is created (owner = requester, answers mapped to fields and metadata, confidential flag copied, status not_started, security reviewer defaulting to the promoting triager, who also receives the owner role) and the response becomes review_created with created_threat_model_id; a second call or a wrong status returns 409.

Why it matters: Converts an intake request into the artifact the whole service exists to produce.

Gaps: There is no distinct promote or approve endpoint: promotion is a PATCH of /status to ready_for_review followed by create_threat_model, and transition order is not enforced (R18). Survey responses carry no priority or assignee field.

Requirements:

- R17: create_threat_model requires status ready_for_review (409 otherwise) and returns 409 if a threat model was already created; on success the response becomes review_created with created_threat_model_id and the response owner owns the threat model.
- R18: The server does not enforce the order of survey-response status transitions beyond the checks listed; the documented flow is the intended process.
- R21: Triage endpoints are open only to reviewer-group members (Security Reviewers for non-confidential, Confidential Project Reviewers for confidential); no administrator bypass; others get 404 on per-response triage endpoints and an empty list.

Operations (9): `createThreatModelFromSurveyResponse`, `createTriageSurveyResponseTriageNote`, `getTriageSurveyResponse`, `getTriageSurveyResponseMetadata`, `getTriageSurveyResponseMetadataByKey`, `getTriageSurveyResponseTriageNote`, `listTriageSurveyResponseTriageNotes`, `listTriageSurveyResponses`, `patchTriageSurveyResponse`

Evidence:

- `wiki:Surveys-and-Intake.md:67`
- `wiki:Surveys-and-Intake.md:110`
- `docs/superpowers/specs/2026-10-17-adr-triage-access-by-reviewer-group.md#Human decision (Eric, 2026-10-17)`
- `docs/superpowers/specs/2026-03-14-create-threat-model-from-survey-design.md#Handler Flow (`CreateThreatModelFromSurveyResponse`)`
- `api-schema/tmi-openapi.json:47924`
- `api-schema/tmi-openapi.json:48402`

## J5: Second triage: prioritize the review and reassign the reviewer

- **Actor:** security reviewer
- **Rank:** 5 (high)
- **Depends on:** J4 (First triage: promote a response to security review)
- **Entry point:** `GET /threat_models?status=...; PATCH /threat_models/{id} (/security_reviewer, /status)`

After promotion, the promoting triager is already the threat model's security reviewer (the default). In second triage, a reviewer lists threat models waiting for review (status filter; security_reviewer is:null finds any whose reviewer was cleared), orders them, and may reassign the security reviewer and update the status by PATCHing the threat model. Outcome: security_reviewer is the newly assigned user, who is automatically added to the authorization list with the owner role (protected from removal), and status_updated advances. Clearing or changing the reviewer re-applies the rule.

Why it matters: Gates when and by whom each review is performed; the assignment drives reviewer authority on the threat model.

Gaps: Prioritization is part of the intended process but is not supported by the API today: neither ThreatModel nor SurveyResponse has a priority field, so the testable part of this journey is reviewer reassignment. Tracked in #1300. Prioritization has no field: ThreatModel and SurveyResponse have no priority (only Threat.priority exists), and ThreatModel.status is a free-form string (not_started default; examples only). Ordering must use status, created/modified filters or metadata. No wiki page documents the second triage. The earlier conflict over the initial reviewer (2026-03-14 spec says ReviewedBy; code set nil) was resolved per #1301: promotion defaults the reviewer to the promoting triager.

Requirements:

- R33: Optimistic locking: REST writes send If-Match; a stale version returns 409 version_mismatch, a missing header 428 if_match_required.

Operations (5): `getThreatModel`, `listAdminUsers`, `listThreatModels`, `patchThreatModel`, `updateThreatModel`

Evidence:

- `docs/superpowers/specs/2026-04-04-security-reviewer-filter-design.md#Background`
- `docs/superpowers/specs/2026-03-14-create-threat-model-from-survey-design.md#Step 5: Build Authorization & Access Control`
- `api-schema/tmi-openapi.json:17486`
- `api-schema/tmi-openapi.json:17892`
- `api/survey_handlers.go:1419`
- `api/threat_model_handlers.go:1259`
- `wiki:REST-API-Reference.md:203`

## J6: Security reviewer reviews, adds, and edits the threat model

- **Actor:** security reviewer
- **Rank:** 6 (critical)
- **Depends on:** J4 (First triage: promote a response to security review), J5 (Second triage: prioritize the review and reassign the reviewer)
- **Entry point:** `GET /threat_models/{id}; PATCH /threat_models/{id}; POST /threat_models/{id}/threats; POST .../assets; POST .../documents; POST .../repositories; POST .../notes; POST .../diagrams; POST .../metadata`

The assigned reviewer opens the threat model and reviews and edits its content: description, framework (CIA, STRIDE, LINDDUN, DIE, PLOT4ai) and status; threats (single and bulk; severity canonical values); assets; documents; source repositories; notes; diagrams (create and PUT cells, DFD model); and metadata on the threat model and on each child. Also shares it via the authorization list, reads per-entity audit trails, rolls back versions and restores deleted entities. Outcome: the model is complete and consistent; REST writes use If-Match (409 version_mismatch, 428 if_match_required); owner outranks the ACL, duplicates are rejected, and server-controlled fields are immutable. Direct creation (POST /threat_models) is an alternate entry point.

Why it matters: The core product: the review artifact is built and edited here; most of the API surface lives here.

Gaps: No spec or ADR describes a security-reviewer-specific editing path; the reviewer edits through the same owner/writer role-gated routes as any user (roles gate, no reviewer-only routes). API-Workflows.md notes diagram cells are edited only by whole-diagram PUT (line 427), apart from the WebSocket journey.

Requirements:

- R23: Any authenticated user may create a new empty object; owner, writer and reader roles apply as defined, and writers cannot change owner or authorization fields or delete.
- R24: The owner field takes absolute precedence over the authorization list; the highest matching role wins when several entries match (owner > writer > reader).
- R25: When ownership transfers, the previous owner is added to the authorization list as owner.
- R26: Duplicate principals in the authorization list (same principal, any role) are rejected with 400 invalid_input.
- R27: id, created_at, modified_at, created_by and count fields are server-controlled; attempts to change created_at or modified_at are rejected.
- R33: Optimistic locking: REST writes send If-Match; a stale version returns 409 version_mismatch, a missing header 428 if_match_required.
- R36: Threat severity canonical values are informational, low, medium, high, critical; none is canonicalized to informational on write and unknown is retired (stored as NULL).
- R37: threat_model_framework must be one of CIA, STRIDE, LINDDUN, DIE, PLOT4ai on create, PUT and PATCH; other non-empty values return 400; omission keeps the default.

Operations (125): `bulkCreateDiagramMetadata`, `bulkCreateDocumentMetadata`, `bulkCreateNoteMetadata`, `bulkCreateRepositoryMetadata`, `bulkCreateThreatMetadata`, `bulkCreateThreatModelAssetMetadata`, `bulkCreateThreatModelAssets`, `bulkCreateThreatModelDocuments`, `bulkCreateThreatModelMetadata`, `bulkCreateThreatModelRepositories`, `bulkCreateThreatModelThreats`, `bulkDeleteThreatModelThreats`, `bulkPatchThreatModelThreats`, `bulkReplaceDiagramMetadata`, `bulkReplaceDocumentMetadata`, `bulkReplaceNoteMetadata`, `bulkReplaceRepositoryMetadata`, `bulkReplaceThreatMetadata`, `bulkReplaceThreatModelAssetMetadata`, `bulkReplaceThreatModelMetadata`, `bulkUpdateThreatModelThreats`, `bulkUpsertDiagramMetadata`, `bulkUpsertDocumentMetadata`, `bulkUpsertNoteMetadata`, `bulkUpsertRepositoryMetadata`, `bulkUpsertThreatMetadata`, `bulkUpsertThreatModelAssetMetadata`, `bulkUpsertThreatModelAssets`, `bulkUpsertThreatModelDocuments`, `bulkUpsertThreatModelMetadata`, `bulkUpsertThreatModelRepositories`, `createDiagramMetadata`, `createDocumentMetadata`, `createNoteMetadata`, `createRepositoryMetadata`, `createThreatMetadata`, `createThreatModel`, `createThreatModelAsset`, `createThreatModelAssetMetadata`, `createThreatModelDiagram`, `createThreatModelDocument`, `createThreatModelMetadata`, `createThreatModelNote`, `createThreatModelRepository`, `createThreatModelThreat`, `deleteDiagramMetadataByKey`, `deleteDocumentMetadataByKey`, `deleteNoteMetadataByKey`, `deleteRepositoryMetadataByKey`, `deleteThreatMetadataByKey`, `deleteThreatModel`, `deleteThreatModelAsset`, `deleteThreatModelAssetMetadata`, `deleteThreatModelDiagram`, `deleteThreatModelDocument`, `deleteThreatModelMetadataByKey`, `deleteThreatModelNote`, `deleteThreatModelRepository`, `deleteThreatModelThreat`, `getAssetAuditTrail`, `getAuditEntry`, `getDiagramAuditTrail`, `getDiagramMetadata`, `getDiagramMetadataByKey`, `getDiagramModel`, `getDocumentAuditTrail`, `getDocumentMetadata`, `getDocumentMetadataByKey`, `getNoteAuditTrail`, `getNoteMetadata`, `getNoteMetadataByKey`, `getRepositoryAuditTrail`, `getRepositoryMetadata`, `getRepositoryMetadataByKey`, `getThreatAuditTrail`, `getThreatMetadata`, `getThreatMetadataByKey`, `getThreatModel`, `getThreatModelAsset`, `getThreatModelAssetMetadata`, `getThreatModelAssetMetadataByKey`, `getThreatModelAssets`, `getThreatModelAuditTrail`, `getThreatModelDiagram`, `getThreatModelDiagrams`, `getThreatModelDocument`, `getThreatModelDocuments`, `getThreatModelMetadata`, `getThreatModelMetadataByKey`, `getThreatModelNote`, `getThreatModelNotes`, `getThreatModelRepositories`, `getThreatModelRepository`, `getThreatModelThreat`, `getThreatModelThreats`, `listThreatModels`, `patchThreatModel`, `patchThreatModelAsset`, `patchThreatModelDiagram`, `patchThreatModelDocument`, `patchThreatModelNote`, `patchThreatModelRepository`, `patchThreatModelThreat`, `restoreAsset`, `restoreDiagram`, `restoreDocument`, `restoreNote`, `restoreRepository`, `restoreThreat`, `restoreThreatModel`, `rollbackToVersion`, `updateDiagramMetadataByKey`, `updateDocumentMetadataByKey`, `updateNoteMetadataByKey`, `updateRepositoryMetadataByKey`, `updateThreatMetadataByKey`, `updateThreatModel`, `updateThreatModelAsset`, `updateThreatModelAssetMetadata`, `updateThreatModelDiagram`, `updateThreatModelDocument`, `updateThreatModelMetadataByKey`, `updateThreatModelNote`, `updateThreatModelRepository`, `updateThreatModelThreat`

Evidence:

- `wiki:API-Workflows.md:198`
- `wiki:API-Workflows.md:421`
- `wiki:API-Workflows.md:451`
- `wiki:Creating-Your-First-Threat-Model.md:11`
- `wiki:Managing-Threats.md:65`
- `api-schema/tmi-openapi.json:17486`
- `api-schema/tmi-openapi.json:17892`
- `api-schema/tmi-openapi.json:18718`
- `api-schema/tmi-openapi.json:21691`
- `api-schema/tmi-openapi.json:24434`
- `api-schema/tmi-openapi.json:27079`
- `api-schema/tmi-openapi.json:28345`
- `api-schema/tmi-openapi.json:31337`
- `api-schema/tmi-openapi.json:33539`
- `api-schema/tmi-openapi.json:58935`
- `api-schema/tmi-openapi.json:59830`

## J7: First triage: return a response for revision

- **Actor:** security reviewer, requester
- **Rank:** 7 (high)
- **Depends on:** J3 (Requester completes and submits a survey response)
- **Entry point:** `PATCH /triage/survey_responses/{id} (/status needs_revision + revision_notes); PATCH /intake/survey_responses/{id} (/status submitted)`

A reviewer returns a submitted response by PATCHing /status to needs_revision with revision_notes (required; 400 otherwise) and optionally a triage note; the requester reads revision_notes and the triage notes through intake, edits, and resubmits. Outcome: status needs_revision then submitted again; the response re-enters the triage queue.

Why it matters: The alternative outcome of first triage; keeps requesters in the loop.

Requirements:

- R14: Survey response intake callers may set /status only to draft or submitted; other targets return 400 invalid_input.
- R15: Submitting a response is allowed only from draft or needs_revision; otherwise 409.
- R16: Moving a response to needs_revision requires revision_notes; unknown status values return 400 invalid_input.
- R18: The server does not enforce the order of survey-response status transitions beyond the checks listed; the documented flow is the intended process.
- R21: Triage endpoints are open only to reviewer-group members (Security Reviewers for non-confidential, Confidential Project Reviewers for confidential); no administrator bypass; others get 404 on per-response triage endpoints and an empty list.

Operations (10): `createTriageSurveyResponseTriageNote`, `getIntakeSurveyResponse`, `getIntakeSurveyResponseTriageNote`, `getTriageSurveyResponse`, `listIntakeSurveyResponseTriageNotes`, `listTriageSurveyResponseTriageNotes`, `listTriageSurveyResponses`, `patchIntakeSurveyResponse`, `patchTriageSurveyResponse`, `updateIntakeSurveyResponse`

Evidence:

- `wiki:Surveys-and-Intake.md:67`
- `docs/superpowers/specs/2026-10-17-adr-triage-access-by-reviewer-group.md#Context`
- `api-schema/tmi-openapi.json:47924`

## J8: Edit a diagram collaboratively in real time

- **Actor:** collaborator
- **Rank:** 8 (high)
- **Depends on:** J6 (Security reviewer reviews, adds, and edits the threat model)
- **Entry point:** `POST /threat_models/{id}/diagrams/{id}/collaborate; GET /ws/ticket; WS /threat_models/{id}/diagrams/{id}/ws`

Collaborators start or join a diagram collaboration session, obtain a single-use WebSocket ticket, connect, exchange diagram_operation messages with update_vector tracking, and recover through resync on conflict. Outcome: concurrent edits converge; readers may join but not modify; idle connections close after 90 s.

Why it matters: Differentiating real-time capability; child of the reviewer editing journey.

Requirements:

- R29: WebSocket upgrade authenticates only via a single-use ticket (30 s expiry) from GET /ws/ticket?session_id=; read access to the threat model is required.
- R30: Diagram updates carry an update_vector; on mismatch the server sends state_correction/resync; structural conflicts (adding an existing cell, updating or removing a missing one) yield operation_rejected.
- R31: The server pings every 30 s and closes the WebSocket if no message or pong arrives within 90 s.
- R32: Readers may start a collaboration session (201, or 200 when one exists) but cannot modify cells.

Operations (5): `createDiagramCollaborationSession`, `endDiagramCollaborationSession`, `getCurrentUserSessions`, `getDiagramCollaborationSession`, `getWsTicket`

Evidence:

- `wiki:Collaborative-Threat-Modeling.md:11`
- `wiki:API-Workflows.md:421`
- `wiki:Authentication.md:828`
- `api-schema/tmi-openapi.json:29359`
- `api-schema/tmi-openapi.json:60996`

## J9: Attach a document from a delegated content provider

- **Actor:** security reviewer, requester
- **Rank:** 9 (medium)
- **Depends on:** J1 (Sign in, keep the session, and link identities), J6 (Security reviewer reviews, adds, and edits the threat model)
- **Entry point:** `POST /me/content_tokens/{provider_id}/authorize; POST /threat_models/{id}/documents; POST /me/picker_tokens/{provider_id}; POST /threat_models/{id}/documents/{id}/request_access`

A user links a content provider account (OAuth), then adds a document to a threat model by URL (paste) or via a picker grant. The server validates access and sets access_status (accessible, pending_access, auth_required, extraction_failed, unknown); for a pending file the user grants access or calls request_access. Outcome: the document becomes accessible; a failed token refresh sets the content token to failed_refresh and the user must re-link. Requires a configured token-encryption key.

Why it matters: Lets reviewers attach authoritative external material; user-approved addition.

Requirements:

- R41: Delegated content providers need the token-encryption key configured; a failed refresh sets status failed_refresh and the user must re-link.

Operations (10): `authorizeContentToken`, `contentOAuthCallback`, `createThreatModelDocument`, `deleteMyContentToken`, `getThreatModelDocument`, `getThreatModelDocuments`, `grantMicrosoftFilePermission`, `listMyContentTokens`, `mintPickerToken`, `requestDocumentAccess`

Evidence:

- `wiki:Delegated-Content-Providers`
- `docs/superpowers/specs/2026-04-26-microsoft-delegated-provider-design.md#Two end-to-end flows`
- `docs/superpowers/specs/2026-04-26-microsoft-delegated-provider-design.md#Overview`
- `api-schema/tmi-openapi.json:67688`
- `api-schema/tmi-openapi.json:68121`
- `api-schema/tmi-openapi.json:67103`

## J10: Administer users, groups, quotas, and access

- **Actor:** administrator
- **Rank:** 10 (high)
- **Depends on:** J1 (Sign in, keep the session, and link identities)
- **Entry point:** `GET /admin/users; PATCH /admin/users/{id}; POST /admin/groups; POST /admin/groups/{id}/members; PUT /admin/quotas/users/{id}`

An administrator lists and filters users, edits or deletes them, transfers ownership of their content, manages groups and membership (Security Reviewers, Confidential Project Reviewers, Administrators), sets per-user API, webhook, and addon quotas, and inspects or revokes users' identities, content tokens, and client credentials. Outcome: reviewer and administrator membership is controlled; first-user promotion grants Administrators only. All /admin routes require an interactive administrator token.

Why it matters: Controls who may triage, review, and administer; reviewer-group membership gates the pipeline.

Gaps: No requirement or wiki journey describes quota administration or group administration end to end; evidence is the OpenAPI surface and the admin-users filter spec only.

Requirements:

- R1: Every /admin/* route (reads and writes) must reject client-credentials (service account) tokens with 403.
- R35: First-user promotion must grant Administrators membership only, not Security Reviewers, unless auth.everyone_is_a_reviewer or an explicit grant.

Operations (39): `addGroupMember`, `adminDeleteUserContentToken`, `adminDeleteUserIdentity`, `adminListUserContentTokens`, `adminListUserIdentities`, `createAdminGroup`, `createAdminUserClientCredential`, `createAutomationAccount`, `deleteAddonInvocationQuota`, `deleteAdminGroup`, `deleteAdminUser`, `deleteAdminUserClientCredential`, `deleteUserAPIQuota`, `deleteUserAccount`, `deleteWebhookQuota`, `getAddonInvocationQuota`, `getAdminGroup`, `getAdminUser`, `getProviderGroups`, `getUserAPIQuota`, `getWebhookQuota`, `listAddonInvocationQuotas`, `listAdminGroups`, `listAdminUserClientCredentials`, `listAdminUsers`, `listGroupMembers`, `listMyGroupMembers`, `listMyGroups`, `listSAMLUsers`, `listUserAPIQuotas`, `listWebhookQuotas`, `removeGroupMember`, `transferAdminUserOwnership`, `transferCurrentUserOwnership`, `updateAddonInvocationQuota`, `updateAdminGroup`, `updateAdminUser`, `updateUserAPIQuota`, `updateWebhookQuota`

Evidence:

- `docs/superpowers/specs/2026-03-15-admin-users-name-filter-design.md#Design`
- `docs/superpowers/specs/2026-06-11-399-cc-admin-denial-design.md#Investigation conclusion`
- `api-schema/tmi-openapi.json:39890`
- `api-schema/tmi-openapi.json:40163`
- `api-schema/tmi-openapi.json:41028`

## J11: Administer system settings, audit logs, and monitoring

- **Actor:** administrator
- **Rank:** 11 (medium)
- **Depends on:** J1 (Sign in, keep the session, and link identities)
- **Entry point:** `GET /admin/settings; PUT /admin/settings/{key}; GET /admin/audit/system`

An administrator lists and changes operational settings (admin-set row wins; static and bootstrap keys return 409), re-encrypts settings, queries the system and threat-model audit logs, and checks Timmy usage and status. High-blast-radius writes require a fresh step-up (auth_time within 5 minutes, else 401) and every admin write is recorded in system_audit_entries. Outcome: configuration changes take effect and are auditable.

Why it matters: Operational control and accountability; high-risk but infrequent.

Operations (14): `deleteSystemSetting`, `getAdminThreatModelAuditEntry`, `getApiInfo`, `getClientConfig`, `getServerInfo`, `getSystemAuditEntry`, `getSystemSetting`, `getTimmyStatus`, `getTimmyUsage`, `listAdminThreatModelAuditEntries`, `listSystemAuditEntries`, `listSystemSettings`, `reencryptSystemSettings`, `updateSystemSetting`

Evidence:

- `docs/superpowers/specs/2026-05-09-step-up-and-admin-audit-design.md#Summary`
- `docs/superpowers/specs/2026-06-11-398-admin-audit-query-design.md#Decisions`
- `docs/superpowers/specs/2026-11-20-adr-settings-precedence-row-wins.md#Human decisions (Eric, 2026-11-20)`
- `wiki:Admin-Audit-API`
- `wiki:Managing-Operational-Settings`
- `api-schema/tmi-openapi.json:44371`
- `api-schema/tmi-openapi.json:69421`

## J12: Provision automation credentials and obtain a token

- **Actor:** administrator, security reviewer, automation account
- **Rank:** 12 (high)
- **Depends on:** J1 (Sign in, keep the session, and link identities)
- **Entry point:** `POST /admin/users/automation; POST /me/client_credentials; POST /oauth2/token (client_credentials)`

An administrator creates an automation account (non-admin user in the TMI Automation group), or an administrator or security reviewer creates a client credential for themselves, optionally with direct_write and an addon_id link. The client_secret is shown once. The automation exchanges client_id and secret at /oauth2/token for a one-hour token (no refresh token) whose sub is sa:{credential}:{owner}, tmi_is_administrator is false, and the administrators group is removed. Outcome: a working service token; admin routes return 403 to it; direct_write is refused (400) for administrator-owned credentials.

Why it matters: Prerequisite for every automation; defines the trust boundary of service accounts.

Gaps: ADR 2026-09-16 names POST /admin/automation_accounts; the spec path is POST /admin/users/automation (OpenAPI line 61193). The wiki shows creation of credentials without mentioning direct_write.

Requirements:

- R1: Every /admin/* route (reads and writes) must reject client-credentials (service account) tokens with 403.
- R2: A client-credentials token must carry tmi_is_administrator=false and exclude the administrators group; other groups such as Security Reviewers are preserved.
- R3: Threat-model write routes must reject every CCG token with 403 unless the credential was created with direct_write=true; with direct_write the request is authorized exactly like the owning user.
- R4: direct_write must be refused (400) on credentials owned by an Administrators member, and withheld at token issue if the owner later becomes an administrator.
- R5: The client_secret is shown only once at creation and cannot be retrieved later.

Operations (9): `createAdminUserClientCredential`, `createAutomationAccount`, `createCurrentUserClientCredential`, `deleteAdminUserClientCredential`, `deleteCurrentUserClientCredential`, `exchangeOAuthCode`, `introspectToken`, `listAdminUserClientCredentials`, `listCurrentUserClientCredentials`

Evidence:

- `wiki:Authentication.md:187`
- `docs/superpowers/specs/2026-09-06-adr-direct-write-client-credentials.md#Decision`
- `docs/superpowers/specs/2026-04-04-restrict-client-credential-creation-design.md#Authorization Logic`
- `docs/superpowers/specs/2026-09-16-adr-client-credential-addon-link.md#Decision`
- `api-schema/tmi-openapi.json:42854`
- `api-schema/tmi-openapi.json:61193`
- `api-schema/tmi-openapi.json:74877`
- `api-schema/tmi-openapi.json:16272`

## J13: Automation reads and writes threat models with direct_write

- **Actor:** automation account
- **Rank:** 13 (high)
- **Depends on:** J12 (Provision automation credentials and obtain a token), J6 (Security reviewer reviews, adds, and edits the threat model)
- **Entry point:** `POST /oauth2/token; GET /threat_models/{id}; POST /threat_models/{id}/threats/bulk; PATCH /threat_models/{id}/metadata/bulk`

A bot service account (non-admin, owner of a direct_write credential) lists and reads threat models, then creates and updates threats, notes, assets, and metadata in bulk, and reads audit trails. Without direct_write every threat-model write returns 403; with it the request is authorized exactly like the owning user and audit-tagged with the credential id. Outcome: automated analysis results land in the model; self-triggered events are suppressed when the credential links its addon.

Why it matters: The user-specified "stuff automation needs to do" core: automated writes into threat models (tmi-tf-wh integration).

Requirements:

- R2: A client-credentials token must carry tmi_is_administrator=false and exclude the administrators group; other groups such as Security Reviewers are preserved.
- R3: Threat-model write routes must reject every CCG token with 403 unless the credential was created with direct_write=true; with direct_write the request is authorized exactly like the owning user.
- R33: Optimistic locking: REST writes send If-Match; a stale version returns 409 version_mismatch, a missing header 428 if_match_required.

Operations (16): `bulkCreateThreatModelAssets`, `bulkCreateThreatModelMetadata`, `bulkCreateThreatModelRepositories`, `bulkCreateThreatModelThreats`, `bulkPatchThreatModelThreats`, `bulkUpsertThreatModelMetadata`, `createThreatModelAsset`, `createThreatModelDocument`, `createThreatModelNote`, `createThreatModelRepository`, `createThreatModelThreat`, `getThreatModel`, `getThreatModelAuditTrail`, `getThreatModelThreats`, `listThreatModels`, `patchThreatModel`

Evidence:

- `docs/superpowers/specs/2026-09-06-adr-direct-write-client-credentials.md#Context`
- `docs/superpowers/specs/2026-09-06-adr-direct-write-client-credentials.md#Consequences`
- `docs/superpowers/specs/2026-09-16-adr-client-credential-addon-link.md#Context`
- `wiki:Authentication.md:187`
- `api-schema/tmi-openapi.json:18718`

## J14: Automation pushes pre-computed embeddings

- **Actor:** automation account
- **Rank:** 14 (low)
- **Depends on:** J12 (Provision automation credentials and obtain a token)
- **Entry point:** `GET /automation/embeddings/{threat_model_id}/config; POST /automation/embeddings/{threat_model_id}`

An embedding automation (member of the embedding-automation group) fetches the embedding provider configuration for a threat model, ingests pre-computed embeddings, and deletes them. Outcome: external embedding models populate the dual-index vector store.

Why it matters: Optional integration for external embedding models.

Operations (3): `deleteEmbeddings`, `getEmbeddingConfig`, `ingestEmbeddings`

Evidence:

- `docs/superpowers/specs/2026-04-10-external-embedding-apis-design.md#Overview`
- `api-schema/tmi-openapi.json:67377`

## J15: Maintain teams and projects

- **Actor:** user
- **Rank:** 15 (low)
- **Depends on:** J1 (Sign in, keep the session, and link identities)
- **Entry point:** `POST /teams; POST /projects; PATCH /projects/{id}`

Users create teams and projects, edit them, attach notes and metadata, and link a threat model or survey response to a project via project_id. Outcome: reviews are organized under projects owned by teams.

Why it matters: Organizational grouping; not on the review critical path.

Gaps: No requirement, spec, or wiki page was read for teams or projects; evidence is the OpenAPI surface only.

Operations (38): `bulkCreateProjectMetadata`, `bulkCreateTeamMetadata`, `bulkReplaceProjectMetadata`, `bulkReplaceTeamMetadata`, `bulkUpsertProjectMetadata`, `bulkUpsertTeamMetadata`, `createProject`, `createProjectMetadata`, `createProjectNote`, `createTeam`, `createTeamMetadata`, `createTeamNote`, `deleteProject`, `deleteProjectMetadata`, `deleteProjectNote`, `deleteTeam`, `deleteTeamMetadata`, `deleteTeamNote`, `getProject`, `getProjectMetadata`, `getProjectNote`, `getTeam`, `getTeamMetadata`, `getTeamNote`, `listProjectNotes`, `listProjects`, `listTeamNotes`, `listTeams`, `patchProject`, `patchProjectNote`, `patchTeam`, `patchTeamNote`, `updateProject`, `updateProjectMetadata`, `updateProjectNote`, `updateTeam`, `updateTeamMetadata`, `updateTeamNote`

Evidence:

- `api-schema/tmi-openapi.json:52575`
- `api-schema/tmi-openapi.json:55649`

## J16: Register and operate a webhook subscription

- **Actor:** administrator
- **Rank:** 16 (low)
- **Depends on:** J1 (Sign in, keep the session, and link identities)
- **Entry point:** `POST /admin/webhooks/subscriptions; POST /admin/webhooks/subscriptions/{id}/test; GET /admin/webhooks/deliveries`

An administrator registers a webhook subscription (URL checked against requirements and a deny list, optional secret returned once), tests it with a challenge, views deliveries, and patches or deletes it. Receivers report delivery status by callback. Outcome: events are delivered to the receiver.

Why it matters: Demoted by the user; supports the automation trigger channel.

Requirements:

- R38: Webhook URLs must meet stated requirements and not match the deny list; secret is optional (generated 64 hex) or 16-128 characters, returned only at creation.

Operations (12): `cancelWebhookDelivery`, `createWebhookSubscription`, `deleteWebhookSubscription`, `getWebhookDelivery`, `getWebhookDeliveryStatus`, `getWebhookSubscription`, `listMyWebhookDeliveries`, `listWebhookDeliveries`, `listWebhookSubscriptions`, `patchAdminWebhookSubscription`, `testWebhookSubscription`, `updateWebhookDeliveryStatus`

Evidence:

- `wiki:API-Workflows.md:518`
- `wiki:Webhook-Integration.md:1`
- `api-schema/tmi-openapi.json:61665`

## J17: Invoke an addon

- **Actor:** user, addon service
- **Rank:** 17 (low)
- **Depends on:** J6 (Security reviewer reviews, adds, and edits the threat model), J16 (Register and operate a webhook subscription)
- **Entry point:** `POST /addons/{id}/invoke`

An administrator registers an addon; a user invokes it on a threat model object; the addon service reports progress by callback (status in_progress, completed, failed; status_percent 0-100) using a scoped delegation token. Outcome: addon results appear on the object.

Why it matters: Demoted by the user; extension point.

Requirements:

- R39: Addon invocation validates object_type against the addon's objects list; callback status must be in_progress, completed or failed with status_percent 0-100.

Operations (6): `createAddon`, `deleteAddon`, `getAddon`, `invokeAddon`, `listAddons`, `patchAddon`

Evidence:

- `wiki:Addon-System.md:409`
- `docs/superpowers/specs/2026-09-06-adr-direct-write-client-credentials.md#Context`
- `api-schema/tmi-openapi.json:37693`

## Cross-cutting requirements

These belong to no single journey.

- R34: Every REST error carries a code from the closed vocabulary (error, error_description required) and HTTP status agrees with the code; protocol routes (/oauth2, /saml, /.well-known) use OAuthError.
- R40: Transaction closures retried by the isolation wrapper must be idempotent; cross-row invariants must also be protected beyond isolation level.

## Machine-readable journeys

```json
{
  "contract_version": "2.0.0",
  "candidates": [
    {
      "id": "J1",
      "name": "Sign in, keep the session, and link identities",
      "actor": "interactive user",
      "narrative": "A user discovers providers, signs in with OAuth 2.0 PKCE (tmi provider, login_hint in dev), receives an access token and HttpOnly cookies, refreshes and revokes the session, and can step up authentication or link a second identity provider. Outcome: an authenticated session whose JWT sub is the provider user id; a second-IdP login with an unlinked same-email account is rejected with 409. Identity linking is folded in here because the user dropped it as a standalone journey.",
      "entry_point": "GET /oauth2/providers; GET /oauth2/authorize; POST /oauth2/token; POST /oauth2/refresh; POST /oauth2/revoke; POST /me/identities/link/start",
      "evidence": [
        "wiki:API-Workflows.md:12",
        "wiki:Authentication.md:56",
        "wiki:Authentication.md:434",
        "wiki:Identity-Linking.md:9",
        "docs/superpowers/specs/2026-05-09-step-up-and-admin-audit-design.md#Architecture",
        "api-schema/tmi-openapi.json:16085",
        "api-schema/tmi-openapi.json:16272",
        "api-schema/tmi-openapi.json:70577"
      ],
      "business_criticality": "critical",
      "rank": 1,
      "rationale": "Every other journey requires an authenticated session.",
      "depends_on": [],
      "requirement_ids": [
        "R6",
        "R7",
        "R8",
        "R9",
        "R10",
        "R11",
        "R12",
        "R13",
        "R28"
      ],
      "operations": [
        "authorizeOAuthProvider",
        "confirmIdentityLink",
        "deleteMyIdentity",
        "exchangeOAuthCode",
        "getAuthProviders",
        "getCurrentUser",
        "getCurrentUserProfile",
        "getCurrentUserSessions",
        "getJWKS",
        "getOAuthAuthorizationServerMetadata",
        "getOAuthProtectedResourceMetadata",
        "getOpenIDConfiguration",
        "getPendingIdentityLink",
        "getProviderGroups",
        "getSAMLMetadata",
        "getSAMLProviders",
        "handleOAuthCallback",
        "initiateSAMLLogin",
        "introspectToken",
        "listMyIdentities",
        "listSAMLUsers",
        "logoutCurrentUser",
        "processSAMLLogout",
        "processSAMLLogoutPost",
        "processSAMLResponse",
        "refreshToken",
        "revokeToken",
        "startIdentityLink",
        "stepUpAuthenticate"
      ],
      "user_supplied": false
    },
    {
      "id": "J2",
      "name": "Administer intake surveys",
      "actor": "administrator",
      "narrative": "An administrator creates a survey (SurveyJS definition, version, settings, field mappings), activates it so it appears in intake, edits or inactivates it, archives it (read-only), and deletes it only while it has no responses (409 otherwise). Outcome: active surveys are listed to requesters.",
      "entry_point": "POST /admin/surveys; PATCH /admin/surveys/{survey_id}",
      "evidence": [
        "wiki:Surveys-and-Intake.md:13",
        "wiki:Surveys-and-Intake.md:55",
        "api-schema/tmi-openapi.json:45079"
      ],
      "business_criticality": "high",
      "rank": 2,
      "rationale": "No active survey means no intake; precondition of the whole survey-to-review pipeline.",
      "depends_on": [
        "J1"
      ],
      "requirement_ids": [
        "R20"
      ],
      "operations": [
        "bulkCreateAdminSurveyMetadata",
        "bulkReplaceAdminSurveyMetadata",
        "bulkUpsertAdminSurveyMetadata",
        "createAdminSurvey",
        "createAdminSurveyMetadata",
        "deleteAdminSurvey",
        "deleteAdminSurveyMetadataByKey",
        "getAdminSurvey",
        "getAdminSurveyMetadata",
        "getAdminSurveyMetadataByKey",
        "listAdminSurveys",
        "patchAdminSurvey",
        "updateAdminSurvey",
        "updateAdminSurveyMetadataByKey"
      ],
      "user_supplied": false
    },
    {
      "id": "J3",
      "name": "Requester completes and submits a survey response",
      "actor": "requester",
      "narrative": "A requester lists active surveys, creates a response (optionally confidential, which is fixed at creation), saves answers as a draft, resumes, and submits. Outcome: status moves draft to submitted (409 unless draft or needs_revision); intake can set status only to draft or submitted (400 otherwise); the matching reviewer group is added to the response ACL.",
      "entry_point": "GET /intake/surveys; POST /intake/survey_responses; PATCH /intake/survey_responses/{id} (/status submitted)",
      "evidence": [
        "wiki:Surveys-and-Intake.md:61",
        "wiki:Surveys-and-Intake.md:67",
        "docs/superpowers/specs/2026-10-17-adr-triage-access-by-reviewer-group.md#Intake status writes (controller ruling, confirmed by Eric as a human decision, 2026-10-17)",
        "api-schema/tmi-openapi.json:46544"
      ],
      "business_criticality": "critical",
      "rank": 3,
      "rationale": "Entry point of the business process: the intake of review requests.",
      "depends_on": [
        "J1",
        "J2"
      ],
      "requirement_ids": [
        "R14",
        "R15",
        "R19",
        "R20",
        "R22",
        "R33"
      ],
      "operations": [
        "bulkCreateIntakeSurveyResponseMetadata",
        "bulkReplaceIntakeSurveyResponseMetadata",
        "bulkUpsertIntakeSurveyResponseMetadata",
        "createIntakeSurveyResponse",
        "createIntakeSurveyResponseMetadata",
        "deleteIntakeSurveyResponse",
        "deleteIntakeSurveyResponseMetadataByKey",
        "getIntakeSurvey",
        "getIntakeSurveyResponse",
        "getIntakeSurveyResponseMetadata",
        "getIntakeSurveyResponseMetadataByKey",
        "getIntakeSurveyResponseTriageNote",
        "listIntakeSurveyResponseTriageNotes",
        "listIntakeSurveyResponses",
        "listIntakeSurveys",
        "patchIntakeSurveyResponse",
        "updateIntakeSurveyResponse",
        "updateIntakeSurveyResponseMetadataByKey"
      ],
      "user_supplied": false
    },
    {
      "id": "J4",
      "name": "First triage: promote a response to security review",
      "actor": "security reviewer",
      "narrative": "A security reviewer (Security Reviewers for non-confidential, Confidential Project Reviewers for confidential responses; no administrator bypass) lists the triage queue, reads a submitted response and its triage notes, records notes, sets status ready_for_review, then calls create_threat_model. Outcome: a threat model is created (owner = requester, answers mapped to fields and metadata, confidential flag copied, status not_started, security reviewer defaulting to the promoting triager, who also receives the owner role) and the response becomes review_created with created_threat_model_id; a second call or a wrong status returns 409.",
      "entry_point": "GET /triage/survey_responses; PATCH /triage/survey_responses/{id} (/status ready_for_review); POST /triage/survey_responses/{id}/create_threat_model",
      "evidence": [
        "wiki:Surveys-and-Intake.md:67",
        "wiki:Surveys-and-Intake.md:110",
        "docs/superpowers/specs/2026-10-17-adr-triage-access-by-reviewer-group.md#Human decision (Eric, 2026-10-17)",
        "docs/superpowers/specs/2026-03-14-create-threat-model-from-survey-design.md#Handler Flow (`CreateThreatModelFromSurveyResponse`)",
        "api-schema/tmi-openapi.json:47924",
        "api-schema/tmi-openapi.json:48402"
      ],
      "business_criticality": "critical",
      "rank": 4,
      "rationale": "Converts an intake request into the artifact the whole service exists to produce.",
      "depends_on": [
        "J3"
      ],
      "requirement_ids": [
        "R17",
        "R18",
        "R21"
      ],
      "operations": [
        "createThreatModelFromSurveyResponse",
        "createTriageSurveyResponseTriageNote",
        "getTriageSurveyResponse",
        "getTriageSurveyResponseMetadata",
        "getTriageSurveyResponseMetadataByKey",
        "getTriageSurveyResponseTriageNote",
        "listTriageSurveyResponseTriageNotes",
        "listTriageSurveyResponses",
        "patchTriageSurveyResponse"
      ],
      "user_supplied": false,
      "evidence_gaps": "There is no distinct promote or approve endpoint: promotion is a PATCH of /status to ready_for_review followed by create_threat_model, and transition order is not enforced (R18). Survey responses carry no priority or assignee field."
    },
    {
      "id": "J5",
      "name": "Second triage: prioritize the review and reassign the reviewer",
      "actor": "security reviewer",
      "narrative": "After promotion, the promoting triager is already the threat model's security reviewer (the default). In second triage, a reviewer lists threat models waiting for review (status filter; security_reviewer is:null finds any whose reviewer was cleared), orders them, and may reassign the security reviewer and update the status by PATCHing the threat model. Outcome: security_reviewer is the newly assigned user, who is automatically added to the authorization list with the owner role (protected from removal), and status_updated advances. Clearing or changing the reviewer re-applies the rule.",
      "entry_point": "GET /threat_models?status=...; PATCH /threat_models/{id} (/security_reviewer, /status)",
      "evidence": [
        "docs/superpowers/specs/2026-04-04-security-reviewer-filter-design.md#Background",
        "docs/superpowers/specs/2026-03-14-create-threat-model-from-survey-design.md#Step 5: Build Authorization & Access Control",
        "api-schema/tmi-openapi.json:17486",
        "api-schema/tmi-openapi.json:17892",
        "api/survey_handlers.go:1419",
        "api/threat_model_handlers.go:1259",
        "wiki:REST-API-Reference.md:203"
      ],
      "business_criticality": "high",
      "rank": 5,
      "rationale": "Gates when and by whom each review is performed; the assignment drives reviewer authority on the threat model.",
      "depends_on": [
        "J4"
      ],
      "requirement_ids": [
        "R33"
      ],
      "operations": [
        "getThreatModel",
        "listAdminUsers",
        "listThreatModels",
        "patchThreatModel",
        "updateThreatModel"
      ],
      "user_supplied": false,
      "evidence_gaps": "Prioritization is part of the intended process but is not supported by the API today: neither ThreatModel nor SurveyResponse has a priority field, so the testable part of this journey is reviewer reassignment. Tracked in #1300. Prioritization has no field: ThreatModel and SurveyResponse have no priority (only Threat.priority exists), and ThreatModel.status is a free-form string (not_started default; examples only). Ordering must use status, created/modified filters or metadata. No wiki page documents the second triage. The earlier conflict over the initial reviewer (2026-03-14 spec says ReviewedBy; code set nil) was resolved per #1301: promotion defaults the reviewer to the promoting triager.",
      "unsupported_steps": [
        "prioritize the review (no priority field; #1300)"
      ]
    },
    {
      "id": "J6",
      "name": "Security reviewer reviews, adds, and edits the threat model",
      "actor": "security reviewer",
      "narrative": "The assigned reviewer opens the threat model and reviews and edits its content: description, framework (CIA, STRIDE, LINDDUN, DIE, PLOT4ai) and status; threats (single and bulk; severity canonical values); assets; documents; source repositories; notes; diagrams (create and PUT cells, DFD model); and metadata on the threat model and on each child. Also shares it via the authorization list, reads per-entity audit trails, rolls back versions and restores deleted entities. Outcome: the model is complete and consistent; REST writes use If-Match (409 version_mismatch, 428 if_match_required); owner outranks the ACL, duplicates are rejected, and server-controlled fields are immutable. Direct creation (POST /threat_models) is an alternate entry point.",
      "entry_point": "GET /threat_models/{id}; PATCH /threat_models/{id}; POST /threat_models/{id}/threats; POST .../assets; POST .../documents; POST .../repositories; POST .../notes; POST .../diagrams; POST .../metadata",
      "evidence": [
        "wiki:API-Workflows.md:198",
        "wiki:API-Workflows.md:421",
        "wiki:API-Workflows.md:451",
        "wiki:Creating-Your-First-Threat-Model.md:11",
        "wiki:Managing-Threats.md:65",
        "api-schema/tmi-openapi.json:17486",
        "api-schema/tmi-openapi.json:17892",
        "api-schema/tmi-openapi.json:18718",
        "api-schema/tmi-openapi.json:21691",
        "api-schema/tmi-openapi.json:24434",
        "api-schema/tmi-openapi.json:27079",
        "api-schema/tmi-openapi.json:28345",
        "api-schema/tmi-openapi.json:31337",
        "api-schema/tmi-openapi.json:33539",
        "api-schema/tmi-openapi.json:58935",
        "api-schema/tmi-openapi.json:59830"
      ],
      "business_criticality": "critical",
      "rank": 6,
      "rationale": "The core product: the review artifact is built and edited here; most of the API surface lives here.",
      "depends_on": [
        "J4",
        "J5"
      ],
      "requirement_ids": [
        "R23",
        "R24",
        "R25",
        "R26",
        "R27",
        "R33",
        "R36",
        "R37"
      ],
      "operations": [
        "bulkCreateDiagramMetadata",
        "bulkCreateDocumentMetadata",
        "bulkCreateNoteMetadata",
        "bulkCreateRepositoryMetadata",
        "bulkCreateThreatMetadata",
        "bulkCreateThreatModelAssetMetadata",
        "bulkCreateThreatModelAssets",
        "bulkCreateThreatModelDocuments",
        "bulkCreateThreatModelMetadata",
        "bulkCreateThreatModelRepositories",
        "bulkCreateThreatModelThreats",
        "bulkDeleteThreatModelThreats",
        "bulkPatchThreatModelThreats",
        "bulkReplaceDiagramMetadata",
        "bulkReplaceDocumentMetadata",
        "bulkReplaceNoteMetadata",
        "bulkReplaceRepositoryMetadata",
        "bulkReplaceThreatMetadata",
        "bulkReplaceThreatModelAssetMetadata",
        "bulkReplaceThreatModelMetadata",
        "bulkUpdateThreatModelThreats",
        "bulkUpsertDiagramMetadata",
        "bulkUpsertDocumentMetadata",
        "bulkUpsertNoteMetadata",
        "bulkUpsertRepositoryMetadata",
        "bulkUpsertThreatMetadata",
        "bulkUpsertThreatModelAssetMetadata",
        "bulkUpsertThreatModelAssets",
        "bulkUpsertThreatModelDocuments",
        "bulkUpsertThreatModelMetadata",
        "bulkUpsertThreatModelRepositories",
        "createDiagramMetadata",
        "createDocumentMetadata",
        "createNoteMetadata",
        "createRepositoryMetadata",
        "createThreatMetadata",
        "createThreatModel",
        "createThreatModelAsset",
        "createThreatModelAssetMetadata",
        "createThreatModelDiagram",
        "createThreatModelDocument",
        "createThreatModelMetadata",
        "createThreatModelNote",
        "createThreatModelRepository",
        "createThreatModelThreat",
        "deleteDiagramMetadataByKey",
        "deleteDocumentMetadataByKey",
        "deleteNoteMetadataByKey",
        "deleteRepositoryMetadataByKey",
        "deleteThreatMetadataByKey",
        "deleteThreatModel",
        "deleteThreatModelAsset",
        "deleteThreatModelAssetMetadata",
        "deleteThreatModelDiagram",
        "deleteThreatModelDocument",
        "deleteThreatModelMetadataByKey",
        "deleteThreatModelNote",
        "deleteThreatModelRepository",
        "deleteThreatModelThreat",
        "getAssetAuditTrail",
        "getAuditEntry",
        "getDiagramAuditTrail",
        "getDiagramMetadata",
        "getDiagramMetadataByKey",
        "getDiagramModel",
        "getDocumentAuditTrail",
        "getDocumentMetadata",
        "getDocumentMetadataByKey",
        "getNoteAuditTrail",
        "getNoteMetadata",
        "getNoteMetadataByKey",
        "getRepositoryAuditTrail",
        "getRepositoryMetadata",
        "getRepositoryMetadataByKey",
        "getThreatAuditTrail",
        "getThreatMetadata",
        "getThreatMetadataByKey",
        "getThreatModel",
        "getThreatModelAsset",
        "getThreatModelAssetMetadata",
        "getThreatModelAssetMetadataByKey",
        "getThreatModelAssets",
        "getThreatModelAuditTrail",
        "getThreatModelDiagram",
        "getThreatModelDiagrams",
        "getThreatModelDocument",
        "getThreatModelDocuments",
        "getThreatModelMetadata",
        "getThreatModelMetadataByKey",
        "getThreatModelNote",
        "getThreatModelNotes",
        "getThreatModelRepositories",
        "getThreatModelRepository",
        "getThreatModelThreat",
        "getThreatModelThreats",
        "listThreatModels",
        "patchThreatModel",
        "patchThreatModelAsset",
        "patchThreatModelDiagram",
        "patchThreatModelDocument",
        "patchThreatModelNote",
        "patchThreatModelRepository",
        "patchThreatModelThreat",
        "restoreAsset",
        "restoreDiagram",
        "restoreDocument",
        "restoreNote",
        "restoreRepository",
        "restoreThreat",
        "restoreThreatModel",
        "rollbackToVersion",
        "updateDiagramMetadataByKey",
        "updateDocumentMetadataByKey",
        "updateNoteMetadataByKey",
        "updateRepositoryMetadataByKey",
        "updateThreatMetadataByKey",
        "updateThreatModel",
        "updateThreatModelAsset",
        "updateThreatModelAssetMetadata",
        "updateThreatModelDiagram",
        "updateThreatModelDocument",
        "updateThreatModelMetadataByKey",
        "updateThreatModelNote",
        "updateThreatModelRepository",
        "updateThreatModelThreat"
      ],
      "user_supplied": false,
      "evidence_gaps": "No spec or ADR describes a security-reviewer-specific editing path; the reviewer edits through the same owner/writer role-gated routes as any user (roles gate, no reviewer-only routes). API-Workflows.md notes diagram cells are edited only by whole-diagram PUT (line 427), apart from the WebSocket journey."
    },
    {
      "id": "J7",
      "name": "First triage: return a response for revision",
      "actor": "security reviewer, requester",
      "narrative": "A reviewer returns a submitted response by PATCHing /status to needs_revision with revision_notes (required; 400 otherwise) and optionally a triage note; the requester reads revision_notes and the triage notes through intake, edits, and resubmits. Outcome: status needs_revision then submitted again; the response re-enters the triage queue.",
      "entry_point": "PATCH /triage/survey_responses/{id} (/status needs_revision + revision_notes); PATCH /intake/survey_responses/{id} (/status submitted)",
      "evidence": [
        "wiki:Surveys-and-Intake.md:67",
        "docs/superpowers/specs/2026-10-17-adr-triage-access-by-reviewer-group.md#Context",
        "api-schema/tmi-openapi.json:47924"
      ],
      "business_criticality": "high",
      "rank": 7,
      "rationale": "The alternative outcome of first triage; keeps requesters in the loop.",
      "depends_on": [
        "J3"
      ],
      "requirement_ids": [
        "R14",
        "R15",
        "R16",
        "R18",
        "R21"
      ],
      "operations": [
        "createTriageSurveyResponseTriageNote",
        "getIntakeSurveyResponse",
        "getIntakeSurveyResponseTriageNote",
        "getTriageSurveyResponse",
        "listIntakeSurveyResponseTriageNotes",
        "listTriageSurveyResponseTriageNotes",
        "listTriageSurveyResponses",
        "patchIntakeSurveyResponse",
        "patchTriageSurveyResponse",
        "updateIntakeSurveyResponse"
      ],
      "user_supplied": false
    },
    {
      "id": "J8",
      "name": "Edit a diagram collaboratively in real time",
      "actor": "collaborator",
      "narrative": "Collaborators start or join a diagram collaboration session, obtain a single-use WebSocket ticket, connect, exchange diagram_operation messages with update_vector tracking, and recover through resync on conflict. Outcome: concurrent edits converge; readers may join but not modify; idle connections close after 90 s.",
      "entry_point": "POST /threat_models/{id}/diagrams/{id}/collaborate; GET /ws/ticket; WS /threat_models/{id}/diagrams/{id}/ws",
      "evidence": [
        "wiki:Collaborative-Threat-Modeling.md:11",
        "wiki:API-Workflows.md:421",
        "wiki:Authentication.md:828",
        "api-schema/tmi-openapi.json:29359",
        "api-schema/tmi-openapi.json:60996"
      ],
      "business_criticality": "high",
      "rank": 8,
      "rationale": "Differentiating real-time capability; child of the reviewer editing journey.",
      "depends_on": [
        "J6"
      ],
      "requirement_ids": [
        "R29",
        "R30",
        "R31",
        "R32"
      ],
      "operations": [
        "createDiagramCollaborationSession",
        "endDiagramCollaborationSession",
        "getCurrentUserSessions",
        "getDiagramCollaborationSession",
        "getWsTicket"
      ],
      "user_supplied": false
    },
    {
      "id": "J9",
      "name": "Attach a document from a delegated content provider",
      "actor": "security reviewer, requester",
      "narrative": "A user links a content provider account (OAuth), then adds a document to a threat model by URL (paste) or via a picker grant. The server validates access and sets access_status (accessible, pending_access, auth_required, extraction_failed, unknown); for a pending file the user grants access or calls request_access. Outcome: the document becomes accessible; a failed token refresh sets the content token to failed_refresh and the user must re-link. Requires a configured token-encryption key.",
      "entry_point": "POST /me/content_tokens/{provider_id}/authorize; POST /threat_models/{id}/documents; POST /me/picker_tokens/{provider_id}; POST /threat_models/{id}/documents/{id}/request_access",
      "evidence": [
        "wiki:Delegated-Content-Providers",
        "docs/superpowers/specs/2026-04-26-microsoft-delegated-provider-design.md#Two end-to-end flows",
        "docs/superpowers/specs/2026-04-26-microsoft-delegated-provider-design.md#Overview",
        "api-schema/tmi-openapi.json:67688",
        "api-schema/tmi-openapi.json:68121",
        "api-schema/tmi-openapi.json:67103"
      ],
      "business_criticality": "medium",
      "rank": 9,
      "rationale": "Lets reviewers attach authoritative external material; user-approved addition.",
      "depends_on": [
        "J1",
        "J6"
      ],
      "requirement_ids": [
        "R41"
      ],
      "operations": [
        "authorizeContentToken",
        "contentOAuthCallback",
        "createThreatModelDocument",
        "deleteMyContentToken",
        "getThreatModelDocument",
        "getThreatModelDocuments",
        "grantMicrosoftFilePermission",
        "listMyContentTokens",
        "mintPickerToken",
        "requestDocumentAccess"
      ],
      "user_supplied": false
    },
    {
      "id": "J10",
      "name": "Administer users, groups, quotas, and access",
      "actor": "administrator",
      "narrative": "An administrator lists and filters users, edits or deletes them, transfers ownership of their content, manages groups and membership (Security Reviewers, Confidential Project Reviewers, Administrators), sets per-user API, webhook, and addon quotas, and inspects or revokes users' identities, content tokens, and client credentials. Outcome: reviewer and administrator membership is controlled; first-user promotion grants Administrators only. All /admin routes require an interactive administrator token.",
      "entry_point": "GET /admin/users; PATCH /admin/users/{id}; POST /admin/groups; POST /admin/groups/{id}/members; PUT /admin/quotas/users/{id}",
      "evidence": [
        "docs/superpowers/specs/2026-03-15-admin-users-name-filter-design.md#Design",
        "docs/superpowers/specs/2026-06-11-399-cc-admin-denial-design.md#Investigation conclusion",
        "api-schema/tmi-openapi.json:39890",
        "api-schema/tmi-openapi.json:40163",
        "api-schema/tmi-openapi.json:41028"
      ],
      "business_criticality": "high",
      "rank": 10,
      "rationale": "Controls who may triage, review, and administer; reviewer-group membership gates the pipeline.",
      "depends_on": [
        "J1"
      ],
      "requirement_ids": [
        "R1",
        "R35"
      ],
      "operations": [
        "addGroupMember",
        "adminDeleteUserContentToken",
        "adminDeleteUserIdentity",
        "adminListUserContentTokens",
        "adminListUserIdentities",
        "createAdminGroup",
        "createAdminUserClientCredential",
        "createAutomationAccount",
        "deleteAddonInvocationQuota",
        "deleteAdminGroup",
        "deleteAdminUser",
        "deleteAdminUserClientCredential",
        "deleteUserAPIQuota",
        "deleteUserAccount",
        "deleteWebhookQuota",
        "getAddonInvocationQuota",
        "getAdminGroup",
        "getAdminUser",
        "getProviderGroups",
        "getUserAPIQuota",
        "getWebhookQuota",
        "listAddonInvocationQuotas",
        "listAdminGroups",
        "listAdminUserClientCredentials",
        "listAdminUsers",
        "listGroupMembers",
        "listMyGroupMembers",
        "listMyGroups",
        "listSAMLUsers",
        "listUserAPIQuotas",
        "listWebhookQuotas",
        "removeGroupMember",
        "transferAdminUserOwnership",
        "transferCurrentUserOwnership",
        "updateAddonInvocationQuota",
        "updateAdminGroup",
        "updateAdminUser",
        "updateUserAPIQuota",
        "updateWebhookQuota"
      ],
      "user_supplied": false,
      "evidence_gaps": "No requirement or wiki journey describes quota administration or group administration end to end; evidence is the OpenAPI surface and the admin-users filter spec only."
    },
    {
      "id": "J11",
      "name": "Administer system settings, audit logs, and monitoring",
      "actor": "administrator",
      "narrative": "An administrator lists and changes operational settings (admin-set row wins; static and bootstrap keys return 409), re-encrypts settings, queries the system and threat-model audit logs, and checks Timmy usage and status. High-blast-radius writes require a fresh step-up (auth_time within 5 minutes, else 401) and every admin write is recorded in system_audit_entries. Outcome: configuration changes take effect and are auditable.",
      "entry_point": "GET /admin/settings; PUT /admin/settings/{key}; GET /admin/audit/system",
      "evidence": [
        "docs/superpowers/specs/2026-05-09-step-up-and-admin-audit-design.md#Summary",
        "docs/superpowers/specs/2026-06-11-398-admin-audit-query-design.md#Decisions",
        "docs/superpowers/specs/2026-11-20-adr-settings-precedence-row-wins.md#Human decisions (Eric, 2026-11-20)",
        "wiki:Admin-Audit-API",
        "wiki:Managing-Operational-Settings",
        "api-schema/tmi-openapi.json:44371",
        "api-schema/tmi-openapi.json:69421"
      ],
      "business_criticality": "medium",
      "rank": 11,
      "rationale": "Operational control and accountability; high-risk but infrequent.",
      "depends_on": [
        "J1"
      ],
      "requirement_ids": [],
      "operations": [
        "deleteSystemSetting",
        "getAdminThreatModelAuditEntry",
        "getApiInfo",
        "getClientConfig",
        "getServerInfo",
        "getSystemAuditEntry",
        "getSystemSetting",
        "getTimmyStatus",
        "getTimmyUsage",
        "listAdminThreatModelAuditEntries",
        "listSystemAuditEntries",
        "listSystemSettings",
        "reencryptSystemSettings",
        "updateSystemSetting"
      ],
      "user_supplied": false
    },
    {
      "id": "J12",
      "name": "Provision automation credentials and obtain a token",
      "actor": "administrator, security reviewer, automation account",
      "narrative": "An administrator creates an automation account (non-admin user in the TMI Automation group), or an administrator or security reviewer creates a client credential for themselves, optionally with direct_write and an addon_id link. The client_secret is shown once. The automation exchanges client_id and secret at /oauth2/token for a one-hour token (no refresh token) whose sub is sa:{credential}:{owner}, tmi_is_administrator is false, and the administrators group is removed. Outcome: a working service token; admin routes return 403 to it; direct_write is refused (400) for administrator-owned credentials.",
      "entry_point": "POST /admin/users/automation; POST /me/client_credentials; POST /oauth2/token (client_credentials)",
      "evidence": [
        "wiki:Authentication.md:187",
        "docs/superpowers/specs/2026-09-06-adr-direct-write-client-credentials.md#Decision",
        "docs/superpowers/specs/2026-04-04-restrict-client-credential-creation-design.md#Authorization Logic",
        "docs/superpowers/specs/2026-09-16-adr-client-credential-addon-link.md#Decision",
        "api-schema/tmi-openapi.json:42854",
        "api-schema/tmi-openapi.json:61193",
        "api-schema/tmi-openapi.json:74877",
        "api-schema/tmi-openapi.json:16272"
      ],
      "business_criticality": "high",
      "rank": 12,
      "rationale": "Prerequisite for every automation; defines the trust boundary of service accounts.",
      "depends_on": [
        "J1"
      ],
      "requirement_ids": [
        "R1",
        "R2",
        "R3",
        "R4",
        "R5"
      ],
      "operations": [
        "createAdminUserClientCredential",
        "createAutomationAccount",
        "createCurrentUserClientCredential",
        "deleteAdminUserClientCredential",
        "deleteCurrentUserClientCredential",
        "exchangeOAuthCode",
        "introspectToken",
        "listAdminUserClientCredentials",
        "listCurrentUserClientCredentials"
      ],
      "user_supplied": false,
      "evidence_gaps": "ADR 2026-09-16 names POST /admin/automation_accounts; the spec path is POST /admin/users/automation (OpenAPI line 61193). The wiki shows creation of credentials without mentioning direct_write."
    },
    {
      "id": "J13",
      "name": "Automation reads and writes threat models with direct_write",
      "actor": "automation account",
      "narrative": "A bot service account (non-admin, owner of a direct_write credential) lists and reads threat models, then creates and updates threats, notes, assets, and metadata in bulk, and reads audit trails. Without direct_write every threat-model write returns 403; with it the request is authorized exactly like the owning user and audit-tagged with the credential id. Outcome: automated analysis results land in the model; self-triggered events are suppressed when the credential links its addon.",
      "entry_point": "POST /oauth2/token; GET /threat_models/{id}; POST /threat_models/{id}/threats/bulk; PATCH /threat_models/{id}/metadata/bulk",
      "evidence": [
        "docs/superpowers/specs/2026-09-06-adr-direct-write-client-credentials.md#Context",
        "docs/superpowers/specs/2026-09-06-adr-direct-write-client-credentials.md#Consequences",
        "docs/superpowers/specs/2026-09-16-adr-client-credential-addon-link.md#Context",
        "wiki:Authentication.md:187",
        "api-schema/tmi-openapi.json:18718"
      ],
      "business_criticality": "high",
      "rank": 13,
      "rationale": "The user-specified \"stuff automation needs to do\" core: automated writes into threat models (tmi-tf-wh integration).",
      "depends_on": [
        "J12",
        "J6"
      ],
      "requirement_ids": [
        "R2",
        "R3",
        "R33"
      ],
      "operations": [
        "bulkCreateThreatModelAssets",
        "bulkCreateThreatModelMetadata",
        "bulkCreateThreatModelRepositories",
        "bulkCreateThreatModelThreats",
        "bulkPatchThreatModelThreats",
        "bulkUpsertThreatModelMetadata",
        "createThreatModelAsset",
        "createThreatModelDocument",
        "createThreatModelNote",
        "createThreatModelRepository",
        "createThreatModelThreat",
        "getThreatModel",
        "getThreatModelAuditTrail",
        "getThreatModelThreats",
        "listThreatModels",
        "patchThreatModel"
      ],
      "user_supplied": false
    },
    {
      "id": "J14",
      "name": "Automation pushes pre-computed embeddings",
      "actor": "automation account",
      "narrative": "An embedding automation (member of the embedding-automation group) fetches the embedding provider configuration for a threat model, ingests pre-computed embeddings, and deletes them. Outcome: external embedding models populate the dual-index vector store.",
      "entry_point": "GET /automation/embeddings/{threat_model_id}/config; POST /automation/embeddings/{threat_model_id}",
      "evidence": [
        "docs/superpowers/specs/2026-04-10-external-embedding-apis-design.md#Overview",
        "api-schema/tmi-openapi.json:67377"
      ],
      "business_criticality": "low",
      "rank": 14,
      "rationale": "Optional integration for external embedding models.",
      "depends_on": [
        "J12"
      ],
      "requirement_ids": [],
      "operations": [
        "deleteEmbeddings",
        "getEmbeddingConfig",
        "ingestEmbeddings"
      ],
      "user_supplied": false
    },
    {
      "id": "J15",
      "name": "Maintain teams and projects",
      "actor": "user",
      "narrative": "Users create teams and projects, edit them, attach notes and metadata, and link a threat model or survey response to a project via project_id. Outcome: reviews are organized under projects owned by teams.",
      "entry_point": "POST /teams; POST /projects; PATCH /projects/{id}",
      "evidence": [
        "api-schema/tmi-openapi.json:52575",
        "api-schema/tmi-openapi.json:55649"
      ],
      "business_criticality": "low",
      "rank": 15,
      "rationale": "Organizational grouping; not on the review critical path.",
      "depends_on": [
        "J1"
      ],
      "requirement_ids": [],
      "operations": [
        "bulkCreateProjectMetadata",
        "bulkCreateTeamMetadata",
        "bulkReplaceProjectMetadata",
        "bulkReplaceTeamMetadata",
        "bulkUpsertProjectMetadata",
        "bulkUpsertTeamMetadata",
        "createProject",
        "createProjectMetadata",
        "createProjectNote",
        "createTeam",
        "createTeamMetadata",
        "createTeamNote",
        "deleteProject",
        "deleteProjectMetadata",
        "deleteProjectNote",
        "deleteTeam",
        "deleteTeamMetadata",
        "deleteTeamNote",
        "getProject",
        "getProjectMetadata",
        "getProjectNote",
        "getTeam",
        "getTeamMetadata",
        "getTeamNote",
        "listProjectNotes",
        "listProjects",
        "listTeamNotes",
        "listTeams",
        "patchProject",
        "patchProjectNote",
        "patchTeam",
        "patchTeamNote",
        "updateProject",
        "updateProjectMetadata",
        "updateProjectNote",
        "updateTeam",
        "updateTeamMetadata",
        "updateTeamNote"
      ],
      "user_supplied": false,
      "evidence_gaps": "No requirement, spec, or wiki page was read for teams or projects; evidence is the OpenAPI surface only."
    },
    {
      "id": "J16",
      "name": "Register and operate a webhook subscription",
      "actor": "administrator",
      "narrative": "An administrator registers a webhook subscription (URL checked against requirements and a deny list, optional secret returned once), tests it with a challenge, views deliveries, and patches or deletes it. Receivers report delivery status by callback. Outcome: events are delivered to the receiver.",
      "entry_point": "POST /admin/webhooks/subscriptions; POST /admin/webhooks/subscriptions/{id}/test; GET /admin/webhooks/deliveries",
      "evidence": [
        "wiki:API-Workflows.md:518",
        "wiki:Webhook-Integration.md:1",
        "api-schema/tmi-openapi.json:61665"
      ],
      "business_criticality": "low",
      "rank": 16,
      "rationale": "Demoted by the user; supports the automation trigger channel.",
      "depends_on": [
        "J1"
      ],
      "requirement_ids": [
        "R38"
      ],
      "operations": [
        "cancelWebhookDelivery",
        "createWebhookSubscription",
        "deleteWebhookSubscription",
        "getWebhookDelivery",
        "getWebhookDeliveryStatus",
        "getWebhookSubscription",
        "listMyWebhookDeliveries",
        "listWebhookDeliveries",
        "listWebhookSubscriptions",
        "patchAdminWebhookSubscription",
        "testWebhookSubscription",
        "updateWebhookDeliveryStatus"
      ],
      "user_supplied": false
    },
    {
      "id": "J17",
      "name": "Invoke an addon",
      "actor": "user, addon service",
      "narrative": "An administrator registers an addon; a user invokes it on a threat model object; the addon service reports progress by callback (status in_progress, completed, failed; status_percent 0-100) using a scoped delegation token. Outcome: addon results appear on the object.",
      "entry_point": "POST /addons/{id}/invoke",
      "evidence": [
        "wiki:Addon-System.md:409",
        "docs/superpowers/specs/2026-09-06-adr-direct-write-client-credentials.md#Context",
        "api-schema/tmi-openapi.json:37693"
      ],
      "business_criticality": "low",
      "rank": 17,
      "rationale": "Demoted by the user; extension point.",
      "depends_on": [
        "J6",
        "J16"
      ],
      "requirement_ids": [
        "R39"
      ],
      "operations": [
        "createAddon",
        "deleteAddon",
        "getAddon",
        "invokeAddon",
        "listAddons",
        "patchAddon"
      ],
      "user_supplied": false
    }
  ],
  "sources_read": [
    "docs.json journey_evidence[], requirements R1..R41, glossary (R42 dropped)",
    "wiki:API-Workflows.md (full read of structure; lines 1-450 read, remainder skimmed by operation)",
    "wiki:Surveys-and-Intake",
    "api-schema/tmi-openapi.json (path registrations, schemas, x-tmi-authz)",
    "docs/superpowers/specs/2026-10-17-adr-triage-access-by-reviewer-group.md",
    "docs/superpowers/specs/2026-03-14-create-threat-model-from-survey-design.md",
    "docs/superpowers/specs/2026-04-04-security-reviewer-filter-design.md",
    "docs/superpowers/specs/2026-09-06-adr-direct-write-client-credentials.md",
    "docs/superpowers/specs/2026-04-04-restrict-client-credential-creation-design.md",
    "docs/superpowers/specs/2026-09-16-adr-client-credential-addon-link.md",
    "docs/superpowers/specs/2026-06-11-399-cc-admin-denial-design.md",
    "docs/superpowers/specs/2026-05-09-step-up-and-admin-audit-design.md",
    "docs/superpowers/specs/2026-06-11-398-admin-audit-query-design.md",
    "docs/superpowers/specs/2026-11-20-adr-settings-precedence-row-wins.md",
    "docs/superpowers/specs/2026-04-26-microsoft-delegated-provider-design.md",
    "docs/superpowers/specs/2026-04-10-external-embedding-apis-design.md (header only)",
    "docs/superpowers/specs/2026-03-15-admin-users-name-filter-design.md"
  ],
  "cross_cutting_requirements": [
    "R34",
    "R40"
  ],
  "surface_coverage": "319 of 335 operations covered by 17 journeys; uncovered: createContentFeedback, createCurrentUserPreferences, createTimmyChatMessage, createTimmyChatSession, createUsabilityFeedback, deleteTimmyChatSession, getContentFeedback, getCurrentUserPreferences, getTimmyChatSession, getUsabilityFeedback, listContentFeedback, listTimmyChatMessages, listTimmyChatSessions, listUsabilityFeedback, refreshTimmySources, updateCurrentUserPreferences"
}
```
