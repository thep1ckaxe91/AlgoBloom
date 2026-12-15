"""Live experiments R2 (adversarial solutions, #17) and R3 (self-revision, #16).

Protocol and pass thresholds: docs/long/research/00-protocol.md (fixed before these runs).
Uses the 10 problems that passed every check on 12/12; model-written programs run only in the
Docker sandbox.

R7 (extreme tests) and R8 (natural failures): docs/long/research/02-protocol-bo-sung.md.

Usage (from services/ai-service, live provider settings in the environment):
    uv run python -m evaluation.research_live adversarial
    uv run python -m evaluation.research_live revise
    uv run python -m evaluation.research_live extreme
    uv run python -m evaluation.research_live natural
    uv run python -m evaluation.research_live kinds
R9 (output kinds and the checker): docs/long/research/04-protocol-r9.md.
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
from evaluation import checks, outputs, programs, sandbox, scoring
from evaluation.run import _error, git_state

HERE = Path(__file__).resolve().parent
SOURCE = HERE / "results" / "2026-12-12-google_gemini-3.8-flash-2" / "generate.jsonl"
REQUESTS = HERE / "generate" / "requests.json"
HARD_REQUESTS = HERE / "generate" / "requests-hard.json"
R9_REQUESTS = HERE / "generate" / "requests-r9.json"
R9B_REQUESTS = HERE / "generate" / "requests-r9b.json"
R9C_REQUESTS = HERE / "generate" / "requests-r9c.json"
ALL_KINDS = list(outputs.KINDS)
MAX_REVISIONS = 2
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

def _verdict(verdict: outputs.Verdict) -> str:
    """OK, WA, or CF when the problem's checker itself failed."""
    return "CF" if verdict.failure else ("OK" if verdict.accepted else "WA")


def run_programs(problem: dict, request: dict, solutions: list[dict]) -> list[dict]:
    """Samples, then the generated tests (4 tiers x seeds 1, 2), graded by the problem's output_kind."""
    limit = request["time_limit_ms"]
    tiers = sorted(problem["subtask_tiers"], key=lambda t: t["tier"])
    with tempfile.TemporaryDirectory() as tmp:
        runner = sandbox.DockerRunner(Path(tmp))
        gen = runner.workdir / "generator.py"
        gen.write_text(problem["generator_code"], encoding="utf-8")
        gen.chmod(0o644)
        ref = runner.compile(problem["reference_solution_cpp"], "reference")
        grader = outputs.Grader(problem, runner)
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
                given = case["input"].encode()
                run = runner.run([binary], given, checks.SAMPLE_LIMIT_MS)
                samples.append(run.status == "OK" and grader.check(given, run.stdout, case["output"].encode()).accepted)
            res["passes_samples"] = all(samples)
            outcomes = []
            for t in tests:
                run = runner.run([binary], t["input"], limit)
                status = run.status if run.status != "OK" else _verdict(grader.check(t["input"], run.stdout,
                                                                                     t["expected"]))
                outcome = {"tier": t["tier"], "seed": t["seed"], "status": status, "time_ms": run.time_ms}
                if grader.kind != "exact" and run.status == "OK":  # what token comparison would have said
                    outcome["exact"] = "OK" if programs.same_tokens(run.stdout, t["expected"]) else "WA"
                outcomes.append(outcome)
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
    return [{"check": c, "note": notes.get(c, "failed")} for c in checks.applicable(result) if not result.get(c)]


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


# ---------- R7: extreme tests, R8: natural failures ----------

def _requests(path: Path) -> list[tuple[str, dict]]:
    return [(r["id"], r["request"]) for r in json.loads(path.read_text(encoding="utf-8")) if not r.get("probe")]


def _passes(result: dict) -> bool:
    return all(result.get(c) for c in checks.applicable(result))


