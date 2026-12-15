"""Live experiments R2 (adversarial solutions, #17) and R3 (self-revision, #16).

Protocol and pass thresholds: docs/long/research/00-protocol.md (fixed before these runs).
Uses the 10 problems that passed every check on 12/12; model-written programs run only in the
Docker sandbox.

Usage (from services/ai-service, live provider settings in the environment):
    uv run python -m evaluation.research_live adversarial
    uv run python -m evaluation.research_live revise
"""

import argparse
import asyncio
import copy
import difflib
import json
import os
import sys
import tempfile
import time
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from app.agents import AdversarialSolver, ProblemGenerator
from app.config import Settings
from app.llm_client import RetryPolicy
from app.main import _default_llm
from evaluation import checks, programs, sandbox, scoring
from evaluation.run import _error, git_state

HERE = Path(__file__).resolve().parent
SOURCE = HERE / "results" / "2026-12-12-google_gemini-3.8-flash-2" / "generate.jsonl"
REQUESTS = HERE / "generate" / "requests.json"
FAULTS = ("sample_output", "tier_time_limit", "reference_compile")
CONCURRENCY = 3


def load_problems() -> list[tuple[str, dict, dict]]:
    requests = {r["id"]: r["request"] for r in json.loads(REQUESTS.read_text(encoding="utf-8"))}
    items = []
    for line in SOURCE.read_text(encoding="utf-8").splitlines():
        rec = json.loads(line)
        if rec.get("response") and all(rec["checks"].get(c) for c in checks.CHECKS):
            items.append((rec["id"], requests[rec["id"]], rec["response"]))
    return items


# ---------- R2: adversarial solutions ----------

def run_programs(problem: dict, request: dict, solutions: list[dict]) -> list[dict]:
    """Samples, then the generated tests (4 tiers x seeds 1, 2) compared with the reference."""
    limit = request["time_limit_ms"]
    tiers = sorted(problem["subtask_tiers"], key=lambda t: t["tier"])
    with tempfile.TemporaryDirectory() as tmp:
        runner = sandbox.DockerRunner(Path(tmp))
        gen = runner.workdir / "generator.py"
        gen.write_text(problem["generator_code"], encoding="utf-8")
        gen.chmod(0o644)
        ref = runner.compile(problem["reference_solution_cpp"], "reference")
        tests = []
        for tier in tiers:
            for seed in checks.SEEDS:
                made = runner.run([runner.python, "-I", runner.path(gen), str(tier["max_n"]), str(seed)], b"",
                                  checks.GENERATOR_LIMIT_MS)
                expected = runner.run([ref], made.stdout, limit)
                tests.append({"tier": tier["tier"], "seed": seed, "input": made.stdout, "expected": expected.stdout})
        results = []
        for i, sol in enumerate(solutions):
            res: dict[str, Any] = {"kind": sol["kind"], "explanation": sol["explanation"]}
            try:
                binary = runner.compile(sol["code_cpp"], f"sol{i}")
            except programs.CompileError as exc:
                results.append(res | {"compiles": False, "note": str(exc)[-200:]})
                continue
            res["compiles"] = True
            samples = []
            for case in problem["sample_cases"]:
                run = runner.run([binary], case["input"].encode(), checks.SAMPLE_LIMIT_MS)
                samples.append(run.status == "OK" and programs.same_tokens(run.stdout, case["output"].encode()))
            res["passes_samples"] = all(samples)
            outcomes = []
            for t in tests:
                run = runner.run([binary], t["input"], limit)
                status = run.status if run.status != "OK" else (
                    "OK" if programs.same_tokens(run.stdout, t["expected"]) else "WA")
                outcomes.append({"tier": t["tier"], "seed": t["seed"], "status": status, "time_ms": run.time_ms})
            res["tests"] = outcomes
            res["killed"] = any(o["status"] != "OK" for o in outcomes)
            res["tle_largest_tier"] = any(o["status"] == "TLE" for o in outcomes if o["tier"] == tiers[-1]["tier"])
            results.append(res)
        return results


