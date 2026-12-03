#!/bin/bash
# scripts/deploy-aws.sh
#
# Deploy TMI to AWS: EKS + RDS + Secrets Manager, with workloads applied via
# kubectl/kustomize (not Terraform). This is a *hybrid* flow:
#
#   preflight -> terraform apply (infra only, including the 5 ECR repos)
#   -> ECR login + build/push 5 images -> EKS kubeconfig
#   -> apply platform base (NATS/KEDA/CRD)
#   -> apply the AWS kustomize overlay (with placeholder substitution)
#   -> upsert the server CNAME -> optional dbtool config import
#   -> verify
#
# Terraform (terraform/environments/aws-public) is the SOLE owner of the 5
# ECR repositories (server, redis, extractor, chunkembed, controller) as
# well as the rest of the infrastructure: VPC, EKS cluster/node group, RDS
# Postgres, IAM/IRSA, ACM certificate, and bootstrap Kubernetes objects
# (namespace, the tmi-server-config ConfigMap, secrets, the tmi-api
# ServiceAccount). Terraform applies first, so the ECR repos already exist
# by the time images are built/pushed — this script never creates ECR repos
# itself. This script owns every workload (server, redis, controller,
# extractor, chunkembed, ingress) via deployments/k8s/dev/aws, mirroring the
# ownership split documented in deployments/k8s/dev/aws/README.md.
# --dry-run stops after `terraform plan`; it never builds or pushes images
# or touches the cluster.
#
# Usage: ./scripts/deploy-aws.sh --domain <fqdn> --zone-id <zone> [options]
#
# Options:
#   --region REGION               AWS region (default: us-east-1)
#   --name-prefix PREFIX          Resource name prefix (default: tmi)
#   --profile PROFILE             AWS CLI/SDK profile, exported as AWS_PROFILE (default: tmi)
#   --domain DOMAIN                Domain name for the ACM certificate and server CNAME (required)
#   --zone-id ZONE_ID              Route 53 hosted zone ID for --domain (required)
#   --config-export FILE           Import this dbtool config-export YAML into the deployed
#                                   database after the overlay is up (optional). Keys
#                                   already set explicitly (admin API or an earlier import)
#                                   are left unchanged, so an upgrade keeps its
#                                   configuration; seeded defaults and missing keys are
#                                   written from the file (#1205).
#   --overwrite-config             With --config-export, also replace explicitly set keys
#                                   with the file's values (destructive; opt-in)
#   --api-cidr CIDR                EKS public API endpoint allowlist, e.g. 203.0.113.5/32
#                                   (default: resolve `api_cidr_host` from the untracked
#                                   .local/aws-deploy.json to a /32; required if absent). Warns, but
#                                   does not fail, if it differs from this machine's current
#                                   public IP (checkip.amazonaws.com) — deploying away from
#                                   home would otherwise lock this machine out afterwards.
#   --skip-build                   Skip container image build/push (use existing ECR images)
#   --destroy                      Destroy the deployment instead of creating it (--domain/--zone-id still required)
#                                  Does not release the NAT egress EIP or the log bucket/trail;
#                                  those live in terraform/environments/aws-persistent.
#   --dry-run                      Run terraform plan only (no apply, no build/push, no cluster changes)
#   --auto-approve                 Skip terraform apply confirmation
#   --help                         Show this help message
#
# Environment variables:
#   TMI_EMBEDDING_API_KEY          API key for the chunk-embed worker's embedding
#                                   provider (Secret/tmi-embedding, key api-key). If
#                                   unset, an existing secret is kept; if there is
#                                   none, it is NOT created and a warning is
#                                   printed — chunk-embed will fail with
#                                   CreateContainerConfigError when KEDA scales it up
#                                   from zero. Not stored anywhere by this script;
#                                   never echoed or logged.
#
# Examples:
#   ./scripts/deploy-aws.sh --domain tmi.example.com --zone-id Z1234567890ABC
#   ./scripts/deploy-aws.sh --domain tmi.example.com --zone-id Z1234567890ABC --skip-build --dry-run
#   ./scripts/deploy-aws.sh --domain tmi.example.com --zone-id Z1234567890ABC --config-export /tmp/tmi-config.yaml
#   ./scripts/deploy-aws.sh --destroy --domain tmi.example.com --zone-id Z1234567890ABC
#   ./scripts/deploy-aws.sh --domain tmi.example.com --zone-id Z1234567890ABC --api-cidr 203.0.113.5/32
#
# Removed flags (no longer apply — see terraform/environments/aws-public/variables.tf):
#   --san, --alert-email, --db-instance-class, --db-multi-az, --multi-az-nat
#   These fed Terraform variables that do not exist in the current aws-public
#   environment (db instance class, Multi-AZ, NAT HA, and SAN are not
#   deployer-configurable there today). Passing them now fails fast with an
#   explanation instead of silently doing nothing.

set -euo pipefail

# Color codes for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
BOLD='\033[1m'
NC='\033[0m' # No Color

# Logging functions
log_info()    { echo -e "${BLUE}[INFO]${NC} $1"; }
log_success() { echo -e "${GREEN}[OK]${NC} $1"; }
log_warning() { echo -e "${YELLOW}[WARN]${NC} $1"; }
log_error()   { echo -e "${RED}[ERROR]${NC} $1"; }
log_step()    { echo -e "\n${BOLD}=== $1 ===${NC}\n"; }

# Script directory and project root
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
TF_DIR="${PROJECT_ROOT}/terraform/environments/aws-public"
PLATFORM_DIR="${PROJECT_ROOT}/deployments/k8s/platform"
OVERLAY_DIR="${PROJECT_ROOT}/deployments/k8s/dev/aws"
NAMESPACE="tmi-platform"

# Default values
REGION="us-east-1"
NAME_PREFIX="tmi"
PROFILE="tmi"
DOMAIN=""
ZONE_ID=""
CONFIG_EXPORT_FILE=""
OVERWRITE_CONFIG=false
SKIP_BUILD=false
DESTROY=false
DRY_RUN=false
AUTO_APPROVE=false
API_CIDR=""

# API_CIDR is set by resolve_api_cidr(); an IPv4 /32, e.g. "203.0.113.5/32".
# It is written into terraform.tfvars, so accept only a /32 with valid octets:
# nothing broader (0.0.0.0/0) and nothing that could break out of HCL quotes.
CIDR_OCTET='(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])'
CIDR_REGEX="^${CIDR_OCTET}\\.${CIDR_OCTET}\\.${CIDR_OCTET}\\.${CIDR_OCTET}/32\$"

# Populated as the script progresses; used by cleanup() on exit.
PF_PID=""
RDS_PROXY_STARTED=false
TMPDIR_TO_CLEAN=""
KUBECONFIG_TO_CLEAN=""

# ----------------------------------------------------------------------------
# Cluster targeting
#
# This script used to call bare `kubectl`, which resolves against the *global*
# kubeconfig current-context. That is a footgun in two directions:
#
#   1. Anything that switches your context while this runs (`make dev-up`,
#      a stray `kubectl config use-context`) silently retargets the applies
#      below — an AWS workload overlay landing on a local cluster.
#   2. `aws eks update-kubeconfig` mutated the operator's own kubeconfig as a
#      side effect, so after a deploy your shell was quietly pointed at
#      production.
#
# Both are fixed by giving the deploy its own throwaway kubeconfig (below), so
# every kubectl/helm child process can only ever see the EKS cluster, and the
# operator's kubeconfig is never touched. assert_cluster_identity() is the
# belt-and-braces check for the case an isolated kubeconfig cannot cover: a
# kubeconfig that points somewhere unexpected in the first place.
# ----------------------------------------------------------------------------

# Point KUBECONFIG at a private throwaway file for the rest of this process.
# Must run before configure_kubeconfig(). Exported so kubectl, kustomize and
# helm inherit it.
isolate_kubeconfig() {
    KUBECONFIG_TO_CLEAN="$(mktemp "${TMPDIR:-/tmp}/tmi-deploy-kubeconfig.XXXXXX")"
    chmod 600 "${KUBECONFIG_TO_CLEAN}"
    export KUBECONFIG="${KUBECONFIG_TO_CLEAN}"
    log_info "Using an isolated kubeconfig for this deploy; your own is untouched"
}