async def extreme(llm, settings: Settings, out: Path) -> dict:
    """Generate the 10 standard requests with the current prompt, then R2 on those that pass."""
    policy = RetryPolicy(max_retries=settings.max_retries, base_backoff_ms=settings.base_backoff_ms)
    generator = ProblemGenerator(llm, policy, settings.generate_deadline_ms, language=settings.problem_language)
    adversary = AdversarialSolver(llm, policy, settings.generate_deadline_ms)
    sem = asyncio.Semaphore(CONCURRENCY)
    records: list[dict] = []

    async def one(pid: str, request: dict) -> None:
        async with sem:
            rec: dict[str, Any] = {"id": pid}
            try:
                problem = await generator.run(request)
                result = await asyncio.to_thread(checks.check_problem, problem, request, sandbox.DockerRunner)
                rec |= {"checks": {c: result[c] for c in checks.applicable(result)}, "notes": result.get("notes", {}),
                        "passes_checks": _passes(result), "problem": problem}
                if rec["passes_checks"]:
                    answer = await adversary.run(problem, request["time_limit_ms"])
                    rec["solutions"] = await asyncio.to_thread(run_programs, problem, request, answer["solutions"])
                    rec["code"] = answer["solutions"]
                rec["outcome"] = "ok"
            except Exception as exc:  # recorded per request
                rec |= {"outcome": _error(exc)["code"], "error": _error(exc), "passes_checks": False}
            records.append(rec)
            _append(out / "extreme.jsonl", rec)
            print(f"extreme {pid:32} {rec['outcome']} checks={rec.get('passes_checks')}", flush=True)

    await asyncio.gather(*(one(pid, req) for pid, req in _requests(REQUESTS)))
    return summarize_extreme(records)


def summarize_extreme(records: list[dict]) -> dict:
    checked = [r for r in records if r.get("solutions") is not None]
    adv = summarize_adversarial([{"outcome": "ok", "solutions": r["solutions"]} for r in checked])
    wrong_valid = [s for r in checked for s in r["solutions"]
                   if s["kind"] == "wrong" and s.get("compiles") and s.get("passes_samples")]
    correct_ok = sum(any(s["kind"] == "correct" and s.get("compiles") and s.get("passes_samples")
                         and not s.get("killed") for s in r["solutions"]) for r in checked)
    res = {
        "requests": len(records),
        "passes_checks": scoring.rate(sum(bool(r.get("passes_checks")) for r in records), len(records)),
        "adversarial_runs": len(checked),
        "wrong_killed": scoring.rate(sum(s["killed"] for s in wrong_valid), len(wrong_valid)),
        "correct_passes_all": scoring.rate(correct_ok, len(checked)),
        "adversarial": adv,
        "baseline_r2_wrong_killed": "6/9 (2026-12-14-research-adversarial)",
    }
    res["pass"] = {
        "passes all 7 checks >= 9/10": sum(bool(r.get("passes_checks")) for r in records) >= 9,
        "valid wrong programs killed >= 85%": (res["wrong_killed"]["pct"] or 0) >= 85,
        "correct control passes all tests >= 80% of runs": (res["correct_passes_all"]["pct"] or 0) >= 80,
    }
    return res


async def natural(llm, settings: Settings, out: Path, requests: Path = HARD_REQUESTS) -> dict:
    """Hard requests; revise natural check failures up to MAX_REVISIONS times."""
    generator = ProblemGenerator(llm, RetryPolicy(max_retries=settings.max_retries,
                                                  base_backoff_ms=settings.base_backoff_ms),
                                 settings.generate_deadline_ms, language=settings.problem_language)
    sem = asyncio.Semaphore(CONCURRENCY)
    records: list[dict] = []

    async def one(pid: str, request: dict) -> None:
        async with sem:
            rec: dict[str, Any] = {"id": pid, "attempts": []}
            try:
                problem = await generator.run(request)
                result = await asyncio.to_thread(checks.check_problem, problem, request, sandbox.DockerRunner)
                rec |= {"outcome": "ok", "failed_first": [f["check"] for f in failing(result)],
                        "notes_first": result.get("notes", {})}
                attempt = 0
                while not _passes(result) and attempt < MAX_REVISIONS:
                    attempt += 1
                    try:
                        problem = await generator.revise(request, problem, failing(result))
                    except Exception as exc:  # a failed revision call ends the loop
                        rec["attempts"].append({"attempt": attempt, "error": _error(exc)})
                        break
                    result = await asyncio.to_thread(checks.check_problem, problem, request, sandbox.DockerRunner)
                    rec["attempts"].append({"attempt": attempt, "failed": [f["check"] for f in failing(result)],
                                            "notes": result.get("notes", {})})
                rec["passes_final"] = _passes(result)
                rec["problem"] = problem
            except Exception as exc:  # generate itself failed: nothing to revise
                rec |= {"outcome": _error(exc)["code"], "error": _error(exc)}
            records.append(rec)
            _append(out / "natural.jsonl", rec)
            print(f"natural {pid:32} {rec['outcome']} first={rec.get('failed_first')} "
                  f"revisions={len(rec['attempts'])} final={rec.get('passes_final')}", flush=True)

    await asyncio.gather(*(one(pid, req) for pid, req in _requests(requests)))
    return summarize_natural(records)


