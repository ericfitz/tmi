#!/usr/bin/env -S uv run
# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml"]
# ///
"""Self-check the journey Arazzo files against api-schema/tmi-openapi.json.

Per file: every operationId resolves, every dependsOn names an emitted workflow,
every $steps/$workflows/$inputs reference resolves, every path parameter is bound,
every $statusCode criterion (2xx and 4xx) is declared for its operation, and every
asserted error code is in the Error.error enum.

Journey shape: every workflow whose workflowId does not end in "-failure-paths"
has at least 3 steps and at least one step that uses $steps.<id>.outputs.<name>
produced by an earlier step.

Exempt list (api-schema/arazzo-coverage-exempt.yaml): every entry names an
operation that exists in the spec, has a reason, and has no success-path step.

Coverage: every spec operation has a success-path step in some file, or is exempt.
A success-path step asserts a 2xx or 3xx status (`$statusCode == 2xx/3xx`, alone or
in a disjunction); steps asserting only 4xx/5xx do not make an operation covered.

Usage: uv run scripts/check-arazzo-journeys.py [--files A.yaml ...] [--spec PATH]
           [--exempt PATH] [--skip-coverage | --uncovered]
"""

import argparse
import json
import pathlib
import re
import sys

import yaml

ROOT = pathlib.Path(__file__).resolve().parent.parent
API = ROOT / "api-schema"
DEFAULT_FILES = [
    API / "tmi-journeys.arazzo.yaml",
    API / "tmi-additional-journeys.arazzo.yaml",
]
DEFAULT_SPEC = API / "tmi-openapi.json"
DEFAULT_EXEMPT = API / "arazzo-coverage-exempt.yaml"

EXPR = re.compile(
    r"\$(steps|workflows|inputs)\.([A-Za-z0-9_-]+)(?:\.outputs\.([A-Za-z0-9_-]+))?"
)
FAILURE_SUFFIX = "-failure-paths"
MIN_JOURNEY_STEPS = 3


def walk(x):
    if isinstance(x, dict):
        for v in x.values():
            yield from walk(v)
    elif isinstance(x, list):
        for v in x:
            yield from walk(v)
    elif isinstance(x, str):
        yield x


def load_spec_ops(spec):
    ops = {}
    for pth, item in spec["paths"].items():
        for m, o in item.items():
            if isinstance(o, dict) and "operationId" in o:
                ops[o["operationId"]] = {
                    "codes": set(o["responses"]),
                    "method": m,
                    "path": pth,
                }
    return ops


def resolve_step_op(step, ops):
    """Return the operationId a step targets (operationId or operationPath), or None."""
    oid = step.get("operationId")
    if oid is not None:
        return oid
    opath = step.get("operationPath")
    if isinstance(opath, str) and "#/paths/" in opath:
        pointer = opath.split("#/paths/", 1)[1]
        escaped_path, _, method = pointer.rpartition("/")
        pth = escaped_path.replace("~1", "/").replace("~0", "~")
        for name, info in ops.items():
            if info["path"] == pth and info["method"] == method:
                return name
    return None


def is_success_step(step):
    """True when a success criterion asserts at least one 2xx or 3xx status."""
    for c in step.get("successCriteria") or []:
        cond = c.get("condition", "") if isinstance(c, dict) else ""
        for code in re.findall(r"\$statusCode\s*==\s*(\d+)", cond):
            if code[0] in "23":
                return True
    return False


def check_journey_shape(doc, label):
    findings = []
    for w in doc.get("workflows", []):
        wid = w["workflowId"]
        if wid.endswith(FAILURE_SUFFIX):
            continue
        steps = w.get("steps", [])
        if len(steps) < MIN_JOURNEY_STEPS:
            findings.append(
                f"{label}: {wid}: journey has {len(steps)} steps, "
                f"needs at least {MIN_JOURNEY_STEPS}"
            )
        earlier = set()
        chained = False
        for s in steps:
            body = {k: v for k, v in s.items() if k != "description"}
            for strv in walk(body):
                for kind, a, b in EXPR.findall(strv):
                    if kind == "steps" and b and a in earlier:
                        chained = True
            earlier.add(s["stepId"])
        if not chained:
            findings.append(
                f"{label}: {wid}: no step uses $steps.<id>.outputs.<name> "
                "from an earlier step"
            )
    return findings


