# Arazzo full coverage and scripted-file retirement (#1310) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Cover every operation in `api-schema/tmi-openapi.json` (minus seven exempt operations) with journey-shaped Arazzo workflows, enforce that coverage in lint and CI, then retire the scripted `tmi.arazzo.yaml`.

**Architecture:** Two Arazzo files: `tmi-journeys.arazzo.yaml` (critical journeys J1–J17, extended with sub-flow workflows) and a new `tmi-additional-journeys.arazzo.yaml` (journeys A1–A3 from `docs/additional-journeys.md`). `scripts/check-arazzo-journeys.py` checks both files and a coverage rule over their union plus an exempt list. One wrapper script runs every Arazzo check, called by `make lint`, `package.json` and CI.

**Tech Stack:** Arazzo 1.0.1 YAML, Python 3.11+ via `uv run` (pyyaml, pytest), vacuum 0.29.7, GitHub Actions.

**Spec:** `docs/superpowers/specs/2026-12-04-adr-user-journeys-artifacts.md`, section "Amendment: full coverage, then retirement".

## Global Constraints

- Do not edit `api-schema/tmi-openapi.json`, `api/api.go`, `.version` or `api/version.go`.
- Do not edit the journey set in `docs/journeys.md` (J1–J17 stay as they are).
- Exempt operations (exactly these seven): `handleOAuthCallback`, `contentOAuthCallback`, `initiateSAMLLogin`, `processSAMLResponse`, `processSAMLLogout`, `processSAMLLogoutPost`, `grantMicrosoftFilePermission`.
- **Journey shape (the main acceptance criterion):** every workflow whose `workflowId` does not end in `-failure-paths` has at least 3 steps, and at least one step uses a `$steps.<id>.outputs.<name>` produced by an earlier step. No single-operation workflows.
- Follow the existing conventions of `tmi-journeys.arazzo.yaml`: bearer tokens are workflow inputs named `<role>_token` (for example `reviewer_token`, `admin_token`), passed as an `Authorization` header parameter `Bearer {$inputs.<role>_token}`. Success criteria use `$statusCode == N`. Assert only status codes the spec declares for that operation. Request bodies must match the operation's request schema (required fields present, no read-only fields).
- Where the spec declares a failure response that is meaningful for the flow (404 after delete, 409 on conflict, 400 on invalid input), include it, either as a step in the sub-flow or in that journey's `*-failure-paths` workflow.
- Sub-flow `workflowId` format: `J<n>-<kebab-description>` (for example `J6-asset-lifecycle-and-metadata`); its `summary` names the parent journey.
- Python scripts carry uv inline metadata; lint with `uv run ruff check` and `uv run ruff format`.
- Commits: conventional, end with the attribution trailer the controller gives you.

## Review Focus

1. A workflow that lists the right operations but is a chain of unrelated single calls (no data flow). Expected: rejected by the check's chaining rule. Reviewers must also read the workflow and confirm it tells a story a user would do.
2. A request body that is missing a required field or sends a read-only one (`id`, `created_at`). Nothing executes these workflows, so reviewers spot-check bodies against the spec schema.
3. An exempt entry that is also covered, missing a reason, or not in the spec. Expected: the check fails. Tested in Task 1.
4. The committed vacuum ignore file is stale after workflows change. Expected: the wrapper fails and says to regenerate. Tested in Task 12.
5. An operation that is listed under two journeys. It needs coverage only once: at the start of each task, run `--uncovered` and skip anything already covered.

---

### Task 1: Coverage check with exempt list and journey-shape rule

**Files:**
- Modify: `scripts/check-arazzo-journeys.py`
- Create: `api-schema/arazzo-coverage-exempt.yaml`
- Create: `scripts/test_check_arazzo_journeys.py`

**Interfaces:**
- Produces, CLI (later tasks rely on it):
  - `uv run scripts/check-arazzo-journeys.py`: runs the existing per-file checks on both default files (`api-schema/tmi-journeys.arazzo.yaml`, `api-schema/tmi-additional-journeys.arazzo.yaml`), plus the journey-shape rule, the exempt-list rules and the coverage rule. Exit 0 when clean, 1 on any finding (one finding per line, naming the file, workflow or operation).
  - `--files A.yaml [B.yaml ...]`: overrides the file list. `--spec PATH` and `--exempt PATH` override the defaults.
  - `--skip-coverage`: runs everything except the coverage rule (used by Tasks 2 to 10).
  - `--uncovered`: prints the uncovered operationIds, sorted, one per line, and exits 0.
  - A missing file in the list is a finding, not a crash.