def summarize_natural(records: list[dict]) -> dict:
    answered = [r for r in records if r["outcome"] == "ok"]
    failed = [r for r in answered if r["failed_first"]]
    fixed = [r for r in failed if r.get("passes_final")]
    res = {
        "requests": len(records),
        "not_revisable": {r["id"]: r["outcome"] for r in records if r["outcome"] != "ok"},
        "passed_first_time": len(answered) - len(failed),
        "natural_failures": len(failed),
        "fixed_within_2": scoring.rate(len(fixed), len(failed)),
        "fixed_on_attempt": {a: sum(len(r["attempts"]) == a for r in fixed) for a in (1, 2)},
    }
    if len(failed) < 3:
        res["verdict"] = "INCONCLUSIVE (fewer than 3 natural failures)"
    else:
        res["verdict"] = "PASS" if 2 * len(fixed) >= len(failed) else "FAIL"
    return res


# ---------- R9: output kinds and the checker ----------

def r9_request(rec: dict) -> dict:
    """The request a stored R9/R9b record was generated for."""
    for path in (R9_REQUESTS, R9B_REQUESTS, R9C_REQUESTS, REQUESTS):
        for item in json.loads(path.read_text(encoding="utf-8")):
            if item["id"] == rec["id"]:
                kinds = {"output_kinds": ALL_KINDS} if rec.get("arm") == "B" else {}
                return item["request"] | kinds
    raise KeyError(rec["id"])


def r9_plan(requests: Path | None = None) -> list[tuple[str, str, str, dict]]:
    """(arm, id, group, request). A: exact only (default); B: all kinds allowed; C: standard requests.

    With a request file (R9b): arm B only, every request with all kinds allowed.
    """
    if requests is not None:
        items = json.loads(requests.read_text(encoding="utf-8"))
        return [("B", r["id"], r["group"], r["request"] | {"output_kinds": ALL_KINDS}) for r in items]
    items = json.loads(R9_REQUESTS.read_text(encoding="utf-8"))
    plan = [("A", r["id"], r["group"], r["request"]) for r in items if r["group"] == "multi"]
    plan += [("B", r["id"], r["group"], r["request"] | {"output_kinds": ALL_KINDS}) for r in items]
    plan += [("C", pid, "standard", req) for pid, req in _requests(REQUESTS)]
    return plan


async def kinds(llm, settings: Settings, out: Path, requests: Path | None = None) -> dict:
    policy = RetryPolicy(max_retries=settings.max_retries, base_backoff_ms=settings.base_backoff_ms)
    generator = ProblemGenerator(llm, policy, settings.generate_deadline_ms, language=settings.problem_language)
    adversary = AdversarialSolver(llm, policy, settings.generate_deadline_ms)
    sem = asyncio.Semaphore(CONCURRENCY)
    records: list[dict] = []

    async def one(arm: str, pid: str, group: str, request: dict) -> None:
        async with sem:
            rec: dict[str, Any] = {"arm": arm, "id": pid, "group": group}
            try:
                problem = await generator.run(request)
                result = await asyncio.to_thread(checks.check_problem, problem, request, sandbox.DockerRunner)
                rec |= {"outcome": "ok", "output_kind": outputs.kind_of(problem),
                        "checks": {c: result[c] for c in checks.applicable(result)},
                        "notes": result.get("notes", {}), "passes_checks": _passes(result), "problem": problem}
                if arm != "C" and rec["passes_checks"]:
                    answer = await adversary.run(problem, request["time_limit_ms"])
                    rec["solutions"] = await asyncio.to_thread(run_programs, problem, request, answer["solutions"])
                    rec["code"] = answer["solutions"]
                elif arm == "B" and rec["output_kind"] == "any_valid" and failing(result):
                    rec["revision"] = await _revise_once(generator, request, problem, result)
            except Exception as exc:  # recorded per request
                rec |= {"outcome": _error(exc)["code"], "error": _error(exc), "passes_checks": False}
            records.append(rec)
            _append(out / "kinds.jsonl", rec)
            print(f"kinds {arm} {pid:30} {rec['outcome']} kind={rec.get('output_kind')} "
                  f"checks={rec.get('passes_checks')}", flush=True)

    await asyncio.gather(*(one(*item) for item in r9_plan(requests)))
    return summarize_kinds(records)


