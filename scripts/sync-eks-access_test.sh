#!/usr/bin/env bash
# Self-test for sync-eks-access.sh using fake aws, curl and dig binaries driven
# by files in a per-case directory. Usage: bash scripts/sync-eks-access_test.sh
set -euo pipefail
script="$(cd "$(dirname "$0")" && pwd)/sync-eks-access.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

mkdir -p "$work/bin"
# Fake aws: describe-cluster / update-cluster-config / wait, driven by $FAKE files.
cat >"$work/bin/aws" <<'EOS'
#!/usr/bin/env bash
echo "$*" >>"$FAKE/aws_calls"
case "$1 $2" in
  "eks describe-cluster")
    echo describe >>"$FAKE/describes"
    if [ -e "$FAKE/missing" ]; then
      echo "An error occurred (ResourceNotFoundException) when calling the DescribeCluster operation: No cluster found" >&2
      exit 254
    fi
    if [ -e "$FAKE/describe_err" ]; then cat "$FAKE/describe_err" >&2; exit 254; fi
    cat "$FAKE/describe" ;;
  "eks update-cluster-config")
    if [ -e "$FAKE/inuse" ]; then
      echo "An error occurred (ResourceInUseException) when calling the UpdateClusterConfig operation: Cluster is updating" >&2
      exit 254
    fi
    if [ -e "$FAKE/update_err" ]; then cat "$FAKE/update_err" >&2; exit 254; fi
    echo "$*" >>"$FAKE/updates" ;;
  "eks wait")
    if [ -e "$FAKE/wait_hang" ]; then sleep 30; fi
    if [ -e "$FAKE/wait_fail" ]; then echo "Waiter ClusterActive failed: Max attempts exceeded" >&2; exit 255; fi ;;
  *) echo "fake aws: unexpected $*" >&2; exit 2 ;;
esac
EOS
# Fake curl: prints $FAKE/curl_<n> for the n-th call (nothing if absent).
cat >"$work/bin/curl" <<'EOS'
#!/usr/bin/env bash
echo "$*" >>"$FAKE/curl_args"
n=$(cat "$FAKE/curl_count" 2>/dev/null || echo 0); n=$((n + 1)); echo "$n" >"$FAKE/curl_count"
if [ -e "$FAKE/curl_$n" ]; then cat "$FAKE/curl_$n"; fi
EOS
# Fake dig: opendns lookups read dig_myip, everything else dig_home.
cat >"$work/bin/dig" <<'EOS'
#!/usr/bin/env bash
f=dig_home
case "$*" in *opendns*) f=dig_myip ;; esac
if [ -e "$FAKE/$f" ]; then cat "$FAKE/$f"; fi
EOS
chmod +x "$work/bin/"*

pass=0 fail=0
FAKE="" OUT="" ERR="" EXIT=0
lock="$work/lock"

# reset: fresh fake state with the anchor at 203.0.113.5 and a config file.
reset() {
  FAKE="$work/case"; rm -rf "$FAKE" "$lock" "$lock.reclaim"; mkdir -p "$FAKE"
  echo 203.0.113.5 >"$FAKE/dig_home"
  echo '{"api_cidr_host":"home.example.net"}' >"$FAKE/config.json"
  live '["203.0.113.5/32"]'
}
# live <cidrs-json-array> [public=true]
live() { echo "{\"public\":${2:-true},\"cidrs\":$1}" >"$FAKE/describe"; }
run() {
  EXIT=0
  local cfg="$FAKE/config.json" errf="$FAKE/stderr"
  OUT=$(FAKE="$FAKE" PATH="$work/bin:$PATH" TMI_EKS_SYNC_CONFIG="$cfg" \
    TMI_EKS_SYNC_LOCK="$lock" AWS_PROFILE=tmi bash "$script" "$@" 2>"$errf") || EXIT=$?
  ERR=$(cat "$FAKE/stderr")
}
count() { if [ -e "$FAKE/$1" ]; then wc -l <"$FAKE/$1" | tr -d ' '; else echo 0; fi; }
last_line() { printf '%s\n' "$OUT" | tail -n1; }

