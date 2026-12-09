# /// script
# requires-python = ">=3.11"
# ///
"""Lint orchestration: unsafe union check + golangci-lint.

Usage:
    uv run scripts/lint.py
"""

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent / "lib"))
from tmi_common import (  # noqa: E402
    get_project_root,
    log_info,
    log_success,
    run_cmd,
)


def main() -> None:
    project_root = get_project_root()

    log_info("Checking for unsafe union method calls...")
    run_cmd(
        ["uv", "run", "scripts/check-unsafe-union-methods.py"],
        cwd=project_root,
    )

    log_info("Checking that error codes are internal/errcode constants...")
    run_cmd(["go", "run", "./scripts/check-error-codes", "."], cwd=project_root)

    log_info("Checking for c.JSON(error) calls missing c.Abort()/return...")
    run_cmd(
        ["uv", "run", "scripts/check-missing-abort.py"],
        cwd=project_root,
    )

    log_info("Checking for direct http.Client / http.DefaultClient use in api/...")
    run_cmd(
        ["uv", "run", "scripts/check-direct-http-client.py"],
        cwd=project_root,
    )

    log_info("Checking that every OpenAPI operation declares x-tmi-authz...")
    run_cmd(
        ["uv", "run", "scripts/check-x-tmi-authz.py"],
        cwd=project_root,
    )

    log_info("Checking handler files for ad-hoc authz calls...")
    run_cmd(
        ["uv", "run", "scripts/check-no-adhoc-authz.py"],
        cwd=project_root,
    )

    log_info("Checking GORM map-keyed predicates route through ColumnMap (Oracle-safe)...")
    run_cmd(
        ["uv", "run", "scripts/check-oracle-unsafe-map-keys.py"],
        cwd=project_root,
    )

    log_info("Checking GORM .Table() calls use dialect-correct table names (Oracle-safe)...")
    run_cmd(
        ["uv", "run", "scripts/check-oracle-table-names.py"],
        cwd=project_root,
    )

    log_info("Checking that no DDL goes through gorm Exec/Raw (Oracle-safe)...")
    run_cmd(
        ["uv", "run", "scripts/check-oracle-ddl-via-gorm.py"],
        cwd=project_root,
    )

    log_info('Checking for hardcoded lowercase gorm:"column:..." tags (Oracle-safe)...')
    run_cmd(
        ["uv", "run", "scripts/check-scan-struct-column-tags.py"],
        cwd=project_root,
    )

    log_info("Checking for sensitive fields passed to logger calls...")
    run_cmd(
        ["uv", "run", "scripts/check-sensitive-log-args.py"],
        cwd=project_root,
    )

    log_info("Checking CATS false-positive rule numbering...")
    run_cmd(
        ["uv", "run", "scripts/check-cats-fp-numbering.py"],
        cwd=project_root,
    )

    log_info("Checking Python scripts for undefined names and unused imports (ruff F)...")
    run_cmd(
        ["uvx", "ruff", "check", "--select", "F", "scripts"],
        cwd=project_root,
    )

    log_info("Linting Arazzo journeys (vacuum, ignore files, operation coverage)...")
    run_cmd(["bash", "scripts/lint-arazzo-journeys.sh"], cwd=project_root)

    log_info("Running golangci-lint...")
    golangci = Path.home() / "go" / "bin" / "golangci-lint"
    run_cmd(
        [
            str(golangci), "run",
            "./api/...", "./auth/...", "./cmd/...", "./internal/...",
        ],
        cwd=project_root,
    )

    log_success("Lint passed")


if __name__ == "__main__":
    main()