async def _revise_once(generator: ProblemGenerator, request: dict, problem: dict, result: dict) -> dict:
    """Secondary R9 measure: one revision for an any_valid problem that failed its checks."""
    try:
        revised = await generator.revise(request, problem, failing(result))
    except Exception as exc:  # recorded, not raised
        return {"error": _error(exc)}
    after = await asyncio.to_thread(checks.check_problem, revised, request, sandbox.DockerRunner)
    return {"output_kind": outputs.kind_of(revised), "passes_checks": _passes(after),
            "failed": [f["check"] for f in failing(after)]}


def _correct_accepted(rec: dict) -> bool:
    return any(s["kind"] == "correct" and s.get("compiles") and s.get("passes_samples") and not s.get("killed")
               for s in rec.get("solutions", []))


def _wrong_rejected(rec: dict) -> bool:
    """Every wrong program that compiles and passes the samples fails some test (vacuous if none)."""
    return all(s.get("killed") for s in rec.get("solutions", [])
               if s["kind"] == "wrong" and s.get("compiles") and s.get("passes_samples"))


def _correct_failure(rec: dict) -> str | None:
    """Why the correct program was not accepted: 'checker' (WA/CF on a test it ran), 'program' (it
    did not compile, failed a sample, or crashed / timed out), or None when it was accepted."""
    if not rec.get("solutions") or _correct_accepted(rec):
        return None
    sol = next((s for s in rec["solutions"] if s["kind"] == "correct"), None)
    if sol and any(t["status"] in ("WA", "CF") for t in sol.get("tests", [])):
        return "checker"
    return "program"


def _wrong_rejected_or_unreached(rec: dict) -> bool:
    """R9c condition 4: each valid wrong program fails some test, or prints the reference's output on
    every test (the tests never reach its bug: test strength, not the checker). A wrong program whose
    output differs from the reference's and is accepted still counts against the checker."""
    for s in rec.get("solutions", []):
        if s["kind"] != "wrong" or not (s.get("compiles") and s.get("passes_samples")) or s.get("killed"):
            continue
        if any(t.get("exact") == "WA" for t in s.get("tests", [])):
            return False
    return True


def _unreached(rec: dict) -> bool:
    return _wrong_rejected_or_unreached(rec) and not _wrong_rejected(rec)


def _exact_would_reject_correct(rec: dict) -> bool:
    return any(s["kind"] == "correct" and not s.get("killed") and
               any(t.get("exact") == "WA" for t in s.get("tests", [])) for s in rec.get("solutions", []))


def summarize_kinds(records: list[dict]) -> dict:
    arm = {a: [r for r in records if r["arm"] == a] for a in "ABC"}
    a_runs = [r for r in arm["A"] if r.get("solutions") is not None]
    multi_b = [r for r in arm["B"] if r["group"] == "multi"]
    any_valid = [r for r in arm["B"] if r.get("output_kind") == "any_valid"]
    all_four = [r for r in any_valid if r.get("passes_checks") and r.get("solutions") is not None
                and _correct_accepted(r) and _wrong_rejected(r)]
    all_four_r9c = [r for r in any_valid if r.get("passes_checks") and r.get("solutions") is not None
                    and _correct_accepted(r) and _wrong_rejected_or_unreached(r)]
    floats = [r for r in arm["B"] if r.get("output_kind") == "float"]
    revised = [r for r in any_valid if "revision" in r]
    res: dict[str, Any] = {
        "A_exact_only": {
            "passes_checks": scoring.rate(sum(bool(r.get("passes_checks")) for r in arm["A"]), len(arm["A"])),
            "correct_accepted": scoring.rate(sum(_correct_accepted(r) for r in a_runs), len(a_runs)),
            "outcomes": _count(r["outcome"] for r in arm["A"]),
        },
        "B_checker": {
            "kinds_multi": _count(r.get("output_kind") or r["outcome"] for r in multi_b),
            "kinds_float_group": _count(r.get("output_kind") or r["outcome"]
                                        for r in arm["B"] if r["group"] == "float"),
            "any_valid": len(any_valid),
            "checker_accepts_reference": sum(bool(r.get("checks", {}).get("checker_accepts_reference"))
                                             for r in any_valid),
            "checker_rejects_corrupted": sum(bool(r.get("checks", {}).get("checker_rejects_corrupted"))
                                             for r in any_valid),
            "all_four": scoring.rate(len(all_four), len(any_valid)),
            "all_four_r9c": scoring.rate(len(all_four_r9c), len(any_valid)),
            "wrong_unreached_by_tests": sum(_unreached(r) for r in any_valid),
            "exact_would_reject_correct": sum(_exact_would_reject_correct(r) for r in any_valid),
            "correct_not_accepted_because": _count(f for r in any_valid if (f := _correct_failure(r))),
            "invalid_kind": sum(any(d.get("field") == "output_kind" for d in r.get("error", {}).get("details", []))
                                for r in arm["B"]),
            "exact_declared_passes_checks": f"{sum(bool(r.get('passes_checks')) for r in arm['B'] if r.get('output_kind') == 'exact')}"
                                            f"/{sum(r.get('output_kind') == 'exact' for r in arm['B'])}",
            "float_passes_and_correct_accepted": f"{sum(_correct_accepted(r) for r in floats)}/{len(floats)}",
            "revised_after_failed_checks": f"{sum(r['revision'].get('passes_checks') is True for r in revised)}"
                                           f"/{len(revised)}",
        },
        "C_regression": {
            "passes_checks": scoring.rate(sum(bool(r.get("passes_checks")) for r in arm["C"]), len(arm["C"])),
            "kinds": _count(r.get("output_kind") or r["outcome"] for r in arm["C"]),
        },
    }
    a, b, c = res["A_exact_only"], res["B_checker"], res["C_regression"]
    verdict = {
        "A": "PASS" if a["passes_checks"]["count"] >= 8 and (a["correct_accepted"]["pct"] or 0) >= 80 else "FAIL",
        "B": ("INCONCLUSIVE (fewer than 5 any_valid)" if b["any_valid"] < 5
              else "PASS" if (b["all_four"]["pct"] or 0) >= 70 else "FAIL"),
        "C": "PASS" if c["passes_checks"]["count"] >= 9 else "FAIL",
    }
    if arm["B"]:  # R9c judges arm B with condition 4 split (see 04-protocol-r9.md)
        verdict["B_r9c"] = ("INCONCLUSIVE (fewer than 5 any_valid)" if b["any_valid"] < 5
                            else "PASS" if (b["all_four_r9c"]["pct"] or 0) >= 70 else "FAIL")
    res["verdict"] = {k: v for k, v in verdict.items() if arm.get(k[0]) and (k[0] != "B" or arm["B"])}
    return res


