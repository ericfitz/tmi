---
name: db
description: Interact with the TMI PostgreSQL database for queries and administration. Use when asked to show data, check tables, or run SQL queries.
allowed-tools: Bash, Read
---

# Database Interaction Skill

The dev PostgreSQL database runs in the Kubernetes dev environment (`make dev-up CLUSTER=...`) as the `postgres` StatefulSet in the `tmi-platform` namespace; its data lives in the PVC `data-postgres-0`. Database `tmi_dev`, user `tmi_dev`; credentials are under `database.postgres.*` in `config-development.yml`. Run `psql` inside the pod with `kubectl exec`, always passing `--context` (`docker-desktop` for local, `k3s-rp` for the remote cluster). Never use `docker exec`.

## Running SQL

```bash
# Single query
kubectl --context docker-desktop -n tmi-platform exec postgres-0 -- \
  psql -U tmi_dev -d tmi_dev -c "SELECT COUNT(*) FROM threat_models;"

# Multi-line SQL (heredoc avoids shell quoting problems)
kubectl --context docker-desktop -n tmi-platform exec -i postgres-0 -- \
  psql -U tmi_dev -d tmi_dev <<'SQL'
SELECT tm.id, tm.name, u.email AS owner, tm.created_at
FROM threat_models tm
JOIN users u ON u.internal_uuid = tm.owner_internal_uuid
ORDER BY tm.created_at DESC
LIMIT 5;
SQL
```

`\dt` lists tables and `\d table_name` describes one. For an interactive session, give the user the command with `-it` to run themselves.

## Schema

The schema is managed by GORM `AutoMigrate()` from the struct tags in `api/models/*.go` and applied on server startup; there are no SQL migration files. The current state is a single-row fingerprint stamp in `tmi_schema_versions` (`id`, a SHA-256 `fingerprint` of the GORM model set, `applied_at`). The `schema_migrations` table (`version`/`dirty`) is a vestigial golang-migrate artifact that GORM does not use.

Key tables: `users`, `threat_models`, `diagrams`, `cells`, `threats`, `documents`, `repositories`, `notes`, `assets`, `metadata`.

## Resetting and cleaning

- Clear generated test data (`@tmi.local` users, test groups, CATS-seeded artifacts) without dropping the database: `make test-db-cleanup`. It runs `scripts/delete-test-users.py` through the admin API, so the server must be running and `charlie@tmi.local` must exist; it cascades related data and preserves charlie.
- Reset the whole dev environment: `make dev-reset CLUSTER=...` (soft) or `make dev-nuke CLUSTER=...` (hard). Re-provisioning the PVC starts from an empty database.

## Troubleshooting

- `pods "postgres-0" not found`: the stack isn't deployed on that cluster. Check `make dev-status CLUSTER=...` and bring it up with `make dev-up CLUSTER=...`.
- Authentication failures: compare against `database.postgres.*` in `config-development.yml`.

## Changing data

Show the user the SQL before running it. Run SELECTs directly; ask for confirmation before any INSERT or UPDATE, and always before DELETE or a reset. Use transactions for multi-statement changes.