ok() { pass=$((pass + 1)); echo "ok   $1"; }
bad() { fail=$((fail + 1)); echo "FAIL $1: $2"; }
# expect <name> <exit: 0|nonzero> <last stdout line or ''> <updates>
expect() {
  local name=$1 want_exit=$2 want_line=$3 want_updates=$4 got_updates
  got_updates=$(count updates)
  if [ "$want_exit" = 0 ] && [ "$EXIT" != 0 ]; then bad "$name" "exit $EXIT, want 0 (stderr: $ERR)"; return; fi
  if [ "$want_exit" = nonzero ] && [ "$EXIT" = 0 ]; then bad "$name" "exit 0, want non-zero"; return; fi
  if [ -n "$want_line" ] && [ "$(last_line)" != "sync-eks-access: $want_line" ]; then
    bad "$name" "last line '$(last_line)', want 'sync-eks-access: $want_line'"; return
  fi
  if [ "$got_updates" != "$want_updates" ]; then bad "$name" "updates $got_updates, want $want_updates"; return; fi
  ok "$name"
}
# expect_no_calls <name>: neither describe nor curl was called.
expect_no_calls() {
  if [ "$(count describes)" = 0 ] && [ ! -e "$FAKE/curl_count" ]; then ok "$1"
  else bad "$1" "describes $(count describes), curl_count $(cat "$FAKE/curl_count" 2>/dev/null || echo none)"; fi
}
# expect_err <name> <substring of stderr>
expect_err() {
  case "$ERR" in *"$2"*) ok "$1" ;; *) bad "$1" "stderr '$ERR' lacks '$2'" ;; esac
}

A=203.0.113.5 B=198.51.100.7

reset; run --current-ip $A
expect same_ip_unchanged 0 "unchanged $A/32" 0

reset; run --current-ip $B
expect failover_adds_current 0 "updated $A/32 -> $B/32,$A/32" 1
if grep -q "publicAccessCidrs=$B/32,$A/32" "$FAKE/updates"; then ok failover_update_args
else bad failover_update_args "args: $(cat "$FAKE/updates" 2>/dev/null)"; fi

reset; live "[\"$A/32\",\"$B/32\"]"; run --current-ip $A
expect recovery_drops_temp 0 "updated $B/32,$A/32 -> $A/32" 1

reset; live "[\"$A/32\",\"$B/32\"]"; run --current-ip $B
expect cidr_order_insensitive 0 "unchanged $B/32,$A/32" 0

reset; live "[\"$A/32\"]" false; run --current-ip $A
expect public_false_updates 0 "updated $A/32 -> $A/32" 1

reset; run --current-ip $B --dry-run
expect dry_run_no_update 0 "dry-run would update $A/32 -> $B/32,$A/32" 0

reset; run
expect current_lookup_fails nonzero "" 0
expect_err current_lookup_fails_msg "current"
if [ ! -e "$lock" ]; then ok lock_released_on_error; else bad lock_released_on_error "lock dir remains"; fi

# Egress quorum: 2 of 3 HTTPS sources must agree on a public address.
reset; echo '<html>' >"$FAKE/curl_1"; echo $B >"$FAKE/curl_2"; echo $B >"$FAKE/curl_3"; run
expect garbage_ip_source_skipped 0 "updated $A/32 -> $B/32,$A/32" 1

reset; echo $B >"$FAKE/curl_1"; echo $B >"$FAKE/curl_2"; echo 198.51.100.99 >"$FAKE/curl_3"; run
expect egress_two_of_three_agree 0 "updated $A/32 -> $B/32,$A/32" 1

reset; echo $B >"$FAKE/curl_1"; run
expect egress_single_source_rejected nonzero "" 0
expect_err egress_single_source_msg "2 of 3"

reset; echo $B >"$FAKE/curl_1"; echo 198.51.100.99 >"$FAKE/curl_2"; echo 198.51.100.98 >"$FAKE/curl_3"; run
expect egress_disagreement_rejected nonzero "" 0

# Plain DNS is no longer an egress source: dig_myip is ignored.
reset; echo $B >"$FAKE/dig_myip"; run
expect egress_dns_not_a_source nonzero "" 0

# Every egress fetch must be HTTPS-only.
reset; echo $B >"$FAKE/curl_1"; echo $B >"$FAKE/curl_2"; run
if [ "$(grep -c -- "--proto =https" "$FAKE/curl_args")" = 3 ] && ! grep -q 'http://' "$FAKE/curl_args"; then ok egress_https_only
else bad egress_https_only "curl args: $(cat "$FAKE/curl_args" 2>/dev/null)"; fi

reset; echo '{}' >"$FAKE/config.json"; run --current-ip $A
expect anchor_missing_fails nonzero "" 0
expect_err anchor_missing_msg api_cidr_host

