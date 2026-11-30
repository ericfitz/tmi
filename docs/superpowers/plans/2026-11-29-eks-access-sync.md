# EKS Access Sync Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Keep the `tmi-eks` public endpoint allowlist equal to {home anchor /32, this Mac's current egress /32}, from cron and from `make deploy-aws`.

**Architecture:** One bash script, `scripts/sync-eks-access.sh`, computes the desired set, compares it to the live cluster, and updates only on a difference, under a lock. `deploy-aws.sh` delegates its EKS allowlist phases to it. A wrapper in `~/Scripts` runs it from cron.

**Tech Stack:** bash (`set -euo pipefail`), aws CLI v2, jq, dig, curl.

**Spec:** `docs/superpowers/specs/2026-11-29-eks-access-sync-design.md`

## Global Constraints

- Cluster `tmi-eks`, region `us-east-1`, profile `AWS_PROFILE` default `tmi`.
- Anchor host from `--home-host` or `.local/aws-deploy.json` key `api_cidr_host`.
- Current IP sources in order: `https://checkip.amazonaws.com`, `https://icanhazip.com`, `dig +short myip.opendns.com @resolver1.opendns.com`; curl `--max-time 5`.
- Never call `aws eks update-cluster-config` when the sorted live list equals the desired list and public access is already true.
- Missing anchor or current IP: exit non-zero, no AWS mutation.
- Entries must be IPv4 `/32`, each octet 0-255, not in 10/8, 172.16/12, 192.168/16, 127/8, 100.64/10, 0/8; reject naming the value.
- Lock dir `${HOME}/.local/state/tmi-eks-access-sync.lock` (parent created with `mkdir -p`; die naming the path if that fails) containing file `pid`.
- Shellcheck clean (SC1091 may be disabled where sourcing).

## Review Focus

- Cron's minimal PATH/env: the script must not depend on interactive shell state; it uses only `aws`, `jq`, `dig`, `curl` from PATH and fails fast naming any that are missing. Test: `missing_tool_fails`.
- A lookup source returning HTML or an error page instead of an IP must be skipped, not used. Test: `garbage_ip_source_skipped`.
- An `update-cluster-config` already in flight (`ResourceInUseException`) must not be reported as failure. Test: `update_in_progress_exit0`.
- Repeated `--cidr` values in a different order than live must not trigger an update. Test: `cidr_order_insensitive`.
- `deploy-aws.sh --dry-run` must never mutate. Test: `dry_run_no_update` (script), plus deploy dry run in Task 2.

---

### Task 1: `scripts/sync-eks-access.sh` and its self-test

**Files:**
- Create: `scripts/sync-eks-access.sh`
- Create: `scripts/sync-eks-access_test.sh`
- Modify: `Makefile` (`verify` target: add `bash scripts/sync-eks-access_test.sh` after the nested-modules self-test)
- Modify: `.github/workflows/security.yml` (add step "Self-test EKS access sync script" running `bash scripts/sync-eks-access_test.sh`, next to the other self-tests)

**Interfaces:**
- Produces CLI: `sync-eks-access.sh [--cluster NAME] [--region R] [--home-host HOST] [--cidr IP/32]... [--current-ip IP] [--dry-run] [--no-wait]`
  - `--cidr` (repeatable) replaces the computed set entirely (no anchor/current lookup).
  - `--current-ip` skips egress lookup (used by tests and deploy-aws).
  - Default waits for `aws eks wait cluster-active` after an update; `--no-wait` skips it (cron).
  - Prints exactly one final line on stdout starting with `sync-eks-access: ` followed by one of `unchanged <list>`, `updated <old> -> <new>`, `dry-run would update <old> -> <new>`, `busy`, `cluster-missing <list>`, `update-in-progress`; errors go to stderr prefixed `sync-eks-access: error: ` with non-zero exit. `<list>` is comma-joined sorted CIDRs.
  - Env `TMI_EKS_SYNC_CONFIG` overrides the path to `aws-deploy.json` (default `<repo>/.local/aws-deploy.json`); env `TMI_EKS_SYNC_LOCK` overrides lock dir (tests).

- [ ] **Step 1: Write the failing self-test** in the style of `scripts/ci-go-mod-download_test.sh`: temp dir with fake `aws`, `curl`, `dig` on PATH driven by files (fake `aws eks describe-cluster` prints `$FAKE/describe` or exits 254 with `ResourceNotFoundException` on stderr when `$FAKE/missing` exists; fake `update-cluster-config` logs its args to `$FAKE/updates` and fails with `ResourceInUseException` when `$FAKE/inuse` exists; fake `curl` prints `$FAKE/curl_<n>` per call; fake `dig` resolves the anchor host from `$FAKE/dig_home` and opendns from `$FAKE/dig_myip`). Cases, each asserting exit code, final stdout line, and update count:
  - `same_ip_unchanged`: anchor 203.0.113.5, current 203.0.113.5, live `["203.0.113.5/32"]` → exit 0, `unchanged 203.0.113.5/32`, 0 updates.
  - `failover_adds_current`: current 198.51.100.7, live anchor only → exit 0, `updated 203.0.113.5/32 -> 198.51.100.7/32,203.0.113.5/32`, 1 update whose args contain `publicAccessCidrs=198.51.100.7/32,203.0.113.5/32`.
  - `recovery_drops_temp`: current 203.0.113.5, live both → `updated ... -> 203.0.113.5/32`, 1 update.
  - `cidr_order_insensitive`: live `["203.0.113.5/32","198.51.100.7/32"]`, desired same set → `unchanged`, 0 updates.
  - `public_false_updates`: live public false with matching CIDRs → 1 update.
  - `dry_run_no_update`: failover case with `--dry-run` → `dry-run would update ...`, 0 updates.
  - `current_lookup_fails`: all curl empty, dig_myip empty → non-zero, 0 updates.
  - `garbage_ip_source_skipped`: curl_1 `<html>`, curl_2 `198.51.100.7` → uses 198.51.100.7.
  - `dig_fallback`: both curl empty, dig_myip 198.51.100.7 → uses it.
  - `anchor_missing_fails`: config without `api_cidr_host` and no `--home-host` → non-zero, stderr names `api_cidr_host`.
  - `invalid_cidr_rejected`: `--cidr 10.0.0.1/32` → non-zero, stderr contains `10.0.0.1/32`; also `--cidr 300.1.1.1/32` and `--cidr 1.2.3.4/24`.
  - `unknown_flag_rejected`: `--bogus` → non-zero.
  - `missing_tool_fails`: PATH without `jq` (fake dir + /usr/bin:/bin only, with jq absent) → non-zero, stderr names `jq`.
  - `cluster_missing_exit0`: `$FAKE/missing` → exit 0, `cluster-missing ...`, 0 updates.
  - `update_in_progress_exit0`: `$FAKE/inuse` with failover → exit 0, `update-in-progress`.
  - `lock_busy`: pre-create lock dir with `pid` of a live process (`$$`) → exit 0, `busy`, 0 updates, lock left intact.
  - `stale_lock_reclaimed`: lock dir with pid `999999` → proceeds normally; lock removed afterward.
  - `lock_released_on_error`: `current_lookup_fails` case leaves no lock dir.
  - Print a summary `N passed, M failed`; exit 1 if any failed.

