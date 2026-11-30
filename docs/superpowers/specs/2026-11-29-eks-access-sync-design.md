# EKS public endpoint access sync — design

Date: 2026-11-29. Status: approved by Eric (approach and design approved inline in session).

## Intent

Keep kubectl and Terraform able to reach the `tmi-eks` public API endpoint (tmi AWS account)
when this Mac's egress IP changes between deploys. Trigger: on 2026-11-29 the home ISP
link (static IP) failed and the home gateway failed over to a satellite backup link (shared
CGNAT); the allowlist still held only the static IP, so `make deploy-aws` timed out.
Analogous to Eric's personal-account scripts `~/Scripts/update-DDNS-home-ip` (Route 53 DDNS,
daily cron) and `~/Scripts/update-home-ip-sg` (add-only security group rule).

## Goals, non-goals, anti-goals

- Goal: the allowlist always contains the home anchor (`api_cidr_host` in
  `.local/aws-deploy.json`, the home DDNS name) and this Mac's current egress IP.
- Goal: a temporary IP (backup-link failover, a café) is removed automatically once the Mac is
  back on the home IP.
- Goal: `make deploy-aws` uses the same logic, so a deploy during a failover does not lock the
  Mac out.
- Non-goal: fixing `update-DDNS-home-ip` to skip the backup link (belongs to the r53 project).
- Anti-goal: accumulating stale IPs (the add-only `update-home-ip-sg` pattern).
- Anti-goal: an EKS update call when nothing changed (EKS rejects no-op updates; each real
  update takes minutes).

## Human decisions (Eric, 2026-11-29)

- Shared (CGNAT) egress IPs are allowlisted temporarily (option A), accepting that other
  customers sharing the IP can reach the endpoint (IAM auth still required), rather than
  refusing them (B) or moving to a private endpoint plus VPN/SSM (C).
- Approach 1 below.
- The anchor stays the DDNS name (`api_cidr_host`), not a pinned IP (Eric, 2026-11-29).

## Approaches

1. **Chosen:** a repo script `scripts/sync-eks-access.sh` computing allowlist = sorted unique
   {anchor/32, current/32}, comparing against the live cluster, and calling
   `aws eks update-cluster-config` only on a difference. Run every 10 minutes from cron via a
   `~/Scripts/update-tmi-eks-ip` wrapper; `deploy-aws.sh` calls it instead of its own
   single-CIDR sync.
2. UniFi gateway WAN-failover hook: rejected (TMI AWS credentials on the gateway; Mac's path
   is what kubectl needs).
3. Add-only, like `update-home-ip-sg`: rejected (stale IPs accumulate; needs a separate
   cleanup).

## Design

- Inputs: `--cluster` (default `tmi-eks`), `--region` (default `us-east-1`), profile from
  `AWS_PROFILE` (default `tmi`), anchor from `--home-host` or `.local/aws-deploy.json`
  `api_cidr_host`, `--cidr <ip/32>` (repeatable; replaces the computed set, used by
  `deploy-aws.sh --api-cidr`), `--dry-run`, `--current-ip <ip>` (skip the egress lookup; used by tests and deploy-aws),
  `--no-wait` (skip waiting for ACTIVE after an update; used by cron), `--print-desired`
  (print the computed list and exit; no AWS call, no lock). Empty flag values are rejected.
- Current egress IP: first non-empty IPv4 from checkip.amazonaws.com, icanhazip.com, then
  `dig myip.opendns.com @resolver1.opendns.com` (HTTPS lookups can fail where DNS works).
  If the anchor or current IP cannot be determined, exit non-zero and change nothing
  (fail safe: never shrink the list on missing data).
- Validation: every entry must match an IPv4 /32 pattern and not be private, loopback, or
  CGNAT-internal 100.64/10; anything else fails fast naming the value.
- Cluster not found: exit 0 with a message (deploy-aws.sh creates it with the list in tfvars).
- Concurrency: a lock directory (fixed path `${HOME}/.local/state/tmi-eks-access-sync.lock` with a pid file, so cron and
  deploy share it; the parent is created, and failure to create it is an error naming the path);
  a second run while one holds the lock exits 0 with a "busy" message; a lock whose pid is
  dead is reclaimed. Second run after success: no-op. Leftover from a killed run: stale lock
  reclaimed; an in-progress EKS update causes `ResourceInUseException`, reported and exit 0
  (next cron run retries).
- Output: one summary line per run (`unchanged`, `updated A -> B`, `dry-run would update`,
  `busy`, `cluster-missing`, `update-in-progress`, or an error); deploy-aws.sh treats
  `unchanged`/`updated`/`dry-run`/`cluster-missing` as ok, warns and continues on
  `update-in-progress`/`busy`, and fails on anything else), suitable for a cron log.
- deploy-aws.sh: `resolve_api_cidr` + `sync_eks_public_access` become one call to the new
  script; tfvars `eks_public_access_cidrs` gets the same list (initial-create only; Terraform
  already ignores live changes to it).
- Wrapper `~/Scripts/update-tmi-eks-ip` (outside the repo): sets PATH for cron, runs the repo
  script with `AWS_PROFILE=tmi`, appends to `~/Library/Logs/update-tmi-eks-ip.log`.
  Crontab: `*/10 * * * *`.
- Tests: `scripts/sync-eks-access_test.sh` with fake `aws`, `curl`, `dig` on PATH covering
  same/different IPs, unchanged no-op, failed lookups, invalid input, lock busy/stale,
  cluster missing, update-in-progress, and dry run. Run in `make verify` and CI
  (`security.yml`) like the other script self-tests.

## Left to the builder

Exact log wording, internal function layout, and fake-binary mechanics.