- Produces, the exempt file format:
  ```yaml
  exempt:
    - operationId: handleOAuthCallback
      reason: <one sentence>
  ```

- [ ] **Step 1: Write failing pytest tests** in `scripts/test_check_arazzo_journeys.py`. Load the script with `importlib` as `scripts/test_cats_check_fixtures.py` does, build a tiny spec and Arazzo files in `tmp_path`, and run the check through `subprocess` (`uv run scripts/check-arazzo-journeys.py --files ... --spec ... --exempt ...`). Tests:
  - `test_full_coverage_passes`: two files that together cover every spec operation; exit 0.
  - `test_uncovered_operation_fails`: the output names the missing operationId; exit 1.
  - `test_exempt_counts_as_covered`: exit 0.
  - `test_exempt_not_in_spec_fails`, `test_exempt_without_reason_fails`, `test_exempt_also_covered_fails`.
  - `test_two_step_workflow_fails`, and `test_unchained_workflow_fails` (3 steps, no `$steps.` reference); `test_failure_paths_workflow_may_be_short` (`X-failure-paths` with 1 step passes).
  - `test_missing_file_is_a_finding`.
  - `test_uncovered_flag_lists_and_exits_zero`.
- [ ] **Step 2: Run them; expect failures.** `uv run --with pytest --with pyyaml pytest scripts/test_check_arazzo_journeys.py -q`
- [ ] **Step 3: Implement.** Refactor the existing module-level checks into a function that takes `(arazzo_doc, path, spec_ops)` and returns findings. Build the covered set from parsed steps (`operationId`, also `operationPath` if present), never with a regex. Keep every existing check unchanged in behavior.
- [ ] **Step 4: Write `api-schema/arazzo-coverage-exempt.yaml`** with the seven operations and these reasons:
  - `handleOAuthCallback`: browser redirect target of the IdP's authorization flow.
  - `contentOAuthCallback`: browser redirect from a content provider's consent page.
  - `initiateSAMLLogin`: starts a browser redirect to an external SAML IdP.
  - `processSAMLResponse`: needs an assertion signed by a real SAML IdP.
  - `processSAMLLogout` and `processSAMLLogoutPost`: need a logout request from a real SAML IdP.
  - `grantMicrosoftFilePermission`: needs live Microsoft Graph and a file picked in the browser.
- [ ] **Step 5: Tests pass; the real files pass with `--skip-coverage`.** If an existing non-failure-path workflow breaks the journey-shape rule, fix that workflow (add a chained step), not the rule. `--uncovered` on the real files should list about 223 operations; save the list in the task report.
- [ ] **Step 6: ruff, then commit** (`test(api-schema): add Arazzo coverage, exempt and journey-shape checks`).

### Task 2: Additional journeys A1–A3

**Files:**
- Create: `docs/additional-journeys.md`
- Create: `api-schema/tmi-additional-journeys.arazzo.yaml`
- Create: `api-schema/tmi-additional-journeys.arazzo.vacuum-ignore.yaml` (generated)

**Interfaces:** consumes Task 1's CLI. Produces the second Arazzo file at the default path.