async def adversarial(llm, settings: Settings, out: Path) -> dict:
    agent = AdversarialSolver(llm, RetryPolicy(max_retries=settings.max_retries,
                                               base_backoff_ms=settings.base_backoff_ms), settings.generate_deadline_ms)
    sem = asyncio.Semaphore(CONCURRENCY)
    records: list[dict] = []

    async def one(pid: str, request: dict, problem: dict) -> None:
        async with sem:
            start = time.perf_counter()
            try:
                answer = await agent.run(problem, request["time_limit_ms"])
                rec: dict[str, Any] = {"id": pid, "outcome": "ok",
                                       "latency_ms": round((time.perf_counter() - start) * 1000),
                                       "solutions": await asyncio.to_thread(run_programs, problem, request,
                                                                            answer["solutions"]),
                                       "code": answer["solutions"]}
            except Exception as exc:  # recorded per problem
                rec = {"id": pid, "outcome": _error(exc)["code"], "error": _error(exc)}
            records.append(rec)
            _append(out / "adversarial.jsonl", rec)
            print(f"adversarial {pid:32} {rec['outcome']}", flush=True)

    await asyncio.gather(*(one(*item) for item in load_problems()))
    return summarize_adversarial(records)


def summarize_adversarial(records: list[dict]) -> dict:
    sols = [s for r in records if r["outcome"] == "ok" for s in r["solutions"]]
    by = {k: [s for s in sols if s["kind"] == k] for k in ("wrong", "slow", "correct")}
    valid = [s for s in by["wrong"] + by["slow"] if s.get("compiles") and s.get("passes_samples")]
    asked = 2 * len(records)  # failed calls count as invalid
    valid_slow = [s for s in by["slow"] if s.get("compiles") and s.get("passes_samples")]
    correct_ok = [s for s in by["correct"] if s.get("compiles") and s.get("passes_samples") and not s.get("killed")]
    res = {
        "problems": len(records),
        "answered": sum(r["outcome"] == "ok" for r in records),
        "adversarial_valid": scoring.rate(len(valid), asked),
        "kill_rate_all": scoring.rate(sum(s["killed"] for s in valid), len(valid)),
        "kill_rate_wrong": scoring.rate(sum(s["killed"] for s in valid if s["kind"] == "wrong"),
                                        sum(s["kind"] == "wrong" for s in valid)),
        "kill_rate_slow": scoring.rate(sum(s["killed"] for s in valid_slow), len(valid_slow)),
        "slow_tle_largest_tier": scoring.rate(sum(s["tle_largest_tier"] for s in valid_slow), len(valid_slow)),
        "correct_passes_all": scoring.rate(len(correct_ok), len(records)),
    }
    res["pass"] = {
        "adversarial_valid >= 70%": (res["adversarial_valid"]["pct"] or 0) >= 70,
        "slow TLE at largest tier >= 60% of valid slow": (res["slow_tle_largest_tier"]["pct"] or 0) >= 60,
        "correct control passes all tests on >= 8/10": len(correct_ok) >= 8,
    }
    return res


# ---------- R3: self-revision ----------

def inject(problem: dict, request: dict, fault: str) -> dict:
    bad = copy.deepcopy(problem)
    if fault == "sample_output":
        out = bad["sample_cases"][0]["output"]
        bad["sample_cases"][0]["output"] = "1\n" if out.strip() == "0" else "0\n"
    elif fault == "tier_time_limit":
        bad["subtask_tiers"][-1]["time_limit_ms"] = request["time_limit_ms"] * 2
    elif fault == "reference_compile":
        code = bad["reference_solution_cpp"]
        i = code.rfind(";")
        bad["reference_solution_cpp"] = code[:i] + code[i + 1:]
    return bad


def failing(result: dict) -> list[dict[str, str]]:
    notes = result.get("notes", {})
    return [{"check": c, "note": notes.get(c, "failed")} for c in checks.CHECKS if not result.get(c)]