# Refuse to continue unless the cluster kubectl would talk to is really the
# EKS cluster we mean to deploy to.
#
# Compares the API server URL, NOT the context name: context names are
# arbitrary local labels that can be renamed or reused, so matching on one
# proves nothing about which cluster is on the other end. The endpoint comes
# from the AWS API, so it is authoritative.
#
# Call this immediately before any mutating apply.
assert_cluster_identity() {
    local expected actual
    expected="$(aws eks describe-cluster --name "${CLUSTER_NAME}" --region "${REGION}" \
        --query 'cluster.endpoint' --output text 2>/dev/null || true)"
    if [[ -z "${expected}" ]] || [[ "${expected}" == "None" ]]; then
        log_error "Could not read the API endpoint for EKS cluster ${CLUSTER_NAME} from AWS."
        echo "  Refusing to apply anything: without it there is no way to prove which"
        echo "  cluster kubectl is pointed at."
        exit 1
    fi

    actual="$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}' 2>/dev/null || true)"
    if [[ "${actual}" != "${expected}" ]]; then
        log_error "Refusing to apply: kubectl is not pointed at ${CLUSTER_NAME}."
        echo "  expected API server: ${expected}"
        echo "  actual API server:   ${actual:-<none>}"
        echo
        echo "  Applying the AWS overlay to the wrong cluster is the failure this check"
        echo "  exists to stop. Nothing has been applied."
        exit 1
    fi
    log_success "Verified kubectl targets ${CLUSTER_NAME} (${expected})"
}

# Parse command line arguments
parse_args() {
    while [[ $# -gt 0 ]]; do
        case $1 in
            --region)
                REGION="$2"; shift 2 ;;
            --name-prefix)
                NAME_PREFIX="$2"; shift 2 ;;
            --profile)
                PROFILE="$2"; shift 2 ;;
            --domain)
                DOMAIN="$2"; shift 2 ;;
            --zone-id)
                ZONE_ID="$2"; shift 2 ;;
            --config-export)
                CONFIG_EXPORT_FILE="$2"; shift 2 ;;
            --overwrite-config)
                OVERWRITE_CONFIG=true; shift ;;
            --api-cidr)
                API_CIDR="$2"; shift 2 ;;
            --skip-build)
                SKIP_BUILD=true; shift ;;
            --destroy)
                DESTROY=true; shift ;;
            --dry-run)
                DRY_RUN=true; shift ;;
            --auto-approve)
                AUTO_APPROVE=true; shift ;;
            --san|--alert-email|--db-instance-class|--db-multi-az|--multi-az-nat)
                log_error "Flag $1 is no longer supported."
                echo "  terraform/environments/aws-public/variables.tf has no backing variable"
                echo "  for it (subject_alternative_names / alert_email / db instance class /"
                echo "  Multi-AZ / NAT HA are not deployer-configurable in this environment)."
                echo "  See the removed-flags note in 'scripts/deploy-aws.sh --help'."
                exit 1 ;;
            --help|-h)
                show_help; exit 0 ;;
            *)
                log_error "Unknown option: $1"
                echo "Use --help for usage information."
                exit 1 ;;
        esac
    done
}

show_help() {
    # Print the header comment block: every line after the shebang up to the
    # first non-comment line.
    awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "${BASH_SOURCE[0]}"
}

# ============================================================================
# Cleanup (runs on any exit)
# ============================================================================

cleanup() {
    local exit_code=$?
    if [[ -n "${PF_PID}" ]]; then
        kill "${PF_PID}" 2>/dev/null || true
    fi
    if [[ "${RDS_PROXY_STARTED}" == "true" ]]; then
        kubectl delete pod rds-proxy -n "${NAMESPACE}" --ignore-not-found >/dev/null 2>&1 || true
    fi
    if [[ -n "${TMPDIR_TO_CLEAN}" ]] && [[ -d "${TMPDIR_TO_CLEAN}" ]]; then
        rm -rf "${TMPDIR_TO_CLEAN}"
    fi
    if [[ -n "${KUBECONFIG_TO_CLEAN}" ]] && [[ -f "${KUBECONFIG_TO_CLEAN}" ]]; then
        rm -f "${KUBECONFIG_TO_CLEAN}"
    fi
    rm -f "${TF_DIR}/tfplan"
    return "${exit_code}"
}
trap cleanup EXIT

# ============================================================================
# PHASE 1: Preflight Checks
# ============================================================================

