# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml>=6.0"]
# ///
"""Run TMI integration tests with formatted output.

Drives the existing PG (and optionally OCI) integration test entry points:
captures `go test -v` output to a temp file, parses it, prints failed-test
verbose output and a SUMMARY block, and exits with a non-zero code if any
package, test, or subtest failed.

Replaces the bash wrappers' `tee | grep` exit-code path which silently
masked failures (tee always exits 0 without `set -o pipefail`).

Targets:
  pg   — run integration + workflow tests against the ISOLATED test PostgreSQL
         container (tmi-postgresql-test @ config-test.yml's port, db tmi_test),
         never the dev DB (#477). This target is self-contained: it brings up
         and migrates the isolated test container, points the api/ suite's
         direct DB connection (TEST_DB_*) at it, and launches a dedicated
         tmiserver bound to it (TMI_DATABASE_URL) for the workflow tests. It
         does NOT require `make dev-up` and never touches the dev container.
  oci  — run integration tests against Oracle ADB (requires oci-env.sh)
         Server started with config-test.yml + TMI_DATABASE_URL=oracle://...
         (TMI_DATABASE_URL set by scripts/oci-env.sh via ORACLE_CONNECT_STRING)
         Requires `make dev-up DB=oracle` to be running.
"""

from __future__ import annotations

import argparse
import atexit
import base64
import binascii
import http.client
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
from datetime import UTC, datetime, timedelta
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent / "lib"))
import database
from tmi_common import (
    add_verbosity_args,
    apply_verbosity,
    config_get,
    get_project_root,
    load_config,
    log_error,
    log_info,
    log_success,
    log_warn,
)
from tmi_test_runner import extract_failed_test_output, parse_output, print_results


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Run TMI integration tests with formatted output.",
        epilog=(
            "--target oci runs against the live `make dev-up DB=oracle` server on "
            "localhost:8080 with scripts/oci-env.sh sourced (TMI_DATABASE_URL, "
            "ORACLE_PASSWORD, TNS_ADMIN) and the workflow suite built with -tags "
            "oracle so its direct-DB helpers reach the same ADB. The ADB keeps state "
            "between runs; the suite tolerates that (it drains/seeds its own test "
            "admins) but skips the first-user promotion cases while a non-test "
            "administrator is present. Filters: TMI_TEST_HTTP_RUN, "
            "TMI_TEST_ORACLE_RUN and TMI_TEST_WORKFLOW_RUN narrow each phase's "
            "`go test -run` (OCI only). The server pod log for the run is saved to "
            "logs/tmi-test-server.log."
        ),
    )
    add_verbosity_args(parser)
    parser.add_argument(
        "--target",
        choices=["pg", "oci"],
        default="pg",
        help="Backend target: pg (PostgreSQL, default) or oci (Oracle ADB)",
    )
    return parser.parse_args()


def server_is_running(url: str) -> bool:
    try:
        with urllib.request.urlopen(url, timeout=2) as resp:
            return resp.status < 500
    except (OSError, http.client.HTTPException, ValueError):
        # OSError covers URLError/HTTPError, refused connections and timeouts.
        return False


def ensure_oauth_stub(project_root: Path) -> bool:
    """Best-effort: try to start the OAuth stub via scripts/oauth-stub-lib.sh.

    Returns True if the stub is reachable on http://localhost:8079/, False
    otherwise. Workflow tests are skipped when the stub is not running.
    """
    stub_url = "http://localhost:8079/"
    if server_is_running(stub_url):
        return True

    # Source the helper and call ensure_oauth_stub from a subshell.
    helper = project_root / "scripts" / "oauth-stub-lib.sh"
    if not helper.exists():
        return False
    try:
        subprocess.run(
            ["bash", "-c", f"source '{helper}' && ensure_oauth_stub"],
            cwd=str(project_root),
            # The helper refuses to run without PROJECT_ROOT; without this the
            # stub only ever "started" when one was already running.
            env={**os.environ, "PROJECT_ROOT": str(project_root)},
            check=False,
            capture_output=True,
        )
    except OSError:
        return False
    return server_is_running(stub_url)


def clear_redis_rate_limits(tls_dir: Path, redis_db: str = "0") -> None:
    """Best-effort: drop auth/IP rate-limit keys from the test Redis logical DB.

    Targets the test logical DB (``-n redis_db``) so it never touches dev's
    keyspace (DB 0). dev and test share the Redis container but are isolated by
    logical DB index (#477).
    """
    if not shutil.which("docker"):
        return
    # The password reaches redis-cli as REDISCLI_AUTH from the env file, never argv.
    cli = ["redis-cli", "--tls", "--cacert", "/tls/ca.crt"]
    envf = ["--env-file", str(tls_dir / "secrets.env")]
    for pattern in ("auth:ratelimit:*", "ip:ratelimit:*"):
        try:
            scan = subprocess.run(
                ["docker", "exec", *envf, TEST_REDIS_CONTAINER, *cli, "-n", redis_db,
                 "--scan", "--pattern", pattern],
                capture_output=True, text=True, check=False,
            )
            keys = [k for k in scan.stdout.splitlines() if k.strip()]
            if not keys:
                continue
            subprocess.run(
                ["docker", "exec", "-i", *envf, TEST_REDIS_CONTAINER, *cli, "-n", redis_db,
                 "DEL", *keys],
                check=False, capture_output=True,
            )
        except OSError:
            return


def run_go_test(cmd: list[str], cwd: Path, env: dict, log_path: str) -> int:
    """Run go test, append all output to log_path, return its exit code."""
    with open(log_path, "a") as fh:
        result = subprocess.run(
            cmd,
            stdout=fh,
            stderr=subprocess.STDOUT,
            check=False,
            cwd=str(cwd),
            env=env,
        )
    return result.returncode


BUILD_FAILURE_MARKERS = (
    "go: updates to go.mod needed",
    "no required module provides package",
    "missing go.sum entry",
    "cannot find module providing package",
    "build constraints exclude all Go files",
    "# github.com/",  # a compile error header from `go build`/`go vet`
)


