# TMI AWS Public Environment Template
# Low-cost "kick the tires" deployment on AWS
#
# This template creates:
# - VPC with public and private subnets
# - EKS cluster with two t3.medium managed nodes
# - RDS PostgreSQL (db.t3.micro, deletion protection enabled)
# - ECR repository for container images
# - Secrets Manager for credentials
# - CloudWatch logging with Fluent Bit
# - ALB (internet-facing) with 3600s idle timeout for WebSocket
#
# Estimated monthly cost: ~$140-150

terraform {
  required_version = ">= 1.5"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 5.0.0"
    }
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = ">= 2.25.0"
    }
    helm = {
      source = "hashicorp/helm"
      # Pinned below 3.0: the helm provider v3 line replaced the
      # `kubernetes { ... }` nested block used by provider "helm" below with
      # a different schema, breaking `terraform validate`/`init` on an
      # unbounded ">= 2.12.0" constraint. Pre-existing gap, unrelated to
      # this change; fixed here because it blocked this task's validation gate.
      version = ">= 2.12.0, < 3.0.0"
    }
    random = {
      source  = "hashicorp/random"
      version = ">= 3.0.0"
    }
    tls = {
      source  = "hashicorp/tls"
      version = ">= 4.0.0"
    }
  }

  # T6/T11 (#344): remote, encrypted state is the default. Bucket / region /
  # S3 lockfile are provided via `terraform init -backend-config=<file>` so
  # the state location is per-deployer/environment but the encryption flag
  # and key path are pinned here. Local state is no longer a silent fallback.
  #
  # Example backend.hcl (NOT committed):
  #   bucket         = "tmi-deployer-tfstate"
  #   region         = "us-east-1"
  #   use_lockfile   = true
  #
  # Then: terraform init -backend-config=backend.hcl
  backend "s3" {
    key     = "tmi/aws-public/terraform.tfstate"
    encrypt = true
  }
}

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = local.common_tags
  }
}

provider "kubernetes" {
  host                   = module.kubernetes.cluster_endpoint
  cluster_ca_certificate = base64decode(module.kubernetes.cluster_ca_certificate)
  exec {
    api_version = "client.authentication.k8s.io/v1beta1"
    command     = "aws"
    args        = ["eks", "get-token", "--cluster-name", module.kubernetes.cluster_name]
  }
}

provider "helm" {
  kubernetes {
    host                   = module.kubernetes.cluster_endpoint
    cluster_ca_certificate = base64decode(module.kubernetes.cluster_ca_certificate)
    exec {
      api_version = "client.authentication.k8s.io/v1beta1"
      command     = "aws"
      args        = ["eks", "get-token", "--cluster-name", module.kubernetes.cluster_name]
    }
  }
}

locals {
  common_tags = merge(var.tags, {
    Project     = "tmi"
    Environment = "public"
    ManagedBy   = "terraform"
  })

  # Components built/pushed by scripts/build-app-containers.py (aws target)
  # and scripts/container_build_helpers.py's `get_target_config("aws", ...)`.
  # Repo names must match what those scripts push:
  #   - server/redis/extractor default to "{name_prefix}-{component}" via
  #     container_build_helpers.py's image_name_prefix pattern.
  #   - controller is special-cased to "tmi-component-controller" (matching
  #     the manifests) rather than the default "{name_prefix}-controller" —
  #     see Task 3 brief.
  #   - chunkembed is special-cased to "tmi-chunk-embed" (hyphenated) to
  #     match the image name used throughout deployments/k8s (e.g.
  #     deployments/k8s/platform/components/tmi-chunk-embed.yml), NOT the
  #     unhyphenated "tmi-chunkembed" that container_build_helpers.py's
  #     default `{prefix}{component}` naming would otherwise produce for the
  #     "chunkembed" component key. container_build_helpers.py's aws target
  #     must add an explicit image_name_map entry so the pushed image name
  #     agrees with this repo name (tracked as a coordination item with
  #     Task 3 — see the Task 4 report).
  ecr_components = ["server", "redis", "extractor", "chunkembed", "controller"]

  ecr_repo_names = {
    server     = "${var.name_prefix}-server"
    redis      = "${var.name_prefix}-redis"
    extractor  = "${var.name_prefix}-extractor"
    chunkembed = "tmi-chunk-embed"
    controller = "tmi-component-controller"
  }
}

