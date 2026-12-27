"""Unit tests for the integration harness PKI preflight (#1303).

The harness generated its throwaway PKI (.local/test-tls) only when ca.crt was
missing. Leaf certificates live 30 days and nothing regenerated them, so a
month later every Redis TLS dial failed with "certificate has expired" and the
run surfaced 503s instead of naming the cause. These tests pin the rotation
and the fail-fast preflight.

The expiry check runs the real openssl against certificates generated here;
the rotation tests replace subprocess calls (tlsgen, manage-*.py) with
recorders, so nothing touches Docker or the real .local/test-tls.
"""
import importlib.util
import shutil
import subprocess
import sys
import tempfile
import unittest
from datetime import UTC, datetime, timedelta
from pathlib import Path
from unittest import mock

_SCRIPT = Path(__file__).resolve().parents[2] / "run-integration-tests.py"


def _load():
    sys.path.insert(0, str(_SCRIPT.parent / "lib"))
    spec = importlib.util.spec_from_file_location("run_integration_tests_tls", _SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


rit = _load()

CERTS = ("ca.crt", "redis.crt", "nats.crt", "client.crt")


def _make_cert(path: Path, days: int) -> None:
    key = path.with_suffix(".key")
    subprocess.run(
        ["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1",
         "-nodes", "-keyout", str(key), "-out", str(path), "-days", str(days),
         "-subj", "/CN=tmi-harness-test"],
        check=True, capture_output=True,
    )


def _pki(days: int = 30) -> Path:
    """A temp dir laid out like tlsgen's output, each certificate valid `days` days."""
    tmp = Path(tempfile.mkdtemp())
    for name in CERTS:
        _make_cert(tmp / name, days)
    for name in ("redis-password", "redis.conf", "secrets.env"):
        (tmp / name).write_text("x\n")
    return tmp


class TestCertExpiryProblem(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.dir = _pki(30)
        cls.addClassCleanup(shutil.rmtree, cls.dir, ignore_errors=True)

    def test_fresh_pki_has_no_problem(self):
        self.assertIsNone(rit.cert_expiry_problem(self.dir))

    def test_expired_certificate_is_named(self):
        later = datetime.now(UTC) + timedelta(days=31)
        problem = rit.cert_expiry_problem(self.dir, now=later)
        self.assertIsNotNone(problem)
        self.assertIn("ca.crt", problem)
        self.assertIn("expired", problem)

    def test_certificate_inside_the_rotation_margin_is_flagged(self):
        # 29 days on, a 30-day cert has about a day left: under the 2-day margin.
        later = datetime.now(UTC) + timedelta(days=29)
        problem = rit.cert_expiry_problem(self.dir, now=later)
        self.assertIsNotNone(problem)
        self.assertIn("expires", problem)

    def test_certificate_just_outside_the_margin_passes(self):
        later = datetime.now(UTC) + timedelta(days=27)
        self.assertIsNone(rit.cert_expiry_problem(self.dir, now=later))

    def test_only_the_bad_leaf_is_named(self):
        tmp = _pki(30)
        self.addCleanup(lambda: shutil.rmtree(tmp, ignore_errors=True))
        _make_cert(tmp / "nats.crt", 1)
        problem = rit.cert_expiry_problem(tmp)
        self.assertIsNotNone(problem)
        self.assertIn("nats.crt", problem)
        for other in ("ca.crt", "redis.crt", "client.crt"):
            self.assertNotIn(other, problem)

    def test_missing_certificate_is_named(self):
        tmp = _pki(30)
        self.addCleanup(lambda: shutil.rmtree(tmp, ignore_errors=True))
        (tmp / "client.crt").unlink()
        problem = rit.cert_expiry_problem(tmp)
        self.assertIsNotNone(problem)
        self.assertIn("client.crt", problem)
        self.assertIn("missing", problem)

    def test_missing_key_or_secret_from_an_interrupted_generate_is_named(self):
        # tlsgen writes the certs first; a run that died after them leaves no
        # keys or password, and run_pg would crash reading redis-password.
        for name in ("redis.key", "redis-password", "secrets.env"):
            with self.subTest(name=name):
                tmp = _pki(30)
                self.addCleanup(lambda t=tmp: shutil.rmtree(t, ignore_errors=True))
                (tmp / name).unlink()
                problem = rit.cert_expiry_problem(tmp)
                self.assertIsNotNone(problem)
                self.assertIn(name, problem)
                self.assertIn("missing", problem)

    def test_unreadable_certificate_is_named(self):
        tmp = _pki(30)
        self.addCleanup(lambda: shutil.rmtree(tmp, ignore_errors=True))
        (tmp / "redis.crt").write_text("not a certificate\n")
        problem = rit.cert_expiry_problem(tmp)
        self.assertIsNotNone(problem)
        self.assertIn("redis.crt", problem)
        self.assertIn("unreadable", problem)


class TestEnsureTestTLS(unittest.TestCase):
    """ensure_test_tls: generate, rotate on expiry, and fail fast."""

    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: shutil.rmtree(self.root, ignore_errors=True))
        (self.root / "scripts").mkdir()
        (self.root / "test" / "integration").mkdir(parents=True)
        self.tls = self.root / rit.TEST_TLS_DIR
        self.calls: list[list[str]] = []

    def _fake_run(self, cmd, **kwargs):
        self.calls.append(list(cmd))
        if "./tlsgen" in cmd:
            out = Path(cmd[cmd.index("-out") + 1])
            out.mkdir(parents=True, exist_ok=True)
            (out / "ca.crt").write_text("fresh\n")
        return subprocess.CompletedProcess(cmd, 0, "", "")

    def _run(self, problems):
        with mock.patch.object(rit.subprocess, "run", side_effect=self._fake_run), \
                mock.patch.object(rit, "cert_expiry_problem", side_effect=problems) as check, \
                mock.patch.object(rit, "log_error") as log_error, \
                mock.patch.object(rit, "log_warn") as log_warn, \
                mock.patch.object(rit, "log_info"):
            result = rit.ensure_test_tls(self.root)
        return result, check, log_error, log_warn

    def _tlsgen_calls(self):
        return [c for c in self.calls if "./tlsgen" in c]

    def _clean_calls(self):
        return [c for c in self.calls if c[-1] == "clean"]

    def test_fresh_checkout_generates_and_checks(self):
        result, check, _, _ = self._run([None])
        self.assertEqual(result, self.tls)
        self.assertEqual(len(self._tlsgen_calls()), 1)
        check.assert_called_once_with(self.tls)

    def test_removed_directory_also_recreates_the_containers(self):
        # Deleting only .local/test-tls must not leave a Redis container that
        # still holds the old certificate and password.
        self._run([None])
        cleaned = {Path(c[2]).name for c in self._clean_calls()}
        self.assertEqual(cleaned, {"manage-redis.py", "manage-nats.py"})
        self.assertLess(self.calls.index(self._clean_calls()[-1]), self.calls.index(self._tlsgen_calls()[0]))

    def test_missing_openssl_fails_without_touching_the_pki(self):
        self.tls.mkdir(parents=True)
        (self.tls / "ca.crt").write_text("old\n")
        with mock.patch.object(rit.shutil, "which", return_value=None):
            result, check, log_error, _ = self._run([None])
        self.assertIsNone(result)
        self.assertEqual(self.calls, [])
        check.assert_not_called()
        self.assertTrue((self.tls / "ca.crt").exists(), "a good PKI must not be rotated because openssl is absent")
        self.assertTrue(any("openssl" in str(c) for c in log_error.call_args_list))

    def test_valid_existing_pki_is_left_alone(self):
        self.tls.mkdir(parents=True)
        (self.tls / "ca.crt").write_text("old\n")
        result, _, _, _ = self._run([None])
        self.assertEqual(result, self.tls)
        self.assertEqual(self.calls, [], "a valid PKI must not be regenerated or its containers removed")
        self.assertEqual((self.tls / "ca.crt").read_text(), "old\n")

    def test_expiring_pki_is_rotated_and_containers_recreated(self):
        self.tls.mkdir(parents=True)
        (self.tls / "ca.crt").write_text("old\n")
        (self.tls / "redis-password").write_text("stale\n")
        result, _, _, log_warn = self._run(["redis.crt expired 2026-12-03 07:53:49 UTC", None])
        self.assertEqual(result, self.tls)
        self.assertEqual((self.tls / "ca.crt").read_text(), "fresh\n")
        self.assertFalse((self.tls / "redis-password").exists(), "the old PKI directory must be removed whole")
        cleaned = {Path(c[2]).name for c in self._clean_calls()}
        self.assertEqual(cleaned, {"manage-redis.py", "manage-nats.py"})
        for c in self._clean_calls():
            self.assertIn("--test", c, "only the isolated test containers may be removed")
        # The containers go before the new PKI is written, so none keeps the old cert.
        self.assertLess(self.calls.index(self._clean_calls()[-1]), self.calls.index(self._tlsgen_calls()[0]))
        self.assertTrue(any("redis.crt expired" in str(c) for c in log_warn.call_args_list))

    def test_still_invalid_after_generation_fails_fast_naming_the_file(self):
        result, _, log_error, _ = self._run(["nats.crt expires 2026-12-05 00:00:00 UTC (within 48h)"])
        self.assertIsNone(result)
        self.assertTrue(any("nats.crt" in str(c) for c in log_error.call_args_list))

    def test_still_invalid_after_rotation_fails_fast(self):
        self.tls.mkdir(parents=True)
        (self.tls / "ca.crt").write_text("old\n")
        result, _, log_error, _ = self._run(["ca.crt expired x", "ca.crt expired y"])
        self.assertIsNone(result)
        self.assertTrue(any("ca.crt" in str(c) for c in log_error.call_args_list))

    def test_tlsgen_failure_fails_fast(self):
        def failing(cmd, **kwargs):
            self.calls.append(list(cmd))
            raise subprocess.CalledProcessError(1, cmd)
        with mock.patch.object(rit.subprocess, "run", side_effect=failing), \
                mock.patch.object(rit, "cert_expiry_problem", return_value=None), \
                mock.patch.object(rit, "log_error") as log_error, \
                mock.patch.object(rit, "log_info"):
            result = rit.ensure_test_tls(self.root)
        self.assertIsNone(result)
        self.assertTrue(log_error.called)

    def test_second_run_after_rotation_is_a_no_op(self):
        self.tls.mkdir(parents=True)
        (self.tls / "ca.crt").write_text("old\n")
        self._run(["ca.crt expired x", None])
        self.calls.clear()
        result, _, _, _ = self._run([None])
        self.assertEqual(result, self.tls)
        self.assertEqual(self.calls, [])


class TestRunPgStopsOnTLSFailure(unittest.TestCase):
    def test_run_pg_returns_failure_without_starting_containers(self):
        with mock.patch.object(rit.database, "test_profile"), \
                mock.patch.object(rit.database, "up"), \
                mock.patch.object(rit.database, "wait"), \
                mock.patch.object(rit.database, "migrate"), \
                mock.patch.object(rit, "log_info"), \
                mock.patch.object(rit, "ensure_test_tls", return_value=None), \
                mock.patch.object(rit, "ensure_redis") as redis, \
                mock.patch.object(rit, "ensure_nats") as nats:
            self.assertEqual(rit.run_pg(Path("."), "/dev/null"), (1, None))
        redis.assert_not_called()
        nats.assert_not_called()


class TestEnsureRedis(unittest.TestCase):
    """ensure_redis must report real start/inspect errors instead of blaming a
    stale plaintext container when no container was started or inspected (#1379)."""

    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: shutil.rmtree(self.root, ignore_errors=True))
        self.tls = self.root / rit.TEST_TLS_DIR

    def _run(self, side_effect):
        with mock.patch.object(rit.subprocess, "run", side_effect=side_effect), \
                mock.patch.object(rit, "log_error") as log_error:
            ok = rit.ensure_redis(self.root, self.tls)
        errors = [str(c) for c in log_error.call_args_list]
        return ok, errors

    def test_start_failure_without_container_reports_start_error_not_stale_plaintext(self):
        def fake_run(cmd, **kwargs):
            if "manage-redis.py" in " ".join(cmd):
                return subprocess.CompletedProcess(
                    cmd, 1, "", "Unable to find image 'tmi/tmi-redis:latest' locally\n"
                )
            if cmd[:2] == ["docker", "inspect"]:
                return subprocess.CompletedProcess(
                    cmd, 1, "", "Error: No such object: tmi-redis-test\n"
                )
            raise AssertionError(f"unexpected command: {cmd}")

        ok, errors = self._run(fake_run)
        self.assertFalse(ok)
        self.assertTrue(any("Unable to find image" in e for e in errors), errors)
        self.assertFalse(any("stale plaintext" in e for e in errors), errors)

    def test_inspect_failure_reports_inspect_error_not_stale_plaintext(self):
        def fake_run(cmd, **kwargs):
            if "manage-redis.py" in " ".join(cmd):
                return subprocess.CompletedProcess(cmd, 0, "", "")
            if cmd[:2] == ["docker", "inspect"]:
                return subprocess.CompletedProcess(
                    cmd, 1, "", "Cannot connect to the Docker daemon\n"
                )
            raise AssertionError(f"unexpected command: {cmd}")

        ok, errors = self._run(fake_run)
        self.assertFalse(ok)
        self.assertTrue(any("Cannot connect to the Docker daemon" in e for e in errors), errors)
        self.assertFalse(any("stale plaintext" in e for e in errors), errors)

    def test_existing_plaintext_container_reports_stale_plaintext(self):
        def fake_run(cmd, **kwargs):
            if "manage-redis.py" in " ".join(cmd):
                return subprocess.CompletedProcess(cmd, 0, "", "")
            if cmd[:2] == ["docker", "inspect"]:
                return subprocess.CompletedProcess(cmd, 0, "--appendonly yes\n", "")
            raise AssertionError(f"unexpected command: {cmd}")

        ok, errors = self._run(fake_run)
        self.assertFalse(ok)
        self.assertTrue(any("stale plaintext test Redis container" in e for e in errors), errors)

    def test_port_conflict_reports_foreign_listener_not_stale_plaintext(self):
        def fake_run(cmd, **kwargs):
            if "manage-redis.py" in " ".join(cmd):
                return subprocess.CompletedProcess(
                    cmd, 1, "", "Bind for 127.0.0.1:6380 failed: port is already allocated\n"
                )
            if cmd[:2] == ["docker", "inspect"]:
                return subprocess.CompletedProcess(cmd, 0, "/tls/redis.conf\n", "")
            if cmd[:2] == ["docker", "port"]:
                return subprocess.CompletedProcess(cmd, 0, "", "")
            if cmd[0] == "lsof":
                return subprocess.CompletedProcess(cmd, 0, "redis-ser 12345 user 6u IPv4 LISTEN\n", "")
            raise AssertionError(f"unexpected command: {cmd}")

        ok, errors = self._run(fake_run)
        self.assertFalse(ok)
        self.assertTrue(any("foreign Redis" in e and "redis-ser" in e for e in errors), errors)
        self.assertFalse(any("stale plaintext" in e for e in errors), errors)

    def test_tls_container_publishing_expected_port_succeeds(self):
        def fake_run(cmd, **kwargs):
            if "manage-redis.py" in " ".join(cmd):
                return subprocess.CompletedProcess(cmd, 0, "", "")
            if cmd[:2] == ["docker", "inspect"]:
                return subprocess.CompletedProcess(cmd, 0, "/tls/redis.conf\n", "")
            if cmd[:2] == ["docker", "port"]:
                return subprocess.CompletedProcess(cmd, 0, "127.0.0.1:6380\n", "")
            raise AssertionError(f"unexpected command: {cmd}")

        ok, errors = self._run(fake_run)
        self.assertTrue(ok)
        self.assertEqual(errors, [])


if __name__ == "__main__":
    unittest.main()