- [ ] **Step 2: Run it to verify it fails**

Run: `bash scripts/sync-eks-access_test.sh`
Expected: failures (script missing).

- [ ] **Step 3: Implement `scripts/sync-eks-access.sh`** with `set -euo pipefail`, absolute paths derived from the script location, functions `parse_args`, `require_tools`, `valid_public_cidr <cidr>`, `resolve_anchor`, `current_egress_ip`, `desired_list`, `acquire_lock`/`release_lock` (trap EXIT), `live_config`, `main`. Normalize lists with `sort -u` and join with commas. Stale lock: `pid` file whose process `kill -0` fails is removed and the lock retaken.

- [ ] **Step 4: Run tests and shellcheck**

Run: `bash scripts/sync-eks-access_test.sh && shellcheck scripts/sync-eks-access.sh scripts/sync-eks-access_test.sh`
Expected: all cases `ok`, `N passed, 0 failed`; shellcheck silent.

- [ ] **Step 5: Live read-only check** (no mutation): `AWS_PROFILE=tmi bash scripts/sync-eks-access.sh --dry-run`
Expected when the DDNS name resolves to a different IP than this Mac egress: `dry-run would update 203.0.113.5/32 -> 198.51.100.7/32,203.0.113.5/32`.

- [ ] **Step 6: Commit** `feat(deploy): add EKS public endpoint access sync script` (Makefile and security.yml included).

### Task 2: `deploy-aws.sh` delegates to the sync script

**Files:**
- Modify: `scripts/deploy-aws.sh` (`resolve_api_cidr` ~L469-510, `sync_eks_public_access` ~L517-558, tfvars ~L726-729, `main` ~L1306-1307, `--api-cidr` help/parse ~L211)

**Interfaces:**
- Consumes: Task 1 CLI. `--api-cidr X` maps to `--cidr X`; `--dry-run` maps to `--dry-run`; profile/region/name prefix pass through (`--cluster "${NAME_PREFIX}-eks" --region "${REGION}"`, `AWS_PROFILE=${PROFILE}`).
- Produces: `EKS_ACCESS_CIDRS` (bash array) used for tfvars `eks_public_access_cidrs = ["a", "b"]`.

- [ ] **Step 1:** Replace the two phases with one `sync_eks_access` phase that calls the script (waiting mode) and fails the deploy on non-zero exit. Compute `EKS_ACCESS_CIDRS` for tfvars via the same desired-list logic: add `--print-desired` to the Task 1 script (prints the comma-joined desired list and exits 0 without touching AWS or the lock) with a self-test case `print_desired_only` (0 describe calls, 0 updates). Remove the now-dead CIDR resolution and the "differs from current IP" warning.
- [ ] **Step 2:** Run `bash scripts/sync-eks-access_test.sh`, `shellcheck scripts/deploy-aws.sh`, and `bash -n scripts/deploy-aws.sh`.
Expected: pass, no new shellcheck findings versus `git stash`-free baseline (`git show HEAD:scripts/deploy-aws.sh | shellcheck -` for comparison).
- [ ] **Step 3:** `make deploy-aws-dry-run ARGS="--domain api.tmi.dev --zone-id Z017072317XPHCAN503JC"` reaches the EKS sync phase and prints the `dry-run would update ...` line (Terraform may still time out on a backup link; that is expected until the allowlist is updated). Delete `terraform/environments/aws-public/tfplan` if present.
- [ ] **Step 4: Commit** `feat(deploy): keep current egress IP in EKS allowlist during deploy`.

### Task 3: cron wrapper (outside the repo; main session)

- [ ] Create `~/Scripts/update-tmi-eks-ip` (bash, `set -euo pipefail`): PATH `/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin`, `AWS_PROFILE=tmi`, runs `bash /Users/efitz/Projects/tmi/scripts/sync-eks-access.sh --no-wait`, prefixes the result with an ISO timestamp and appends stdout+stderr to `~/Library/Logs/update-tmi-eks-ip.log`.
- [ ] Add crontab line `*/10 * * * * /Users/efitz/Scripts/update-tmi-eks-ip` preserving existing entries.
- [ ] Run the wrapper once by hand only after Eric approves the live allowlist change (it is a production access-control mutation).
