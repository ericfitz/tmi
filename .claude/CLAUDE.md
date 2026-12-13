# CLAUDE.md

## Project overview

TMI is a Go service implementing the REST API and store for a security review process, from request (intake) through analysis and followup, centered on threat modeling with collaborative data flow diagrams. Artifacts can be created, read, or updated by machines or humans interchangeably, and the service is designed to be integrated with and extended without code changes. The REST API is defined by an OpenAPI 3 spec (`api-schema/tmi-openapi.json`), which is the source of truth; real-time collaborative diagram editing runs over WebSockets, defined by an AsyncAPI spec. Auth is OAuth or SAML with JWT, RBAC assigns roles to users or groups, and persistence is via GORM.

Sibling projects (client, wiki, etc.) are registered in `.local/repos.json`; check it for local paths before fetching from GitHub.

## Code structure

### Storage

`api/store.go` declares the store interfaces (DiagramStore, ThreatModelStore, etc.); each entity type has a GORM-backed implementation (`api/*_store_gorm.go`) with CRUD and concurrency control. There is no generic `Store[T]`. Validate entity fields before storing; use the `WithTimestamps` interface for entities with `created_at`/`modified_at`.

PostgreSQL for persistence, Redis for caching and sessions, in-memory storage for tests. Schema is managed by GORM `AutoMigrate()` from struct tags in `api/models/*.go` (single source of truth). **Oracle ADB is a supported production target**; any DB-touching change must be reviewed by the `oracle-db-admin` subagent (see Policies).

### OpenAPI and code generation

- `make generate-api` runs oapi-codegen v2 (`oapi-codegen-config.yml`, gin-middleware package) to produce `api/api.go`: Gin server handlers and the embedded spec. Gin, not Echo.
- OpenAPI validation middleware clears security schemes; auth is the JWT middleware's job.
- `make validate-openapi` (jq + Vacuum with OWASP rules) writes `api-schema/openapi-validation-report.json`. `make validate-asyncapi` for the WS spec.
- Public endpoints (OAuth, OIDC, SAML) carry the `x-public-endpoint` vendor extension and are intentionally unauthenticated per their RFCs.

**Discriminator union type safety — CRITICAL:** never call the generated `FromNode`, `MergeNode`, `FromMinimalNode`, or `MergeMinimalNode` in non-generated code. They currently marshal the value as given, because oapi-codegen v2.9.0 assigns the discriminator in `From<Variant>`/`Merge<Variant>` only when the discriminator mapping has exactly one entry per oneOf member (cells.items has 2 members and 6 mapping entries, so nothing is assigned). Collapsing `Node`'s five `shape` entries to one would make the union qualify and hardcode a single shape into every node; the safe helpers are the guard. Use `SafeFromNode()` / `SafeFromEdge()` from `api/cell_union_helpers.go`. Affected unions: `DfdDiagram_Cells_Item`, `DfdDiagramInput_Cells_Item`, `MinimalCell`. `make check-unsafe-union-methods` enforces this (part of `make lint`).

**Nullable optional properties need `x-omitempty: true`:** oapi-codegen v2.9.0 drops `omitempty` from `nullable: true` fields (a nil pointer would serialize as `null`), so every nullable, non-required property carries `x-omitempty: true` to keep the wire format; a required nullable property inherited from a base that annotates it must be redeclared as nullable in the derived schema, or the base annotation wins (see `RepositoryBulkUpdateItem.name`). Check by diffing the `json:` tags of `api/api.go` before and after regenerating.

## Commands

**MANDATORY: always use Make targets.** Never run `go run`, `go test`, `./bin/tmiserver`, `docker run`, or `docker exec` directly; the targets carry the required environment. `make list-targets` lists everything.