def check_doc(doc, path, ops, errcodes):
    """Per-file checks.

    Returns (findings, referenced_operationIds, success_operationIds, n_steps, n_4xx).
    """
    label = str(path)
    errors = []
    covered = set()
    success = set()
    n4xx = 0
    nsteps = 0
    if not isinstance(doc, dict) or "workflows" not in doc:
        return (
            [f"{label}: not an Arazzo document (no workflows)"],
            covered,
            success,
            0,
            0,
        )
    if doc.get("arazzo") != "1.0.1":
        errors.append(f"{label}: arazzo version is not 1.0.1")
    if doc.get("sourceDescriptions") != [
        {"name": "tmi", "url": "./tmi-openapi.json", "type": "openapi"}
    ]:
        errors.append(f"{label}: unexpected sourceDescriptions")
    ids = [w["workflowId"] for w in doc["workflows"]]
    if len(ids) != len(set(ids)):
        errors.append(f"{label}: duplicate workflowId")
    for i in ids:
        if not re.fullmatch(r"[A-Za-z0-9_-]+", i):
            errors.append(f"{label}: bad workflowId {i}")
    wmap = {w["workflowId"]: w for w in doc["workflows"]}

    for w in doc["workflows"]:
        wid = w["workflowId"]
        for d in w.get("dependsOn", []):
            if d not in wmap:
                errors.append(f"{label}: {wid}: dependsOn {d} not emitted")
        inputs = set(w.get("inputs", {}).get("properties", {}))
        seen = {}
        sids = [s["stepId"] for s in w["steps"]]
        if len(sids) != len(set(sids)):
            errors.append(f"{label}: {wid}: duplicate stepId")
        for s in w["steps"]:
            nsteps += 1
            sid = s["stepId"]
            oid = resolve_step_op(s, ops)
            if oid not in ops:
                errors.append(f"{label}: {wid}/{sid}: operationId {oid} not in spec")
                continue
            covered.add(oid)
            if is_success_step(s):
                success.add(oid)
            for strv in walk({k: v for k, v in s.items() if k != "description"}):
                for kind, a, b in EXPR.findall(strv):
                    if kind == "inputs":
                        if a not in inputs:
                            errors.append(
                                f"{label}: {wid}/{sid}: $inputs.{a} undefined"
                            )
                    elif kind == "steps":
                        if a not in seen:
                            errors.append(
                                f"{label}: {wid}/{sid}: $steps.{a} not defined before use"
                            )
                        elif not b or b not in seen[a]:
                            errors.append(
                                f"{label}: {wid}/{sid}: $steps.{a}.outputs.{b} undefined"
                            )
                    elif kind == "workflows":
                        if a not in w.get("dependsOn", []):
                            errors.append(
                                f"{label}: {wid}/{sid}: $workflows.{a} not in dependsOn"
                            )
                        elif not b or b not in wmap[a].get("outputs", {}):
                            errors.append(
                                f"{label}: {wid}/{sid}: "
                                f"$workflows.{a}.outputs.{b} undefined"
                            )
            crit = s.get("successCriteria") or []
            if not crit:
                errors.append(f"{label}: {wid}/{sid}: no successCriteria")
            for c in crit:
                for code in re.findall(r"\$statusCode\s*==\s*(\d+)", c["condition"]):
                    if code not in ops[oid]["codes"]:
                        errors.append(
                            "{}: {}/{}: status {} not declared for {} (declared {})".format(
                                label, wid, sid, code, oid, sorted(ops[oid]["codes"])
                            )
                        )
            for c in crit:
                for code in re.findall(r"\$statusCode\s*==\s*(4\d\d)", c["condition"]):
                    n4xx += 1
                for ec in re.findall(r"#/error\s*==\s*'([^']+)'", c["condition"]):
                    if ec not in errcodes:
                        errors.append(
                            f"{label}: {wid}/{sid}: error code {ec} not in Error.error enum"
                        )
            if not any("$statusCode" in c["condition"] for c in crit):
                errors.append(f"{label}: {wid}/{sid}: no $statusCode criterion")
            need = set(re.findall(r"\{(\w+)\}", ops[oid]["path"]))
            have = {p["name"] for p in s.get("parameters", []) if p["in"] == "path"}
            if need - have:
                errors.append(
                    f"{label}: {wid}/{sid}: missing path params {sorted(need - have)}"
                )
            seen[sid] = set(s.get("outputs", {}))
        for name, expr in (w.get("outputs") or {}).items():
            for kind, a, b in EXPR.findall(expr):
                if kind == "steps" and (a not in seen or b not in seen[a]):
                    errors.append(
                        f"{label}: {wid}: output {name} refs undefined step output"
                    )
                if kind == "workflows" and (
                    a not in w.get("dependsOn", [])
                    or b not in wmap[a].get("outputs", {})
                ):
                    errors.append(
                        f"{label}: {wid}: output {name} refs undefined workflow output"
                    )
    errors.extend(check_journey_shape(doc, label))
    return errors, covered, success, nsteps, n4xx