preflight_checks() {
    log_step "Phase 1: Preflight Checks"

    local failed=0

    export AWS_PROFILE="${PROFILE}"

    # 1. --name-prefix is currently required to be "tmi": the build helper
    # (scripts/container_build_helpers.py's aws image_name_prefix), the
    # deployments/k8s/dev/aws kustomize overlay (hardcoded ECR repo/image
    # names), and the Secret/ConfigMap names this script and the overlay
    # reference (tmi-secrets, tmi-server-config, tmi-embedding) are all
    # hardcoded to "tmi", not templated from --name-prefix. Passing a
    # different prefix would desync Terraform's ECR repo names from what the
    # build/push and kustomize steps push to and expect. Flag kept for future
    # work (templating those three coupling points).
    if [[ "${NAME_PREFIX}" != "tmi" ]]; then
        log_error "--name-prefix must be \"tmi\" (got: ${NAME_PREFIX})"
        echo "  The build helper, the deployments/k8s/dev/aws kustomize overlay, and the"
        echo "  Secret/ConfigMap names it references are hardcoded to the \"tmi\" prefix."
        echo "  The flag is kept for future work; do not pass a different value yet."
        failed=1
    fi

    # 2. AWS CLI
    if command -v aws &>/dev/null; then
        local aws_version
        aws_version=$(aws --version 2>&1 | awk '{print $1}')
        log_success "AWS CLI installed (${aws_version})"
    else
        log_error "AWS CLI not installed"
        echo "  Install: brew install awscli"
        failed=1
    fi

    # 3. AWS credentials (respects --profile via AWS_PROFILE)
    if aws sts get-caller-identity &>/dev/null; then
        local account_id identity
        account_id=$(aws sts get-caller-identity --query Account --output text)
        identity=$(aws sts get-caller-identity --query Arn --output text)
        log_success "AWS credentials valid (profile: ${PROFILE}, account: ${account_id}, identity: ${identity})"
    else
        log_error "AWS credentials not configured or expired for profile '${PROFILE}'"
        echo "  Configure: aws configure --profile ${PROFILE}"
        echo "  For SSO:   aws sso login --profile ${PROFILE}"
        failed=1
    fi

    # 4. Terraform
    if command -v terraform &>/dev/null; then
        local tf_version
        tf_version=$(terraform version -json 2>/dev/null | jq -r '.terraform_version' 2>/dev/null || terraform version | head -1)
        log_success "Terraform installed (${tf_version})"

        local major minor
        major=$(echo "${tf_version}" | cut -d. -f1)
        minor=$(echo "${tf_version}" | cut -d. -f2)
        if [[ "${major}" -lt 1 ]] || { [[ "${major}" -eq 1 ]] && [[ "${minor}" -lt 5 ]]; }; then
            log_error "Terraform >= 1.5.0 required (found ${tf_version})"
            failed=1
        fi
    else
        log_error "Terraform not installed"
        echo "  Install: brew install terraform"
        failed=1
    fi

    # 5. Docker (unless skipping build)
    if [[ "${SKIP_BUILD}" == "false" ]] && [[ "${DESTROY}" == "false" ]]; then
        if command -v docker &>/dev/null; then
            if docker info &>/dev/null; then
                log_success "Docker installed and running"
            else
                log_error "Docker is installed but not running"
                echo "  Start Docker Desktop or run: open -a Docker"
                failed=1
            fi
        else
            log_error "Docker not installed (required for container builds)"
            echo "  Or skip:  --skip-build (if images are already in ECR)"
            failed=1
        fi
    else
        log_info "Skipping Docker check (--skip-build or --destroy)"
    fi

    # 6. uv (drives build-app-containers.py)
    if [[ "${SKIP_BUILD}" == "false" ]] && [[ "${DESTROY}" == "false" ]]; then
        if command -v uv &>/dev/null; then
            log_success "uv installed"
        else
            log_error "uv not installed (required to run scripts/build-app-containers.py)"
            echo "  Install: https://docs.astral.sh/uv/getting-started/installation/"
            failed=1
        fi
    fi

    # 7. kubectl
    if command -v kubectl &>/dev/null; then
        log_success "kubectl installed"
    else
        log_error "kubectl not installed (required to apply the platform base and overlay)"
        echo "  Install: brew install kubectl"
        failed=1
    fi

    # 8. jq
    if command -v jq &>/dev/null; then
        log_success "jq installed"
    else
        log_error "jq not installed (required by this script)"
        echo "  Install: brew install jq"
        failed=1
    fi

    # 9. Terraform directory exists
    if [[ -d "${TF_DIR}" ]]; then
        log_success "Terraform config found at terraform/environments/aws-public/"
    else
        log_error "Terraform config not found at ${TF_DIR}"
        echo "  Ensure you are running from the TMI project root"
        failed=1
    fi

    # 10. Backend config exists (terraform init -backend-config=...)
    if [[ -d "${TF_DIR}" ]]; then
        local backend_config="${BACKEND_CONFIG:-${TF_DIR}/backend.hcl}"
        if [[ -f "${backend_config}" ]]; then
            log_success "Terraform backend config found: ${backend_config}"
        else
            log_error "Terraform backend config not found: ${backend_config}"
            echo "  Create it from the example in terraform/environments/aws-public/main.tf's"
            echo "  backend comment block, e.g.:"
            echo "    bucket         = \"tmi-deployer-tfstate\""
            echo "    region         = \"us-east-1\""
            echo "    use_lockfile   = true"
            echo "  Or set BACKEND_CONFIG=/path/to/backend.hcl"
            failed=1
        fi
    fi

    # 11. Overlay directory exists
    if [[ -d "${OVERLAY_DIR}" ]]; then
        log_success "AWS kustomize overlay found at deployments/k8s/dev/aws/"
    else
        log_error "AWS kustomize overlay not found at ${OVERLAY_DIR}"
        failed=1
    fi

    # 12. --domain / --zone-id required for deploy, dry-run, AND destroy:
    # terraform/environments/aws-public/variables.tf declares domain_name and
    # hosted_zone_id with no default, so `terraform destroy` needs a tfvars
    # file supplying them just as much as `terraform apply` does.
    if [[ -z "${DOMAIN}" ]] || [[ -z "${ZONE_ID}" ]]; then
        log_error "--domain and --zone-id are both required (including for --destroy)"
        echo "  domain_name/hosted_zone_id are required Terraform variables with no"
        echo "  default; Terraform needs them to plan/apply OR destroy this environment."
        failed=1
    fi

    if [[ "${OVERWRITE_CONFIG}" == "true" ]] && [[ -z "${CONFIG_EXPORT_FILE}" ]]; then
        log_error "--overwrite-config requires --config-export FILE (there is nothing to import)"
        failed=1
    fi

    # 13. Check AWS region is valid
    if [[ "${failed}" -eq 0 ]]; then
        if aws ec2 describe-regions --region "${REGION}" --region-names "${REGION}" &>/dev/null; then
            log_success "AWS region '${REGION}' is valid"
        else
            log_error "Invalid AWS region: ${REGION}"
            failed=1
        fi
    fi

    if [[ "${failed}" -ne 0 ]]; then
        echo ""
        log_error "Preflight checks failed. Please fix the issues above and retry."
        exit 1
    fi

    log_success "All preflight checks passed"
}

# ============================================================================
# PHASE 1.5: EKS Public Endpoint (T366)
#
# Runs before any terraform or kubectl step, including --destroy: the
# kubernetes/helm terraform providers and this script's own kubectl calls
# (pre_destroy_cleanup, apply_overlay, etc.) all need a reachable public
# endpoint from wherever this script is run, not just from home.
# ============================================================================

