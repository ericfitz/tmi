#!/usr/bin/env bash
# Self-test for the sync-eks-access.sh glue in deploy-aws.sh: argument mapping,
# outcome handling, and tfvars rendering. deploy-aws.sh is sourced (its main
# only runs when executed) with SYNC_SCRIPT reassigned to a fake.
# Usage: bash scripts/deploy-aws_eks_sync_test.sh
set -euo pipefail
deploy="$(cd "$(dirname "$0")" && pwd)/deploy-aws.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Fake sync script: records args; prints $FAKE/out (default "unchanged x") and
# exits with $FAKE/rc (default 0). With --print-desired it prints $FAKE/desired.
cat >"$work/fake-sync.sh" <<'EOS'
#!/usr/bin/env bash
echo "$*" >>"$FAKE/calls"
echo "AWS_PROFILE=${AWS_PROFILE:-}" >>"$FAKE/calls"
case " $* " in
  *" --print-desired "*) cat "$FAKE/desired"; exit "$(cat "$FAKE/rc_desired" 2>/dev/null || echo 0)" ;;
esac
cat "$FAKE/out" 2>/dev/null || echo "sync-eks-access: unchanged x"
exit "$(cat "$FAKE/rc" 2>/dev/null || echo 0)"
EOS
chmod +x "$work/fake-sync.sh"

pass=0 fail=0
ok() { pass=$((pass + 1)); echo "ok   $1"; }
bad() { fail=$((fail + 1)); echo "FAIL $1: $2"; }

