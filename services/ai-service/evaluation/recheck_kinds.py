"""Re-run the sandbox part of R9/R9b on the stored problems and programs (no model call).

Usage (from services/ai-service): uv run python -m evaluation.recheck_kinds <results dir> [...]
Writes recheck.jsonl next to kinds.jsonl and prints one line per any_valid problem. Exploratory:
the stored problems were chosen before the sandbox change, so this is not a new measurement.
"""

import argparse
import json
from pathlib import Path

from evaluation import checks, research_live, sandbox


def recheck(rec: dict) -> dict:
    request = research_live.r9_request(rec)
    problem = rec["problem"]
    result = checks.check_problem(problem, request, sandbox.DockerRunner)
    out = {"id": rec["id"], "before_passes_checks": rec.get("passes_checks"),
           "passes_checks": research_live._passes(result),
           "failed": [f["check"] for f in research_live.failing(result)], "notes": result.get("notes", {})}
    if rec.get("code") and out["passes_checks"]:
        out["solutions"] = research_live.run_programs(problem, request, rec["code"])
    return out


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("results", nargs="+", type=Path)
    args = parser.parse_args(argv)
    for folder in args.results:
        records = [json.loads(line) for line in (folder / "kinds.jsonl").read_text(encoding="utf-8").splitlines()]
        with (folder / "recheck.jsonl").open("w", encoding="utf-8") as f:
            for rec in records:
                if rec.get("output_kind") != "any_valid":
                    continue
                res = recheck(rec)
                f.write(json.dumps(res, ensure_ascii=False) + "\n")
                sols = res.get("solutions") or []
                print(f"{folder.name} {res['id']:32} checks {res['before_passes_checks']}->{res['passes_checks']} "
                      f"{[(s['kind'], s.get('killed')) for s in sols]} {res['failed']}", flush=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