- Build: `make build-server` → `bin/tmiserver`. Lint: `make lint` (golangci-lint). Generate API: `make generate-api`.
- Done gate: `make verify` (build; `go vet`; `make lint` plus lint on `./...` as CI does; `go vet -tags oracle`; `go test -race -short ./...`; `go vet` and `go test -short` again with `-tags test`, which is the only pass that builds files tagged `dev || test`; mirrors `.github/workflows/security.yml`). Integration tests (`make test-integration*`) are separate and need a live stack.
- Dev environment: `make dev-up` deploys the full stack into a Kubernetes cluster in the `tmi-platform` namespace. `CLUSTER` is required on every dev-\* target, with no default: `CLUSTER=docker-desktop` (local) or `CLUSTER=k3s` (remote). The stack runs the server and Redis as Deployments, PostgreSQL and NATS as StatefulSets; server at localhost:8080. `DB=oracle` uses an external managed Oracle ADB instead. `make dev-down` (keeps DB data), `make dev-status`, `make dev-reset`/`make dev-nuke` (soft/hard reset), `make clean-everything`. Orchestration is `scripts/devenv.py`; manifests are under `deployments/k8s/dev/<cluster>/`. **PostgreSQL data lives in a Kubernetes PVC (`data-postgres-0`)**, not a host Docker volume; re-provisioning the PVC starts from an empty database.
- kubectl: always pass `--context` (docker-desktop, k3s-rp, or the EKS ARN). `make dev-up`/`dev-deploy CLUSTER=k3s` switches the ambient context to k3s-rp, so switch it back afterwards.
- Health check: `curl http://localhost:8080/` (root endpoint; **there is no /health**).
- Config: `.env.dev` and `config-development.yaml`; `config-example.yml` (generated by `cmd/genconfig`) is the annotated template. Local Postgres credentials are under `database.postgres.*` in `config-development.yaml` (mirrored as `POSTGRES_*` in `.env.dev`). Dev/test logs go to `logs/tmi.log`. TLS is configurable.

## Testing

**Never disable or skip failing tests; find and fix the root cause.**

- Unit: `make test-unit` (`name=TestName` for one test; options `count1=true passfail=true`)
- Integration: `make test-integration` / `make test-integration-pg` (PostgreSQL); `make test-integration-oci` (Oracle ADB, needs `scripts/oci-env.sh`)
  - Integration test function names must contain `Integration` (Oracle-only tests: `OracleIntegration`); the runner selects tests with `-run Integration`, so a misnamed test silently never runs.
- Coverage: `make test-coverage`

### CATS API fuzzing

CATS fuzzes the API via the portable `test-api-fuzzing@estack` plugin (`make cats-fuzz`, `/test-api-fuzzing:run`, `/test-api-fuzzing:analyze`, `/test-api-fuzzing:fp`, `/test-api-fuzzing:report`). Before any CATS run, seeding, analysis, or false-positive work, load the project `cats-tmi` skill: it holds the TMI-specific run-validity gates and gotchas.

### OAuth callback stub

OAuth 2.0 + PKCE test harness for manual and automated flows (`scripts/oauth-client-callback-stub.py`; logs at `/tmp/oauth-stub.log`). Always use a normal OAuth login with the `tmi` provider for any dev or test task needing auth. `make start-oauth-stub` / `make stop-oauth-stub`.

| Endpoint              | Purpose                                          |
| --------------------- | ------------------------------------------------ |
| `POST /oauth/init`    | Initialize OAuth flow, returns authorization URL |
| `POST /flows/start`   | Start automated e2e flow, returns flow_id        |
| `GET /flows/{id}`     | Poll flow status and retrieve tokens             |
| `GET /creds?userid=X` | Retrieve saved credentials for user              |
| `POST /refresh`       | Refresh access token                             |

```bash
make start-oauth-stub
curl -X POST http://localhost:8079/flows/start -H 'Content-Type: application/json' -d '{"userid": "alice"}'
curl "http://localhost:8079/creds?userid=alice" | jq '.access_token'   # after the flow completes
```

By convention `charlie` is the administrator user; `alice`, `bob`, etc. are ordinary users.

### WebSocket test harness

`wstest/` is a standalone Go app: `make wstest`, `make monitor-wstest`.

```bash
./wstest --user alice --host --participants "bob,charlie"  # host
./wstest --user bob                                        # participant
```

## Authentication

**login_hint** on `/oauth2/authorize?idp=tmi` gives predictable test users (TMI provider only, not in production builds). Format `^[a-zA-Z0-9-]{3,20}$`, case-insensitive.