# ============================================================================
# ECR Repositories (container registry — one per app/worker component)
# ============================================================================

resource "aws_ecr_repository" "tmi" {
  for_each             = toset(local.ecr_components)
  name                 = local.ecr_repo_names[each.key]
  image_tag_mutability = "MUTABLE"

  # kick-the-tires environment: repos routinely still hold pushed images at
  # teardown time (every `scripts/deploy-aws.sh` deploy re-pushes :latest),
  # and ECR repositories with images in them block a plain `terraform
  # destroy`. force_delete lets destroy remove the repo (and its images)
  # in one step instead of failing partway through. Do not carry this into
  # an environment where image loss on destroy should require a separate,
  # explicit step.
  force_delete = true

  image_scanning_configuration {
    scan_on_push = true
  }

  tags = local.common_tags
}

# ============================================================================
# Network
# ============================================================================

# The NAT egress EIP (34.232.165.1), the log bucket and the settings-key
# escrow secret are owned by the long-lived aws-persistent stack, which must
# be applied first. The EIP is
# NEVER released: an external system monitors traffic from it (human-made
# architectural decision, Eric, 2026-09-26). Destroying this environment
# leaves all three untouched.
data "aws_caller_identity" "current" {}

data "aws_eip" "nat_egress" {
  tags = {
    Name = "tmi-nat-eip"
  }
}

# Owned by aws-persistent (#1009); apply that stack first.
data "aws_secretsmanager_secret" "settings_key_escrow" {
  name = "tmi-settings-key-escrow"
}

locals {
  log_bucket_arn = "arn:aws:s3:::tmi-logs-${data.aws_caller_identity.current.account_id}"
}

module "network" {
  source = "../../modules/network/aws"

  name_prefix           = var.name_prefix
  vpc_cidr              = var.vpc_cidr
  enable_public_subnets = true
  alb_ingress_cidr      = "0.0.0.0/0"
  nat_eip_allocation_id = data.aws_eip.nat_egress.id
  flow_log_s3_arn       = "${local.log_bucket_arn}/vpc-flow/"

  tags = local.common_tags
}

# ============================================================================
# Secrets
# ============================================================================

module "secrets" {
  source = "../../modules/secrets/aws"

  name_prefix = var.name_prefix
  db_username = var.db_username

  tags = local.common_tags
}

# ============================================================================
# Database
# ============================================================================

module "database" {
  source = "../../modules/database/aws"

  name_prefix    = var.name_prefix
  instance_class = "db.t3.micro"
  # Storage autoscaling ceiling (T362): live allocated storage is 20 GB with
  # no ceiling (module default 0 = disabled), so growth past it fails
  # writes instead of growing. 100 GB gives headroom without a Multi-AZ-style
  # cost jump; the FreeStorageSpace alarm in aws-persistent is the earlier
  # warning before autoscaling would even kick in.
  max_allocated_storage  = 100
  db_name                = var.db_name
  db_username            = var.db_username
  db_password            = module.secrets.db_password
  db_subnet_group_name   = module.network.db_subnet_group_name
  vpc_security_group_ids = [module.network.rds_security_group_id]
  # T376: protect against an accidental destroy/replace, and always take a
  # final snapshot (backups are already 7-day; this just stops the LAST
  # copy from being discarded too). `terraform destroy` now needs
  # deletion_protection disabled first — a deliberate two-step teardown.
  deletion_protection = true
  skip_final_snapshot = false

  # Connection logging exported to CloudWatch (30 d). The parameter group
  # needs a reboot to take effect. RDS modifications wait for the maintenance
  # window (apply_immediately stays false; Eric, 2026-09-26: true was used
  # for the one apply that introduced this logging only).
  enable_log_export = true

  tags = local.common_tags
}

# ============================================================================
# Certificates (ACM, DNS-validated via Route 53)
# ============================================================================

module "certificates" {
  source = "../../modules/certificates/aws"

  name_prefix               = var.name_prefix
  domain_name               = var.domain_name
  hosted_zone_id            = var.hosted_zone_id
  subject_alternative_names = []
  tags                      = local.common_tags
}

