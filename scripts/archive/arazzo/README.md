# Archived Arazzo generators

Retired 2026-12-05 by issue #1310. Kept for historical interest only; these scripts are unmaintained and will not run as-is (they use paths relative to `scripts/` and files that no longer exist).

They generated `api-schema/tmi.arazzo.yaml` (last present in git at the commit before the one that archived these scripts) by scaffolding with Redocly and enhancing with `api-schema/api-workflows.json`.

That file is superseded by the hand-authored journey files `api-schema/tmi-journeys.arazzo.yaml` and `api-schema/tmi-additional-journeys.arazzo.yaml`, checked by `scripts/lint-arazzo-journeys.sh` (`pnpm run arazzo:lint:journeys`, part of `make lint`).
