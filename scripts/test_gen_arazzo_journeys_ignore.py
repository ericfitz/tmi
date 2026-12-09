"""Regression test: gen-arazzo-journeys-ignore.py must accept relative paths.

Run: uv run --with pytest --with pyyaml pytest scripts/test_gen_arazzo_journeys_ignore.py -q
"""

import os
import pathlib
import subprocess
import sys

SCRIPT = pathlib.Path(
    os.environ.get(
        "GEN_SCRIPT",
        pathlib.Path(__file__).resolve().parent / "gen-arazzo-journeys-ignore.py",
    )
)

ARAZZO = """arazzo: 1.0.1
info: {title: t, version: "1"}
workflows:
  - workflowId: w
    steps:
      - stepId: s
        operationId: op
        parameters:
          - {name: Authorization, in: header, value: x}
"""


def test_relative_paths_from_other_cwd(tmp_path):
    (tmp_path / "in.arazzo.yaml").write_text(ARAZZO)
    result = subprocess.run(
        [sys.executable, str(SCRIPT), "in.arazzo.yaml", "out.yaml"],
        cwd=tmp_path,
        capture_output=True,
        text=True,
        check=False,
    )
    assert result.returncode == 0, result.stderr
    assert (
        "$.workflows[0].steps[0].parameters[0].name"
        in (tmp_path / "out.yaml").read_text()
    )
