#!/usr/bin/env bash
# Unit tests for the deploy-aws.sh EKS sync glue.
set -euo pipefail

script="$(cd "$(dirname "$0")" && pwd)/deploy-aws.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin"
cat >"$work/bin/sync-eks-access.sh" <<'EOS'
#!/usr/bin/env bash
echo "$*" >>"$FAKE/log"
if [[ "$*" == *"--print-desired"* ]]; then
    echo "198.51.100.7/32,203.0.113.5/32"
else
    echo "sync-eks-access: $SYNC_OUTCOME"
fi
EOS
chmod +x "$work/bin/sync-eks-access.sh"
: >"$work/log"
export FAKE="$work"
export SYNC_OUTCOME=updated

# Sourcing must only define the deployment functions; it must not start a deploy.
source "$script"
trap - EXIT
SCRIPT_DIR="$work/bin"
PROFILE=test-profile
NAME_PREFIX=demo
REGION=eu-west-1
API_CIDR=198.51.100.7/32
DRY_RUN=false

sync_eks_args
declared=$(declare -p SYNC_ARGS)
[[ "$declared" == *'--cluster'* && "$declared" == *'demo-eks'* &&
   "$declared" == *'--region'* && "$declared" == *'eu-west-1'* &&
   "$declared" == *'--cidr'* && "$declared" == *'198.51.100.7/32'* ]]

resolve_eks_access_cidrs
grep -F -- '--cluster demo-eks --region eu-west-1 --cidr 198.51.100.7/32 --print-desired' "$work/log" >/dev/null

: >"$work/log"
DRY_RUN=true
SYNC_OUTCOME=dry-run
sync_eks_access
grep -F -- '--cluster demo-eks --region eu-west-1 --cidr 198.51.100.7/32 --dry-run' "$work/log" >/dev/null

: >"$work/log"
DRY_RUN=false
SYNC_OUTCOME=updated
sync_eks_access
grep -F -- '--cluster demo-eks --region eu-west-1 --cidr 198.51.100.7/32' "$work/log" >/dev/null

echo "deploy EKS sync glue passed"