def build_failure_reason(log_path: str) -> str | None:
    """Return the line explaining a Go build failure in the run log, or None.

    Distinguishes "the tests failed" from "the package never compiled". The
    latter emits no test output, so every count-based signal reads as though
    that package simply wasn't part of the run — see #607, where a nested
    module left un-tidied by a dependency bump took the entire end-to-end
    suite offline behind a summary reading "22 passed, 0 failed".
    """
    try:
        with open(log_path) as fh:
            lines = fh.read().splitlines()
    except OSError:
        return None
    # Scan the WHOLE log, not a tail window. `go test ./...` emits a package's
    # build failure when it reaches that package, and the packages that do
    # build keep printing verbose output afterwards — in a real run the
    # "# github.com/..." header landed at line 131 of 1000+. A tail window
    # silently found nothing, which is the same class of miss this function
    # exists to prevent.
    for line in lines:
        stripped = line.strip()
        if any(marker in stripped for marker in BUILD_FAILURE_MARKERS):
            return stripped
    return None


def wait_for_server(url: str, timeout: int = 60) -> bool:
    """Poll url until it answers (status < 500) or timeout elapses."""
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if server_is_running(url):
            return True
        time.sleep(1)
    return False


TEST_REDIS_CONTAINER = "tmi-redis-test"
TEST_REDIS_HOST_PORT = "6380"
TEST_TLS_DIR = ".local/test-tls"  # gitignored throwaway PKI + Redis password (tlsgen)
TEST_NATS_CONTAINER = "tmi-nats-itest"  # not tmi-nats-test: `make test-workers` owns that name
TEST_NATS_HOST_PORT = "4223"


TEST_TLS_CERTS = ("ca.crt", "redis.crt", "nats.crt", "client.crt")
# Every file tlsgen writes; a run that died mid-generate leaves some missing.
TEST_TLS_FILES = (*TEST_TLS_CERTS, "redis.key", "nats.key", "client.key",
                  "redis-password", "redis.conf", "secrets.env")
# Leaf certificates live 30 days (internal/tlsconfig/testpki); rotate when any
# certificate has less than this left, so no run starts on a cert that expires
# mid-run (#1303).
TEST_TLS_ROTATE_WITHIN = timedelta(days=2)


def _cert_not_after(path: Path) -> datetime:
    """Return a PEM certificate's notAfter, via openssl. Raises ValueError."""
    proc = subprocess.run(
        ["openssl", "x509", "-noout", "-enddate", "-in", str(path)],
        check=False, capture_output=True, text=True,
    )
    out = proc.stdout.strip()
    if proc.returncode != 0 or not out.startswith("notAfter="):
        raise ValueError((proc.stderr.strip().splitlines() or ["openssl could not parse it"])[0])
    # e.g. "notAfter=Dec  3 07:53:49 2026 GMT"
    stamp = " ".join(out.removeprefix("notAfter=").split())
    return datetime.strptime(stamp, "%b %d %H:%M:%S %Y GMT").replace(tzinfo=UTC)