def load_exempt(path):
    """Return (entries, findings). Entries are dicts from the exempt file."""
    if not path.exists():
        return [], [f"{path}: exempt file not found"]
    data = yaml.safe_load(path.read_text()) or {}
    entries = data.get("exempt") if isinstance(data, dict) else None
    if not isinstance(entries, list):
        return [], [f"{path}: expected a top-level 'exempt' list"]
    return entries, []


def check_exempt(entries, path, ops, covered):
    findings = []
    seen = set()
    for e in entries:
        oid = e.get("operationId") if isinstance(e, dict) else None
        if not oid:
            findings.append(f"{path}: exempt entry without operationId: {e!r}")
            continue
        if oid in seen:
            findings.append(f"{path}: {oid}: duplicate exempt entry")
        seen.add(oid)
        if oid not in ops:
            findings.append(f"{path}: {oid}: exempt operationId not in spec")
        if not str(e.get("reason") or "").strip():
            findings.append(f"{path}: {oid}: exempt entry has no reason")
        if oid in covered:
            findings.append(
                f"{path}: {oid}: exempt but also covered by a success-path step"
            )
    return findings


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--files", nargs="+", type=pathlib.Path, default=DEFAULT_FILES)
    ap.add_argument("--spec", type=pathlib.Path, default=DEFAULT_SPEC)
    ap.add_argument("--exempt", type=pathlib.Path, default=DEFAULT_EXEMPT)
    mode = ap.add_mutually_exclusive_group()
    mode.add_argument("--skip-coverage", action="store_true")
    mode.add_argument("--uncovered", action="store_true")
    args = ap.parse_args(argv)

    spec = json.loads(args.spec.read_text())
    ops = load_spec_ops(spec)
    errcodes = set(
        spec["components"]["schemas"]["Error"]["properties"]["error"]["enum"]
    )
    entries, findings = load_exempt(args.exempt)
    exempt_ids = {
        e["operationId"]
        for e in entries
        if isinstance(e, dict) and e.get("operationId")
    }

    covered = set()
    success = set()
    nsteps = nworkflows = n4xx = 0
    for path in args.files:
        if not path.exists():
            findings.append(f"{path}: file not found")
            continue
        try:
            doc = yaml.safe_load(path.read_text())
        except yaml.YAMLError as exc:
            findings.append(f"{path}: invalid YAML: {exc}")
            continue
        f, c, sc, ns, n4 = check_doc(doc, path, ops, errcodes)
        findings.extend(f)
        covered |= c
        success |= sc
        nsteps += ns
        n4xx += n4
        nworkflows += len(doc.get("workflows", [])) if isinstance(doc, dict) else 0

    uncovered = sorted(set(ops) - success - exempt_ids)
    if args.uncovered:
        for oid in uncovered:
            print(oid)
        return 0

    findings.extend(check_exempt(entries, args.exempt, ops, success))
    if not args.skip_coverage:
        for oid in uncovered:
            if oid in covered:
                findings.append(f"coverage: operation {oid} has no success-path step")
            else:
                findings.append(f"coverage: operation {oid} is not covered or exempt")

    print(
        f"workflows={nworkflows} steps={nsteps} 4xx_criteria={n4xx} "
        f"covered={len(success)} errors={len(findings)}"
    )
    for e in findings:
        print("ERROR", e)
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main())
