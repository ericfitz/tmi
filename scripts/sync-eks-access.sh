#!/usr/bin/env bash
# Keep the EKS public API endpoint allowlist equal to {home anchor /32, this
# machine's current egress /32}. Calls `aws eks update-cluster-config` only on a
# difference (EKS rejects no-op updates). Safe to run from cron.
#
# Usage: sync-eks-access.sh [--cluster NAME] [--region R] [--home-host HOST]
#        [--cidr IP/32]... [--current-ip IP] [--dry-run] [--no-wait] [--print-desired]
#
# Env: AWS_PROFILE (default tmi), TMI_EKS_SYNC_CONFIG (path to aws-deploy.json),
#      TMI_EKS_SYNC_LOCK (lock directory;
#      default ~/.local/state/tmi-eks-access-sync.lock, shared by cron and deploy),
#      TMI_EKS_SYNC_LOCK_GRACE (default 5 seconds) and
#      TMI_EKS_SYNC_LOCK_MAX_AGE (default 21600 seconds).
# Prints one final stdout line "sync-eks-access: <outcome>"; errors go to stderr.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
CONFIG_FILE="${TMI_EKS_SYNC_CONFIG:-${PROJECT_ROOT}/.local/aws-deploy.json}"

CLUSTER="tmi-eks"
REGION="us-east-1"
HOME_HOST=""
CURRENT_IP=""
DRY_RUN=false
NO_WAIT=false
PRINT_DESIRED=false
CIDRS=()
LOCK_DIR=""
LOCK_HELD=false
TMP_DIR=""

err() { echo "sync-eks-access: error: $*" >&2; }
die() { err "$*"; exit 1; }
say() { echo "sync-eks-access: $*"; }

if [[ -n "${TMI_EKS_SYNC_LOCK:-}" ]]; then
    LOCK_DIR="${TMI_EKS_SYNC_LOCK}"
elif [[ -n "${HOME:-}" ]]; then
    LOCK_DIR="${HOME}/.local/state/tmi-eks-access-sync.lock"
else
    die "HOME is unset; set HOME or TMI_EKS_SYNC_LOCK"
fi

LOCK_GRACE="${TMI_EKS_SYNC_LOCK_GRACE:-5}"
LOCK_MAX_AGE="${TMI_EKS_SYNC_LOCK_MAX_AGE:-21600}"
[[ "${LOCK_GRACE}" =~ ^[0-9]+$ ]] || die "TMI_EKS_SYNC_LOCK_GRACE must be a non-negative integer"
[[ "${LOCK_MAX_AGE}" =~ ^[0-9]+$ ]] || die "TMI_EKS_SYNC_LOCK_MAX_AGE must be a non-negative integer"

parse_args() {
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --cluster|--region|--home-host|--cidr|--current-ip)
                [[ $# -ge 2 && -n "$2" ]] || die "$1 requires a non-empty value"
                case "$1" in
                    --cluster) CLUSTER="$2" ;;
                    --region) REGION="$2" ;;
                    --home-host) HOME_HOST="$2" ;;
                    --cidr) CIDRS+=("$2") ;;
                    --current-ip) CURRENT_IP="$2" ;;
                esac
                shift 2 ;;
            --dry-run) DRY_RUN=true; shift ;;
            --no-wait) NO_WAIT=true; shift ;;
            --print-desired) PRINT_DESIRED=true; shift ;;
            *) die "unknown argument: $1" ;;
        esac
    done
}

