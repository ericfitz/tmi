#!/usr/bin/env bash
# Self-test for deploy-aws.sh resolve_api_cidr(): the EKS public endpoint allowlist
# is --api-cidr, or else api_cidr_host from .local/aws-deploy.json resolved to a /32.
# Only a valid IPv4 /32 may reach terraform.tfvars. Uses fake dig/curl/python3 on PATH.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEPLOY="${SCRIPT_DIR}/deploy-aws.sh"
T=$(mktemp -d "${TMPDIR:-/tmp}/deploy-aws-cidr-test.XXXXXX")
trap 'rm -rf "${T}"' EXIT

mkdir -p "${T}/bin" "${T}/root/.local"
cat >"${T}/bin/dig" <<'EOF'
#!/bin/sh
printf '%s' "${FAKE_DIG_OUT:-}"
EOF
cat >"${T}/bin/curl" <<'EOF'
#!/bin/sh
printf '%s\n' "${FAKE_CURL_OUT:-}"
EOF
cat >"${T}/bin/python3" <<'EOF'
#!/bin/sh
printf '%s' "${FAKE_PY_OUT:-}"
EOF
chmod +x "${T}/bin/"*

pass=0 fail=0 failed=()
# check <name> <want rc> <want substring in output> <api-cidr arg> [config json]
check() {
    local name="$1" want_rc="$2" want="$3" arg="$4" cfg="${5:-}"
    rm -f "${T}/root/.local/aws-deploy.json"
    [[ -n "${cfg}" ]] && printf '%s\n' "${cfg}" >"${T}/root/.local/aws-deploy.json"
    local rc=0 got
    got=$(PATH="${T}/bin:${PATH}" bash -c '
        source "$1"
        trap - EXIT
        PROJECT_ROOT="$2"
        API_CIDR="$3"
        resolve_api_cidr
        echo "API_CIDR=${API_CIDR}"' _ "${DEPLOY}" "${T}/root" "${arg}" 2>&1) || rc=$?
    if [[ ${rc} -eq ${want_rc} && "${got}" == *"${want}"* ]]; then
        pass=$((pass + 1))
    else
        fail=$((fail + 1)); failed+=("${name}")
        echo "FAIL ${name}: rc=${rc} (want ${want_rc}) out=${got}" >&2
    fi
}
reset() { unset FAKE_DIG_OUT FAKE_CURL_OUT FAKE_PY_OUT; }
HOSTCFG='{"api_cidr_host": "home.example.test"}'

reset; export FAKE_DIG_OUT=$'198.51.7.9\n' FAKE_CURL_OUT=198.51.7.9
check "host resolves to /32" 0 "API_CIDR=198.51.7.9/32" "" "${HOSTCFG}"

reset; export FAKE_DIG_OUT=$'alias.example.test.\n198.51.7.9\n' FAKE_CURL_OUT=198.51.7.9
check "CNAME line skipped" 0 "API_CIDR=198.51.7.9/32" "" "${HOSTCFG}"

reset; export FAKE_DIG_OUT=198.51.7.9 FAKE_CURL_OUT=203.0.114.1
check "differing egress only warns" 0 "differs from this machine" "" "${HOSTCFG}"

reset; export FAKE_PY_OUT=198.51.7.9
check "python fallback when dig is empty" 0 "API_CIDR=198.51.7.9/32" "" "${HOSTCFG}"

reset; export FAKE_PY_OUT='1.2.3.4/0'
check "invalid fallback answer rejected" 1 "invalid IPv4 address" "" "${HOSTCFG}"

reset; export FAKE_DIG_OUT=999.1.1.1
check "out-of-range octet rejected" 1 "invalid IPv4 address" "" "${HOSTCFG}"

reset
check "unresolvable host fails" 1 "Could not resolve" "" "${HOSTCFG}"
check "no host and no override fails" 1 "has no api_cidr_host" ""
check "override used verbatim" 0 "API_CIDR=203.0.113.5/32" "203.0.113.5/32"
for bad in 0.0.0.0/0 203.0.113.0/24 256.0.0.1/32 '1.2.3.4/32"' 1.2.3.4 'x.y.z.w/32'; do
    check "override ${bad} rejected" 1 "must be an IPv4 /32" "${bad}"
done

echo "deploy-aws cidr tests: run=$((pass + fail)) passed=${pass} failed=${fail}${failed[*]:+ (${failed[*]})}"
[[ ${fail} -eq 0 ]]