```bash
curl "http://localhost:8080/oauth2/authorize?idp=tmi&login_hint=alice"     # alice@tmi.local, "Alice (TMI User)"
curl "http://localhost:8080/oauth2/authorize?idp=tmi"                      # random testuser-12345678@tmi.local
curl "http://localhost:8080/oauth2/authorize?idp=tmi&login_hint=alice&client_callback=http://localhost:8079/"
```

**Client credentials grant** (RFC 6749 §4.4) for webhooks, addons, automation. Like GitHub PATs: the secret is shown once at creation; the token acts as the creating user **except on `/admin/*`**, where service-account tokens are denied (403) — admin operations require interactive PKCE auth (#399). Client IDs are `tmi_cc_*`, secrets bcrypt-hashed, tokens live 1 hour with JWT subject `sa:{id}:{owner}`.

| Endpoint                             | Purpose                                 |
| ------------------------------------ | --------------------------------------- |
| `POST /me/client_credentials`        | Create credential (returns secret once) |
| `GET /me/client_credentials`         | List credentials (no secrets)           |
| `DELETE /me/client_credentials/{id}` | Delete and revoke credential            |

```bash
curl -X POST http://localhost:8080/oauth2/token \
  -d "grant_type=client_credentials" -d "client_id=tmi_cc_..." -d "client_secret=..."
# {"access_token": "...", "token_type": "Bearer", "expires_in": 3600}
```

## Policies

**Zero 500 errors.** Every 500 found in any testing (unit, integration, API, CATS) is investigated and fixed before release: file a `bug` issue in the current milestone and replace the unhandled condition with the right 4xx or graceful handling. Never dismiss one as an edge case or fuzzer artifact; if the server can return 500, it will in production.

**Documented status codes only.** The server must never return a status code the OpenAPI spec doesn't document for that operation, including 4xx. If a handler legitimately needs a new code, add it to the spec and regenerate; that is expected and encouraged. CATS "undocumented response code" true positives are handled like 500s.

**Client bug triage.** If the root cause of a problem is in the client ([tmi-ux](https://github.com/ericfitz/tmi-ux)) rather than the server — the server follows the spec but the client mishandles the response, sends malformed requests, misuses the auth flow, or mishandles documented errors — stop, explain the evidence, and ask: "This appears to be a client bug. Would you like me to file a bug against tmi-ux?" If confirmed, file it with the `/file-client-bug` skill, then resume remaining server work or report the task blocked.

**Oracle compatibility review.** PostgreSQL in development, Oracle ADB in production; they diverge subtly (cascade semantics, identifier limits, types, error codes, isolation, upsert syntax) and Oracle-only bugs are expensive. Any change that can affect Oracle must be reviewed by the **`oracle-db-admin` subagent** (invoke the `oracle-db-admin` skill; definition in `.claude/agents/oracle-db-admin.md`) before the task is complete. What counts: migrations, GORM models/tags, `*_repository.go`, `*_store_gorm.go`, raw SQL, transaction/locking patterns, FKs/cascades, JSON/CLOB handling, retry logic, `internal/dberrors/`, schema-affecting config; when in doubt, dispatch. Before committing a schema or FK change, also check for residual constraints and GORM hooks; prefer `UpdateColumn` over `Save` when a hook must be bypassed. A **minor or patch** bump of `github.com/godror/godror` or any other DB driver does **not** need review (no TMI code changes; normal gates still apply); a **major** bump, or any bump with accompanying code changes, does. Verdicts: `APPROVED` (proceed, note it in the summary); `APPROVED WITH NOTES` (fix the easy items now, file follow-ups); `BLOCKING ISSUES` (fix every item, or get an explicit user waiver with reasoning). Don't argue with findings in your own head; if one seems wrong, ask the user to adjudicate.

## Task completion checklist

1. `make verify` (the done gate; show its last lines in the completion report)
2. If `api-schema/tmi-openapi.json` changed: `make validate-openapi`, then `make generate-api`
3. If any Go file changed (including regenerated `api/api.go`): `make test-integration` for API functionality, in addition to the gate. Not required when only non-Go files changed.
4. If DB-touching code changed: Oracle review (above); address every BLOCKING finding first
5. If the schema changed: update `cmd/dbtool/` to match
6. Suggest a conventional commit message
7. If tied to a GitHub issue: the resolving commit references it (`Fixes #123` / `Closes #123` in the body) and the issue is closed as done (manually, if the commit was not directly to main)

## Guidelines

**Logging — CRITICAL:** never import the standard `log` package or use print-based logging (`fmt.Println`). Always use `github.com/ericfitz/tmi/internal/slogging`: `slogging.Get()` globally or `slogging.Get().WithContext(c)` per request; levels `Debug/Info/Warn/Error`. For fatal startup errors, `slogging.Get().Error()` then `os.Exit(1)` instead of `log.Fatalf()`.

**Staticcheck:** `api/api.go` is generated and carries many expected ST1005 warnings (capitalized error strings); ignore them (`staticcheck ./... | grep -v "api/api.go"`). All expected issues are in that file.

**API design:** OpenAPI 3.0.3; `snake_case` JSON properties, path segments, and parameters (RFC-mandated `kebab-case` only under `/.well-known/`); `PascalCase` schema names; `camelCase` operation IDs; `Title Case` tags. Describe every property and endpoint; document error responses (401, 403, 404); UUID IDs, ISO8601 timestamps; reader/writer/owner roles; bearer JWT; JSON Patch for partial updates; limit/offset pagination.

**URL patterns** — pick the first that applies:

| Pattern                   | Authorization                             | Example                                       | When                                                                                                                                                |
| ------------------------- | ----------------------------------------- | --------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Protocol**              | Per RFC                                   | `/oauth2/token`, `/.well-known/jwks.json`     | Auth/identity endpoints defined by external standards                                                                                               |
| **User-scoped**           | Current user                              | `/me/preferences`                             | Personal resources for the requester                                                                                                                |
| **Resource-hierarchical** | Parent ownership (readers/writers/owners) | `/threat_models/{id}/assets/{id}`             | A parent resource controls access                                                                                                                   |
| **Domain-segregated**     | Workflow stage                            | `/admin/surveys/{id}`, `/intake/surveys/{id}` | Same resource, different capabilities per stage (default prefixes `/admin/`, `/intake/`, `/triage/`; new prefix only when the workflow doesn't fit) |
| **Cross-cutting**         | Ownership + admin                         | `/projects/{id}`, `/addons/{id}`              | Top-level resources with their own access control                                                                                                   |

Key question: does authorization flow from a parent entity (hierarchical) or from workflow context (domain-segregated)?

## Git and versioning

**Conventional commits:** `<type>(<scope>): <description>`, imperative mood. Types: `feat`, `fix`, `docs`, `style`, `refactor`, `test`, `chore`, `perf`, `ci`, `build`, `revert`, `deps`. Scope optional (`api`, `auth`, `websocket`). Examples: `feat(api): add WebSocket heartbeat mechanism`, `fix(auth): correct JWT token expiration validation`, `deps: update Gin framework to v1.11.0`.

**Branching:** feature work happens in `dev/<semver>/<feature-name>` branches or `feature/<feature-name>` children of `dev/<semver>`. `main` only gets direct commits for patches, security fixes, and release merges.

**Versioning is automatic, after merge** (human decisions, Eric 2026-10-02/03; `docs/superpowers/specs/2026-10-03-adr-adopt-version-bump-bot.md`). The portable [version-bump-bot](https://github.com/ericfitz/version-bump-bot) (`@v1`, config `.github/version-bump.toml`, caller `.github/workflows/version.yml`) does it; **PRs never edit `.version`, `api/version.go`, or the spec `info.version`**.

- **guard / Version Guard** (required, every PR): fails if the PR edits a version value, or if `api/api.go`'s embedded spec disagrees with `api-schema/tmi-openapi.json` (`scripts/check-embedded-spec.sh`).
- **bump** (push to main): folds every first-parent commit since the last version change, oldest first, by commit subject (the squash title = PR title): `feat:` → MINOR with PATCH reset, `type!:` → MINOR (server), anything else → PATCH; commits touching only `docs/**` or `*.md` bump nothing. The OpenAPI **schema** version is decoupled (2026-09-28 ADR): it bumps only for commits that changed the spec (`info.version` excluded), with `!` → MAJOR, then runs `make generate-api` with `oapi-codegen` v2.9.0 (other versions silently miscompile `api/api.go`). It pushes one `chore(version)` commit plus a `v<server>` tag atomically, as the `ericfitz-version-bump` App, the main ruleset's only bypass actor.
- Squash merges only, with the PR title as the commit subject, so **the PR title decides the bump**. A build of the squash commit alone reports the previous version until the bump commit lands (usually a minute or two).

**Bump exclusions:**

- `github.com/golang/protobuf` — deprecated transitive dependency; can't be pinned (`go mod tidy` removes it); ignored in Dependabot
- `github.com/mattn/go-sqlite3` — must stay on **v1.x**. The `v2.0.3+incompatible` tag is mis-tagged (older than v1.14.x, but Go orders `+incompatible` v2 as newest), so `go get -u`/`go mod tidy` will latch it and break SQLite-backed tests (e.g. `TestPruneAuditEntries_ManyRows`). Keep the `exclude github.com/mattn/go-sqlite3 v2.0.3+incompatible` directive in `go.mod`; never accept a v2 bump.

## Documentation

All project documentation lives in the GitHub Wiki (https://github.com/ericfitz/tmi/wiki). `docs/` is deprecated and will be removed: do not add or update anything there, **except** `docs/superpowers/`, where superpowers skills (brainstorming, writing-plans, etc.) write specs and plans. That subtree is only for superpowers-generated artifacts; hand-authored docs still go to the wiki.

## Python

Run Python scripts with uv; when creating one, add uv inline metadata for automatic package management.

## Subagents

Dispatch subagents whenever that is the most efficient route (parallel independent work, broad searches that would flood the main context, fresh-eyes review); no permission needed. Pick the model for the task the _agent_ performs, per the global model-selection guidelines. `oracle-db-admin` for DB-touching changes is mandatory, not an efficiency choice.

## Session completion (landing the plane)

Work is NOT complete until `git push` succeeds. When ending a work session:

1. File issues for remaining work
2. Run formatters and linters (use Go's tools to fix formatting rather than editing by hand)
3. Code changes: build and unit tests; then run the `security-review` skill — if it reports issues, stop, report them, and ask the user what to do
4. API changes: integration tests, postman/newman API tests, and CATS fuzzing. Fix integration/postman failures; analyze CATS results with the make target and prepare a plan for true positives. Stop and review the plan with the user.
5. Update issue status: close finished work, update in-progress items
6. Commit locally with a conventional message
7. **Push:** `git pull --rebase && git push`, then `git status` must show up to date with origin. Never stop before pushing, never say "ready to push when you are", and if push fails, resolve and retry until it succeeds.
8. Clean up (clear stashes, prune remote branches), verify everything is committed and pushed, and hand off context for the next session

## Related Projects

- `~/Projects/tmi`: verbose unit output lands in `/tmp/tmi-test-unit-*`; use `rg -n '^--- FAIL' <log>` instead of `sed -n` over large ranges (42KB overflow). `pnpm run arazzo:lint:journeys` runs `scripts/lint-arazzo-journeys.sh`.
- `~/Projects/tmi-ux` (Angular, pnpm): `pnpm run lint:all`, `pnpm exec vitest run <spec>`, `pnpm run build:aws`. `build:aws` font inlining needs network to Google Fonts; a fonts failure is environmental, not code. Auto-merge is disabled on the repo (`gh pr merge --auto` fails); use `gh pr checks N --watch` then plain `gh pr merge N --squash --delete-branch`.

## AWS guidance

- Two AWS accounts: default profile = personal, `--profile tmi` = project account. `tmi.dev` hosted zone now lives in the project account (zone `Z017072317XPHCAN503JC`); the old personal zone `Z0771889287QQTOYN4BDL` is being retired. SPA is `www.tmi.dev` (CloudFront `d11dob1we4l0n7.cloudfront.net`), API is `api.tmi.dev`; `*.aws.tmi.dev` names are stale.
- Terraform: `tmi-ux/terraform/aws` and `tmi/terraform/environments/aws-public`, run with `export AWS_PROFILE=tmi`. Local `dig @ns` against the new nameservers times out from this network; use `aws route53 test-dns-answer` to verify records.
- Every AWS CLI/Terraform operation against the tmi account uses the `tmi` profile (`AWS_PROFILE=tmi`).

### Protected AWS Resources

- **Never release, disassociate, or otherwise put at risk the tmi NAT egress EIP `34.232.165.1`** (`eipalloc-07c325e51173c0bc9`, account 967218005408, us-east-1) unless the user explicitly instructs it, naming the address. An external monitor depends on it. This includes destroying the `aws-persistent` Terraform stack, `state rm` of the EIP, and weakening the `deny-release-tmi-nat-eip` IAM policy. A PreToolUse hook (`~/.claude/hooks/protect-tmi-eip.py`) enforces this.

### Infrastructure-as-Code

- **Terraform is the only IaC tool.** Infrastructure lives in `terraform/environments/<env>` (`aws-public` is live) and `terraform/modules/<name>/aws`. Change infrastructure there, not with `aws` CLI mutations. There is no CDK or CloudFormation, so ignore advice that assumes either (including `{{resolve:secretsmanager:...}}`).
- **Workloads are not Terraform's job.** Terraform owns infra and bootstrap objects (namespace, ConfigMap, Secret, IRSA service account); every Deployment/Service/Ingress belongs to the kustomize overlay in `deployments/k8s/dev/aws`. Adding a workload to Terraform re-breaks that boundary.
- Run Terraform from the environment directory with the `tmi` profile (`cd terraform/environments/aws-public && AWS_PROFILE=tmi terraform plan`) and read the plan before applying. `terraform.tfvars` is generated and gitignored; `scripts/deploy-aws.sh` rewrites it on every run, so hand-edits are temporary.
- The `aws` CLI is for _reading_ state and the few operations Terraform doesn't own (Route 53 record surgery during a cutover, ECR pushes, `eks update-kubeconfig`). The AWS MCP Server always targets the default (personal) account, so for the tmi account use the CLI with `AWS_PROFILE=tmi`.
- Before an AWS task, check for a relevant AWS skill via `retrieve_skill` and prefer it over general knowledge; verify skill names, since the set here may not match AWS's catalogue. Verify uncertain details (API parameters, permissions, limits, error codes) against documentation and state uncertainty explicitly.
- Follow AWS Well-Architected Framework principles. No em dashes in AWS resource names or descriptions; use hyphens.

## Secret safety

Secret _values_ must never reach a command line, environment variable, log, or the model's context. Use the sanctioned patterns rather than inventing one:

- **Never** echo, `cat`, `printf`, or interpolate a secret into a shell command, and never `set -x` in a script that handles one.
- Injecting a secret into the cluster: follow `scripts/set-oauth-secret.sh` / `scripts/rotate-openai-keys.sh` — the operator writes the value to a `umask 077` file and `kubectl --from-file` reads it from disk, so it never appears in argv or the environment.
- That umask-file pattern exists to keep secrets out of agent sessions; it is not universal. Deterministic code that already holds the value (e.g. `scripts/lib/deploy.py`) builds the Secret manifest or patch in memory and pipes it to `kubectl ... -f -` / `--patch-file=/dev/stdin`, writing nothing to disk (human decision, Eric 2026-11-27, PR #1247).
- Reading a secret for a deploy: `scripts/deploy-aws.sh` is the sanctioned caller of `aws secretsmanager get-secret-value`; it fetches DB credentials into a `umask 077` temp config and never prints them. Extend that script rather than adding ad-hoc callers.
- Terraform-managed secrets (`terraform/modules/secrets/aws`, `random_password`) land in remote state, which is why `encrypt = true` is pinned in `terraform/environments/aws-public/main.tf` while bucket/table come per-deployer from the gitignored `backend.hcl`. Never write state locally or paste it anywhere; mark secret outputs `sensitive`.

## Learned Preferences

- CATS fuzzing is a branch-level gate run before merging a dev/feature branch into main, not part of per-task validation.
- Security mitigations: prefer one centralized enforcement point (middleware, shared validator, allowlist) over per-handler checks, and simple readable implementations over clever ones.
- Debugging: read the TMI server log first (`logs` skill / `logs/tmi.log`) before code review, hypotheses, or asking the user for details, unless the issue clearly cannot appear in the log.
- Log identifiers and outcomes, never values, unless the user asks; then assess sensitivity, propose redaction, and write it so CodeQL can see it is safe (omit or transform the value; an `if IsSecret()` branch is NOT a sanitizer; use `MigratableSetting.IsSecret()`).