reset; run --cidr 10.0.0.1/32
expect invalid_cidr_private nonzero "" 0
expect_err invalid_cidr_private_msg 10.0.0.1/32
expect_no_calls invalid_cidr_private_no_calls
reset; run --cidr 300.1.1.1/32
expect invalid_cidr_octet nonzero "" 0
expect_err invalid_cidr_octet_msg 300.1.1.1/32
expect_no_calls invalid_cidr_octet_no_calls
reset; run --cidr 1.2.3.4/24
expect invalid_cidr_prefix nonzero "" 0
expect_err invalid_cidr_prefix_msg 1.2.3.4/24
expect_no_calls invalid_cidr_prefix_no_calls
reset; run --cidr 100.64.1.1/32
expect invalid_cidr_cgnat nonzero "" 0
expect_no_calls invalid_cidr_cgnat_no_calls

reset; run --cidr $B/32 --cidr $A/32
expect cidr_override 0 "updated $A/32 -> $B/32,$A/32" 1
if [ "$(count describes)" = 1 ] && [ ! -e "$FAKE/curl_count" ]; then ok cidr_override_no_lookups
else bad cidr_override_no_lookups "curl_count=$(cat "$FAKE/curl_count" 2>/dev/null || echo none)"; fi

reset; run --bogus
expect unknown_flag_rejected nonzero "" 0

# missing_tool_fails: a PATH holding the fakes and symlinks to coreutils, but no jq.
reset
mkdir -p "$work/nojq"
for t in bash sort tr head tail mkdir rm cat kill dirname paste perl mktemp date grep sed wc env uname; do
  p=$(command -v "$t" || true); [ -n "$p" ] && ln -sf "$p" "$work/nojq/$t"
done
cp "$work/bin/"* "$work/nojq/"
EXIT=0
bash_bin=$(command -v bash) cfg="$FAKE/config.json" errf="$FAKE/stderr"
OUT=$(FAKE="$FAKE" PATH="$work/nojq" TMI_EKS_SYNC_CONFIG="$cfg" TMI_EKS_SYNC_LOCK="$lock" \
  "$bash_bin" "$script" --current-ip $A 2>"$errf") || EXIT=$?
ERR=$(cat "$FAKE/stderr")
expect missing_tool_fails nonzero "" 0
expect_err missing_tool_msg jq

reset; touch "$FAKE/missing"; run --current-ip $B
expect cluster_missing_exit0 0 "cluster-missing $B/32,$A/32" 0

reset; touch "$FAKE/inuse"; run --current-ip $B
expect update_in_progress_exit0 0 "update-in-progress" 0

reset; mkdir -p "$lock"; echo $$ >"$lock/pid"; run --current-ip $B
expect lock_busy 0 "busy" 0
if [ -d "$lock" ] && [ "$(cat "$lock/pid")" = "$$" ] && [ "$(count describes)" = 0 ]; then ok lock_busy_intact
else bad lock_busy_intact "lock removed/changed or aws called"; fi

reset; mkdir -p "$lock"; echo 999999 >"$lock/pid"; run --current-ip $B
expect stale_lock_reclaimed 0 "updated $A/32 -> $B/32,$A/32" 1
if [ ! -e "$lock" ]; then ok stale_lock_removed_after; else bad stale_lock_removed_after "lock dir remains"; fi

reset; mkdir -p "$lock"; : >"$lock/pid"; run --current-ip $B
expect empty_pid_not_reclaimed_when_fresh 0 "busy" 0
if [ -d "$lock" ] && [ "$(count describes)" = 0 ]; then ok empty_pid_fresh_lock_intact
else bad empty_pid_fresh_lock_intact "lock removed or aws called"; fi

reset; mkdir -p "$lock"; : >"$lock/pid"; touch -t 202001010000 "$lock"; run --current-ip $B
expect empty_pid_reclaimed_when_old 0 "updated $A/32 -> $B/32,$A/32" 1

reset; mkdir -p "$lock"; echo notapid >"$lock/pid"; run --current-ip $B
expect corrupt_pid_not_reclaimed_when_fresh 0 "busy" 0

reset; mkdir -p "$lock"; echo notapid >"$lock/pid"; touch -t 202001010000 "$lock"; run --current-ip $B
expect corrupt_pid_reclaimed_when_old 0 "updated $A/32 -> $B/32,$A/32" 1

reset; mkdir -p "$lock" "$lock.reclaim"; echo 999999 >"$lock/pid"; run --current-ip $B
expect reclaim_in_progress_busy 0 "busy" 0

reset; echo 'not json' >"$FAKE/describe"; run --current-ip $B
expect describe_garbage_no_update nonzero "" 0
expect_err describe_garbage_msg tmi-eks
if [ ! -e "$lock" ] && [ ! -e "$lock.reclaim" ]; then ok describe_garbage_lock_released; else bad describe_garbage_lock_released "lock remains"; fi

reset; echo '{"public":true,"cidrs":null}' >"$FAKE/describe"; run --current-ip $B
expect describe_null_cidrs_no_update nonzero "" 0

