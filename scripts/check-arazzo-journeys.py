#!/usr/bin/env -S uv run
# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml"]
# ///
"""Self-check api-schema/tmi-journeys.arazzo.yaml against api-schema/tmi-openapi.json.

Checks that every operationId resolves, every dependsOn names an emitted workflow,
every $steps/$workflows/$inputs reference resolves, every path parameter is bound,
every $statusCode criterion (2xx and 4xx) is declared for its operation, and every
asserted error code is in the Error.error enum.

Usage: uv run scripts/check-arazzo-journeys.py [arazzo.yaml] [openapi.json]
"""

import json
import pathlib
import re
import sys

import yaml

ROOT = pathlib.Path(__file__).resolve().parent.parent
ARAZZO = (
    pathlib.Path(sys.argv[1])
    if len(sys.argv) > 1
    else ROOT / "api-schema" / "tmi-journeys.arazzo.yaml"
)
SPEC = (
    pathlib.Path(sys.argv[2])
    if len(sys.argv) > 2
    else ROOT / "api-schema" / "tmi-openapi.json"
)

doc = yaml.safe_load(ARAZZO.read_text())
spec = json.loads(SPEC.read_text())
ops = {}
for pth, item in spec["paths"].items():
    for m, o in item.items():
        if isinstance(o, dict) and "operationId" in o:
            ops[o["operationId"]] = {
                "codes": set(o["responses"]),
                "method": m,
                "path": pth,
            }

errors = []
ERRCODES = set(spec["components"]["schemas"]["Error"]["properties"]["error"]["enum"])
n4xx = 0
ids = [w["workflowId"] for w in doc["workflows"]]
if len(ids) != len(set(ids)):
    errors.append("duplicate workflowId")
for i in ids:
    if not re.fullmatch(r"[A-Za-z0-9_-]+", i):
        errors.append(f"bad workflowId {i}")
wmap = {w["workflowId"]: w for w in doc["workflows"]}
EXPR = re.compile(
    r"\$(steps|workflows|inputs)\.([A-Za-z0-9_-]+)(?:\.outputs\.([A-Za-z0-9_-]+))?"
)
nsteps = 0


def walk(x):
    if isinstance(x, dict):
        for v in x.values():
            yield from walk(v)
    elif isinstance(x, list):
        for v in x:
            yield from walk(v)
    elif isinstance(x, str):
        yield x


for w in doc["workflows"]:
    wid = w["workflowId"]
    for d in w.get("dependsOn", []):
        if d not in wmap:
            errors.append(f"{wid}: dependsOn {d} not emitted")
    inputs = set(w.get("inputs", {}).get("properties", {}))
    seen = {}
    sids = [s["stepId"] for s in w["steps"]]
    if len(sids) != len(set(sids)):
        errors.append(f"{wid}: duplicate stepId")
    for s in w["steps"]:
        nsteps += 1
        sid = s["stepId"]
        oid = s.get("operationId")
        if oid not in ops:
            errors.append(f"{wid}/{sid}: operationId {oid} not in spec")
            continue
        for strv in walk({k: v for k, v in s.items() if k != "description"}):
            for kind, a, b in EXPR.findall(strv):
                if kind == "inputs":
                    if a not in inputs:
                        errors.append(f"{wid}/{sid}: $inputs.{a} undefined")
                elif kind == "steps":
                    if a not in seen:
                        errors.append(f"{wid}/{sid}: $steps.{a} not defined before use")
                    elif not b or b not in seen[a]:
                        errors.append(f"{wid}/{sid}: $steps.{a}.outputs.{b} undefined")
                elif kind == "workflows":
                    if a not in w.get("dependsOn", []):
                        errors.append(f"{wid}/{sid}: $workflows.{a} not in dependsOn")
                    elif not b or b not in wmap[a].get("outputs", {}):
                        errors.append(
                            f"{wid}/{sid}: $workflows.{a}.outputs.{b} undefined"
                        )
        crit = s.get("successCriteria") or []
        if not crit:
            errors.append(f"{wid}/{sid}: no successCriteria")
        for c in crit:
            for code in re.findall(r"\$statusCode\s*==\s*(\d+)", c["condition"]):
                if code not in ops[oid]["codes"]:
                    errors.append(
                        "{}/{}: status {} not declared for {} (declared {})".format(
                            wid, sid, code, oid, sorted(ops[oid]["codes"])
                        )
                    )
        for c in crit:
            for code in re.findall(r"\$statusCode\s*==\s*(4\d\d)", c["condition"]):
                n4xx += 1
            for ec in re.findall(r"#/error\s*==\s*'([^']+)'", c["condition"]):
                if ec not in ERRCODES:
                    errors.append(
                        f"{wid}/{sid}: error code {ec} not in Error.error enum"
                    )
        if not any("$statusCode" in c["condition"] for c in crit):
            errors.append(f"{wid}/{sid}: no $statusCode criterion")
        # path params present
        need = set(re.findall(r"\{(\w+)\}", ops[oid]["path"]))
        have = {p["name"] for p in s.get("parameters", []) if p["in"] == "path"}
        if need - have:
            errors.append(f"{wid}/{sid}: missing path params {sorted(need - have)}")
        seen[sid] = set(s.get("outputs", {}))
    for name, expr in (w.get("outputs") or {}).items():
        for kind, a, b in EXPR.findall(expr):
            if kind == "steps" and (a not in seen or b not in seen[a]):
                errors.append(f"{wid}: output {name} refs undefined step output")
            if kind == "workflows" and (
                a not in w.get("dependsOn", []) or b not in wmap[a].get("outputs", {})
            ):
                errors.append(f"{wid}: output {name} refs undefined workflow output")
assert doc["arazzo"] == "1.0.1"
assert doc["sourceDescriptions"] == [
    {"name": "tmi", "url": "./tmi-openapi.json", "type": "openapi"}
]
print(f"workflows={len(ids)} steps={nsteps} 4xx_criteria={n4xx} errors={len(errors)}")
for e in errors:
    print("ERROR", e)
sys.exit(1 if errors else 0)