def cert_expiry_problem(tls_dir: Path, within: timedelta = TEST_TLS_ROTATE_WITHIN,
                        now: datetime | None = None) -> str | None:
    """Name the first harness file that is missing, or certificate that is
    unreadable, expired, or expires within `within`; None when all are good."""
    now = now or datetime.now(UTC)
    for name in TEST_TLS_FILES:
        if not (tls_dir / name).exists():
            return f"{name} is missing"
    for name in TEST_TLS_CERTS:
        path = tls_dir / name
        try:
            not_after = _cert_not_after(path)
        except (OSError, ValueError) as exc:
            return f"{name} is unreadable: {exc}"
        when = not_after.strftime("%Y-%m-%d %H:%M:%S UTC")
        if not_after <= now:
            return f"{name} expired {when}"
        if not_after - now < within:
            hours = int(within.total_seconds() // 3600)
            return f"{name} expires {when} (within {hours}h)"
    return None


def ensure_test_tls(project_root: Path) -> Path | None:
    """Return the harness PKI directory (see test/integration/tlsgen), or None.

    Generates it when absent. When any file is missing, or any certificate is
    expired, unreadable or close to expiry, deletes the directory. Before every
    generate it removes the test Redis and NATS containers, which mount the old
    material.
    The result is checked again; a PKI that is still not usable fails the
    preflight with the offending file named, instead of 503s mid-run (#1303).
    """
    tls_dir = project_root / TEST_TLS_DIR
    scripts_dir = project_root / "scripts"
    if shutil.which("openssl") is None:
        # Without it every certificate reads as unreadable, which would rotate a
        # good PKI on every run.
        log_error("openssl is not on PATH; the harness needs it to check certificate expiry")
        return None
    try:
        if tls_dir.exists():
            problem = cert_expiry_problem(tls_dir)
            if problem is None:
                return tls_dir
            log_warn(f"Rotating harness TLS material in {TEST_TLS_DIR}: {problem}")
            shutil.rmtree(tls_dir)
        # Containers from an earlier PKI (rotated, or a directory someone
        # removed) would keep its cert and password; remove them first.
        for script in ("manage-redis.py", "manage-nats.py"):
            subprocess.run(["uv", "run", str(scripts_dir / script), "--test", "clean"],
                           cwd=str(project_root), check=True, capture_output=True)
        log_info(f"Generating harness TLS material in {TEST_TLS_DIR}")
        subprocess.run(["go", "run", "./tlsgen", "-out", str(tls_dir)],
                       cwd=str(project_root / "test" / "integration"), check=True)
    except (OSError, subprocess.CalledProcessError) as exc:
        log_error(f"Could not prepare harness TLS material in {TEST_TLS_DIR}: {exc}")
        return None
    problem = cert_expiry_problem(tls_dir)
    if problem is not None:
        log_error(f"Harness TLS preflight failed ({TEST_TLS_DIR}): {problem}")
        return None
    return tls_dir


def ensure_nats(project_root: Path, tls_dir: Path) -> bool:
    """Start the isolated test NATS container in mTLS mode on its own port."""
    script = str(project_root / "scripts" / "manage-nats.py")
    try:
        subprocess.run(["uv", "run", script, "--test", "--tls-dir", str(tls_dir), "start"],
                       cwd=str(project_root), check=True, capture_output=True)
        subprocess.run(["uv", "run", script, "--test", "wait"],
                       cwd=str(project_root), check=True, capture_output=True)
    except (OSError, subprocess.CalledProcessError) as exc:
        log_error(f"Could not start the test NATS container: {exc}")
        return False
    return True


def ensure_redis(project_root: Path, tls_dir: Path) -> bool:
    """Start the ISOLATED test Redis container and verify it owns its port.

    Redis used to share the dev instance on localhost:6379, so whatever
    answered there — a kubectl port-forward into the dev cluster, another
    project's Redis — was silently adopted and the webhook/addon workflow
    tests failed on challenge timeouts (#778). Like the tmi-postgresql-test
    container, the test Redis now has its own name and host port, and this
    refuses to proceed unless that container is the listener on that port.
    """
    scripts_dir = project_root / "scripts"
    try:
        start = subprocess.run(
            ["uv", "run", str(scripts_dir / "manage-redis.py"), "--test",
             "--tls-dir", str(tls_dir), "start"],
            cwd=str(project_root), check=False, capture_output=True, text=True,
        )
    except OSError as exc:
        log_error(f"Could not start the test Redis container: {exc}")
        return False
    start_detail = (start.stderr or start.stdout or "").strip()
    # ensure_container reuses an existing container as-is, so a pre-TLS
    # (plaintext, password-less) one survives --tls-dir; refuse it loudly, but
    # only once docker inspect actually succeeds against an existing container.
    inspect = subprocess.run(
        ["docker", "inspect", "-f", '{{join .Args " "}}', TEST_REDIS_CONTAINER],
        check=False, capture_output=True, text=True,
    )
    if inspect.returncode != 0:
        if start.returncode != 0:
            msg = f"Could not start the test Redis container (exit {start.returncode})"
            if start_detail:
                msg = f"{msg}: {start_detail}"
            log_error(msg)
        else:
            inspect_detail = (inspect.stderr or inspect.stdout or "").strip()
            msg = f"Could not inspect {TEST_REDIS_CONTAINER} (exit {inspect.returncode})"
            if inspect_detail:
                msg = f"{msg}: {inspect_detail}"
            log_error(msg)
        return False
    if "/tls/redis.conf" not in inspect.stdout:
        log_error("stale plaintext test Redis container; run: "
                  "uv run scripts/manage-redis.py --test clean")
        return False
    published = subprocess.run(
        ["docker", "port", TEST_REDIS_CONTAINER, "6379/tcp"],
        check=False, capture_output=True, text=True,
    ).stdout
    if f":{TEST_REDIS_HOST_PORT}" in published:
        if start.returncode != 0:
            msg = f"Could not start the test Redis container (exit {start.returncode})"
            if start_detail:
                msg = f"{msg}: {start_detail}"
            log_error(msg)
            return False
        return True
    listeners = subprocess.run(
        ["lsof", "-nP", f"-iTCP:{TEST_REDIS_HOST_PORT}", "-sTCP:LISTEN"],
        check=False, capture_output=True, text=True,
    ).stdout.strip()
    log_error(
        f"Container {TEST_REDIS_CONTAINER} is not publishing localhost:{TEST_REDIS_HOST_PORT} "
        f"(docker port: {published.strip() or 'none'}). Refusing to run against a foreign Redis (#778)."
        + (f"\nmanage-redis.py output:\n{start_detail}" if start.returncode != 0 and start_detail else "")
        + (f"\nCurrent listeners on {TEST_REDIS_HOST_PORT}:\n{listeners}" if listeners else "")
    )
    return False


TEST_SERVER_CONTAINER = "tmi-server-test"
TEST_SERVER_IMAGE = "tmi/tmi-server:latest"
TEST_SERVER_HOST_PORT = "8081"


def build_server_image(project_root: Path) -> bool:
    """Build the dev-tagged test server image (tmi/tmi-server:latest).

    The `dev` build tag compiles in login_hint + the built-in tmi OAuth provider
    the workflow tests rely on. Returns True on success.
    """
    log_info("Building the test server container image (BUILD_TAGS=dev)...")
    try:
        result = subprocess.run(
            ["uv", "run", "scripts/build-app-containers.py",
             "--target", "local", "--component", "server", "--build-tags", "dev"],
            cwd=str(project_root), check=False,
        )
    except OSError as exc:
        log_error(f"Failed to invoke image build: {exc}")
        return False
    return result.returncode == 0


def stop_test_server_container() -> None:
    """Remove the test server container (best-effort)."""
    if not shutil.which("docker"):
        return
    subprocess.run(
        ["docker", "rm", "-f", TEST_SERVER_CONTAINER],
        check=False, capture_output=True,
    )


def start_test_server_container(
    project_root: Path, config_path: Path, container_db_url: str,
    redis_host: str, redis_port: str, host_port: str, tls_dir: Path,
    *, disable_rate_limiting: bool = True,
    force_auth_flow_rate_limiting: bool = False,
) -> str | None:
    """Start the test server in a Docker container, mirroring the dev pod topology.

    The container reaches all host-side dependencies (test DB, Redis, OAuth stub,
    webhook receiver) via host.docker.internal, and the host reaches the server
    via the published port. Because host→server traffic is NAT'd through the
    Docker bridge, the server sees a NON-loopback client IP — so IP/auth
    rate-limiting and the webhook SSRF path behave exactly as in dev-up. The
    workflow tests depend on this; a host-run loopback server cannot satisfy
    them (#477).

    Rate limiting is disabled by default (like the dev server): during testing,
    rate limits are a liability that flakes unrelated tests. Set the runner env
    TMI_TEST_ENABLE_RATE_LIMITING=true to keep it on (e.g. when explicitly
    exercising the rate-limit workflow tests).

    The auth-flow limiter additionally no-ops in build_mode=test (which the
    container runs for the built-in tmi provider), so force_auth_flow_rate_limiting
    sets the server-side override that enforces it anyway — required for the
    auth-flow multi-scope workflow test to actually run instead of skip.

    Redis is TLS + password: the PKI dir is mounted read-only and the password
    arrives via --env-file (TMI_REDIS_PASSWORD), never on the docker command line.

    Returns the container name, or None on failure.
    """
    stop_test_server_container()
    cmd = [
        "docker", "run", "-d", "--name", TEST_SERVER_CONTAINER,
        "--add-host", "host.docker.internal:host-gateway",
        "-p", f"{host_port}:8080",
        "-v", f"{tls_dir}:/etc/tmi-test-tls:ro",
        "--env-file", str(tls_dir / "secrets.env"),
        "-e", "TMI_REDIS_TLS_ENABLED=true",
        "-e", "TMI_REDIS_TLS_CA_FILE=/etc/tmi-test-tls/ca.crt",
        # The settings encryption key itself arrives via secrets.env (tlsgen);
        # without it POST /admin/settings/reencrypt returns 409.
        "-e", "TMI_SECRET_SETTINGS_ENCRYPTION_CONTEXT_ID=1",
        "-v", f"{config_path}:/etc/tmi/config.yml:ro",
        "-e", f"TMI_DATABASE_URL={container_db_url}",
        "-e", f"TMI_REDIS_HOST={redis_host}",
        "-e", f"TMI_REDIS_PORT={redis_port}",
        "-e", "TMI_SERVER_INTERFACE=0.0.0.0",
        "-e", "TMI_SERVER_PORT=8080",
        "-e", "LOGGING_IS_TEST=true",
        # The server builds self-referential OAuth callback URLs from this. The
        # container listens on 8080 internally but the host reaches it on the
        # published port, so advertise the host-reachable URL or the OAuth
        # callback the tests follow would point at an unreachable port.
        "-e", f"TMI_OAUTH_CALLBACK_URL=http://localhost:{host_port}/oauth2/callback",
        # Dev/test toggles mirrored from deployments/k8s/dev/server.yml: the tmi
        # OAuth provider, first-user admin auto-promote, http webhook targets, and
        # the SSRF allowlist for the host-run webhook receiver (reached, like the
        # dev pod, via host.docker.internal).
        "-e", "OAUTH_PROVIDERS_TMI_ENABLED=true",
        "-e", "TMI_AUTH_AUTO_PROMOTE_FIRST_USER=true",
        "-e", "TMI_WEBHOOK_ALLOW_HTTP_TARGETS=true",
        "-e", "TMI_SSRF_WEBHOOK_ALLOWLIST=host.docker.internal",
        # The OAuth flow drives the callback stub at localhost:8079; allowlist it
        # here (tracked runner) rather than in the gitignored config-test.yml, so
        # the harness is reproducible. Comma-separated; overrides the file value.
        "-e", (
            "TMI_OAUTH_CLIENT_CALLBACK_ALLOWLIST="
            "http://localhost:8079/,http://localhost:8079/*,http://localhost:4200/*"
        ),
    ]
    if disable_rate_limiting:
        cmd += ["-e", "TMI_DISABLE_RATE_LIMITING=true"]
    if force_auth_flow_rate_limiting:
        cmd += ["-e", "TMI_TEST_FORCE_AUTH_FLOW_RATE_LIMITING=true"]
    cmd += [TEST_SERVER_IMAGE, "--config=/etc/tmi/config.yml"]
    try:
        result = subprocess.run(
            cmd, cwd=str(project_root), check=False, capture_output=True, text=True,
        )
    except OSError as exc:
        log_error(f"Failed to start test server container: {exc}")
        return None
    if result.returncode != 0:
        log_error(f"docker run failed: {result.stderr.strip()}")
        return None
    return TEST_SERVER_CONTAINER


def dump_test_server_logs(server_log: str) -> None:
    """Capture the test server container logs to a file for debugging."""
    if not shutil.which("docker"):
        return
    try:
        with open(server_log, "w") as fh:
            subprocess.run(
                ["docker", "logs", TEST_SERVER_CONTAINER],
                check=False, stdout=fh, stderr=subprocess.STDOUT,
            )
    except OSError:
        pass


def run_pg(project_root: Path, log_path: str) -> tuple[int, str | None]:
    # Bring up the ISOLATED test database container (tmi-postgresql-test on the
    # config-test.yml port, db tmi_test) and migrate it. This never touches the
    # dev container, and does not require `make dev-up` (#477).
    test_cfg = project_root / "config-test.yml"
    profile = database.test_profile(str(test_cfg))

    log_info(
        f"Starting isolated test DB container '{profile.container}' on port {profile.port}"
    )
    database.up(profile)
    database.wait(profile, timeout=120)
    log_info("Running migrations against the isolated test DB")
    database.migrate(profile)

    tls_dir = ensure_test_tls(project_root)
    if tls_dir is None:
        return 1, None
    if not ensure_redis(project_root, tls_dir):
        return 1, None
    if not ensure_nats(project_root, tls_dir):
        return 1, None

    db_host = "localhost"
    db_port = str(profile.port)
    db_user = profile.user
    db_password = profile.password
    db_name = profile.database
    db_url = (
        f"postgres://{db_user}:{db_password}@{db_host}:{db_port}/{db_name}?sslmode=disable"
    )

    # Redis is the isolated test container on its own host port (#778); the
    # logical DB index still comes from config-test.yml and is propagated to
    # the test helpers via TEST_REDIS_DB (#477).
    raw_test_cfg = load_config(test_cfg)
    redis_host = "localhost"
    redis_port = TEST_REDIS_HOST_PORT
    redis_db = str(config_get(raw_test_cfg, "database.redis.db") or "0")

    base_env = {
        **os.environ,
        "TEST_REDIS_TLS_CA_FILE": str(tls_dir / "ca.crt"),
        "TEST_REDIS_PASSWORD": (tls_dir / "redis-password").read_text().strip(),
        "TMI_TEST_NATS_URL": f"tls://127.0.0.1:{TEST_NATS_HOST_PORT}",
        # The production TLS contract (internal/tlsconfig): every in-process
        # worker.Connect and the spawned worker-probe present the harness
        # client cert.
        "TMI_NATS_TLS_CA_FILE": str(tls_dir / "ca.crt"),
        "TMI_NATS_TLS_CERT_FILE": str(tls_dir / "client.crt"),
        "TMI_NATS_TLS_KEY_FILE": str(tls_dir / "client.key"),
        "TMI_DATABASE_URL": db_url,
        "LOGGING_IS_TEST": "true",
        "TEST_DB_HOST": db_host,
        "TEST_DB_PORT": db_port,
        "TEST_DB_USER": db_user,
        "TEST_DB_PASSWORD": db_password,
        "TEST_DB_NAME": db_name,
        # framework.NewDevDatabase() reads TEST_DEV_DB_PORT (default 5432) for
        # the "same DB the server uses" cleanup connection. The server now uses
        # the isolated test DB, so point this at the test port too (#477).
        "TEST_DEV_DB_PORT": db_port,
        "TEST_REDIS_HOST": redis_host,
        "TEST_REDIS_PORT": redis_port,
        "TEST_REDIS_DB": redis_db,
        # The webhook receiver binds on the host; advertise it as
        # host.docker.internal so the containerized test server reaches it the
        # same way the dev pod does (and the SSRF deny-list, which globs literal
        # hostnames, doesn't block it) (#477).
        "TEST_WEBHOOK_ADVERTISE_HOST": "host.docker.internal",
    }

    # Optional: restrict the workflow run to tests matching a regex (e.g. to
    # iterate on one workflow). When set, the api/ suite is skipped so the run
    # is fast and focused.
    workflow_run = os.environ.get("TMI_TEST_WORKFLOW_RUN", "").strip()

    # The api/ integration suite connects directly to TEST_DB_* (and spins up
    # in-process httptest servers where needed), so it is self-contained — no
    # external server required. internal/dbschema's own _Integration tests
    # (PostgreSQL-only schema/migration checks) read the same TEST_DB_* vars
    # and run here too.
    api_exit = 0
    if workflow_run:
        log_info(f"TMI_TEST_WORKFLOW_RUN={workflow_run} set — skipping api/ suite")
    else:
        log_info("Running api/ integration tests against the isolated test DB")
        api_cmd = [
            "go", "test", "-v", "-count=1", "-timeout=10m", "-tags=test",
            "./api/...", "./internal/dbschema/...", "-run", "Integration",
        ]
        api_exit = run_go_test(api_cmd, project_root, base_env, log_path)

    # The workflow tests drive a live HTTP server. Run a dedicated server
    # CONTAINER bound to the isolated test DB (never the dev-up server),
    # mirroring the dev pod topology so non-loopback-dependent behaviour
    # (rate-limiting, webhook SSRF) works (#477).
    # A skip here is a FAILURE, not a pass. The workflows package holds the
    # end-to-end API tests, so a run that quietly omits it and still exits 0
    # tells CI (or a person) the API contract was verified when it never was
    # (#601). workflow_exit alone could not express this: it stayed 0 through
    # every skip branch below. `workflows_skipped` records why, and the caller
    # turns it into a non-zero exit and a summary line that does not read like
    # a clean pass.
    workflow_exit = 0
    workflows_skipped: str | None = None
    server_log = str(project_root / "logs" / "tmi-test-server.log")
    (project_root / "logs").mkdir(exist_ok=True)
    oauth_running = ensure_oauth_stub(project_root)
    if not oauth_running:
        workflows_skipped = "OAuth stub not available"
        log_warn(f"{workflows_skipped} — workflow tests will be skipped")
    elif not build_server_image(project_root):
        workflows_skipped = "test server image build failed"
        log_warn(f"{workflows_skipped} — workflow tests will be skipped")
    else:
        server_url = f"http://localhost:{TEST_SERVER_HOST_PORT}"
        # The container reaches the host-published test DB and dev Redis via
        # host.docker.internal (its own localhost is the container, not the host).
        container_db_url = (
            f"postgres://{db_user}:{db_password}@host.docker.internal:{db_port}"
            f"/{db_name}?sslmode=disable"
        )
        # Rate limiting is a testing liability (flakes unrelated tests), so the
        # test server disables it by default — matching the dev server. Opt back
        # in with TMI_TEST_ENABLE_RATE_LIMITING=true to run the rate-limit
        # workflow tests (which otherwise skip via IsRateLimitingActive).
        enable_rl = os.environ.get("TMI_TEST_ENABLE_RATE_LIMITING", "").lower() == "true"
        container = start_test_server_container(
            project_root, test_cfg, container_db_url,
            "host.docker.internal", redis_port, TEST_SERVER_HOST_PORT, tls_dir,
            disable_rate_limiting=not enable_rl,
            force_auth_flow_rate_limiting=enable_rl,
        )
        try:
            if container is None or not wait_for_server(f"{server_url}/", timeout=90):
                dump_test_server_logs(server_log)
                workflows_skipped = f"test server did not become ready (see {server_log})"
                log_warn(f"{workflows_skipped} — skipping workflow tests")
            else:
                log_info(f"Test server ready on {server_url}")
                clear_redis_rate_limits(tls_dir, redis_db)
                log_info("Running workflow integration tests against the isolated test server")
                wf_env = {
                    **base_env,
                    "INTEGRATION_TESTS": "true",
                    "TMI_SERVER_URL": server_url,
                    "TEST_SERVER_URL": server_url,
                    # api/ NATS tests keep their opt-in; the worker-probe contract test runs always.
                    "TMI_RUN_NATS_TESTS": "1",
                }
                wf_cmd = ["go", "test", "-v", "-count=1", "-timeout=15m", "-p", "1", "./workflows/..."]
                if workflow_run:
                    wf_cmd += ["-run", workflow_run]
                # The workflows package is a separate module under test/integration.
                workflow_exit = run_go_test(
                    wf_cmd, project_root / "test" / "integration", wf_env, log_path,
                )
                # A build failure in the nested module produces no parseable
                # test output at all, so the summary shows only the api/
                # package's counts and reads like a near-pass while the whole
                # end-to-end suite never ran (#607). The exit code is non-zero,
                # but nothing in the summary says why — name it explicitly.
                if workflow_exit != 0:
                    reason = build_failure_reason(log_path)
                    if reason:
                        workflows_skipped = f"workflows package failed to build: {reason}"
        finally:
            dump_test_server_logs(server_log)
            stop_test_server_container()

    if api_exit != 0:
        return api_exit, workflows_skipped
    return workflow_exit, workflows_skipped


def dump_dev_server_pod_logs(project_root: Path, since: str) -> None:
    """Save the dev server pod's log for this run to logs/tmi-test-server.log.

    The OCI target drives the `make dev-up` pod, whose container log rotates
    within minutes at DEBUG level, so an Oracle-only 500 is undiagnosable once
    the run is over unless the log is captured immediately (#900).
    """
    if not shutil.which("kubectl"):
        log_warn("kubectl not found; dev server pod log not captured")
        return
    server_log = project_root / "logs" / "tmi-test-server.log"
    server_log.parent.mkdir(exist_ok=True)
    result = subprocess.run(
        ["kubectl", "-n", "tmi-platform", "logs", "deploy/tmi-server", f"--since-time={since}"],
        capture_output=True, text=True, check=False,
    )
    if result.returncode != 0:
        log_warn(f"could not capture dev server pod log: {result.stderr.strip()}")
        return
    server_log.write_text(result.stdout)
    first = result.stdout.split("\n", 1)[0]
    if first.startswith("time=") and first[5:25] > since:
        log_warn(f"dev server pod log rotated during the run; it starts at {first[5:25]}, run started {since}")
    log_info(f"Dev server pod log for this run: {server_log}")


# The OCI target drives the `make dev-up DB=oracle` stack, which exists only on
# docker-desktop. Pinned so a run never reads another cluster's Secrets because
# the ambient kube context happened to point elsewhere.
OCI_KUBE_CONTEXT = "docker-desktop"
OCI_KUBE_NAMESPACE = "tmi-platform"
OCI_REDIS_PORT = "6379"
# The cluster Redis certificate names the Service, not localhost, and the host
# reaches it through `kubectl port-forward` (deployments/k8s/dev/redis.yml).
OCI_REDIS_TLS_SERVER_NAME = "redis"


def _cluster_secret_value(secret: str, key: str) -> tuple[bytes | None, str | None]:
    """Return (decoded value, None) or (None, what is wrong) for one Secret key."""
    where = f"Secret/{secret} key {key} (context {OCI_KUBE_CONTEXT}, namespace {OCI_KUBE_NAMESPACE})"
    jsonpath = "jsonpath={.data." + key.replace(".", "\\.") + "}"
    result = subprocess.run(
        ["kubectl", "--context", OCI_KUBE_CONTEXT, "-n", OCI_KUBE_NAMESPACE,
         "get", "secret", secret, "-o", jsonpath],
        capture_output=True, text=True, check=False,
    )
    if result.returncode != 0:
        return None, f"cannot read {where}: {result.stderr.strip()}"
    encoded = result.stdout.strip()
    if not encoded:
        return None, f"{where} is missing or empty"
    try:
        return base64.b64decode(encoded, validate=True), None
    except (binascii.Error, ValueError):
        return None, f"{where} is not valid base64"


def _port_is_open(host: str, port: str) -> bool:
    try:
        with socket.create_connection((host, int(port)), timeout=3):
            return True
    except OSError:
        return False


def cluster_redis_env(project_root: Path, secret_dir: Path) -> tuple[dict[str, str], list[str]]:
    """Return (TEST_REDIS_* variables, problems) for the dev cluster's Redis.

    The workflow tests write to the Redis the live server reads (step-up) and
    rotate its password (secret rotation), so they need the cluster Redis, not
    an isolated container. That Redis is TLS-only with a password (#1358): the
    host reaches it through the dev-up port-forward on localhost:6379, verifies
    it against the CA in Secret/redis-tls under the Service name, and
    authenticates with TMI_REDIS_PASSWORD from Secret/tmi-secrets.

    The CA certificate is public and is written to .local/. The password goes
    kubectl stdout -> memory -> a 0600 file in secret_dir (a private directory
    the caller removes), and the tests read it through
    TEST_REDIS_PASSWORD_FILE. It never reaches a command line, the
    environment, or a log.
    """
    if not shutil.which("kubectl"):
        return {}, ["kubectl not found on PATH"]
    problems: list[str] = []
    ca, ca_problem = _cluster_secret_value("redis-tls", "ca.crt")
    password, password_problem = _cluster_secret_value("tmi-secrets", "TMI_REDIS_PASSWORD")
    problems += [p for p in (ca_problem, password_problem) if p]
    if not _port_is_open("localhost", OCI_REDIS_PORT):
        problems.append(
            f"nothing is listening on localhost:{OCI_REDIS_PORT}; the Redis port-forward is "
            f"started by `make dev-up DB=oracle CLUSTER={OCI_KUBE_CONTEXT}`"
        )
    if problems or ca is None or password is None:
        return {}, problems
    ca_file = project_root / ".local" / "oci-redis-ca.crt"
    ca_file.parent.mkdir(exist_ok=True)
    ca_file.write_bytes(ca)
    password_file = secret_dir / "redis-password"
    fd = os.open(password_file, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "wb") as fh:
        fh.write(password)
    return {
        "TEST_REDIS_HOST": "localhost",
        "TEST_REDIS_PORT": OCI_REDIS_PORT,
        "TEST_REDIS_TLS_CA_FILE": str(ca_file),
        "TEST_REDIS_TLS_SERVER_NAME": OCI_REDIS_TLS_SERVER_NAME,
        "TEST_REDIS_PASSWORD_FILE": str(password_file),
    }, []


def check_oci_wallet(tns_admin: str, database_url: str) -> list[str]:
    """Return what is wrong with the Oracle wallet the OCI target would use.

    A missing wallet directory or an alias absent from tnsnames.ora otherwise
    surfaces as ORA-12154 from the first test, and a wallet whose sqlnet.ora
    still points at the Instant Client default directory as ORA-28759, each
    after the server check and OAuth stub have already run (#1355). An empty
    list means the wallet is usable as far as files can show.
    """
    if not tns_admin:
        return ["TNS_ADMIN is not set by scripts/oci-env.sh"]
    wallet = Path(tns_admin)
    if not wallet.is_dir():
        return [
            (f"wallet directory {wallet} does not exist: unzip the ADB wallet there "
             "(oci db autonomous-database generate-wallet)")
        ]
    problems = [
        f"{wallet / name} is missing"
        for name in ("tnsnames.ora", "sqlnet.ora", "cwallet.sso")
        if not (wallet / name).is_file()
    ]
    alias = database_url.rsplit("@", 1)[-1].split("?", 1)[0].strip() if "@" in database_url else ""
    if not alias:
        problems.append("TMI_DATABASE_URL is not set to oracle://USER@alias by scripts/oci-env.sh")
    tnsnames = wallet / "tnsnames.ora"
    if alias and tnsnames.is_file():
        aliases = [
            line.split("=", 1)[0].strip().lower()
            for line in tnsnames.read_text(errors="replace").splitlines()
            if "=" in line and line[:1].isalnum()
        ]
        if alias.lower() not in aliases:
            problems.append(
                f"alias '{alias}' (from TMI_DATABASE_URL) is not in {tnsnames}; "
                f"it defines: {', '.join(aliases) or 'none'}"
            )
    sqlnet = wallet / "sqlnet.ora"
    if sqlnet.is_file() and "?/network/admin" in sqlnet.read_text(errors="replace"):
        problems.append(
            f'{sqlnet} still has DIRECTORY="?/network/admin"; set it to "{wallet}" '
            "or host-side connections fail with ORA-28759"
        )
    return problems


def read_oci_env(oci_env_file: Path) -> tuple[str, str]:
    """Return (TNS_ADMIN, TMI_DATABASE_URL) as scripts/oci-env.sh exports them.

    Neither value is a secret: the URL carries a user and an alias, and the
    password travels separately in ORACLE_PASSWORD, which is not read here.
    """
    result = subprocess.run(
        ["bash", "-c", 'source "$1" >/dev/null 2>&1; printf "%s\n%s\n" "$TNS_ADMIN" "$TMI_DATABASE_URL"',
         "bash", str(oci_env_file)],
        capture_output=True, text=True, check=False,
    )
    lines = result.stdout.splitlines() + ["", ""]
    return lines[0].strip(), lines[1].strip()


def run_oci(project_root: Path, log_path: str) -> tuple[int, str | None]:
    oci_env_file = project_root / "scripts" / "oci-env.sh"
    if not oci_env_file.exists():
        log_error(f"OCI environment file not found: {oci_env_file}")
        log_info("Set up with: cp scripts/oci-env.sh.example scripts/oci-env.sh")
        return 2, None

    wallet_problems = check_oci_wallet(*read_oci_env(oci_env_file))
    if wallet_problems:
        log_error("Oracle wallet is not usable; no test was run:")
        for problem in wallet_problems:
            log_error(f"  - {problem}")
        return 2, None

    server_url = "http://localhost:8080"
    if not server_is_running(f"{server_url}/"):
        log_error(f"TMI server is not running on {server_url}")
        log_info("Start the server first with: make dev-up DB=oracle")
        return 2, None

    log_info("Server is ready")
    # mkdtemp creates the directory 0700; it holds the Redis password file and
    # is removed when the run ends.
    secret_dir = Path(tempfile.mkdtemp(prefix="tmi-oci-redis-"))
    atexit.register(shutil.rmtree, secret_dir, ignore_errors=True)
    redis_env, redis_problems = cluster_redis_env(project_root, secret_dir)
    if redis_problems:
        log_error("The dev cluster's Redis is not usable from the host; no test was run:")
        for problem in redis_problems:
            log_error(f"  - {problem}")
        return 2, None
    # A TEST_REDIS_PASSWORD inherited from the caller would describe some other
    # Redis; the file is the only source for this run.
    test_env = {k: v for k, v in os.environ.items() if k != "TEST_REDIS_PASSWORD"} | redis_env
    ensure_oauth_stub(project_root)
    run_started = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())

    def go_run(env_name: str) -> str:
        pattern = os.environ.get(env_name, "").strip()
        return f" -run '{pattern}'" if pattern else ""

    # Source oci-env.sh and run go test in the resulting environment. This
    # mirrors the original bash wrapper's behavior — the env file sets
    # DYLD_LIBRARY_PATH, TNS_ADMIN, ORACLE_PASSWORD, etc.
    # config-test.yml is the bootstrap config; TMI_DATABASE_URL selects the
    # Oracle ADB backend (oci-env.sh must export TMI_DATABASE_URL or set
    # ORACLE_CONNECT_STRING which the server startup script translates).
    log_info("Running api/ integration tests against OCI ADB")
    bash_cmd = (
        f"source '{oci_env_file}' && "
        "LOGGING_IS_TEST=true "
        f"TEST_SERVER_URL='{server_url}' "
        "go test -v -count=1 -timeout=10m ./api/..."
        + (go_run("TMI_TEST_HTTP_RUN") or " -run Integration")
    )
    with open(log_path, "a") as fh:
        result = subprocess.run(
            ["bash", "-c", bash_cmd],
            stdout=fh,
            stderr=subprocess.STDOUT,
            check=False,
            cwd=str(project_root),
            env=test_env,
        )
    http_exit = result.returncode

    # Oracle driver-level store tests (#441) open a direct gorm-oracle connection
    # rather than talking to the running server over HTTP, so they need the
    # gorm-oracle driver compiled in — the `oracle` build tag, CGO, and the
    # Oracle Instant Client. The HTTP suite above is intentionally CGO-free, so
    # run these in a dedicated invocation (matched by name suffix
    # "OracleIntegration") instead of widening the whole suite's build tags.
    #
    # internal/dbschema is in scope alongside api/ (#735): the schema-migration
    # paths that are Oracle-specific by construction — the catalog probes, the
    # function-based sparse-email index DDL, the ORA-00955/ORA-01408 branches,
    # the #732 non-unique-index upgrade — live there, and their oracle-tagged
    # tests were previously never executed by any make target.
    log_info("Running oracle-tagged driver-level store tests against OCI ADB")
    oracle_cmd = (
        f"source '{oci_env_file}' && "
        "LOGGING_IS_TEST=true "
        "CGO_ENABLED=1 "
        "go test -v -count=1 -timeout=10m -tags oracle ./api/... ./internal/dbschema/..."
        + (go_run("TMI_TEST_ORACLE_RUN") or " -run OracleIntegration")
    )
    with open(log_path, "a") as fh:
        oracle_result = subprocess.run(
            ["bash", "-c", oracle_cmd],
            stdout=fh,
            stderr=subprocess.STDOUT,
            check=False,
            cwd=str(project_root),
        )

    # Workflow (end-to-end API) tests against the already-running Oracle-backed
    # dev server (#671). run_pg spins up an isolated test-server container, but
    # the OCI target's whole premise is the live `make dev-up DB=oracle` server
    # verified reachable at the top of this function — so drive that. Runs even
    # when an earlier phase failed: one hung driver test must not silently
    # remove end-to-end coverage for the rest of the run (#671), and a skip is
    # reported as a failure for the same reason run_pg treats it as one (#601).
    workflows_skipped: str | None = None
    log_info("Running workflow integration tests against the Oracle-backed dev server")
    workflow_run = os.environ.get("TMI_TEST_WORKFLOW_RUN", "").strip()
    # -tags oracle: framework.NewDevDatabase follows TMI_DATABASE_URL to the
    # ADB, so the admin drain/seed helpers act on the database the server is
    # actually using (#898).
    # 30m, not the pg target's 15m: every request crosses the network to the
    # ADB, and the workflows package alone ran past 15 minutes there (#1358;
    # it takes about 9 minutes on the local PostgreSQL).
    wf_go_cmd = "go test -v -count=1 -timeout=30m -p 1 -tags oracle ./workflows/..."
    if workflow_run:
        wf_go_cmd += f" -run '{workflow_run}'"
    wf_cmd = (
        f"source '{oci_env_file}' && "
        "LOGGING_IS_TEST=true "
        "CGO_ENABLED=1 "
        "INTEGRATION_TESTS=true "
        f"TMI_SERVER_URL='{server_url}' "
        f"TEST_SERVER_URL='{server_url}' "
        + wf_go_cmd
    )
    with open(log_path, "a") as fh:
        workflow_result = subprocess.run(
            ["bash", "-c", wf_cmd],
            stdout=fh,
            stderr=subprocess.STDOUT,
            check=False,
            cwd=str(project_root / "test" / "integration"),
            env=test_env,
        )
    if workflow_result.returncode != 0:
        reason = build_failure_reason(log_path)
        if reason:
            workflows_skipped = f"workflows package failed to build: {reason}"

    dump_dev_server_pod_logs(project_root, run_started)

    for code in (http_exit, oracle_result.returncode, workflow_result.returncode):
        if code != 0:
            return code, workflows_skipped
    return 0, workflows_skipped


