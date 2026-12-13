"""Unit tests for the Oracle wallet preflight in scripts/run-integration-tests.py (#1355).

`make test-integration-oci` once ran with the wallet directory missing; every
connection failed with ORA-12154 and no test executed. The preflight names the
offending file or alias before anything else starts. Nothing here touches a
database: each case builds a wallet directory in a temp dir.
"""
import importlib.util
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

_SCRIPT = Path(__file__).resolve().parents[2] / "run-integration-tests.py"


def _load():
    """Import the hyphenated script by path (it is not an importable module)."""
    sys.path.insert(0, str(_SCRIPT.parent / "lib"))
    spec = importlib.util.spec_from_file_location("run_integration_tests_wallet", _SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


rit = _load()

URL = "oracle://ADMIN@tmiadb_tp"
TNSNAMES = (
    "tmiadb_high = (description= (address=(protocol=tcps)(port=1522)(host=example.invalid)))\n"
    "tmiadb_tp = (description= (address=(protocol=tcps)(port=1522)(host=example.invalid)))\n"
)


class TestCheckOciWallet(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.wallet = Path(tmp.name) / "wallet"

    def _wallet(self, sqlnet_dir=None, tnsnames=TNSNAMES, skip=()):
        self.wallet.mkdir()
        directory = sqlnet_dir or str(self.wallet)
        files = {
            "tnsnames.ora": tnsnames,
            "sqlnet.ora": f'WALLET_LOCATION = (SOURCE = (METHOD = file) (METHOD_DATA = (DIRECTORY="{directory}")))\n',
            "cwallet.sso": "",
        }
        for name, content in files.items():
            if name not in skip:
                (self.wallet / name).write_text(content)

    def test_complete_wallet_has_no_problems(self):
        self._wallet()
        self.assertEqual(rit.check_oci_wallet(str(self.wallet), URL), [])

    def test_alias_match_ignores_case_and_url_options(self):
        self._wallet()
        self.assertEqual(rit.check_oci_wallet(str(self.wallet), "oracle://ADMIN@TMIADB_TP?x=1"), [])

    def test_unset_tns_admin(self):
        problems = rit.check_oci_wallet("", URL)
        self.assertEqual(len(problems), 1)
        self.assertIn("TNS_ADMIN", problems[0])

    def test_missing_directory_is_named(self):
        problems = rit.check_oci_wallet(str(self.wallet), URL)
        self.assertEqual(len(problems), 1)
        self.assertIn(str(self.wallet), problems[0])
        self.assertIn("does not exist", problems[0])

    def test_missing_files_are_each_named(self):
        self._wallet(skip=("tnsnames.ora", "cwallet.sso"))
        problems = rit.check_oci_wallet(str(self.wallet), URL)
        self.assertEqual(len(problems), 2)
        self.assertTrue(any("tnsnames.ora" in p for p in problems))
        self.assertTrue(any("cwallet.sso" in p for p in problems))

    def test_unknown_alias_lists_the_defined_ones(self):
        self._wallet()
        problems = rit.check_oci_wallet(str(self.wallet), "oracle://ADMIN@otherdb_tp")
        self.assertEqual(len(problems), 1)
        self.assertIn("'otherdb_tp'", problems[0])
        self.assertIn("tmiadb_high, tmiadb_tp", problems[0])

    def test_missing_database_url(self):
        self._wallet()
        problems = rit.check_oci_wallet(str(self.wallet), "")
        self.assertEqual(len(problems), 1)
        self.assertIn("TMI_DATABASE_URL", problems[0])

    def test_default_sqlnet_directory_is_flagged(self):
        self._wallet(sqlnet_dir="?/network/admin")
        problems = rit.check_oci_wallet(str(self.wallet), URL)
        self.assertEqual(len(problems), 1)
        self.assertIn("ORA-28759", problems[0])


class TestReadOciEnv(unittest.TestCase):
    def test_reads_both_values_and_tolerates_a_failing_env_file(self):
        # Values the env file does not export fall through to the caller's
        # environment, as they do for the go test run itself; clear them here.
        ambient = {k: v for k, v in os.environ.items() if k not in ("TNS_ADMIN", "TMI_DATABASE_URL")}
        with tempfile.TemporaryDirectory() as tmp, mock.patch.dict(os.environ, ambient, clear=True):
            env = Path(tmp) / "oci-env.sh"
            env.write_text('export TNS_ADMIN="/some/wallet"\nexport TMI_DATABASE_URL="oracle://ADMIN@tmiadb_tp"\necho noise\n')
            self.assertEqual(rit.read_oci_env(env), ("/some/wallet", "oracle://ADMIN@tmiadb_tp"))
            env.write_text("source /nonexistent/key/file\n")
            self.assertEqual(rit.read_oci_env(env), ("", ""))


if __name__ == "__main__":
    unittest.main()