# ============================================================================
# Kubernetes (EKS) — infra + bootstrap only (namespace, ConfigMap, Secret,
# ServiceAccount, ALB controller). Workloads are applied separately by the
# deployments/k8s/dev/aws kustomize overlay (deploy script).
# ============================================================================

module "kubernetes" {
  source = "../../modules/kubernetes/aws"

  name_prefix = var.name_prefix

  # #1009: rotator-only escrow target; deliberately not in module.secrets.
  settings_key_escrow_secret_arn = data.aws_secretsmanager_secret.settings_key_escrow.arn

  # null falls through to the module's own default (Terraform substitutes a
  # module variable's default when the caller passes null), so the pin lives in
  # one place unless an operator is deliberately stepping through an upgrade.
  kubernetes_version = var.kubernetes_version
  node_instance_type = "t3.medium"

  cluster_log_types = ["audit", "authenticator"]

  # Two nodes, not one (#575). The binding constraint is the VPC CNI's
  # pod-per-node ceiling, not CPU or memory: a t3.medium allows 3 ENIs x 6 IPs
  # - 1 = 17 pods, and this platform sits at 16 at rest. A deploy that rolls
  # several workloads at once therefore has nowhere to put the surge pods, and
  # they sit Pending with "Too many pods" / "failed to assign an IP address"
  # until something terminates. That happened on the 2026-07-26 deploy: the
  # rollout stalled for ~3 minutes, during which the old tmi-server kept
  # serving against the newly authenticated redis and the API reported
  # degraded.
  #
  # A second node also removes the single point of failure for the whole
  # platform, which a one-node cluster running an internet-facing service had
  # regardless of the pod ceiling.
  #
  # Note this makes max_size 3 (the module sets node_count + 1 for upgrade
  # headroom), so a managed node-group upgrade still has room to launch
  # replacement capacity before draining.
  node_count             = 2
  endpoint_public_access = true
  # T366: set at cluster create from the tfvars list computed by
  # scripts/sync-eks-access.sh (home anchor plus current egress IP) and kept
  # current by that script from deploys and cron; the module's lifecycle block
  # ignores subsequent drift on this attribute so Terraform does not fight it.
  public_access_cidrs = var.eks_public_access_cidrs

  # Network
  vpc_id                     = module.network.vpc_id
  subnet_ids                 = concat(module.network.public_subnet_ids, module.network.private_subnet_ids)
  node_subnet_ids            = module.network.private_subnet_ids
  cluster_security_group_ids = [module.network.eks_nodes_security_group_id]

  # Secrets Manager ARNs for IRSA
  secret_arns = values(module.secrets.secret_arns)

  # TMI Server (build mode only — image/replicas/ALB are overlay-owned now).
  # production: the TMI "tmi" OAuth provider stays enabled but is restricted to
  # the Client Credentials Grant — the Authorization Code / login_hint flow that
  # mints an ephemeral user with no credential check is disabled at runtime in
  # production (auth/test_provider.go isDevOrTestBuild gate). This is what keeps
  # the public endpoint from handing out anonymous JWTs; it does NOT depend on
  # whether the tmi provider is registered, so it is robust against the
  # replicated DB config re-enabling that provider.
  tmi_build_mode = "production"

  # Grant every authenticated user security-reviewer capability. Deliberately
  # decoupled from build_mode (a plain runtime flag) so it stays on under
  # production build mode.
  everyone_is_a_reviewer = true

  # Optional vendored AWS Load Balancer Controller chart (air-gapped /
  # flaky-registry escape hatch). Empty by default (remote fetch).
  lb_controller_chart_local_path = var.lb_controller_chart_local_path

  # Redis (password only — feeds the tmi-secrets Secret; image is overlay-owned)
  redis_password = module.secrets.redis_password

  # Database
  db_host     = module.database.host
  db_port     = module.database.port
  db_name     = var.db_name
  db_username = var.db_username
  db_password = module.secrets.db_password

  # JWT
  jwt_secret = module.secrets.jwt_secret

  # Encrypts secret-classified system settings at rest in RDS (#547)
  settings_encryption_key = module.secrets.settings_encryption_key

