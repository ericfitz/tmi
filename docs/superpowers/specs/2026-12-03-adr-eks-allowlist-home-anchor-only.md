# ADR: EKS public endpoint allowlist is the home DDNS address only

- Status: accepted (human decision, Eric, 2026-12-03)
- Supersedes: the `{home anchor, current egress IP}` design in
  `2026-11-29-eks-access-sync-design.md` (PRs #1292, #1296, #1298)

## Context

`scripts/sync-eks-access.sh` set the tmi-eks public API endpoint allowlist to the home
DDNS address plus this machine's current egress IP. The egress IP had to be confirmed
by 2 of 3 HTTPS IP-echo services. From 2026-12-02 the quorum stopped passing, so
the cron sync failed every run, and `deploy-aws.sh` without `--api-cidr` would have
failed too.

## Decision

- The allowlist is only the address of the operator's home DDNS name
  (`api_cidr_host` in the untracked `.local/aws-deploy.json`), or `--api-cidr` when given.
  The egress-IP quorum is dropped.
- Keeping the allowlist current between deploys is personal automation and stays out of
  the repo: the operator runs it from their own cron.
- `deploy-aws.sh` goes back to resolving `api_cidr_host` itself (as before #1292). It
  keeps the stricter IPv4 `/32` validation from the #1296 security review, which is
  tested by `scripts/deploy-aws_cidr_test.sh`.

## Consequences

- `scripts/sync-eks-access.sh` and its tests are removed.
- Deploying from away from home still warns (single `checkip.amazonaws.com` lookup) that
  this machine will be locked out; pass `--api-cidr <ip>/32` to allow it.
- After the home IP changes, access is restored only once the DDNS record and the
  operator's cron have both run.
