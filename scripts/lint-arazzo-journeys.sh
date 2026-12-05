#!/usr/bin/env bash
# Lint both Arazzo journeys files: ignore files must be current, vacuum must report
# no errors, and every OpenAPI operation must be covered (or exempt).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

for tool in uv vacuum; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "ERROR: required tool '$tool' not found on PATH" >&2
    exit 1
  fi
done

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

failed=0
for name in tmi-journeys tmi-additional-journeys; do
  arazzo="$ROOT/api-schema/$name.arazzo.yaml"
  ignore="$ROOT/api-schema/$name.arazzo.vacuum-ignore.yaml"
  fresh="$TMP_DIR/$name.vacuum-ignore.yaml"

  uv run "$ROOT/scripts/gen-arazzo-journeys-ignore.py" "$arazzo" "$fresh" >/dev/null
  if ! diff -u "$ignore" "$fresh" >/dev/null; then
    echo "ERROR: ignore file stale: run uv run scripts/gen-arazzo-journeys-ignore.py api-schema/$name.arazzo.yaml api-schema/$name.arazzo.vacuum-ignore.yaml" >&2
    failed=1
    continue
  fi

  echo "vacuum: $name"
  if ! vacuum lint -b -d -r "$ROOT/arazzo-journeys-spectral.yaml" --ignore-file "$ignore" "$arazzo"; then
    failed=1
  fi
done

if [ "$failed" -ne 0 ]; then
  exit 1
fi

uv run "$ROOT/scripts/check-arazzo-journeys.py"