FAKE="" OUT="" EXIT=0
reset() { FAKE="$work/case"; rm -rf "$FAKE"; mkdir -p "$FAKE/tf"; echo "203.0.113.5/32,198.51.100.7/32" >"$FAKE/desired"; }
# in_deploy <bash snippet>: run the snippet after sourcing deploy-aws.sh in a subshell.
in_deploy() {
  EXIT=0
  OUT=$(FAKE="$FAKE" FAKE_SYNC="$work/fake-sync.sh" bash -c '
    set -euo pipefail
    source "$1"
    SYNC_SCRIPT="$FAKE_SYNC"
    TF_DIR="$FAKE/tf"
    PROFILE=tmi-test
    shift
    eval "$1"' _ "$deploy" "$1" 2>&1) || EXIT=$?
}
calls() { cat "$FAKE/calls" 2>/dev/null || true; }
has_line() { calls | grep -qxF -- "$1"; }
want_exit() { # name want(0|nonzero)
  if [ "$2" = 0 ] && [ "$EXIT" != 0 ]; then bad "$1" "exit $EXIT: $OUT"; return 1; fi
  if [ "$2" = nonzero ] && [ "$EXIT" = 0 ]; then bad "$1" "exit 0, want non-zero: $OUT"; return 1; fi
  return 0
}

# Sourcing must not run main (no side effects, no output).
reset; in_deploy 'true'
if [ "$EXIT" = 0 ] && [ -z "$OUT" ]; then ok source_does_not_run_main; else bad source_does_not_run_main "exit $EXIT out: $OUT"; fi

# resolve_eks_access_cidrs: args, profile, array parsing.
reset
# shellcheck disable=SC2016
in_deploy 'NAME_PREFIX=tmi; REGION=us-west-2; resolve_eks_access_cidrs; printf "%s\n" "${EKS_ACCESS_CIDRS[@]}"'
if want_exit resolve_ok 0 && has_line "--cluster tmi-eks --region us-west-2 --print-desired" \
  && has_line "AWS_PROFILE=tmi-test" && printf '%s\n' "$OUT" | grep -qx '198.51.100.7/32' \
  && printf '%s\n' "$OUT" | grep -qx '203.0.113.5/32'; then ok resolve_args_profile_and_parse
else bad resolve_args_profile_and_parse "calls: $(calls) out: $OUT"; fi

reset; in_deploy 'NAME_PREFIX=acme; API_CIDR=192.0.2.9/32; resolve_eks_access_cidrs'
if has_line "--cluster acme-eks --region us-east-1 --cidr 192.0.2.9/32 --print-desired"; then ok resolve_api_cidr_mapped
else bad resolve_api_cidr_mapped "calls: $(calls)"; fi

reset; echo 1 >"$FAKE/rc_desired"; in_deploy 'resolve_eks_access_cidrs'
if want_exit resolve_fails_propagates nonzero; then ok resolve_fails_propagates; fi

reset; : >"$FAKE/desired"; in_deploy 'resolve_eks_access_cidrs'
if want_exit resolve_empty_fails nonzero && printf '%s' "$OUT" | grep -q 'no CIDRs'; then ok resolve_empty_fails
else bad resolve_empty_fails "exit $EXIT out: $OUT"; fi

# resolve_eks_access_cidrs rejects anything but IPv4 /32s before tfvars.
for badcidr in 0.0.0.0/0 203.0.113.0/24 '203.0.113.5/32"]' 999.1.1.1/32 not-a-cidr; do
  reset; printf '%s\n' "203.0.113.5/32,$badcidr" >"$FAKE/desired"; in_deploy 'resolve_eks_access_cidrs'
  want_exit "resolve_rejects $badcidr" nonzero || continue
  if printf '%s' "$OUT" | grep -q 'invalid CIDR'; then ok "resolve_rejects $badcidr"
  else bad "resolve_rejects $badcidr" "no 'invalid CIDR' error: $OUT"; fi
done

# The environment cannot redirect the sync script.
if ! grep -q 'TMI_EKS_SYNC_SCRIPT' "$deploy"; then ok no_sync_script_env_override
else bad no_sync_script_env_override "deploy-aws.sh still reads TMI_EKS_SYNC_SCRIPT"; fi

# sync_eks_access: argument mapping.
reset; in_deploy 'sync_eks_access'
if want_exit sync_ok 0 && has_line "--cluster tmi-eks --region us-east-1" && has_line "AWS_PROFILE=tmi-test"; then ok sync_args_mapped
else bad sync_args_mapped "calls: $(calls)"; fi
reset; in_deploy 'DRY_RUN=true; API_CIDR=192.0.2.9/32; sync_eks_access'
if has_line "--cluster tmi-eks --region us-east-1 --cidr 192.0.2.9/32 --dry-run"; then ok sync_dry_run_and_cidr_mapped
else bad sync_dry_run_and_cidr_mapped "calls: $(calls)"; fi

# sync_eks_access: outcome handling.
outcome() { # name outcome-line rc want(0|nonzero) [warning text]
  reset; printf '%s\n' "$2" >"$FAKE/out"; echo "$3" >"$FAKE/rc"; in_deploy 'sync_eks_access'
  want_exit "$1" "$4" || return 0
  if [ -n "${5:-}" ] && ! printf '%s' "$OUT" | grep -q "$5"; then bad "$1" "output lacks '$5': $OUT"; return 0; fi
  if [ "$4" = nonzero ] && [ "$3" = 0 ] && ! printf '%s' "$OUT" | grep -q 'Unrecognized'; then bad "$1" "no Unrecognized error: $OUT"; return 0; fi
  ok "$1"
}
outcome outcome_unchanged "sync-eks-access: unchanged 1.2.3.4/32" 0 0
outcome outcome_updated "sync-eks-access: updated a -> b" 0 0
outcome outcome_dry_run "sync-eks-access: dry-run would update a -> b" 0 0
outcome outcome_cluster_missing "sync-eks-access: cluster-missing 1.2.3.4/32" 0 0
outcome outcome_update_in_progress "sync-eks-access: update-in-progress" 0 0 "not changed this run"
outcome outcome_busy "sync-eks-access: busy" 0 0 "holds the lock"
outcome outcome_unknown_word_fails "sync-eks-access: frobnicated" 0 nonzero
outcome outcome_garbage_fails "no prefix at all" 0 nonzero
outcome sync_nonzero_exit_fails "sync-eks-access: updated a -> b" 1 nonzero "failed (exit 1)"
# The final line decides: earlier noise must not mask an unrecognized outcome.
reset; printf 'sync-eks-access: updated x\nsync-eks-access: weird\n' >"$FAKE/out"; in_deploy 'sync_eks_access'
if want_exit last_line_decides nonzero; then ok last_line_decides; fi

# generate_tfvars rendering.
reset; in_deploy 'REGION=us-west-2; NAME_PREFIX=acme; DOMAIN=tmi.example.com; ZONE_ID=Z123; EKS_ACCESS_CIDRS=(203.0.113.5/32 198.51.100.7/32); generate_tfvars'
tf="$FAKE/tf/terraform.tfvars"
if want_exit tfvars_ok 0 && [ -f "$tf" ] \
  && grep -qxF 'eks_public_access_cidrs = ["203.0.113.5/32", "198.51.100.7/32"]' "$tf" \
  && grep -qxF 'aws_region  = "us-west-2"' "$tf" && grep -qxF 'name_prefix = "acme"' "$tf" \
  && grep -qxF 'domain_name    = "tmi.example.com"' "$tf" && grep -qxF 'hosted_zone_id = "Z123"' "$tf"; then ok tfvars_rendered
else bad tfvars_rendered "exit $EXIT out: $OUT file: $(cat "$tf" 2>/dev/null)"; fi
reset; in_deploy 'EKS_ACCESS_CIDRS=(203.0.113.5/32); generate_tfvars'
if grep -qxF 'eks_public_access_cidrs = ["203.0.113.5/32"]' "$FAKE/tf/terraform.tfvars"; then ok tfvars_single_cidr
else bad tfvars_single_cidr "$(cat "$FAKE/tf/terraform.tfvars" 2>/dev/null)"; fi
# A second run overwrites rather than appends.
in_deploy 'EKS_ACCESS_CIDRS=(198.51.100.7/32); generate_tfvars; generate_tfvars'
if [ "$(grep -c '^eks_public_access_cidrs' "$FAKE/tf/terraform.tfvars")" = 1 ]; then ok tfvars_rewritten_not_appended
else bad tfvars_rewritten_not_appended "$(cat "$FAKE/tf/terraform.tfvars")"; fi

echo "$pass passed, $fail failed"
[ "$fail" -eq 0 ]
