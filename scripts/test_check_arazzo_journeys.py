"""Tests for check-arazzo-journeys.py. Run: uv run --with pytest --with pyyaml pytest scripts/test_check_arazzo_journeys.py -q"""

import json
import subprocess
from pathlib import Path

import yaml

SCRIPT = Path(__file__).with_name("check-arazzo-journeys.py")

SPEC = {
    "paths": {
        "/a": {"get": {"operationId": "opA", "responses": {"200": {}, "404": {}}}},
        "/b": {"post": {"operationId": "opB", "responses": {"201": {}, "400": {}}}},
        "/c/{id}": {"get": {"operationId": "opC", "responses": {"200": {}, "404": {}}}},
    },
    "components": {
        "schemas": {"Error": {"properties": {"error": {"enum": ["not_found"]}}}}
    },
}


def step(sid, oid, code="200", extra=None):
    s = {
        "stepId": sid,
        "operationId": oid,
        "successCriteria": [{"condition": f"$statusCode == {code}"}],
    }
    if oid == "opC":
        s["parameters"] = [{"name": "id", "in": "path", "value": "x"}]
    s.update(extra or {})
    return s


def chained(wid, ops):
    """A valid 3-step journey whose last step uses the first step's output."""
    s1 = step("s1", ops[0], extra={"outputs": {"v": "$response.body#/id"}})
    s2 = step("s2", ops[1], "201" if ops[1] == "opB" else "200")
    s3 = step(
        "s3",
        ops[2],
        extra={
            "requestBody": {"payload": {"x": "$steps.s1.outputs.v"}},
        },
    )
    return {"workflowId": wid, "steps": [s1, s2, s3]}


def arazzo(*workflows):
    return {
        "arazzo": "1.0.1",
        "sourceDescriptions": [
            {"name": "tmi", "url": "./tmi-openapi.json", "type": "openapi"}
        ],
        "workflows": list(workflows),
    }


def run(tmp_path, docs, exempt=None, extra_args=(), spec=SPEC):
    spec_p = tmp_path / "spec.json"
    spec_p.write_text(json.dumps(spec))
    exempt_p = tmp_path / "exempt.yaml"
    exempt_p.write_text(yaml.safe_dump({"exempt": exempt or []}))
    files = []
    for i, d in enumerate(docs):
        p = tmp_path / f"f{i}.arazzo.yaml"
        p.write_text(yaml.safe_dump(d))
        files.append(str(p))
    cmd = ["uv", "run", str(SCRIPT), "--files", *files, "--spec", str(spec_p)]
    cmd += ["--exempt", str(exempt_p), *extra_args]
    return subprocess.run(cmd, check=False, capture_output=True, text=True)


def full_docs():
    return [
        arazzo(chained("j1", ["opA", "opB", "opC"])),
        arazzo(chained("j2", ["opA", "opB", "opC"])),
    ]


def test_full_coverage_passes(tmp_path):
    r = run(tmp_path, full_docs())
    assert r.returncode == 0, r.stdout + r.stderr


def test_uncovered_operation_fails(tmp_path):
    docs = [arazzo(chained("j1", ["opA", "opA", "opC"]))]
    r = run(tmp_path, docs)
    assert r.returncode == 1
    assert "opB" in r.stdout


def test_exempt_counts_as_covered(tmp_path):
    docs = [arazzo(chained("j1", ["opA", "opA", "opC"]))]
    r = run(tmp_path, docs, exempt=[{"operationId": "opB", "reason": "browser only."}])
    assert r.returncode == 0, r.stdout + r.stderr


def test_exempt_not_in_spec_fails(tmp_path):
    r = run(
        tmp_path,
        full_docs(),
        exempt=[{"operationId": "ghostOp", "reason": "gone."}],
    )
    assert r.returncode == 1
    assert "ghostOp" in r.stdout


def test_exempt_without_reason_fails(tmp_path):
    docs = [arazzo(chained("j1", ["opA", "opA", "opC"]))]
    r = run(tmp_path, docs, exempt=[{"operationId": "opB", "reason": "  "}])
    assert r.returncode == 1
    assert "opB" in r.stdout


def test_exempt_also_covered_fails(tmp_path):
    r = run(
        tmp_path,
        full_docs(),
        exempt=[{"operationId": "opA", "reason": "stale."}],
    )
    assert r.returncode == 1
    assert "opA" in r.stdout


def test_two_step_workflow_fails(tmp_path):
    wf = chained("short", ["opA", "opB", "opC"])
    wf["steps"] = wf["steps"][:2]
    wf["steps"][1]["requestBody"] = {"payload": "$steps.s1.outputs.v"}
    r = run(tmp_path, [arazzo(wf), full_docs()[1]])
    assert r.returncode == 1
    assert "short" in r.stdout


def test_unchained_workflow_fails(tmp_path):
    wf = {
        "workflowId": "flat",
        "steps": [step("s1", "opA"), step("s2", "opB", "201"), step("s3", "opC")],
    }
    r = run(tmp_path, [arazzo(wf), full_docs()[1]])
    assert r.returncode == 1
    assert "flat" in r.stdout


def test_failure_paths_workflow_may_be_short(tmp_path):
    wf = {"workflowId": "x-failure-paths", "steps": [step("s1", "opC", "404")]}
    r = run(tmp_path, [arazzo(wf), *full_docs()])
    assert r.returncode == 0, r.stdout + r.stderr