- [ ] **Step 1: Write `docs/additional-journeys.md`.** Mirror the structure of `docs/journeys.md`: header, summary table, one section per journey, and a closing `json` block with `"contract_version": "2.0.0"` and `candidates` using the same keys (`id`, `name`, `actor`, `narrative`, `entry_point`, `evidence`, `operations`, `rank`, `business_criticality`, `depends_on`, `rationale`, `requirement_ids`, `user_supplied`). The header says these are secondary journeys outside the critical set, added for coverage per the ADR amendment (#1310). Journeys:
  - **A1: Ask Timmy about a threat model** (security reviewer; depends on J6): `createTimmyChatSession`, `listTimmyChatSessions`, `getTimmyChatSession`, `createTimmyChatMessage`, `listTimmyChatMessages`, `refreshTimmySources`, `deleteTimmyChatSession`.
  - **A2: Give feedback on content and usability** (user; depends on J1): `createContentFeedback`, `listContentFeedback`, `getContentFeedback`, `createUsabilityFeedback`, `listUsabilityFeedback`, `getUsabilityFeedback`.
  - **A3: Manage personal preferences** (user; depends on J1): `createCurrentUserPreferences`, `getCurrentUserPreferences`, `updateCurrentUserPreferences`.
  
  Read the spec operations, and the wiki under the path in `.local/repos.json`, for narratives and evidence lines.
- [ ] **Step 2: Write the Arazzo file.** Use the same `arazzo`, `info` (version = the spec's current `info.version`) and `sourceDescriptions` (`./tmi-openapi.json`) shape as the journeys file. One main workflow per journey, plus `A1-…-failure-paths` covering at least one declared 4xx (for example a message to a deleted session returns 404).
- [ ] **Step 3: Generate the ignore file and lint.** `uv run scripts/gen-arazzo-journeys-ignore.py api-schema/tmi-additional-journeys.arazzo.yaml api-schema/tmi-additional-journeys.arazzo.vacuum-ignore.yaml`, then `vacuum lint -b -d -r arazzo-journeys-spectral.yaml --ignore-file api-schema/tmi-additional-journeys.arazzo.vacuum-ignore.yaml api-schema/tmi-additional-journeys.arazzo.yaml`. Expect no errors.
- [ ] **Step 4:** `uv run scripts/check-arazzo-journeys.py --skip-coverage` exits 0, and `--uncovered` no longer lists any of the 16 operations.
- [ ] **Step 5: Commit** (`docs(journeys): add additional journeys A1-A3 and their Arazzo workflows`).

### Tasks 3–11: Sub-flow workflows in `tmi-journeys.arazzo.yaml`

Every one of these tasks uses the same steps, applied to its own operation list. The lists come from each journey's `operations` in `docs/journeys.md`, minus the operations already covered and the exempt ones.

**Files:**
- Modify: `api-schema/tmi-journeys.arazzo.yaml`
- Regenerate: `api-schema/tmi-journeys.arazzo.vacuum-ignore.yaml`

- [ ] **Step 1:** `uv run scripts/check-arazzo-journeys.py --uncovered > /tmp/before.txt`. Your scope is the intersection of your list with this output.
- [ ] **Step 2:** Add 1 to 4 sub-flow workflows under the named journey that together use every operation in scope. Each one is a realistic lifecycle: create, read and list, update or patch, delete, then confirm 404 or restore, with outputs chained between steps. Bulk metadata operations go in a metadata sub-flow (bulk create, then by-key get and update, bulk upsert, bulk replace, list, delete by key). Put declared failure statuses in the journey's existing `*-failure-paths` workflow, or create one.
- [ ] **Step 3:** Regenerate the ignore file (`uv run scripts/gen-arazzo-journeys-ignore.py`), then run vacuum lint on the file. Expect no errors.
- [ ] **Step 4:** `uv run scripts/check-arazzo-journeys.py --skip-coverage` exits 0, and `--uncovered` contains none of your operations.
- [ ] **Step 5: Commit** (`test(api-schema): add <journey> sub-flow Arazzo workflows`).

Operation lists:

- **Task 3: J6 threat model and threats.**
  - Model: `bulkReplaceThreatModelMetadata`, `bulkUpsertThreatModelMetadata`, `createThreatModel`, `deleteThreatModel`, `deleteThreatModelMetadataByKey`, `deleteThreatModelThreat`, `getAuditEntry`, `getThreatModelMetadata`, `getThreatModelMetadataByKey`, `restoreThreat`, `restoreThreatModel`, `rollbackToVersion`, `updateThreatModel`, `updateThreatModelMetadataByKey`, `updateThreatModelThreat`.
  - Threats: `bulkCreateThreatMetadata`, `bulkDeleteThreatModelThreats`, `bulkReplaceThreatMetadata`, `bulkUpdateThreatModelThreats`, `bulkUpsertThreatMetadata`, `createThreatMetadata`, `deleteThreatMetadataByKey`, `getThreatAuditTrail`, `getThreatMetadata`, `getThreatMetadataByKey`, `updateThreatMetadataByKey`.
- **Task 4: J6 assets and documents.**
  - Assets: `bulkCreateThreatModelAssetMetadata`, `bulkCreateThreatModelAssets`, `bulkReplaceThreatModelAssetMetadata`, `bulkUpsertThreatModelAssetMetadata`, `bulkUpsertThreatModelAssets`, `createThreatModelAssetMetadata`, `deleteThreatModelAsset`, `deleteThreatModelAssetMetadata`, `getAssetAuditTrail`, `getThreatModelAssetMetadata`, `getThreatModelAssetMetadataByKey`, `getThreatModelAssets`, `restoreAsset`, `updateThreatModelAsset`, `updateThreatModelAssetMetadata`.
  - Documents: `bulkCreateDocumentMetadata`, `bulkCreateThreatModelDocuments`, `bulkReplaceDocumentMetadata`, `bulkUpsertDocumentMetadata`, `bulkUpsertThreatModelDocuments`, `createDocumentMetadata`, `deleteDocumentMetadataByKey`, `deleteThreatModelDocument`, `getDocumentAuditTrail`, `getDocumentMetadata`, `getDocumentMetadataByKey`, `patchThreatModelDocument`, `restoreDocument`, `updateDocumentMetadataByKey`, `updateThreatModelDocument`.
- **Task 5: J6 repositories and notes.**
  - Repositories: `bulkCreateRepositoryMetadata`, `bulkCreateThreatModelRepositories`, `bulkReplaceRepositoryMetadata`, `bulkUpsertRepositoryMetadata`, `bulkUpsertThreatModelRepositories`, `createRepositoryMetadata`, `deleteRepositoryMetadataByKey`, `deleteThreatModelRepository`, `getRepositoryAuditTrail`, `getRepositoryMetadata`, `getRepositoryMetadataByKey`, `getThreatModelRepositories`, `getThreatModelRepository`, `patchThreatModelRepository`, `restoreRepository`, `updateRepositoryMetadataByKey`, `updateThreatModelRepository`.
  - Notes: `bulkCreateNoteMetadata`, `bulkReplaceNoteMetadata`, `bulkUpsertNoteMetadata`, `createNoteMetadata`, `deleteNoteMetadataByKey`, `deleteThreatModelNote`, `getNoteAuditTrail`, `getNoteMetadata`, `getNoteMetadataByKey`, `getThreatModelNote`, `getThreatModelNotes`, `restoreNote`, `updateNoteMetadataByKey`, `updateThreatModelNote`.
- **Task 6: J6 diagrams, J13 and J5.**
  - J6 diagrams: `bulkCreateDiagramMetadata`, `bulkReplaceDiagramMetadata`, `bulkUpsertDiagramMetadata`, `deleteDiagramMetadataByKey`, `deleteThreatModelDiagram`, `getDiagramAuditTrail`, `getDiagramMetadata`, `getDiagramMetadataByKey`, `getThreatModelDiagram`, `getThreatModelDiagrams`, `patchThreatModelDiagram`, `restoreDiagram`, `updateDiagramMetadataByKey`, `updateThreatModelDiagram`.
  - J13 (automation account): `bulkCreateThreatModelAssets`, `bulkCreateThreatModelRepositories`, `bulkUpsertThreatModelMetadata`.
  - J5: `updateThreatModel`.
  - Diagram cells must be built with valid node and edge shapes per the spec's `DfdDiagram` schema.
- **Task 7: J1, J9, J11, J12, J16 and J17.**
  - J1: `deleteMyIdentity`, `getCurrentUser`, `getJWKS`, `getOAuthAuthorizationServerMetadata`, `getOAuthProtectedResourceMetadata`, `getOpenIDConfiguration`, `getProviderGroups`, `getSAMLMetadata`, `getSAMLProviders`, `listSAMLUsers`, `logoutCurrentUser`.
  - J9: `deleteMyContentToken`.
  - J11: `deleteSystemSetting`, `getAdminThreatModelAuditEntry`, `getApiInfo`, `getClientConfig`, `getServerInfo`, `reencryptSystemSettings`.
  - J12: `createAdminUserClientCredential`, `deleteAdminUserClientCredential`, `listAdminUserClientCredentials`.
  - J16: `cancelWebhookDelivery`, `deleteWebhookSubscription`, `getWebhookDeliveryStatus`, `listMyWebhookDeliveries`, `listWebhookSubscriptions`.
  - J17: `patchAddon`.
  - Discovery operations make a "client bootstraps from discovery documents" J1 sub-flow: `getApiInfo` and `getClientConfig` to the OIDC and OAuth metadata, then `getJWKS` using the `jwks_uri` path.
- **Task 8: Survey metadata and responses (J2, J3, J4, J7).**
  - J2: `bulkCreateAdminSurveyMetadata`, `bulkReplaceAdminSurveyMetadata`, `bulkUpsertAdminSurveyMetadata`, `createAdminSurveyMetadata`, `deleteAdminSurveyMetadataByKey`, `getAdminSurveyMetadata`, `getAdminSurveyMetadataByKey`, `updateAdminSurvey`, `updateAdminSurveyMetadataByKey`.
  - J3: `bulkCreateIntakeSurveyResponseMetadata`, `bulkReplaceIntakeSurveyResponseMetadata`, `bulkUpsertIntakeSurveyResponseMetadata`, `createIntakeSurveyResponseMetadata`, `deleteIntakeSurveyResponse`, `deleteIntakeSurveyResponseMetadataByKey`, `getIntakeSurveyResponseMetadata`, `getIntakeSurveyResponseMetadataByKey`, `getIntakeSurveyResponseTriageNote`, `listIntakeSurveyResponses`, `updateIntakeSurveyResponse`, `updateIntakeSurveyResponseMetadataByKey`.
  - J4 and J7: `getTriageSurveyResponseMetadata`, `getTriageSurveyResponseMetadataByKey`, `getTriageSurveyResponseTriageNote`, `listTriageSurveyResponseTriageNotes`.
  - `updateIntakeSurveyResponse` is a full PUT and replaces the resource: send `ui_state` and `project_id` (see #1307).
- **Task 9: J10.** `adminDeleteUserContentToken`, `adminDeleteUserIdentity`, `adminListUserContentTokens`, `deleteAddonInvocationQuota`, `deleteAdminUser`, `deleteUserAccount`, `deleteUserAPIQuota`, `deleteWebhookQuota`, `getAddonInvocationQuota`, `getAdminGroup`, `getWebhookQuota`, `listAddonInvocationQuotas`, `listAdminGroups`, `listMyGroupMembers`, `listMyGroups`, `listUserAPIQuotas`, `listWebhookQuotas`, `transferAdminUserOwnership`, `transferCurrentUserOwnership`, `updateAddonInvocationQuota`, `updateAdminGroup`, `updateWebhookQuota`. Admin operations need an interactive admin token; service-account tokens get 403 on `/admin/*`.
- **Task 10: J15.** `bulkCreateProjectMetadata`, `bulkCreateTeamMetadata`, `bulkReplaceProjectMetadata`, `bulkReplaceTeamMetadata`, `bulkUpsertProjectMetadata`, `bulkUpsertTeamMetadata`, `createProjectMetadata`, `createTeamMetadata`, `createTeamNote`, `deleteProject`, `deleteProjectMetadata`, `deleteProjectNote`, `deleteTeam`, `deleteTeamMetadata`, `deleteTeamNote`, `getProjectMetadata`, `getProjectNote`, `getTeam`, `getTeamMetadata`, `getTeamNote`, `listProjectNotes`, `listTeamNotes`, `listTeams`, `patchProjectNote`, `patchTeam`, `patchTeamNote`, `updateProject`, `updateProjectMetadata`, `updateProjectNote`, `updateTeam`, `updateTeamMetadata`, `updateTeamNote`.
- **Task 11: Sweep.** Run `--uncovered`. Any remaining operation goes into a sub-flow under the journey whose `operations` list it, or into A1–A3 if no journey lists it. Finish with `--uncovered` printing nothing and the full check (without `--skip-coverage`) exiting 0. Update the "Surface coverage" line in `docs/additional-journeys.md` if needed. Do not change `docs/journeys.md`.

### Task 12: One lint entry point, wired into make lint and CI

**Files:**
- Create: `scripts/lint-arazzo-journeys.sh`
- Modify: `scripts/lint.py`, `package.json`, `.github/workflows/security.yml` (the `openapi-validation` job), `arazzo-journeys-spectral.yaml` (header comment), `scripts/gen-arazzo-journeys-ignore.py` (docstring only, if it names one file)

**Interfaces:** `bash scripts/lint-arazzo-journeys.sh`: exit 0 when clean, nonzero otherwise.

- [ ] **Step 1: Write the script** (`set -euo pipefail`, absolute paths from the repo root). For each of the two Arazzo files:
  - regenerate its ignore file into a `mktemp` path and `diff` it against the committed one; on a difference, fail with `ignore file stale: run uv run scripts/gen-arazzo-journeys-ignore.py <arazzo> <ignore>`;
  - run `vacuum lint -b -d -r arazzo-journeys-spectral.yaml --ignore-file <ignore> <arazzo>`.

  Then run `uv run scripts/check-arazzo-journeys.py`. Fail fast with an actionable message if `vacuum` or `uv` is missing.
- [ ] **Step 2: Test the script.** Run it and see it pass. Append a dummy workflow to a copy and confirm the stale-ignore failure (restore afterwards). Remove one step's operation in a scratch copy and confirm the coverage failure. Record both outputs in the report.
- [ ] **Step 3: Wire it in.**
  - `scripts/lint.py`: add a step after the existing checks, `run_cmd(["bash", "scripts/lint-arazzo-journeys.sh"], cwd=project_root)`, with a `log_info` line.
  - `package.json`: replace `arazzo:lint:journeys` with `bash scripts/lint-arazzo-journeys.sh`.
  - `security.yml` `openapi-validation` job, after "Install vacuum": add `astral-sh/setup-uv@v7` (the same pin as `deps-bump.yml`), then a step that runs `bash scripts/lint-arazzo-journeys.sh` and `uv run --with pytest --with pyyaml pytest scripts/test_check_arazzo_journeys.py -q`.
- [ ] **Step 4:** `make lint` passes.
- [ ] **Step 5: Commit** (`ci(api-schema): run the Arazzo journeys lint and coverage check in make lint and CI`).

### Task 13: Retire the scripted Arazzo file

**Files:**
- Move: `scripts/manage-arazzo.py`, `scripts/generate-arazzo-scaffold.sh`, `scripts/enhance-arazzo-with-workflows.py`, `scripts/validate-arazzo.py` → `scripts/archive/arazzo/`
- Create: `scripts/archive/arazzo/README.md`
- Delete: `api-schema/tmi.arazzo.yaml`, `api-schema/tmi.arazzo.json`, `api-schema/arazzo/` (scaffolds)
- Modify: `Makefile` (lines ~753–772: the `.PHONY` entries and the `arazzo-install`, `arazzo-scaffold`, `arazzo-enhance`, `generate-arazzo` and `validate-arazzo` targets), `package.json` (`arazzo:scaffold`, `arazzo:lint`), `scripts/help.py` (lines ~121–125), `scripts/README.md` (lines ~25–27), `.claude/CLAUDE.md` (the `pnpm run arazzo:lint` note under Related Projects becomes `pnpm run arazzo:lint:journeys` (runs scripts/lint-arazzo-journeys.sh))
- Keep: `arazzo-spectral.yaml` (extended by `arazzo-journeys-spectral.yaml`) and `api-schema/api-workflows.json` (read by the test and postman docs)

- [ ] **Step 1:** `rg -n -i 'tmi\.arazzo|arazzo/scaffolds|manage-arazzo|generate-arazzo|enhance-arazzo|validate-arazzo|arazzo:scaffold|arazzo:lint\b' . --glob '!docs/superpowers/**'`. Also run the same search in the wiki checkout (path from `.local/repos.json`) and list wiki hits in the report; don't edit the wiki.
- [ ] **Step 2:** Use `git mv` for the scripts. Write the README: retired 2026-12-05 by #1310, kept for historical interest, unmaintained, generated `tmi.arazzo.yaml` (last in git at the commit before this one), superseded by `tmi-journeys.arazzo.yaml` and `tmi-additional-journeys.arazzo.yaml`.
- [ ] **Step 3:** Delete the generated files and edit the references listed above. Step 1's search, rerun outside `docs/superpowers/` and `scripts/archive/`, returns nothing.
- [ ] **Step 4:** `make help` (or `uv run scripts/help.py`) runs; `bash scripts/lint-arazzo-journeys.sh` passes; `make verify` passes (show the last lines).
- [ ] **Step 5: Commit** (`chore(api-schema): retire the scripted tmi.arazzo.yaml; archive its generators`). The body includes `Closes #1310`.