async def revise(llm, settings: Settings, out: Path) -> dict:
    agent = ProblemGenerator(llm, RetryPolicy(max_retries=settings.max_retries,
                                              base_backoff_ms=settings.base_backoff_ms),
                             settings.generate_deadline_ms, language=settings.problem_language)
    sem = asyncio.Semaphore(CONCURRENCY)
    records: list[dict] = []

    async def one(pid: str, request: dict, problem: dict, fault: str) -> None:
        async with sem:
            bad = inject(problem, request, fault)
            before = await asyncio.to_thread(checks.check_problem, bad, request, sandbox.DockerRunner)
            failures = failing(before)
            rec: dict[str, Any] = {"id": pid, "fault": fault, "failed_before": [f["check"] for f in failures]}
            if not failures:
                rec["outcome"] = "fault_not_detected"
            else:
                start = time.perf_counter()
                try:
                    fixed = await agent.revise(request, bad, failures)
                    rec["latency_ms"] = round((time.perf_counter() - start) * 1000)
                    after = await asyncio.to_thread(checks.check_problem, fixed, request, sandbox.DockerRunner)
                    rec |= {
                        "outcome": "ok",
                        "checks_after": {c: after[c] for c in checks.CHECKS},
                        "notes_after": after.get("notes", {}),
                        "fixed": all(after[c] for c in checks.CHECKS),
                        "regressions": [c for c in checks.CHECKS if before[c] and not after[c]],
                        "title_kept": fixed["title"] == problem["title"],
                        "statement_similarity": round(difflib.SequenceMatcher(
                            None, problem["statement_md"], fixed["statement_md"]).ratio(), 3),
                        "response": fixed,
                    }
                except Exception as exc:  # recorded per case
                    rec |= {"outcome": _error(exc)["code"], "error": _error(exc), "fixed": False}
            records.append(rec)
            _append(out / "revise.jsonl", rec)
            print(f"revise {pid:32} {fault:18} {rec['outcome']} fixed={rec.get('fixed')}", flush=True)

    await asyncio.gather(*(one(pid, req, prob, fault) for pid, req, prob in load_problems() for fault in FAULTS))
    return summarize_revise(records)


def summarize_revise(records: list[dict]) -> dict:
    cases = [r for r in records if r["outcome"] != "fault_not_detected"]
    fixed = sum(bool(r.get("fixed")) for r in cases)
    regressed = sum(bool(r.get("regressions")) for r in cases)
    res: dict[str, Any] = {
        "cases": len(records),
        "fault_not_detected": len(records) - len(cases),
        "fixed": scoring.rate(fixed, len(cases)),
        "with_regression": scoring.rate(regressed, len(cases)),
        "by_fault": {f: scoring.rate(sum(bool(r.get("fixed")) for r in cases if r["fault"] == f),
                                     sum(r["fault"] == f for r in cases)) for f in FAULTS},
        "title_kept": scoring.rate(sum(bool(r.get("title_kept")) for r in cases), len(cases)),
    }
    res["pass"] = {"fixed >= 70%": (res["fixed"]["pct"] or 0) >= 70,
                   "regression <= 10%": (res["with_regression"]["pct"] or 0) <= 10}
    return res


# ---------- shared ----------

def _append(path: Path, rec: dict) -> None:
    with path.open("a", encoding="utf-8") as f:
        f.write(json.dumps(rec, ensure_ascii=False) + "\n")


async def main_async(task: str, out_base: Path) -> int:
    settings = Settings(internal_api_key=os.environ.get("INTERNAL_API_KEY") or "unused-by-evaluation")
    llm = _default_llm(settings)
    if settings.mock_ai:
        raise SystemExit("live experiment: set MOCK_AI=false")
    if reason := sandbox.docker_available():
        raise SystemExit(f"sandbox not ready: {reason}")
    out = out_base / f"{datetime.now(UTC):%Y-%m-%d}-research-{task}"
    out.mkdir(parents=True, exist_ok=False)
    conditions = {"task": task, "model_version": llm.model_version, "provider": settings.llm_provider,
                  "problem_language": settings.problem_language, "commit": git_state(),
                  "started_utc": datetime.now(UTC).isoformat(timespec="seconds"), "source": SOURCE.parent.name,
                  "concurrency": CONCURRENCY}
    try:
        summary = await (adversarial if task == "adversarial" else revise)(llm, settings, out)
    finally:
        if hasattr(llm, "aclose"):
            await llm.aclose()
    conditions["finished_utc"] = datetime.now(UTC).isoformat(timespec="seconds")
    (out / "summary.json").write_text(json.dumps({"conditions": conditions, "result": summary}, indent=2,
                                                 ensure_ascii=False) + "\n", encoding="utf-8")
    print(json.dumps(summary, indent=1))
    print(f"\nwrote {out}")
    return 0


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Live research experiments R2/R3")
    parser.add_argument("task", choices=("adversarial", "revise"))
    parser.add_argument("--out", default=str(HERE / "results"))
    args = parser.parse_args(argv)
    return asyncio.run(main_async(args.task, Path(args.out)))


if __name__ == "__main__":
    sys.exit(main())