def test_missing_file_is_a_finding(tmp_path):
    spec_p = tmp_path / "spec.json"
    spec_p.write_text(json.dumps(SPEC))
    exempt_p = tmp_path / "exempt.yaml"
    exempt_p.write_text(yaml.safe_dump({"exempt": []}))
    good = tmp_path / "good.yaml"
    good.write_text(yaml.safe_dump(full_docs()[0]))
    missing = tmp_path / "nope.yaml"
    r = subprocess.run(
        [
            "uv",
            "run",
            str(SCRIPT),
            "--files",
            str(good),
            str(missing),
            "--spec",
            str(spec_p),
            "--exempt",
            str(exempt_p),
        ],
        check=False,
        capture_output=True,
        text=True,
    )
    assert r.returncode == 1
    assert "nope.yaml" in r.stdout
    assert "Traceback" not in r.stderr


def test_uncovered_flag_lists_and_exits_zero(tmp_path):
    docs = [arazzo(chained("j1", ["opC", "opA", "opC"]))]
    r = run(tmp_path, docs, extra_args=["--uncovered"])
    assert r.returncode == 0, r.stdout + r.stderr
    assert r.stdout.split() == ["opB"]


def test_skip_coverage_ignores_uncovered(tmp_path):
    docs = [arazzo(chained("j1", ["opA", "opA", "opC"]))]
    r = run(tmp_path, docs, extra_args=["--skip-coverage"])
    assert r.returncode == 0, r.stdout + r.stderr


SHAPE_MSG = "no step uses $steps.<id>.outputs.<name> from an earlier step"


def three_steps(extra_by_index):
    steps = [step("s1", "opA"), step("s2", "opB", "201"), step("s3", "opC")]
    for i, extra in extra_by_index.items():
        steps[i].update(extra)
    return steps


def test_forward_reference_does_not_chain(tmp_path):
    steps = three_steps(
        {
            0: {"requestBody": {"payload": "$steps.s3.outputs.x"}},
            2: {"outputs": {"x": "$response.body#/id"}},
        }
    )
    wf = {"workflowId": "fwd", "steps": steps}
    r = run(tmp_path, [arazzo(wf), full_docs()[1]])
    assert r.returncode == 1
    assert any("fwd" in line and SHAPE_MSG in line for line in r.stdout.splitlines())


def test_self_reference_does_not_chain(tmp_path):
    steps = three_steps(
        {
            0: {
                "outputs": {"x": "$response.body#/id"},
                "requestBody": {"payload": "$steps.s1.outputs.x"},
            }
        }
    )
    wf = {"workflowId": "selfref", "steps": steps}
    r = run(tmp_path, [arazzo(wf), full_docs()[1]])
    assert r.returncode == 1
    assert any(
        "selfref" in line and SHAPE_MSG in line for line in r.stdout.splitlines()
    )


def test_operation_path_counts_as_covered(tmp_path):
    wf = chained("j1", ["opA", "opA", "opA"])
    wf["steps"][1] = {
        "stepId": "s2",
        "operationPath": "{$sourceDescriptions.tmi.url}#/paths/~1c~1{id}/get",
        "parameters": [{"name": "id", "in": "path", "value": "x"}],
        "successCriteria": [{"condition": "$statusCode == 200"}],
    }
    r = run(tmp_path, [arazzo(wf)], exempt=[{"operationId": "opB", "reason": "x."}])
    assert r.returncode == 0, r.stdout + r.stderr


def set_criterion(wf, idx, condition):
    wf["steps"][idx]["successCriteria"] = [{"condition": condition}]
    return wf


def test_failure_only_operation_reports_no_success_path(tmp_path):
    wf = chained("j1", ["opA", "opB", "opC"])
    set_criterion(wf, 2, "$statusCode == 404")
    r = run(tmp_path, [arazzo(wf)])
    assert r.returncode == 1
    assert "opC" in r.stdout
    assert "no success-path step" in r.stdout
    assert "not covered or exempt" not in r.stdout


def test_unreferenced_operation_keeps_not_covered_message(tmp_path):
    docs = [arazzo(chained("j1", ["opA", "opA", "opC"]))]
    r = run(tmp_path, docs)
    assert "opB is not covered or exempt" in r.stdout
    assert "no success-path step" not in r.stdout


def test_status_disjunction_with_success_counts(tmp_path):
    wf = chained("j1", ["opA", "opB", "opC"])
    set_criterion(wf, 0, "$statusCode == 200 || $statusCode == 404")
    r = run(tmp_path, [arazzo(wf)])
    assert r.returncode == 0, r.stdout + r.stderr


def test_status_disjunction_all_failure_does_not_count(tmp_path):
    wf = chained("j1", ["opA", "opB", "opC"])
    set_criterion(wf, 2, "$statusCode == 404 || $statusCode == 404")
    r = run(tmp_path, [arazzo(wf)])
    assert r.returncode == 1
    assert "opC" in r.stdout and "no success-path step" in r.stdout


def test_redirect_step_counts(tmp_path):
    spec = json.loads(json.dumps(SPEC))
    spec["paths"]["/d"] = {
        "get": {"operationId": "opD", "responses": {"302": {}, "404": {}}}
    }
    wf = chained("j1", ["opA", "opB", "opC"])
    wf["steps"].append(step("s4", "opD", "302"))
    r = run(tmp_path, [arazzo(wf)], spec=spec)
    assert r.returncode == 0, r.stdout + r.stderr


def test_exempt_with_only_failure_steps_passes(tmp_path):
    wf = chained("j1", ["opA", "opB", "opC"])
    set_criterion(wf, 2, "$statusCode == 404")
    r = run(tmp_path, [arazzo(wf)], exempt=[{"operationId": "opC", "reason": "x."}])
    assert r.returncode == 0, r.stdout + r.stderr


def test_exempt_with_success_step_still_flagged(tmp_path):
    r = run(
        tmp_path,
        full_docs(),
        exempt=[{"operationId": "opC", "reason": "stale."}],
    )
    assert r.returncode == 1
    assert "opC: exempt but also covered" in r.stdout