def main() -> int:
    args = parse_args()
    apply_verbosity(args)

    project_root = get_project_root()

    fd, log_path = tempfile.mkstemp(prefix=f"tmi-test-integration-{args.target}-", dir="/tmp")
    os.close(fd)

    log_info(f"Integration tests target={args.target}; raw log={log_path}")

    if args.target == "pg":
        exit_code, workflows_skipped = run_pg(project_root, log_path)
    else:
        exit_code, workflows_skipped = run_oci(project_root, log_path)

    stats = parse_output(log_path)
    failed_output: list[str] = []
    if stats["failed"] > 0:
        failed_output = extract_failed_test_output(log_path)

    print_results(stats, failed_output, log_path, label="Integration tests")

    # Exit non-zero if either go test reported failure OR the parsed log
    # observed any FAIL line. Either signal alone must surface as failure —
    # don't trust just one (go test exit code can be 0 if nothing ran, and
    # FAIL counts can be 0 if go test crashed before any subtest).
    if exit_code != 0 or stats["failed"] > 0 or stats["pkg_fail"] > 0:
        log_error(
            f"Integration tests failed "
            f"(go test exit={exit_code}, failed_tests={stats['failed']}, failed_pkgs={stats['pkg_fail']})"
        )
        if workflows_skipped:
            log_error(f"Workflow tests were also SKIPPED: {workflows_skipped}")
        return exit_code if exit_code != 0 else 1

    # Everything that ran passed -- but if the workflows package never ran,
    # this is not a pass. It holds the end-to-end API tests; reporting success
    # without them tells the caller the API contract was verified when only
    # the in-process api/ suite was (#601).
    if workflows_skipped:
        log_error(
            f"Workflow tests were SKIPPED ({workflows_skipped}) — the end-to-end "
            "API suite did not run, so this is NOT a pass. Everything that did "
            "run passed."
        )
        return 1

    log_success("All integration tests passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