require_tools() {
    local missing=() t tools=(jq curl dig perl)
    [[ "${PRINT_DESIRED}" == "true" ]] || tools+=(aws)
    for t in "${tools[@]}"; do
        command -v "${t}" >/dev/null 2>&1 || missing+=("${t}")
    done
    if [[ ${#missing[@]} -gt 0 ]]; then
        die "required tool(s) not found on PATH: ${missing[*]}"
    fi
}

# valid_public_cidr <cidr>: an IPv4 /32 that is not private, loopback,
# link-local, CGNAT, multicast, or reserved.
valid_public_cidr() {
    local oct='(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])'
    local re="^${oct}\\.${oct}\\.${oct}\\.${oct}/32\$"
    [[ "$1" =~ ${re} ]] || return 1
    local a=${BASH_REMATCH[1]} b=${BASH_REMATCH[2]}
    ((a == 0 || a == 10 || a == 127 || a >= 224)) && return 1
    ((a == 100 && b >= 64 && b <= 127)) && return 1
    ((a == 169 && b == 254)) && return 1
    ((a == 172 && b >= 16 && b <= 31)) && return 1
    ((a == 192 && b == 168)) && return 1
    return 0
}

# first_ipv4 reads stdin and prints the last line that is a bare IPv4 address.
first_ipv4() {
    { grep -E '^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$' || true; } | tail -n1
}

resolve_anchor() {
    local host="${HOME_HOST}" ip
    if [[ -z "${host}" && -f "${CONFIG_FILE}" ]]; then
        host=$(jq -r '.api_cidr_host // empty' "${CONFIG_FILE}" 2>/dev/null || true)
    fi
    [[ -n "${host}" ]] || die "no home anchor: pass --home-host or set api_cidr_host in ${CONFIG_FILE}"
    ip=$(dig +short "${host}" A 2>/dev/null | first_ipv4 || true)
    [[ -n "${ip}" ]] || die "could not resolve api_cidr_host ${host} to an IPv4 address"
    valid_public_cidr "${ip}/32" || die "home anchor ${host} resolved to non-public address ${ip}"
    echo "${ip}/32"
}

current_egress_ip() {
    local ip="${CURRENT_IP}" url out
    local -a sources=()
    if [[ -z "${ip}" ]]; then
        for url in https://checkip.amazonaws.com https://icanhazip.com; do
            out=$(curl -s --max-time 5 "${url}" 2>/dev/null | tr -d '[:space:]' || true)
            if [[ -n "${out}" ]] && valid_public_cidr "${out}/32"; then
                sources+=("${out}")
            fi
        done
        # A disagreement means an untrusted source could silently add an
        # arbitrary public /32. Keep the deployment fail-closed when both
        # independent HTTPS sources answer, while retaining availability when
        # one source is temporarily unavailable.
        if (( ${#sources[@]} > 1 )) && [[ "${sources[0]}" != "${sources[1]}" ]]; then
            die "IP echo sources disagree: ${sources[0]} vs ${sources[1]}"
        fi
        if (( ${#sources[@]} > 0 )); then
            ip="${sources[0]}"
        fi
    fi
    if [[ -z "${ip}" ]]; then
        out=$(dig +short myip.opendns.com @resolver1.opendns.com 2>/dev/null | first_ipv4 || true)
        if [[ -n "${out}" ]] && valid_public_cidr "${out}/32"; then ip="${out}"; fi
    fi
    [[ -n "${ip}" ]] || die "could not determine this machine's current public IP (checkip.amazonaws.com, icanhazip.com, opendns all failed)"
    valid_public_cidr "${ip}/32" || die "current IP is not a valid public IPv4 address: ${ip}"
    echo "${ip}/32"
}

# desired_list prints the comma-joined sorted unique desired CIDRs.
desired_list() {
    local items=() c
    if [[ ${#CIDRS[@]} -gt 0 ]]; then
        for c in "${CIDRS[@]}"; do
            valid_public_cidr "${c}" || die "invalid CIDR (need a public IPv4 /32): ${c}"
            items+=("${c}")
        done
    else
        # Separate assignments with explicit || exit: errexit is not inherited by "$(...)" in bash.
        local anchor current
        anchor=$(resolve_anchor) || exit 1
        current=$(current_egress_ip) || exit 1
        items+=("${anchor}" "${current}")
    fi
    printf '%s\n' "${items[@]}" | LC_ALL=C sort -u | paste -sd, -
}

cleanup() {
    local rc=$?
    if [[ "${LOCK_HELD}" == "true" ]]; then
        rm -rf -- "${LOCK_DIR}"
        LOCK_HELD=false
    fi
    if [[ -n "${TMP_DIR}" && -d "${TMP_DIR}" ]]; then
        rm -rf -- "${TMP_DIR}"
        TMP_DIR=""
    fi
    return "${rc}"
}

init_tmp_dir() {
    if [[ -z "${TMP_DIR}" ]]; then
        TMP_DIR=$(mktemp -d) || die "could not create temporary directory"
    fi
}

# lock_age <path> prints the seconds since the path was last modified.
# A missing path or missing mtime is an error; callers must not interpret it
# as an old lock because that could reclaim a lock that was just released.
lock_age() {
    perl -e '
        my @stat = stat($ARGV[0]);
        exit 1 unless @stat && defined $stat[9];
        my $age = time - $stat[9];
        exit 1 if $age < 0;
        print $age;
    ' "$1"
}

# lock_is_stale: true when the lock holder is gone or the lock is older than
# LOCK_MAX_AGE. A live numeric pid is otherwise never stale. A missing, empty
# or non-numeric pid is stale only once the lock dir is older than LOCK_GRACE.
lock_is_stale() {
    local pid age
    age=$(lock_age "${LOCK_DIR}") || return 1
    ((age >= LOCK_MAX_AGE)) && return 0
    pid=$(cat "${LOCK_DIR}/pid" 2>/dev/null || true)
    if [[ "${pid}" =~ ^[0-9]+$ ]]; then
        kill -0 "${pid}" 2>/dev/null && return 1
        return 0
    fi
    ((age >= LOCK_GRACE))
}

# acquire_lock returns 1 when another live run holds the lock (or is reclaiming
# a stale one). mkdir is the only atomic acquire; reclaiming a stale lock is
# serialized through "${LOCK_DIR}.reclaim" so two reclaimers cannot both win.
acquire_lock() {
    local reclaim="${LOCK_DIR}.reclaim" reclaim_age
    mkdir -p "$(dirname "${LOCK_DIR}")" 2>/dev/null \
        || die "cannot create lock directory parent for ${LOCK_DIR}"
    for _ in 1 2 3; do
        if mkdir "${LOCK_DIR}" 2>/dev/null; then
            echo $$ >"${LOCK_DIR}/pid"
            LOCK_HELD=true
            return 0
        fi
        # A holder can remove the directory between mkdir and this check. Give
        # the next atomic mkdir a chance before declaring the path unusable.
        if [[ ! -d "${LOCK_DIR}" ]]; then
            continue
        fi
        if ! lock_is_stale; then
            [[ -d "${LOCK_DIR}" ]] || continue
            return 1
        fi
        if mkdir "${reclaim}" 2>/dev/null; then
            # Re-check inside the reclaim lock: another reclaimer may have finished.
            if [[ -d "${LOCK_DIR}" ]] && lock_is_stale; then
                rm -rf -- "${LOCK_DIR}"
            fi
            rmdir "${reclaim}" 2>/dev/null || true
        else
            # A crashed reclaimer leaves its marker behind; clear it once old.
            if reclaim_age=$(lock_age "${reclaim}") && ((reclaim_age >= 30)); then
                rmdir "${reclaim}" 2>/dev/null || true
            fi
            return 1
        fi
    done
    [[ -d "${LOCK_DIR}" ]] || die "lock directory disappeared while acquiring ${LOCK_DIR}"
    return 1
}

# live_config sets LIVE_PUBLIC and LIVE_CIDRS; returns 2 if the cluster is missing.
live_config() {
    local json out_err
    init_tmp_dir
    out_err="${TMP_DIR}/describe.err"
    : >"${out_err}"
    if ! json=$(aws eks describe-cluster --name "${CLUSTER}" --region "${REGION}" \
        --query 'cluster.resourcesVpcConfig.{public:endpointPublicAccess,cidrs:publicAccessCidrs}' \
        --output json 2>"${out_err}"); then
        local msg; msg=$(cat "${out_err}")
        [[ "${msg}" == *ResourceNotFoundException* ]] && return 2
        die "could not describe EKS cluster ${CLUSTER}: ${msg}"
    fi
    # Fail safe: never fall through to an update on unparseable output.
    LIVE_PUBLIC=$(jq -er '.public | tostring' <<<"${json}" 2>/dev/null) \
        || die "could not parse describe-cluster output for ${CLUSTER} (public access flag)"
    LIVE_CIDRS=$(jq -er '.cidrs | sort | join(",")' <<<"${json}" 2>/dev/null) \
        || die "could not parse describe-cluster output for ${CLUSTER} (public access CIDRs)"
    [[ "${LIVE_PUBLIC}" == "true" || "${LIVE_PUBLIC}" == "false" ]] \
        || die "unexpected endpointPublicAccess value '${LIVE_PUBLIC}' for cluster ${CLUSTER}"
}

main() {
    parse_args "$@"
    require_tools
    export AWS_PROFILE="${AWS_PROFILE:-tmi}"
    trap cleanup EXIT

    local desired
    if [[ "${PRINT_DESIRED}" == "true" ]]; then
        desired=$(desired_list) || exit 1
        echo "${desired}"
        return 0
    fi

    if ! acquire_lock; then
        say "busy"
        return 0
    fi
    desired=$(desired_list) || exit 1

    local rc=0
    LIVE_PUBLIC="" LIVE_CIDRS=""
    live_config || rc=$?
    case "${rc}" in
        0) ;;
        2)
            say "cluster-missing ${desired}"
            return 0 ;;
        *) die "unexpected live_config status ${rc} for cluster ${CLUSTER}" ;;
    esac

    if [[ "${LIVE_PUBLIC}" == "true" && "${LIVE_CIDRS}" == "${desired}" ]]; then
        say "unchanged ${desired}"
        return 0
    fi
    local old="${LIVE_CIDRS:-none}"
    if [[ "${DRY_RUN}" == "true" ]]; then
        say "dry-run would update ${old} -> ${desired}"
        return 0
    fi

    [[ -n "${desired}" ]] || die "refusing to update ${CLUSTER} with an empty allowlist"
    local upd_err msg
    init_tmp_dir
    upd_err="${TMP_DIR}/update.err"
    : >"${upd_err}"
    if ! aws eks update-cluster-config --name "${CLUSTER}" --region "${REGION}" \
        --resources-vpc-config "endpointPublicAccess=true,publicAccessCidrs=${desired}" \
        >/dev/null 2>"${upd_err}"; then
        msg=$(cat "${upd_err}")
        if [[ "${msg}" == *ResourceInUseException* ]]; then
            say "update-in-progress"
            return 0
        fi
        die "update-cluster-config failed: ${msg}"
    fi
    if [[ "${NO_WAIT}" != "true" ]]; then
        aws eks wait cluster-active --name "${CLUSTER}" --region "${REGION}" \
            || die "update submitted for ${CLUSTER} but the cluster did not become ACTIVE; the next run will re-check"
    fi
    say "updated ${old} -> ${desired}"
}

main "$@"