reset; run --current-ip $B --print-desired
expect print_desired_only 0 "" 0
if [ "$OUT" = "$B/32,$A/32" ] && [ "$(count describes)" = 0 ] && [ ! -e "$lock" ]; then ok print_desired_output
else bad print_desired_output "out '$OUT', describes $(count describes)"; fi

reset; run --current-ip $B --no-wait
expect no_wait_updates 0 "updated $A/32 -> $B/32,$A/32" 1
if ! grep -q "eks wait" "$FAKE/aws_calls"; then ok no_wait_skips_wait; else bad no_wait_skips_wait "wait was called"; fi
reset; run --current-ip $B
if grep -q "eks wait cluster-active" "$FAKE/aws_calls"; then ok default_waits; else bad default_waits "wait not called"; fi

# Fail-safe paths: never mutate on missing or bad data.
reset; : >"$FAKE/dig_home"; run --current-ip $B
expect anchor_unresolvable_fails nonzero "" 0
expect_err anchor_unresolvable_msg "could not resolve"

reset; echo 10.1.2.3 >"$FAKE/dig_home"; run --current-ip $B
expect anchor_private_fails nonzero "" 0
expect_err anchor_private_msg 10.1.2.3

reset; run --current-ip '1.2.3.4;rm'
expect current_ip_garbage_fails nonzero "" 0
expect_no_calls current_ip_garbage_no_calls

reset; run --current-ip 192.168.1.5
expect current_ip_private_fails nonzero "" 0

reset; echo $B >"$FAKE/curl_1"; run --current-ip ''
expect current_ip_empty_fails nonzero "" 0
expect_err current_ip_empty_msg "non-empty"
expect_no_calls current_ip_empty_no_calls

reset; run --cidr ''
expect cidr_empty_fails nonzero "" 0
reset; run --cluster ''
expect cluster_empty_fails nonzero "" 0
reset; run --region ''
expect region_empty_fails nonzero "" 0
reset; run --home-host ''
expect home_host_empty_fails nonzero "" 0

reset; echo 'An error occurred (AccessDeniedException) when calling the DescribeCluster operation: denied' >"$FAKE/describe_err"; run --current-ip $B
expect describe_other_error_fails nonzero "" 0
expect_err describe_other_error_msg AccessDenied

reset; echo 'An error occurred (InvalidParameterException) when calling the UpdateClusterConfig operation: no changes' >"$FAKE/update_err"; run --current-ip $B
expect update_other_error_fails nonzero "" 0
expect_err update_other_error_msg InvalidParameterException

reset; touch "$FAKE/wait_fail"; run --current-ip $B
expect wait_failure_fails nonzero "" 1
expect_err wait_failure_msg "update submitted"
if [ ! -e "$lock" ]; then ok wait_failure_lock_released; else bad wait_failure_lock_released "lock remains"; fi

reset; : >"$work/notadir"; EXIT=0
OUT=$(env FAKE="$FAKE" PATH="$work/bin:$PATH" TMI_EKS_SYNC_CONFIG="$FAKE/config.json" \
  TMI_EKS_SYNC_LOCK="$work/notadir/sub/lock" AWS_PROFILE=tmi bash "$script" --current-ip $B 2>"$FAKE/stderr") || EXIT=$?
ERR=$(cat "$FAKE/stderr")
expect lock_uncreatable_fails nonzero "" 0
expect_err lock_uncreatable_msg "$work/notadir/sub/lock"
expect_no_calls lock_uncreatable_no_calls

# Lock hardening.
# A live pid on a lock older than the maximum age is reclaimed (pid reuse).
reset; mkdir -p "$lock"; echo $$ >"$lock/pid"; touch -t 202001010000 "$lock"; run --current-ip $B
expect live_pid_old_lock_reclaimed 0 "updated $A/32 -> $B/32,$A/32" 1
# A live pid on a young lock stays busy, even with a short max age configured above its age.
reset; mkdir -p "$lock"; echo $$ >"$lock/pid"; TMI_EKS_SYNC_LOCK_MAX_AGE=3600 run --current-ip $B
expect live_pid_young_lock_busy 0 "busy" 0
reset; EXIT=0
OUT=$(env FAKE="$FAKE" PATH="$work/bin:$PATH" TMI_EKS_SYNC_CONFIG="$FAKE/config.json" TMI_EKS_SYNC_LOCK="$lock" \
  TMI_EKS_SYNC_LOCK_MAX_AGE=abc AWS_PROFILE=tmi bash "$script" --current-ip $B 2>"$FAKE/stderr") || EXIT=$?