# Resolve the /32 to allow on the EKS public endpoint into API_CIDR: either
# --api-cidr verbatim, or the current address of `api_cidr_host` in the
# untracked .local/aws-deploy.json ({"api_cidr_host": "<your-home-hostname>"}). Warns (does not
# fail) when that /32 differs from this machine's own current public IP,
# since deploying from somewhere other than home would otherwise lock this
# machine's own kubectl/terraform out once the endpoint is restricted.
resolve_api_cidr() {
    log_step "Phase 1.5a: Resolve EKS API CIDR"

    if [[ -n "${API_CIDR}" ]]; then
        if [[ ! "${API_CIDR}" =~ ${CIDR_REGEX} ]]; then
            log_error "--api-cidr must be an IPv4 /32 (e.g. 203.0.113.5/32), got: ${API_CIDR}"
            exit 1
        fi
        log_info "Using --api-cidr override: ${API_CIDR}"
    else
        local cfg="${PROJECT_ROOT}/.local/aws-deploy.json" host="" resolved=""
        if [[ -f "${cfg}" ]]; then
            host=$(jq -r '.api_cidr_host // empty' "${cfg}" 2>/dev/null || true)
        fi
        if [[ -z "${host}" ]]; then
            log_error "No EKS API CIDR: --api-cidr was not given and .local/aws-deploy.json has no api_cidr_host."
            echo "  Pass --api-cidr <ip>/32, or create .local/aws-deploy.json containing"
            echo "  {\"api_cidr_host\": \"<hostname that resolves to your public IP>\"}."
            exit 1
        fi
        resolved=$(dig +short "${host}" A 2>/dev/null | grep -E '^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$' | tail -n1 || true)
        if [[ -z "${resolved}" ]]; then
            resolved=$(python3 -c 'import socket, sys; print(socket.gethostbyname(sys.argv[1]))' "${host}" 2>/dev/null || true)
        fi
        if [[ -z "${resolved}" ]]; then
            log_error "Could not resolve ${host} to an IPv4 address."
            echo "  Pass --api-cidr <ip>/32 to set the EKS public endpoint allowlist explicitly."
            exit 1
        fi
        API_CIDR="${resolved}/32"
        if [[ ! "${API_CIDR}" =~ ${CIDR_REGEX} ]]; then
            log_error "${host} resolved to an invalid IPv4 address: ${resolved}"
            exit 1
        fi
        log_success "Resolved ${host} -> ${API_CIDR}"
    fi

    local current_ip
    current_ip=$(curl -s --max-time 5 https://checkip.amazonaws.com 2>/dev/null | tr -d '[:space:]' || true)
    if [[ -n "${current_ip}" ]] && [[ "${API_CIDR}" != "${current_ip}/32" ]]; then
        log_warning "EKS API CIDR (${API_CIDR}) differs from this machine's current public IP (${current_ip}/32)."
        log_warning "If this deploy is not from home, this machine's own kubectl/terraform will be"
        log_warning "locked out once the endpoint is restricted. Rerun with --api-cidr ${current_ip}/32"
        log_warning "to allow this location instead."
    fi
}

# Idempotently point the EKS public endpoint's allowlist at API_CIDR. EKS
# rejects a no-op update-cluster-config call, so this compares against the
# live cluster first and only calls the API when something would actually
# change. If the cluster does not exist yet, generate_tfvars() passes
# API_CIDR into eks_public_access_cidrs for the initial apply instead.
sync_eks_public_access() {
    log_step "Phase 1.5b: Sync EKS Public Endpoint"

    local cluster_name="${NAME_PREFIX}-eks"
    local current_json describe_err err_file
    err_file=$(mktemp "${TMPDIR:-/tmp}/tmi-eks-describe-err.XXXXXX")
    if ! current_json=$(aws eks describe-cluster --name "${cluster_name}" --region "${REGION}" \
        --query 'cluster.resourcesVpcConfig.{public:endpointPublicAccess,cidrs:publicAccessCidrs}' \
        --output json 2>"${err_file}"); then
        describe_err=$(cat "${err_file}" 2>/dev/null || true)
        rm -f "${err_file}"
        if [[ "${describe_err}" == *"ResourceNotFoundException"* ]]; then
            log_info "EKS cluster ${cluster_name} does not exist yet — ${API_CIDR} will be set via terraform.tfvars on create."
            return 0
        fi
        log_error "Could not read EKS cluster ${cluster_name}'s public endpoint config:"
        echo "  ${describe_err}"
        exit 1
    fi
    rm -f "${err_file}"

    local current_public current_cidrs
    current_public=$(jq -r '.public' <<<"${current_json}")
    current_cidrs=$(jq -r '.cidrs | sort | join(",")' <<<"${current_json}")

    if [[ "${current_public}" == "true" ]] && [[ "${current_cidrs}" == "${API_CIDR}" ]]; then
        log_success "EKS public endpoint already restricted to ${API_CIDR} — no update needed"
        return 0
    fi

    if [[ "${DRY_RUN}" == "true" ]]; then
        log_info "Dry run: would run 'aws eks update-cluster-config' (public=${current_public}, cidrs=${current_cidrs:-none} -> ${API_CIDR})"
        return 0
    fi

    log_info "Restricting EKS public endpoint to ${API_CIDR} (was: ${current_cidrs:-none}, public=${current_public})..."
    aws eks update-cluster-config --name "${cluster_name}" --region "${REGION}" \
        --resources-vpc-config "endpointPublicAccess=true,publicAccessCidrs=${API_CIDR}" >/dev/null
    log_info "Waiting for cluster to become ACTIVE..."
    aws eks wait cluster-active --name "${cluster_name}" --region "${REGION}"
    log_success "EKS public endpoint restricted to ${API_CIDR}"
}

# ============================================================================
# PHASE 2: Terraform (infrastructure only, including the 5 ECR repos)
# ============================================================================

terraform_init() {
    log_info "Initializing Terraform..."
    terraform -chdir="${TF_DIR}" init -backend-config="${BACKEND_CONFIG:-${TF_DIR}/backend.hcl}"
    log_success "Terraform initialized"
}

terraform_deploy() {
    # Test the VALUE, not just whether the variable is set. DESTROY is always
    # non-empty -- it is initialised to the string "false" and only ever set to
    # "true" -- so the previous `${DESTROY:+(Destroy)}` expanded on every run
    # and labelled ordinary applies "(Destroy)" (#548). Alarming, and worse,
    # it trained the reader to ignore the one label that should never be
    # ignored.
    local phase2_label="Phase 2: Terraform Infrastructure"
    if [[ "${DESTROY}" == "true" ]]; then
        phase2_label+=" (Destroy)"
    fi
    log_step "${phase2_label}"

    terraform_init

    # domain_name/hosted_zone_id have no default in variables.tf, so both the
    # deploy and the destroy path need terraform.tfvars generated first —
    # one code path, not a throwaway -var=... special case for destroy.
    generate_tfvars

    if [[ "${DESTROY}" == "true" ]]; then
        if [[ "${DRY_RUN}" == "true" ]]; then
            log_info "Dry run: showing destroy plan..."
            terraform -chdir="${TF_DIR}" plan -destroy
        else
            pre_destroy_cleanup
            log_warning "This will DESTROY all TMI AWS infrastructure (including the ECR repos)!"
            if [[ "${AUTO_APPROVE}" == "true" ]]; then
                terraform -chdir="${TF_DIR}" destroy -auto-approve
            else
                terraform -chdir="${TF_DIR}" destroy
            fi
            log_success "Infrastructure destroyed"
        fi
        return 0
    fi

    log_info "Running terraform plan..."
    terraform -chdir="${TF_DIR}" plan -out=tfplan
    log_success "Plan complete"

    if [[ "${DRY_RUN}" == "true" ]]; then
        log_info "Dry run complete. Review the plan above."
        log_info "To apply (and build/push images, and deploy), run without --dry-run"
        return 0
    fi

    log_info "Applying Terraform plan (creates/updates infra, including the 5 ECR repos)..."
    if [[ "${AUTO_APPROVE}" == "true" ]]; then
        terraform -chdir="${TF_DIR}" apply tfplan
    else
        echo ""
        echo -e "${YELLOW}Review the plan above. Terraform will prompt for confirmation.${NC}"
        echo ""
        terraform -chdir="${TF_DIR}" apply tfplan
    fi

    log_success "Terraform apply complete"
}

# Cluster-side objects the ALB controller and this script create at runtime
# (the ALB behind ingress/tmi-server, and the Route 53 CNAME upserted in
# Phase 6) are NOT terraform-managed — if left behind they orphan a load
# balancer with ENIs still attached to the VPC, which can make `terraform
# destroy` hang or fail deleting the VPC/subnets/security groups. Best-effort
# only: every step tolerates absence or an unreachable cluster (`|| true`
# equivalents), since destroy must still proceed even if the cluster was
# already torn down out-of-band.
pre_destroy_cleanup() {
    log_step "Phase 2.5: Pre-Destroy Cleanup (best-effort)"

    local cluster_name
    cluster_name=$(terraform -chdir="${TF_DIR}" output -raw cluster_name 2>/dev/null || true)
    if [[ -z "${cluster_name}" ]]; then
        log_info "No cluster_name in Terraform state (nothing deployed yet?) — skipping cluster cleanup"
        return 0
    fi

    # Isolated kubeconfig here too: this path DELETES an ingress, so it must
    # never resolve against whatever the operator's context happens to be. It
    # also must not mutate their kubeconfig on the way to a destroy.
    isolate_kubeconfig
    aws eks update-kubeconfig --name "${cluster_name}" --region "${REGION}" \
        --kubeconfig "${KUBECONFIG}" &>/dev/null || true
    if ! kubectl cluster-info &>/dev/null; then
        log_info "Cluster ${cluster_name} not reachable — skipping ingress/ALB/DNS cleanup"
        return 0
    fi

    # CLUSTER_NAME drives assert_cluster_identity; on the destroy path the name
    # comes from Terraform state, so align them before asserting.
    CLUSTER_NAME="${cluster_name}"
    assert_cluster_identity

    local alb_host
    alb_host=$(kubectl get ingress tmi-server -n "${NAMESPACE}" \
        -o jsonpath='{.status.loadBalancer.ingress[0].hostname}' 2>/dev/null || true)

    # --timeout bounds the wait and --wait=false stops kubectl blocking on the
    # object actually disappearing. ingress/tmi-server carries the
    # ingress.k8s.aws/resources finalizer, which only clears once the AWS Load
    # Balancer Controller has torn the ALB down; if that controller is already
    # gone or wedged, the finalizer never clears and a plain `kubectl delete`
    # blocks forever. This whole function is best-effort cleanup ahead of
    # `terraform destroy`, so it must degrade to "deletion requested" rather
    # than hang the destroy.
    log_info "Deleting ingress/tmi-server (releases the ALB)..."
    kubectl delete ingress tmi-server -n "${NAMESPACE}" \
        --ignore-not-found --wait=false --timeout=60s &>/dev/null || true

    if [[ -n "${alb_host}" ]]; then
        log_info "Waiting up to 5 minutes for ALB (${alb_host}) to be deprovisioned..."
        local waited=0 lb_count
        while [[ "${waited}" -lt 300 ]]; do
            lb_count=$(aws elbv2 describe-load-balancers --region "${REGION}" \
                --query "length(LoadBalancers[?DNSName=='${alb_host}'])" --output text 2>/dev/null || echo "0")
            if [[ "${lb_count}" == "0" ]]; then
                log_success "ALB deprovisioned"
                break
            fi
            sleep 10
            waited=$((waited + 10))
        done
    else
        log_info "No ALB hostname on ingress/tmi-server — nothing to wait for"
    fi

    log_info "Removing Route 53 CNAME for ${DOMAIN}..."
    local existing_value
    existing_value=$(aws route53 list-resource-record-sets --hosted-zone-id "${ZONE_ID}" \
        --query "ResourceRecordSets[?Name=='${DOMAIN}.' && Type=='CNAME'].ResourceRecords[0].Value | [0]" \
        --output text 2>/dev/null || true)
    if [[ -n "${existing_value}" ]] && [[ "${existing_value}" != "None" ]]; then
        if aws route53 change-resource-record-sets --hosted-zone-id "${ZONE_ID}" \
            --change-batch "{\"Changes\":[{\"Action\":\"DELETE\",\"ResourceRecordSet\":{
              \"Name\":\"${DOMAIN}\",\"Type\":\"CNAME\",\"TTL\":300,
              \"ResourceRecords\":[{\"Value\":\"${existing_value}\"}]}}]}" &>/dev/null; then
            log_success "Route 53 CNAME removed"
        else
            log_warning "Failed to remove Route 53 CNAME for ${DOMAIN} (continuing destroy)"
        fi
    else
        log_info "No CNAME found for ${DOMAIN} — nothing to remove"
    fi
}

generate_tfvars() {
    log_info "Generating terraform.tfvars (gitignored, will not be committed)..."

    cat > "${TF_DIR}/terraform.tfvars" <<TFVARS
# Auto-generated by deploy-aws.sh — this file is gitignored
# Generated: $(date -u +"%Y-%m-%dT%H:%M:%SZ")

aws_region  = "${REGION}"
name_prefix = "${NAME_PREFIX}"

# EKS public API endpoint allowlist (T366). Kept in sync out of band by
# sync_eks_public_access() on every deploy; this only matters for the
# cluster's initial creation.
eks_public_access_cidrs = ["${API_CIDR}"]

# Certificate (ACM) + DNS
domain_name    = "${DOMAIN}"
hosted_zone_id = "${ZONE_ID}"
TFVARS

    log_success "Generated terraform.tfvars"
}

capture_terraform_outputs() {
    log_info "Capturing Terraform outputs..."
    ECR_URLS_JSON=$(terraform -chdir="${TF_DIR}" output -json ecr_repository_urls)
    CERT_ARN=$(terraform -chdir="${TF_DIR}" output -raw certificate_arn)
    CLUSTER_NAME=$(terraform -chdir="${TF_DIR}" output -raw cluster_name)
    RDS_ENDPOINT=$(terraform -chdir="${TF_DIR}" output -raw rds_endpoint)
    ECR_REGISTRY=$(echo "${ECR_URLS_JSON}" | jq -r '.server' | sed 's|/[^/]*$||')
    log_success "cluster_name=${CLUSTER_NAME}"
}

# ============================================================================
# Image tag (#553)
#
# Deploys are pinned to an immutable per-deploy tag rather than :latest. The
# tag MUST match what scripts/container_build_helpers.py's get_image_tags()
# pushes, which is `git rev-parse --short HEAD` — the same command, so the two
# cannot drift as long as neither is changed independently.
#
# Why this matters beyond hygiene: with :latest every deploy produced an
# identical Deployment spec, so `kubectl apply` was a no-op and a rollout only
# happened because the script explicitly restarted server and controller. Redis
# was never in that list, so a redis image rebuild simply never reached the
# cluster. An immutable tag changes the spec, so Kubernetes rolls each workload
# whose image actually moved, and nothing needs restarting by hand.
# ============================================================================

resolve_image_tag() {
    IMAGE_TAG=$(git -C "${PROJECT_ROOT}" rev-parse --short HEAD 2>/dev/null || echo "")
    if [[ -z "${IMAGE_TAG}" ]]; then
        log_error "Could not determine the git commit to tag images with."
        echo "  scripts/container_build_helpers.py tags pushed images with"
        echo "  \`git rev-parse --short HEAD\`; deploying requires the same value."
        echo "  Run from inside the TMI git working tree."
        exit 1
    fi

    # A dirty tree means the images about to be built (or, with --skip-build,
    # the images already in ECR under this SHA) do not correspond to the commit
    # the tag names. Warn rather than fail: iterating on an uncommitted change
    # is a legitimate thing to do in this environment.
    if [[ -n "$(git -C "${PROJECT_ROOT}" status --porcelain 2>/dev/null)" ]]; then
        log_warning "Working tree is dirty — images will be tagged ${IMAGE_TAG}, which names"
        log_warning "the last commit and NOT the code being deployed. Commit first if the tag"
        log_warning "needs to be meaningful for rollback."
    fi

    log_success "Image tag: ${IMAGE_TAG}"
}

# With --skip-build nothing verifies that this tag exists in ECR, and a missing
# tag surfaces late and unhelpfully as ImagePullBackOff on every workload. Check
# up front instead. Only the server repo is probed: all five images are built
# and pushed together by the same invocation, so either the whole set is present
# for a given SHA or none of it is.
verify_image_tag_present() {
    log_info "Verifying image tag ${IMAGE_TAG} exists in ECR (--skip-build)..."
    if aws ecr describe-images --region "${REGION}" \
        --repository-name "${NAME_PREFIX}-server" \
        --image-ids "imageTag=${IMAGE_TAG}" &>/dev/null; then
        log_success "Found ${NAME_PREFIX}-server:${IMAGE_TAG} in ECR"
    else
        log_error "No image tagged ${IMAGE_TAG} in ECR repository ${NAME_PREFIX}-server."
        echo "  --skip-build deploys the images already pushed for the current commit,"
        echo "  but nothing has been pushed for this one. Either drop --skip-build to"
        echo "  build and push it, or check out the commit you intend to deploy."
        exit 1
    fi

    # verify_image_tag_present() only confirms presence; it never scanned the
    # image it just found. Reuse the same scanner (--scan-only), which scans
    # by the immutable ${IMAGE_TAG} instead of :latest (see scan_component()
    # in build-app-containers.py), so a --skip-build deploy still runs the
    # gate on the exact images it is about to roll out.
    log_info "Scanning existing ECR images for tag ${IMAGE_TAG}..."
    (cd "${PROJECT_ROOT}" && uv run "${SCRIPT_DIR}/build-app-containers.py" \
        --target aws --component all --scan-only)
}

# ============================================================================
# PHASE 3: Container Images (ECR login + build/push, after infra exists)
# ============================================================================

build_and_push_images() {
    log_step "Phase 3: Container Images"

    if [[ "${SKIP_BUILD}" == "true" ]]; then
        log_info "Skipping build/push (--skip-build); assuming images already exist in ECR"
        return 0
    fi

    # Terraform (Phase 2) already created the 5 ECR repos this script pushes
    # to — Terraform is their sole owner, so nothing here creates or manages
    # ECR repositories. build-app-containers.py authenticates to ECR itself
    # (aws ecr get-login-password | docker login, see
    # scripts/container_build_helpers.py's _aws_ecr_login()) before pushing,
    # so no separate `docker login` call is needed here.
    log_info "Building and pushing all 5 images (server, redis, extractor, chunkembed, controller)..."
    # No `--build-tags dev`: this is an internet-facing, production-build-mode
    # deployment. The "tmi" OAuth provider remains enabled, but the control that
    # closes the anonymous-login hole is the RUNTIME build mode
    # (TMI_BUILD_MODE=production, set in the terraform ConfigMap), not the build
    # tag: auth/test_provider.go's ExchangeCode refuses the Authorization Code /
    # login_hint flow unless isDevOrTestBuild() (TMI_BUILD_MODE in {dev,test}),
    # leaving the tmi provider usable only for the Client Credentials Grant
    # (which requires real client_id/secret). Interactive human auth comes from
    # the real OAuth providers (e.g. Google) in the replicated database config.
    # Do NOT add `--build-tags dev` here — it changes the default provider and
    # log paths but, more importantly, a production runtime build mode is what
    # keeps this endpoint from minting anonymous JWTs.
    (cd "${PROJECT_ROOT}" && uv run "${SCRIPT_DIR}/build-app-containers.py" \
        --target aws --component all --push --scan)
    log_success "All images built, pushed, and scanned"
}

configure_kubeconfig() {
    log_info "Configuring kubectl for EKS cluster ${CLUSTER_NAME}..."
    isolate_kubeconfig
    # --kubeconfig is explicit rather than relying on the exported KUBECONFIG,
    # so this can never fall back to writing the operator's real kubeconfig.
    aws eks update-kubeconfig --name "${CLUSTER_NAME}" --region "${REGION}" \
        --kubeconfig "${KUBECONFIG}"
    log_success "kubectl configured"
    assert_cluster_identity
}

# ============================================================================
# PHASE 4: Kubernetes Platform Base
# ============================================================================

apply_platform_base() {
    log_step "Phase 4: Platform Base (cert-manager, Reloader, PKI, NATS, KEDA, TMIComponent CRD)"

    # Re-asserted here rather than trusting the check in configure_kubeconfig:
    # this is the first mutating apply, and the two are separated by the image
    # build/push phase, which takes long enough for the environment to change.
    assert_cluster_identity

    # Mirrors apply_platform_base() in scripts/lib/deploy.py; keep in sync.
    # Keep only Helm-managed cert-manager/Reloader installs; everything else gets the
    # vendored manifests re-applied (idempotent via SSA). Leftover-CRD recovery: after a
    # Helm uninstall the CRDs stay with no webhook, so the fresh apply can hit an SSA
    # conflict on the Helm-created CRDs; fix with
    # `kubectl delete crd -l app.kubernetes.io/instance=cert-manager`.
    local webhook="" sel
    if kubectl get crd certificates.cert-manager.io -o name >/dev/null 2>&1; then
        for sel in "app.kubernetes.io/name=webhook,app.kubernetes.io/instance=cert-manager,app.kubernetes.io/managed-by=Helm" \
                   "app.kubernetes.io/component=webhook,app.kubernetes.io/instance=cert-manager,app.kubernetes.io/managed-by=Helm"; do
            webhook=$(kubectl get deploy -A -l "${sel}" \
                -o jsonpath='{range .items[*]}{.metadata.namespace} {.metadata.name}{"\n"}{end}' | head -n1) || true
            [[ -n "${webhook}" ]] && break
        done
    fi
    local cm_ns cm_webhook
    if [[ -n "${webhook}" ]]; then
        read -r cm_ns cm_webhook <<<"${webhook}"
        if [[ "${cm_ns}" != "cert-manager" ]]; then
            log_error "Existing cert-manager runs in namespace '${cm_ns}', but pki.yml assumes 'cert-manager'; refusing to guess."
            exit 1
        fi
        log_info "Existing cert-manager found (webhook ${cm_ns}/${cm_webhook}); skipping the vendored cert-manager.yml"
    else
        kubectl apply --server-side -f "${PLATFORM_DIR}/cert-manager.yml"
        local dep
        for dep in cert-manager cert-manager-cainjector cert-manager-webhook; do
            kubectl -n cert-manager rollout status "deploy/${dep}" --timeout=180s
        done
        cm_ns=cert-manager
        cm_webhook=cert-manager-webhook
    fi
    kubectl -n "${cm_ns}" wait --for=condition=Available "deploy/${cm_webhook}" --timeout=180s
    if [[ -n "$(kubectl get deploy -A -l app.kubernetes.io/name=reloader,app.kubernetes.io/managed-by=Helm -o name 2>/dev/null || true)" ]]; then
        log_info "Existing Reloader found; skipping the vendored reloader.yml"
    else
        kubectl apply -f "${PLATFORM_DIR}/reloader.yml"
    fi
    # The webhook's serving cert can lag its rollout by a few seconds.
    local attempt
    for attempt in 1 2 3 4 5; do
        if kubectl apply -f "${PLATFORM_DIR}/pki.yml"; then break; fi
        if [[ "${attempt}" == "5" ]]; then log_error "pki.yml apply failed after 5 attempts"; exit 1; fi
        log_warning "pki.yml apply failed (attempt ${attempt}/5); retrying in 3s"
        sleep 3
    done
    kubectl -n cert-manager wait --for=condition=Ready certificate/tmi-internal-ca --timeout=120s
    kubectl -n "${NAMESPACE}" wait --for=condition=Ready certificate --all --timeout=180s
    kubectl apply -f "${PLATFORM_DIR}/nats.yml"
    kubectl apply --server-side -f "${PLATFORM_DIR}/keda.yml"
    kubectl apply -f "${PROJECT_ROOT}/config/crd/bases/tmi.dev_tmicomponents.yaml"

    log_success "Platform base applied"
}

# ============================================================================
# PHASE 4.5: Chunk-Embed API Key Secret
# ============================================================================

# Mirrors create_embedding_secret() in scripts/lib/deploy.py (create-or-
# update via `kubectl create --dry-run=client -o yaml | kubectl apply -f -`,
# key never echoed) but does NOT fall back to a placeholder value the way the
# local-dev helper does: on AWS a placeholder key would deploy successfully
# and fail invisibly later (bad embedding-API auth) rather than obviously, so
# instead we skip creating the Secret and warn loudly. The chunk-embed
# TMIComponent (deployments/k8s/platform/components/tmi-chunk-embed.yml)
# references Secret/tmi-embedding's `api-key` key via secretKeyRef; if the
# Secret doesn't exist, the pod KEDA scales up from zero fails immediately
# with CreateContainerConfigError.
create_embedding_secret() {
    log_step "Phase 4.5: Chunk-Embed API Key Secret"

    if [[ -z "${TMI_EMBEDDING_API_KEY:-}" ]] && \
        kubectl get secret tmi-embedding -n "${NAMESPACE}" >/dev/null 2>&1; then
        log_info "TMI_EMBEDDING_API_KEY not set; keeping the existing Secret/tmi-embedding"
        return 0
    fi

    if [[ -z "${TMI_EMBEDDING_API_KEY:-}" ]]; then
        log_warning "TMI_EMBEDDING_API_KEY is not set — Secret/tmi-embedding will NOT be created."
        log_warning "chunk-embed (deployments/k8s/platform/components/tmi-chunk-embed.yml) reads"
        log_warning "its embedding-provider API key from this Secret's 'api-key' key via secretKeyRef."
        log_warning "When KEDA scales chunk-embed up from zero without it, the pod will fail with"
        log_warning "CreateContainerConfigError. Set TMI_EMBEDDING_API_KEY and re-run to fix."
        return 0
    fi

    log_info "Creating/updating Secret/tmi-embedding (key never logged)..."
    # The key goes through a umask-077 file and --from-file (printf is a bash
    # builtin), so it never reaches kubectl's argv; same pattern as
    # scripts/rotate-openai-keys.sh.
    local keydir rendered
    keydir=$(umask 077 && mktemp -d "${TMPDIR:-/tmp}/tmi-embed.XXXXXX")
    (umask 077 && printf '%s' "${TMI_EMBEDDING_API_KEY}" > "${keydir}/api-key")
    if ! rendered=$(kubectl create secret generic tmi-embedding -n "${NAMESPACE}" \
        --from-file="api-key=${keydir}/api-key" \
        --dry-run=client -o yaml); then
        rm -rf "${keydir}"
        log_error "Failed to render Secret/tmi-embedding"
        return 1
    fi
    rm -rf "${keydir}"
    echo "${rendered}" | kubectl apply -f - >/dev/null
    log_success "Secret/tmi-embedding created/updated"
}

# ============================================================================
# PHASE 5: Application Overlay
# ============================================================================

apply_overlay() {
    log_step "Phase 5: AWS Kustomize Overlay"

    # This is the apply that would do real damage on the wrong cluster: it owns
    # every workload (server, redis, controller, extractor, chunkembed, ingress).
    assert_cluster_identity

    # Rewrite account-specific placeholders into the rendered kustomize
    # stream (never onto tracked files on disk, and never as generated files
    # written into the overlay directory) and apply.
    #
    # Three placeholder tokens exist in the overlay (see
    # deployments/k8s/dev/aws/README.md): CERT_ARN_PLACEHOLDER (ingress.yml's
    # ACM certificate-arn annotation), ECR_REGISTRY_PLACEHOLDER, and
    # IMAGE_TAG_PLACEHOLDER. The latter two appear in the top-level `images:`
    # transformer in kustomization.yaml (tmi-server, tmi-component-controller,
    # tmi-redis) and in the two TMIComponent JSON6902 patches for
    # tmi-extractor/tmi-chunk-embed. All five workload images are covered by
    # that transformer/patches — this script does not need, and must not add,
    # any further image-rewrite substitutions.
    #
    # Images are pinned to the immutable per-deploy tag resolved by
    # resolve_image_tag() (#553). Because that tag differs between deploys, the
    # rendered Deployment spec differs too, so `kubectl apply` triggers a
    # rollout for exactly the workloads whose image changed. The previous
    # :latest scheme could not do this: the spec was byte-identical every time,
    # so the apply was a no-op and rollouts had to be forced by hand for a
    # hardcoded list of two Deployments — which is why a rebuilt redis image
    # never actually reached the cluster.
    #
    # imagePullPolicy is intentionally left unset. Kubernetes defaults it to
    # IfNotPresent for any tag other than ":latest", which is exactly right for
    # an immutable tag: the digest behind it never changes, so re-pulling on
    # every reschedule would be wasted work.
    log_info "Rendering and applying overlay (ECR registry: ${ECR_REGISTRY}, tag: ${IMAGE_TAG})..."
    sed -e "s|CERT_ARN_PLACEHOLDER|${CERT_ARN}|" \
        -e "s|ECR_REGISTRY_PLACEHOLDER|${ECR_REGISTRY}|" \
        -e "s|IMAGE_TAG_PLACEHOLDER|${IMAGE_TAG}|" \
        <(kubectl kustomize --load-restrictor LoadRestrictionsNone "${OVERLAY_DIR}") \
      | kubectl apply -f -

    log_success "Overlay applied"
}

# ============================================================================
# PHASE 6: Server CNAME
# ============================================================================

upsert_cname() {
    log_step "Phase 6: Server DNS (CNAME)"

    log_info "Waiting for ALB hostname..."
    local alb_host=""
    for _ in $(seq 1 60); do
        alb_host=$(kubectl get ingress tmi-server -n "${NAMESPACE}" \
            -o jsonpath='{.status.loadBalancer.ingress[0].hostname}' 2>/dev/null || true)
        [[ -n "${alb_host}" ]] && break
        sleep 10
    done
    if [[ -z "${alb_host}" ]]; then
        log_error "Ingress never got an ALB hostname"
        exit 1
    fi
    log_success "ALB hostname: ${alb_host}"

    log_info "Upserting Route 53 CNAME ${DOMAIN} -> ${alb_host}..."
    aws route53 change-resource-record-sets --hosted-zone-id "${ZONE_ID}" \
        --change-batch "{\"Changes\":[{\"Action\":\"UPSERT\",\"ResourceRecordSet\":{
          \"Name\":\"${DOMAIN}\",\"Type\":\"CNAME\",\"TTL\":300,
          \"ResourceRecords\":[{\"Value\":\"${alb_host}\"}]}}]}" >/dev/null
    log_success "DNS record upserted"
}

# ============================================================================
# URL encoding helper (used by import_config())
# ============================================================================

# Percent-encode a string for safe use in a URL userinfo (username/password)
# position, mirroring terraform's urlencode() usage in
# terraform/modules/kubernetes/aws/k8s_resources.tf:99 (TMI_DATABASE_URL).
# random_password's override_special charset includes `% # ? & =`: a stray
# `%` makes Go's net/url.Parse hard-fail, and `#`/`?` truncate the URL at the
# fragment/query boundary before the real host:port/dbname is even reached.
# RFC 3986 unreserved characters (ALPHA / DIGIT / "-" / "." / "_" / "~") pass
# through unencoded; everything else becomes %XX. This is a superset of what
# userinfo strictly requires — safe, just occasionally over-encodes — and is
# pure bash (no external dependency, no shellout per character).
urlencode() {
    local string="$1" length i c
    length="${#string}"
    for (( i = 0; i < length; i++ )); do
        c="${string:i:1}"
        case "${c}" in
            [a-zA-Z0-9.~_-]) printf '%s' "${c}" ;;
            *) printf '%%%02X' "'${c}" ;;
        esac
    done
}