  # Extra env vars from deployer
  extra_environment_variables = var.extra_env_vars

  tags = local.common_tags
}

# ============================================================================
# Logging
# ============================================================================

module "logging" {
  source = "../../modules/logging/aws"

  name_prefix       = var.name_prefix
  retention_days    = 30
  oidc_provider_arn = module.kubernetes.oidc_provider_arn
  oidc_provider_url = replace(module.kubernetes.cluster_oidc_issuer_url, "https://", "")

  tags = local.common_tags
}

# #965 / #968: the rotator logs one JSON line per secret per run ("rotation
# status", with age_days). A 100-day lookback is impossible in one alarm
# (period x evaluation periods is capped at one day), so the AGE is the metric:
# Maximum over a day > 100 means a secret is stale. Every run emits a
# datapoint (age -1 = never rotated, never > 100), and treat_missing_data =
# "breaching" turns a day with no datapoint (CronJob stopped, or none yet)
# into an alarm. Two consecutive daily buckets must breach: buckets may align
# to 00:00 UTC while the CronJob runs later, so a single empty current bucket
# would flap daily (a one-day delay is irrelevant at a 100-day threshold).
# That also means a fresh cluster alarms until the rotator's
# first run.
data "aws_sns_topic" "security_alerts" {
  name = "tmi-security-alerts" # owned by terraform/environments/aws-persistent
}

resource "aws_cloudwatch_log_metric_filter" "secret_age" {
  name           = "tmi-secret-age-days"
  log_group_name = module.logging.log_group_name
  pattern        = "{ $.msg = \"rotation status\" }"

  metric_transformation {
    name      = "SecretAgeDays"
    namespace = "TMI/Rotator"
    value     = "$.age_days"
    unit      = "Count"
  }
}

resource "aws_cloudwatch_metric_alarm" "secret_rotation_stale" {
  alarm_name          = "tmi-secret-rotation-stale"
  alarm_description   = "No successful rotation of a tmi-secrets value in 100 days, or the tmi-rotator CronJob stopped reporting"
  comparison_operator = "GreaterThanThreshold"
  evaluation_periods  = 2
  datapoints_to_alarm = 2
  metric_name         = aws_cloudwatch_log_metric_filter.secret_age.metric_transformation[0].name
  namespace           = "TMI/Rotator"
  period              = 86400
  statistic           = "Maximum"
  threshold           = 100
  treat_missing_data  = "breaching"
  alarm_actions       = [data.aws_sns_topic.security_alerts.arn]
  ok_actions          = [data.aws_sns_topic.security_alerts.arn]
  tags                = local.common_tags
}

# #1003: the age alarm above cannot see a rotation that fails every night until
# the secret is 100 days old. cmd/rotator logs the single JSON line
# msg = "Rotation run failed: <err>" (Error is Sprintf'd into msg, so the
# filter needs a trailing wildcard); one or more per day alarms. No failures
# means no datapoints, which is healthy.
resource "aws_cloudwatch_log_metric_filter" "rotation_failed" {
  name           = "tmi-rotation-run-failed"
  log_group_name = module.logging.log_group_name
  pattern        = "{ $.msg = \"Rotation run failed*\" }"

  metric_transformation {
    name      = "RotationRunFailed"
    namespace = "TMI/Rotator"
    value     = "1"
    unit      = "Count"
  }
}

resource "aws_cloudwatch_metric_alarm" "secret_rotation_failing" {
  alarm_name          = "tmi-secret-rotation-failing"
  alarm_description   = "The tmi-rotator CronJob logged a failed rotation run in the last day"
  comparison_operator = "GreaterThanOrEqualToThreshold"
  evaluation_periods  = 1
  datapoints_to_alarm = 1
  metric_name         = aws_cloudwatch_log_metric_filter.rotation_failed.metric_transformation[0].name
  namespace           = "TMI/Rotator"
  period              = 86400
  statistic           = "Sum"
  threshold           = 1
  treat_missing_data  = "notBreaching"
  alarm_actions       = [data.aws_sns_topic.security_alerts.arn]
  ok_actions          = [data.aws_sns_topic.security_alerts.arn]
  tags                = local.common_tags
}
