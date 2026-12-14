"""Unit tests for the OCI target's cluster Redis preflight in scripts/run-integration-tests.py (#1358).

`make test-integration-oci` used to point the host-side tests at
localhost:6379 with no TLS and no password, which the dev cluster's Redis
refuses, so four workflow tests could never pass. cluster_redis_env reads the
CA and the password from the cluster and names what is missing before any test
starts. Nothing here touches a cluster: kubectl and the port probe are stubbed.
"""
import base64
import importlib.util
import io
import shutil
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

_SCRIPT = Path(__file__).resolve().parents[2] / "run-integration-tests.py"


def _load():
    """Import the hyphenated script by path (it is not an importable module)."""
    sys.path.insert(0, str(_SCRIPT.parent / "lib"))
    spec = importlib.util.spec_from_file_location("run_integration_tests_oci_redis", _SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


rit = _load()

CA = b"-----BEGIN CERTIFICATE-----\nnot a real one\n-----END CERTIFICATE-----\n"
PASSWORD = "harness-test-value"


def _b64(value: bytes) -> str:
    return base64.b64encode(value).decode()


class TestClusterRedisEnv(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: shutil.rmtree(self.root, ignore_errors=True))
        self.secret_dir = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: shutil.rmtree(self.secret_dir, ignore_errors=True))
        self.calls: list[list[str]] = []
        # (secret, jsonpath) -> CompletedProcess fields
        self.answers = {
            "redis-tls": (0, _b64(CA), ""),
            "tmi-secrets": (0, _b64(PASSWORD.encode()), ""),
        }

    def _fake_run(self, cmd, **kwargs):
        self.calls.append(list(cmd))
        code, out, err = self.answers[cmd[cmd.index("secret") + 1]]
        return subprocess.CompletedProcess(cmd, code, out, err)

    def _run(self, port_open=True, kubectl="/usr/bin/kubectl"):
        self.stdout, self.stderr = io.StringIO(), io.StringIO()
        with mock.patch.object(rit.subprocess, "run", side_effect=self._fake_run), \
                mock.patch.object(rit.shutil, "which", return_value=kubectl), \
                mock.patch.object(rit, "_port_is_open", return_value=port_open), \
                redirect_stdout(self.stdout), redirect_stderr(self.stderr):
            return rit.cluster_redis_env(self.root, self.secret_dir)

    def test_usable_cluster_yields_the_tls_and_password_settings(self):
        env, problems = self._run()
        self.assertEqual(problems, [])
        ca_file = self.root / ".local" / "oci-redis-ca.crt"
        self.assertEqual(env, {
            "TEST_REDIS_HOST": "localhost",
            "TEST_REDIS_PORT": "6379",
            "TEST_REDIS_TLS_CA_FILE": str(ca_file),
            "TEST_REDIS_TLS_SERVER_NAME": "redis",
            "TEST_REDIS_PASSWORD_FILE": str(self.secret_dir / "redis-password"),
        })
        self.assertEqual(ca_file.read_bytes(), CA)

    def test_password_is_written_only_to_a_private_file(self):
        env, _ = self._run()
        password_file = Path(env["TEST_REDIS_PASSWORD_FILE"])
        self.assertEqual(password_file.read_text(), PASSWORD)
        self.assertEqual(password_file.stat().st_mode & 0o777, 0o600)
        self.assertNotIn(PASSWORD, " ".join(env.values()))

    def test_every_kubectl_call_pins_context_and_namespace_and_escapes_the_key(self):
        self._run()
        self.assertEqual(len(self.calls), 2)
        for call in self.calls:
            self.assertEqual(call[:5], ["kubectl", "--context", "docker-desktop", "-n", "tmi-platform"])
        self.assertEqual(self.calls[0][-1], "jsonpath={.data.ca\\.crt}")
        self.assertEqual(self.calls[1][-1], "jsonpath={.data.TMI_REDIS_PASSWORD}")

    def test_password_is_never_printed_or_passed_as_an_argument(self):
        env, _ = self._run()
        self.assertNotIn(PASSWORD, " ".join(env.values()))
        self.assertNotIn(PASSWORD, self.stdout.getvalue() + self.stderr.getvalue())
        for call in self.calls:
            self.assertNotIn(PASSWORD, " ".join(call))
        written = [p for p in self.root.rglob("*") if p.is_file()]
        for path in written:
            self.assertNotIn(PASSWORD.encode(), path.read_bytes())

    def test_missing_password_key_is_named(self):
        self.answers["tmi-secrets"] = (0, "", "")
        env, problems = self._run()
        self.assertEqual(env, {})
        self.assertEqual(len(problems), 1)
        self.assertIn("Secret/tmi-secrets key TMI_REDIS_PASSWORD", problems[0])
        self.assertIn("missing or empty", problems[0])
        self.assertFalse((self.root / ".local" / "oci-redis-ca.crt").exists())
        self.assertEqual(list(self.secret_dir.iterdir()), [])

    def test_unreadable_secret_reports_the_kubectl_error(self):
        self.answers["redis-tls"] = (1, "", 'Error from server (NotFound): secrets "redis-tls" not found\n')
        env, problems = self._run()
        self.assertEqual(env, {})
        self.assertEqual(len(problems), 1)
        self.assertIn("cannot read Secret/redis-tls key ca.crt", problems[0])
        self.assertIn("NotFound", problems[0])

    def test_invalid_base64_is_named_without_echoing_the_value(self):
        self.answers["tmi-secrets"] = (0, "%%%not-base64%%%", "")
        env, problems = self._run()
        self.assertEqual(env, {})
        self.assertIn("not valid base64", problems[0])
        self.assertNotIn("%%%", problems[0])

    def test_closed_port_names_the_command_that_starts_the_forward(self):
        env, problems = self._run(port_open=False)
        self.assertEqual(env, {})
        self.assertEqual(len(problems), 1)
        self.assertIn("localhost:6379", problems[0])
        self.assertIn("make dev-up DB=oracle CLUSTER=docker-desktop", problems[0])

    def test_all_problems_are_reported_together(self):
        self.answers["redis-tls"] = (0, "", "")
        self.answers["tmi-secrets"] = (0, "", "")
        _, problems = self._run(port_open=False)
        self.assertEqual(len(problems), 3)

    def test_missing_kubectl_fails_before_any_call(self):
        env, problems = self._run(kubectl=None)
        self.assertEqual((env, problems), ({}, ["kubectl not found on PATH"]))
        self.assertEqual(self.calls, [])

    def test_second_run_overwrites_the_ca_and_password_files(self):
        self._run()
        self.answers["redis-tls"] = (0, _b64(b"rotated\n"), "")
        self.answers["tmi-secrets"] = (0, _b64(b"next-value"), "")
        env, _ = self._run()
        self.assertEqual(Path(env["TEST_REDIS_TLS_CA_FILE"]).read_bytes(), b"rotated\n")
        self.assertEqual(Path(env["TEST_REDIS_PASSWORD_FILE"]).read_text(), "next-value")


class TestRunOciStopsOnRedisProblems(unittest.TestCase):
    def test_no_test_runs_when_the_cluster_redis_is_unusable(self):
        root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: shutil.rmtree(root, ignore_errors=True))
        (root / "scripts").mkdir()
        (root / "scripts" / "oci-env.sh").write_text("")
        with mock.patch.object(rit, "read_oci_env", return_value=("x", "y")), \
                mock.patch.object(rit, "check_oci_wallet", return_value=[]), \
                mock.patch.object(rit, "server_is_running", return_value=True), \
                mock.patch.object(rit, "cluster_redis_env", return_value=({}, ["nothing is listening"])), \
                mock.patch.object(rit, "ensure_oauth_stub") as stub, \
                mock.patch.object(rit.subprocess, "run") as run, \
                mock.patch.object(rit, "log_error") as log_error, \
                mock.patch.object(rit, "log_info"):
            result = rit.run_oci(root, str(root / "log"))
        self.assertEqual(result, (2, None))
        run.assert_not_called()
        stub.assert_not_called()
        self.assertIn("nothing is listening", " ".join(str(c) for c in log_error.call_args_list))


if __name__ == "__main__":
    unittest.main()