# ============================================================================
# PHASE 7: Optional dbtool config import (via in-cluster TCP proxy)
# ============================================================================

# RDS lives in private subnets and is unreachable directly from the deployer.
# We stand up a short-lived in-cluster socat TCP proxy (rds-proxy pod) and
# `kubectl port-forward` to it, then point dbtool's --config at a temporary,
# umask-077 YAML file whose database.url targets localhost:15432 with
# credentials fetched fresh from AWS Secrets Manager. Nothing here is ever
# echoed or logged, and `set -x` is never enabled anywhere in this script.
#
# Deviation from "make targets only": scripts/run-dbtool.py is hardcoded to
# tmi-dbtool's -t/--import-test-data (CATS seed) mode — it always builds and
# runs with -t plus --user/--provider/--server/--input-file, and cannot
# target an arbitrary host:port or drive --import-config. So this step
# builds the dbtool binary via the same command the `make build-dbtool`
# target uses (`uv run scripts/build-server.py --component dbtool`) and then
# invokes the built ./bin/tmi-dbtool binary directly with --import-config,
# since no existing wrapper or make target exposes that operation.
import_config() {
    if [[ -z "${CONFIG_EXPORT_FILE}" ]]; then
        return 0
    fi

    log_step "Phase 7: Config Import"

    if [[ ! -f "${CONFIG_EXPORT_FILE}" ]]; then
        log_error "--config-export file not found: ${CONFIG_EXPORT_FILE}"
        exit 1
    fi

    log_info "Starting in-cluster RDS proxy..."
    kubectl run rds-proxy --restart=Never -n "${NAMESPACE}" \
        --image=alpine/socat -- tcp-listen:5432,fork,reuseaddr "tcp:${RDS_ENDPOINT}:5432"
    RDS_PROXY_STARTED=true
    kubectl wait --for=condition=Ready pod/rds-proxy -n "${NAMESPACE}" --timeout=120s

    kubectl port-forward -n "${NAMESPACE}" pod/rds-proxy 15432:5432 &
    PF_PID=$!
    sleep 2 # give the port-forward a moment to establish before connecting

    log_info "Fetching database credentials from Secrets Manager (not logged)..."
    local secret_json db_user db_password
    secret_json=$(aws secretsmanager get-secret-value \
        --secret-id "${NAME_PREFIX}-db-credentials" --region "${REGION}" \
        --query SecretString --output text)
    db_user=$(echo "${secret_json}" | jq -r '.username')
    db_password=$(echo "${secret_json}" | jq -r '.password')
    unset secret_json

    local db_password_encoded
    db_password_encoded=$(urlencode "${db_password}")
    unset db_password

    local tmp_dir
    tmp_dir=$(mktemp -d)
    TMPDIR_TO_CLEAN="${tmp_dir}"
    umask 077

    # Settings keyring from tmi-secrets (#965): one file per secret key, the
    # names internal/secrets/provider.go SecretKeys uses. The previous pair is
    # only present mid-rotation; an absent key leaves no file, which the
    # provider treats as not found. Values go straight from kubectl to disk.
    mkdir -p "${tmp_dir}/keyring"
    kubectl -n "${NAMESPACE}" get secret tmi-secrets -o json \
        | jq -r --arg d "${tmp_dir}/keyring" '
            .data // {} | to_entries[]
            | select(.key | test("^TMI_SECRET_SETTINGS_ENCRYPTION_(KEY|CONTEXT_ID|PREVIOUS_KEY|PREVIOUS_CONTEXT_ID)$"))
            | "\(.key)\t\(.value)"' \
        | while IFS=$'\t' read -r name b64; do
            lower="$(printf '%s' "${name#TMI_SECRET_}" | tr '[:upper:]' '[:lower:]')"
            printf '%s' "${b64}" | base64 -d > "${tmp_dir}/keyring/${lower}"
        done || {
        log_error "cannot read tmi-secrets from the cluster"
        exit 1
    }
    [[ -s "${tmp_dir}/keyring/settings_encryption_key" ]] || {
        log_error "tmi-secrets has no TMI_SECRET_SETTINGS_ENCRYPTION_KEY; cannot encrypt the imported config"
        exit 1
    }

    ( cat > "${tmp_dir}/dbtool-connect.yaml" <<EOF
server:
  port: "8080"
  interface: "0.0.0.0"
database:
  url: "postgres://${db_user}:${db_password_encoded}@localhost:15432/tmi?sslmode=require"
  redis:
    host: "localhost"
    port: "6379"
auth:
  build_mode: "test"
  jwt:
    secret: "deploy-aws-transient-connect-only"
# Settings-at-rest encryption for the imported config (#547, #965).
#
# cmd/dbtool/config.go builds its OWN secrets provider from this file. Left
# unset it defaults to the EnvProvider, finds no key, and writes every
# Secret-classified setting to RDS as PLAINTEXT. The "file" provider reads the
# keyring this function materialised from Secret/tmi-secrets (one file per
# secret key) into ${tmp_dir}/keyring, so the values never reach a shell
# variable, argv or the environment.
secrets:
  provider: "file"
  file_dir: "${tmp_dir}/keyring"
EOF
    )
    unset db_password_encoded

    log_info "Building dbtool..."
    (cd "${PROJECT_ROOT}" && uv run "${SCRIPT_DIR}/build-server.py" --component dbtool)

    log_info "Importing config from ${CONFIG_EXPORT_FILE}..."
    # Without --overwrite, dbtool keeps existing explicit rows and replaces only
    # seeded defaults (#1205); --overwrite-config opts into replacing them too.
    local -a overwrite_args=()
    if [[ "${OVERWRITE_CONFIG}" == "true" ]]; then
        log_warning "--overwrite-config: explicitly set keys will be replaced by the file's values"
        overwrite_args=(--overwrite)
    fi
    "${PROJECT_ROOT}/bin/tmi-dbtool" --import-config -f "${CONFIG_EXPORT_FILE}" \
        --config "${tmp_dir}/dbtool-connect.yaml" "${overwrite_args[@]+"${overwrite_args[@]}"}"

    log_success "Config import complete (secret-classified settings encrypted at rest)"

    rm -rf "${tmp_dir}"
    TMPDIR_TO_CLEAN=""
    kill "${PF_PID}" 2>/dev/null || true
    PF_PID=""
    kubectl delete pod rds-proxy -n "${NAMESPACE}" --ignore-not-found >/dev/null 2>&1 || true
    RDS_PROXY_STARTED=false
}

# ============================================================================
# PHASE 8: Verification
# ============================================================================

verify_deployment() {
    log_step "Phase 8: Verification"

    local code="000"
    for _ in $(seq 1 30); do
        code=$(curl -s -o /dev/null -w '%{http_code}' "https://${DOMAIN}/" || true)
        [[ "${code}" == "200" ]] && break
        sleep 10
    done
    if [[ "${code}" != "200" ]]; then
        log_error "https://${DOMAIN}/ returned ${code}"
        exit 1
    fi
    log_success "https://${DOMAIN}/ is responding (HTTP 200)"

    curl -s "https://${DOMAIN}/" | jq . || true
    kubectl get pods -n "${NAMESPACE}"

    echo ""
    log_step "Deployment Summary"
    echo "  Region:          ${REGION}"
    echo "  Name prefix:     ${NAME_PREFIX}"
    echo "  AWS profile:     ${PROFILE}"
    echo "  EKS cluster:     ${CLUSTER_NAME}"
    echo "  Domain:          https://${DOMAIN}"
    echo ""
    echo "  Useful commands:"
    echo "    kubectl get pods -n ${NAMESPACE}                 # Check pod status"
    echo "    kubectl logs -n ${NAMESPACE} -l app=tmi-server   # View API logs"
    echo "    ./scripts/deploy-aws.sh --destroy                # Tear down"
    echo ""
    log_info "Auth posture: production build mode. The tmi provider is enabled but"
    log_info "restricted to the Client Credentials Grant — the login_hint/authorization-code"
    log_info "flow is disabled at runtime, so no anonymous JWTs. Interactive human sign-in"
    log_info "uses the real OAuth providers (e.g. Google) from the replicated config."
    log_info "First-user auto-promotion is OFF; admin comes solely from the 'administrators'"
    log_info "setting (expected: the configured Google admin identity). Every authenticated"
    log_info "user is a security reviewer (everyone_is_a_reviewer=true)."
    echo ""
    check_plaintext_secrets
}

# The server checks at startup whether any Secret-classified setting is still
# stored as plaintext (#547) and logs exactly one line whose message starts
# with "settings-at-rest check: ": all clear, the affected key names (never
# values) plus the remediation, or "could not verify". Report that line from
# the newest server pod, so an already-encrypted deployment is not told it
# might be insecure. Only the text after the prefix is printed, never the
# whole log line. On a re-run of the same commit the pod is not replaced, so
# the result is as of that pod's start.
check_plaintext_secrets() {
    local prefix='settings-at-rest check: '
    local pod logs result
    kubectl rollout status deployment/tmi-server -n "${NAMESPACE}" --timeout=300s >/dev/null 2>&1 || true
    pod=$(kubectl get pods -n "${NAMESPACE}" -l app=tmi-server \
        --sort-by=.metadata.creationTimestamp -o name 2>/dev/null | tail -n 1)
    if [[ -z "${pod}" ]] || ! logs=$(kubectl logs "${pod}" -n "${NAMESPACE}" 2>/dev/null); then
        log_warning "Could not read the tmi-server log to confirm settings are encrypted at rest."
        return 0
    fi
    result=$(grep -o "\"msg\":\"${prefix}[^\"]*" <<<"${logs}" | tail -n 1 || true)
    result=${result#*"${prefix}"}
    case "${result}" in
        "no Secret-classified settings are stored as plaintext")
            log_success "Settings at rest: no Secret-classified settings are stored as plaintext" ;;
        "SECURITY WARNING:"*)
            log_warning "Settings at rest: ${result}"
            log_warning "The call needs an interactive (PKCE) admin token; service-account tokens are refused on /admin/*." ;;
        *)
            log_warning "Could not confirm that settings are encrypted at rest (${result:-no check result in ${pod} log})." ;;
    esac
}

# ============================================================================
# Main
# ============================================================================

main() {
    echo -e "${BOLD}TMI AWS Deployment${NC}"
    echo ""

    parse_args "$@"

    preflight_checks
    resolve_api_cidr
    sync_eks_public_access
    terraform_deploy

    if [[ "${DESTROY}" == "true" ]] || [[ "${DRY_RUN}" == "true" ]]; then
        # terraform_deploy() already logged plan/destroy-plan output above.
        # Nothing is built/pushed and the cluster is never touched.
        return 0
    fi

    capture_terraform_outputs
    resolve_image_tag
    if [[ "${SKIP_BUILD}" == "true" ]]; then
        verify_image_tag_present
    fi
    build_and_push_images
    configure_kubeconfig
    apply_platform_base
    create_embedding_secret
    apply_overlay
    upsert_cname
    import_config
    verify_deployment

    log_success "Deployment complete!"
}

# Run main only when executed, so tests can source this file for its functions.
if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then
    main "$@"
fi
