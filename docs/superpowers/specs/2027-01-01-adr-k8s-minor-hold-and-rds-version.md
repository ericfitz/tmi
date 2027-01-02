# ADR: Hold k8s.io minor bumps, and let AWS own the live RDS minor version

- Status: accepted (human decision, Eric, 2027-01-01). Both were agent defaults chosen on 2026-12-31.

## Dependabot skips k8s.io minor versions

- Context: k8s.io 0.38 does not build with controller-runtime v0.25.3 (#1373).
- Options: (A) ignore `k8s.io/*` minor versions in `.github/dependabot.yml`; (B) let Dependabot keep proposing them, with failing PRs.
- Decision: A. Patch releases still come through.
- Consequences: no automatic notice of new minor versions. #1373 moves both together and removes the rule.

## RDS PostgreSQL version

- Context: AWS applies minor upgrades to the live instance itself, so a version set in Terraform made every plan try to downgrade it (#1402).
- Options: (A) create new instances on major version 16 and ignore `engine_version` afterwards; (B) the same with another major version; (C) pin an exact version in Terraform and update it after each AWS minor upgrade.
- Decision: A.
- Consequences: a deliberate major upgrade must remove the `ignore_changes` entry in `terraform/modules/database/aws/main.tf` for that apply.