ERR=$(cat "$FAKE/stderr")
expect lock_max_age_invalid_fails nonzero "" 0
expect_err lock_max_age_invalid_msg TMI_EKS_SYNC_LOCK_MAX_AGE
# Below the 60 s minimum (or octal-looking) would reclaim a live holder's lock.
for maxage in 0 59 08 060; do
  reset; EXIT=0
  OUT=$(env FAKE="$FAKE" PATH="$work/bin:$PATH" TMI_EKS_SYNC_CONFIG="$FAKE/config.json" TMI_EKS_SYNC_LOCK="$lock" \
    TMI_EKS_SYNC_LOCK_MAX_AGE="$maxage" AWS_PROFILE=tmi bash "$script" --current-ip $B 2>"$FAKE/stderr") || EXIT=$?
  ERR=$(cat "$FAKE/stderr")
  expect "lock_max_age_${maxage}_rejected" nonzero "" 0
  expect_err "lock_max_age_${maxage}_msg" ">= 60"
done
reset; TMI_EKS_SYNC_LOCK_MAX_AGE=60 run --current-ip $B
expect lock_max_age_minimum_accepted 0 "updated $A/32 -> $B/32,$A/32" 1

# lock_age fails on a vanished path instead of printing an epoch-sized age.
age_out=$(bash -c 'source <(sed -n "/^lock_age()/p" "$1"); lock_age "$2"' _ "$script" "$work/nonexistent" 2>/dev/null) && age_rc=0 || age_rc=$?
if [ "$age_rc" != 0 ] && [ -z "$age_out" ]; then ok lock_age_vanished_fails; else bad lock_age_vanished_fails "rc $age_rc out '$age_out'"; fi
age_out=$(bash -c 'source <(sed -n "/^lock_age()/p" "$1"); lock_age "$2"' _ "$script" "$work")
if [ "$age_out" -ge 0 ] && [ "$age_out" -lt 1000000 ]; then ok lock_age_existing_ok; else bad lock_age_existing_ok "out '$age_out'"; fi

# Scratch files live in the lock dir: gone after success, failure, and SIGTERM.
reset; run --current-ip $B
if [ ! -e "$lock" ]; then ok scratch_gone_after_update; else bad scratch_gone_after_update "$(find "$lock")"; fi
reset; echo 'An error occurred (AccessDeniedException) denied' >"$FAKE/update_err"; run --current-ip $B
if [ ! -e "$lock" ]; then ok scratch_gone_after_failure; else bad scratch_gone_after_failure "$(find "$lock")"; fi
# SIGTERM while waiting for ACTIVE: the trap still removes lock and scratch.
reset; touch "$FAKE/wait_hang"
env FAKE="$FAKE" PATH="$work/bin:$PATH" TMI_EKS_SYNC_CONFIG="$FAKE/config.json" TMI_EKS_SYNC_LOCK="$lock" \
  AWS_PROFILE=tmi bash "$script" --current-ip $B >/dev/null 2>&1 &
sp=$!
for _ in $(seq 1 50); do [ -e "$FAKE/updates" ] && break; sleep 0.1; done
# While the run is in progress its lock, scratch dir and files are owner-only.
mode() { perl -e 'printf "%o", (stat $ARGV[0])[2] & 07777' "$1"; }
if [ "$(mode "$lock")" = 700 ] && [ "$(mode "$lock/work")" = 700 ] \
  && [ "$(mode "$lock/pid")" = 600 ] && [ "$(mode "$lock/work/update.err")" = 600 ]; then ok lock_and_scratch_private
else bad lock_and_scratch_private "modes: lock $(mode "$lock") work $(mode "$lock/work") pid $(mode "$lock/pid") update.err $(mode "$lock/work/update.err" 2>/dev/null)"; fi
pkill -TERM -P "$sp" 2>/dev/null || true
kill -TERM "$sp" 2>/dev/null || true
wait "$sp" 2>/dev/null || true
if [ ! -e "$lock" ]; then ok scratch_gone_after_sigterm; else bad scratch_gone_after_sigterm "$(find "$lock")"; fi
# SIGKILL leaves a stale lock holding the scratch dir; the next run reclaims both.
reset; mkdir -p "$lock/work"; echo 999999 >"$lock/pid"; : >"$lock/work/describe.err"; run --current-ip $B
expect sigkill_leftovers_reclaimed 0 "updated $A/32 -> $B/32,$A/32" 1
if [ ! -e "$lock" ]; then ok sigkill_leftovers_removed; else bad sigkill_leftovers_removed "$(find "$lock")"; fi

echo "$pass passed, $fail failed"
[ "$fail" -eq 0 ]