def _count(values) -> dict[str, int]:
    counts: dict[str, int] = {}
    for v in values:
        counts[str(v)] = counts.get(str(v), 0) + 1
    return dict(sorted(counts.items()))


# ---------- shared ----------

def _append(path: Path, rec: dict) -> None:
    with path.open("a", encoding="utf-8") as f:
        f.write(json.dumps(rec, ensure_ascii=False) + "\n")


async def main_async(task: str, out_base: Path, requests: Path | None = None, name: str | None = None) -> int:
    settings = Settings(internal_api_key=os.environ.get("INTERNAL_API_KEY") or "unused-by-evaluation")
    llm = _default_llm(settings)
    if settings.mock_ai:
        raise SystemExit("live experiment: set MOCK_AI=false")
    if reason := sandbox.docker_available():
        raise SystemExit(f"sandbox not ready: {reason}")
    out = out_base / f"{datetime.now(UTC):%Y-%m-%d}-research-{name or task}"
    out.mkdir(parents=True, exist_ok=False)
    conditions = {"task": task, "model_version": llm.model_version, "provider": settings.llm_provider,
                  "problem_language": settings.problem_language, "commit": git_state(),
                  "started_utc": datetime.now(UTC).isoformat(timespec="seconds"), "source": SOURCE.parent.name,
                  "concurrency": CONCURRENCY}
    if requests is not None:
        conditions["requests"] = requests.name
    try:
        tasks = {"adversarial": adversarial, "revise": revise, "extreme": extreme, "natural": natural, "kinds": kinds}
        extra = {"requests": requests} if requests is not None else {}
        summary = await tasks[task](llm, settings, out, **extra)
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
    parser = argparse.ArgumentParser(description="Live research experiments R2, R3, R7, R8, R9")
    parser.add_argument("task", choices=("adversarial", "revise", "extreme", "natural", "kinds"))
    parser.add_argument("--out", default=str(HERE / "results"))
    parser.add_argument("--requests", type=Path, help="natural: request file (default requests-hard.json); "
                                                      "kinds: arm B only on this file (R9b)")
    parser.add_argument("--name", help="results folder suffix (default: the task)")
    args = parser.parse_args(argv)
    if args.requests is not None and args.task not in ("natural", "kinds"):
        parser.error("--requests applies to natural and kinds only")
    return asyncio.run(main_async(args.task, Path(args.out), args.requests, args.name))


if __name__ == "__main__":
    sys.exit(main())
