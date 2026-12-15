"""R11: does a store of past fixes help the model repair a problem the referee flagged?

Protocol and thresholds: docs/long/research/08-protocol-r11.md (fixed before the run).
Failures are R10's seeded mutants that the referee detected, so the correct repair is known: the
original reference or checker. Each case is revised twice, with and without store hints; the
store grows round by round from repairs that passed the gold check.

    uv run python -m evaluation.research_r11 plan R10_DIR      # cases and rounds, no model call
    uv run python -m evaluation.research_r11 run R10_DIR       # paid
"""

import argparse
import asyncio
import copy
import json
import os
import random
import re
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from app.agents import ProblemGenerator
from app.config import Settings
from app.llm_client import RetryPolicy
from app.main import _default_llm
from evaluation import cases as store
from evaluation import checks, mutants, outputs, programs, sandbox, scoring
from evaluation import research_r10 as r10
from evaluation.run import _error, git_state

HERE = Path(__file__).resolve().parent
REQUEST_FILES = ("requests.json", "requests-hard.json", "requests-r8b.json", "requests-r9.json", "requests-r9b.json",
                 "requests-r9c.json")
CODE = {"exact": "ORACLE_MISMATCH", "any_valid": "CHECKER_DISAGREES_ORACLE"}
CHECK_NAME = "oracle_agrees"
# Operator classes never added to the store: their cases measure hints on a kind of bug the store has not seen.
HELD_OUT = {"exact": "relational", "any_valid": "flip_compare"}
ROUNDS = 4  # round 0 warms the store up (no-hint arm only); rounds 1-3 run both arms on the same cases
PLAN_SEED = 11
MAX_CASES = 100  # 25 warm-up revisions + 2 x 75 paired ones = 175 model calls, inside the approved cap
CONCURRENCY = 3
SPEC_FIELDS = ("statement_md", "input_format_md", "output_format_md", "constraints_md")
NOTE_INPUT = 180
NOTE_OUTPUT = 90


def request_for(item: dict) -> dict:
    """The teacher request a stored problem was generated for (all kinds allowed for R9 arm B)."""
    _, arm, pid = item["key"].split("/")
    for name in REQUEST_FILES:
        for entry in json.loads((HERE / "generate" / name).read_text(encoding="utf-8")):
            if entry["id"] == pid:
                # A stored any_valid problem is revised under a request that allows it (as production would).
                kinds = {"output_kinds": list(outputs.KINDS)} if arm == "B" or item["kind"] == "any_valid" else {}
                return entry["request"] | kinds
    raise KeyError(item["key"])


# ---------------------------------------------------------------- plan


def build_cases(r10_dir: Path) -> list[dict]:
    """R10 mutants the referee detected, on problems where the referee was usable and raised no flag."""
    records = {json.loads(x)["key"]: json.loads(x) for x in (r10_dir / "r10.jsonl").read_text().splitlines()}
    found = []
    for item in r10.sample():
        rec = records.get(item["key"])
        if not rec or not rec.get("usable") or r10.flagged(rec):
            continue
        problem = item["problem"]
        made = (mutants.checker_mutants(problem["checker_code"], r10.MUTANTS_PER_PROBLEM, r10._seed(item["key"]))
                if item["kind"] == "any_valid" else
                mutants.cpp_mutants(problem["reference_solution_cpp"], r10.MUTANTS_PER_PROBLEM, r10._seed(item["key"])))
        assert len(made) == len(rec["mutants"]), item["key"]
        for n, (mut, entry) in enumerate(zip(made, rec["mutants"], strict=True)):
            if entry.get("detected_oracle") and entry.get("wrong"):
                found.append({"case": f"{item['key']}#{n}", "key": item["key"], "kind": item["kind"], "index": n,
                              "operator": mut.operator, "where": mut.where,
                              "held_out": mut.operator == HELD_OUT[item["kind"]]})
    return found


def plan(found: list[dict]) -> list[list[dict]]:
    """Shuffle with a fixed seed, keep the first MAX_CASES, then deal into ROUNDS rounds of near-equal size."""
    order = sorted(found, key=lambda c: c["case"])
    random.Random(PLAN_SEED).shuffle(order)
    order = order[:MAX_CASES]
    return [order[i::ROUNDS] for i in range(ROUNDS)]


# ---------------------------------------------------------------- sandbox: context, evidence, gold


def _clip(data: bytes, limit: int) -> str:
    text = data.decode("utf-8", "replace").strip()
    return text if len(text) <= limit else text[:limit] + " …"


def mutated_problem(item: dict, index: int) -> dict:
    problem = copy.deepcopy(item["problem"])
    key = item["key"]
    if item["kind"] == "any_valid":
        made = mutants.checker_mutants(problem["checker_code"], r10.MUTANTS_PER_PROBLEM, r10._seed(key))
        problem["checker_code"] = made[index].source
    else:
        made = mutants.cpp_mutants(problem["reference_solution_cpp"], r10.MUTANTS_PER_PROBLEM, r10._seed(key))
        problem["reference_solution_cpp"] = made[index].source
    return problem


def evidence(item: dict, oracle: dict, broken: dict) -> str:
    """The note production would get from the referee: the smallest small test that shows the mismatch."""
    problem = item["problem"]
    with tempfile.TemporaryDirectory() as tmp:
        runner = sandbox.DockerRunner(Path(tmp))
        small_n = min(oracle["small_max_n"], min(t["max_n"] for t in problem["subtask_tiers"]))
        kind = item["kind"]
        small = r10._inputs(runner, problem, small_n, r10.SMALL_TESTS[kind])["small"]
        ref = runner.compile(problem["reference_solution_cpp"], "reference")
        ref_out = r10._run_binary(runner, ref, small, r10.REF_LIMIT_MS)
        order = sorted(range(len(small)), key=lambda i: len(small[i]))
        if kind != "any_valid":
            brute = runner.compile(oracle["brute_cpp"], "brute")
            bro = r10._run_binary(runner, brute, small, r10.BRUTE_LIMIT_MS)
            mut = r10._run_binary(runner, runner.compile(broken["reference_solution_cpp"], "mutant"), small,
                                  r10.REF_LIMIT_MS)
            prec = problem.get("float_precision", 6)
            for i in order:
                if ref_out[i].status == "OK" and bro[i].status == "OK" and r10._same(
                        kind, ref_out[i].stdout, bro[i].stdout, prec) and (
                        mut[i].status != "OK" or not r10._same(kind, mut[i].stdout, bro[i].stdout, prec)):
                    got = mut[i].stdout if mut[i].status == "OK" else mut[i].status.encode()
                    return (f"On a small generated test the reference solution's output differs from an "
                            f"independent brute force written from the statement. Input: {_clip(small[i], NOTE_INPUT)} "
                            f"| reference prints: {_clip(got, NOTE_OUTPUT)} | brute force prints: "
                            f"{_clip(bro[i].stdout, NOTE_OUTPUT)}")[:500]
            raise RuntimeError("no evidence")
        valid = r10._write(runner, "valid.py", oracle["valid_py"])
        for name, code in (("checker.py", broken["checker_code"]),):
            r10._write(runner, name, code)
        for i in order:
            if ref_out[i].status != "OK":
                continue
            answer = ref_out[i].stdout
            cands = [answer] + [out for _, out in mutants.output_mutants(answer, r10.POOL_MUTATIONS,
                                                                       r10._seed(item["key"]) + i)]
            fin = r10._write(runner, "t.in", small[i])
            fans = r10._write(runner, "t.ans", answer)
            outs = [r10._write(runner, f"c{k}.out", c) for k, c in enumerate(cands)]
            labels = [r10._verdict(r) for r in sandbox.run_many(runner, [
                ([runner.python, "-I", runner.path(valid), runner.path(fin), runner.path(o)], b"", r10.PY_LIMIT_MS)
                for o in outs])]
            verdicts = [r10._verdict(r) for r in sandbox.run_many(runner, [
                ([runner.python, "-I", "/w/checker.py", runner.path(fin), runner.path(o), runner.path(fans)], b"",
                 r10.CHECKER_LIMIT_MS) for o in outs])]
            for k, c in enumerate(cands):
                if labels[k] is not None and verdicts[k] is not None and verdicts[k] != labels[k]:
                    said = "accepts" if verdicts[k] else "rejects"
                    truth = "is a correct answer" if labels[k] else "is not a correct answer"
                    return (f"The checker {said} an output that an independent brute-force check from the statement "
                            f"says {truth}. Input: {_clip(small[i], NOTE_INPUT)} | output: {_clip(c, NOTE_OUTPUT)} "
                            f"| reference output: {_clip(answer, NOTE_OUTPUT)}")[:500]
        raise RuntimeError("no evidence")


def _norm(text: str) -> str:
    return re.sub(r"\s+", " ", text or "").strip()


def spec_changed(before: dict, after: dict) -> list[str]:
    changed = [f for f in SPEC_FIELDS if _norm(before.get(f, "")) != _norm(after.get(f, ""))]
    samples = lambda p: [(_norm(c["input"]), _norm(c["output"])) for c in p.get("sample_cases", [])]
    if samples(before) != samples(after):
        changed.append("sample_cases")
    tiers = lambda p: sorted((t["tier"], t["max_n"]) for t in p.get("subtask_tiers", []))
    if tiers(before) != tiers(after):
        changed.append("subtask_tiers")
    if outputs.kind_of(before) != outputs.kind_of(after):
        changed.append("output_kind")
    return changed


def gold(item: dict, revised: dict) -> dict:
    """Does the revision behave like the original (known good) problem on the original's tests?"""
    problem = item["problem"]
    with tempfile.TemporaryDirectory() as tmp:
        runner = sandbox.DockerRunner(Path(tmp))
        small_n = min(t["max_n"] for t in problem["subtask_tiers"])
        tests = r10._inputs(runner, problem, min(small_n, 50), 20)
        inputs = tests["small"] + tests["samples"] + tests["tier"]
        tier_limit = 2 * max(t["time_limit_ms"] for t in problem["subtask_tiers"])
        ref = runner.compile(problem["reference_solution_cpp"], "reference")
        expected = r10._run_binary(runner, ref, inputs, tier_limit)
        try:
            new = runner.compile(revised["reference_solution_cpp"], "revised")
        except programs.CompileError:
            return {"ok": False, "why": "revised reference does not compile"}
        got = r10._run_binary(runner, new, inputs, tier_limit)
        kind = outputs.kind_of(problem)
        if kind != "any_valid":
            prec = problem.get("float_precision", 6)
            bad = sum(1 for e, g in zip(expected, got, strict=True) if e.status == "OK" and (
                g.status != "OK" or not r10._same(kind, g.stdout, e.stdout, prec)))
            return {"ok": bad == 0, "differs_on": bad, "of": len(inputs)}
        # any_valid: the revised checker must judge like the original on reference outputs, edits of them and
        # the revised reference's outputs.
        old = r10._write(runner, "old.py", problem["checker_code"])
        newc = r10._write(runner, "new.py", revised.get("checker_code", ""))
        jobs_old, jobs_new = [], []
        for j, (inp, e, g) in enumerate(zip(inputs, expected, got, strict=True)):
            if e.status != "OK":
                continue
            fin, fans = r10._write(runner, f"g{j}.in", inp), r10._write(runner, f"g{j}.ans", e.stdout)
            cands = [e.stdout, g.stdout] + [o for _, o in mutants.output_mutants(e.stdout, 10, j)]
            for k, c in enumerate(cands):
                fout = r10._write(runner, f"g{j}_{k}.out", c)
                args = [runner.path(fin), runner.path(fout), runner.path(fans)]
                jobs_old.append(([runner.python, "-I", runner.path(old), *args], b"", r10.CHECKER_LIMIT_MS))
                jobs_new.append(([runner.python, "-I", runner.path(newc), *args], b"", r10.CHECKER_LIMIT_MS))
        v_old = [r10._verdict(r) for r in sandbox.run_many(runner, jobs_old)]
        v_new = [r10._verdict(r) for r in sandbox.run_many(runner, jobs_new)]
        bad = sum(1 for a, b in zip(v_old, v_new, strict=True) if a is not None and a != b)
        return {"ok": bad == 0, "differs_on": bad, "of": len(v_old)}


# ---------------------------------------------------------------- hints


def pick_hints(pool: list[dict], case: dict, limit: int = 2) -> list[dict]:
    """Same failure code, another problem; same kind first, then the most recent round."""
    code = CODE[case["kind"]]
    ok = [h for h in pool if h["code"] == code and h["key"] != case["key"]]
    ok.sort(key=lambda h: (h["kind"] != case["kind"], -h["round"], h["case"]))
    return [{"code": h["code"], "failure": h["failure"], "fix": h["fix"]} for h in ok[:limit]]


# ---------------------------------------------------------------- run


async def run(r10_dir: Path, out: Path) -> dict:
    items = {it["key"]: it for it in r10.sample()}
    oracles = {}
    for line in (r10_dir / "oracle.jsonl").read_text(encoding="utf-8").splitlines():
        rec = json.loads(line)
        oracles[rec.pop("key")] = rec
    rounds = plan(build_cases(r10_dir))
    settings = Settings(internal_api_key=os.environ.get("INTERNAL_API_KEY") or "unused-by-evaluation")
    if settings.mock_ai:
        raise SystemExit("live experiment: set MOCK_AI=false")
    llm = _default_llm(settings)
    generator = ProblemGenerator(llm, RetryPolicy(max_retries=settings.max_retries,
                                                  base_backoff_ms=settings.base_backoff_ms),
                                 settings.generate_deadline_ms, language=settings.problem_language)
    pool: list[dict] = []  # the store's R11 part: repairs that passed the gold check
    records: list[dict] = []
    sem = asyncio.Semaphore(CONCURRENCY)
    threads = ThreadPoolExecutor(CONCURRENCY)
    loop = asyncio.get_running_loop()

    async def attempt(case: dict, arm: str, rnd: int, frozen: list[dict], broken: dict, note: str) -> dict:
        item = items[case["key"]]
        request = request_for(item)
        hints = pick_hints(frozen, case) if arm == "hints" else []
        rec: dict[str, Any] = {"case": case["case"], "round": rnd, "arm": arm, "kind": case["kind"],
                               "operator": case["operator"], "held_out": case["held_out"], "hints": len(hints)}
        async with sem:
            try:
                revised = await generator.revise(request, broken, [{"check": CHECK_NAME, "note": note}], hints)
            except Exception as exc:  # noqa: BLE001  (recorded per attempt)
                return rec | {"outcome": _error(exc)["code"]}
        result = await loop.run_in_executor(threads, checks.check_problem, revised, request, sandbox.DockerRunner)
        g = await loop.run_in_executor(threads, gold, item, revised)
        changed = spec_changed(item["problem"], revised)
        passes = all(result.get(c) for c in checks.applicable(result))
        rec |= {"outcome": "ok", "passes_checks": passes, "gold": g, "spec_changed": changed,
                "repaired": passes and g["ok"] and not changed,
                "fix": store.fix_summary(broken, revised)}
        return rec

    try:
        for rnd, chunk in enumerate(rounds):
            frozen = list(pool)
            prepared = []
            for case in chunk:
                item = items[case["key"]]
                broken = mutated_problem(item, case["index"])
                try:
                    note = await loop.run_in_executor(threads, evidence, item, oracles[case["key"]], broken)
                except Exception as exc:  # noqa: BLE001  (a case without evidence is dropped and reported)
                    records.append({"case": case["case"], "round": rnd, "arm": "-", "outcome": "NO_EVIDENCE",
                                    "why": str(exc)[:200]})
                    continue
                prepared.append((case, broken, note))
            arms = ("plain",) if rnd == 0 else ("plain", "hints")
            jobs = [attempt(c, arm, rnd, frozen, b, n) for c, b, n in prepared for arm in arms]
            done = await asyncio.gather(*jobs)
            for rec, (case, _, note) in zip(done, [p for p in prepared for _ in arms], strict=True):
                rec["note"] = note
                records.append(rec)
                with (out / "r11.jsonl").open("a", encoding="utf-8") as f:
                    f.write(json.dumps(rec, ensure_ascii=False) + "\n")
                print(f"r11 round {rnd} {rec['arm']:6} {rec['case'][:70]:70} repaired={rec.get('repaired')}",
                      flush=True)
                if (rec.get("repaired") and not case["held_out"] and rec["fix"]
                        and not any(h["case"] == case["case"] for h in pool)):
                    pool.append({"case": case["case"], "key": case["key"], "kind": case["kind"],
                                 "code": CODE[case["kind"]], "round": rnd, "failure": note[:500],
                                 "fix": rec["fix"]})
    finally:
        threads.shutdown(wait=True)
        if hasattr(llm, "aclose"):
            await llm.aclose()
    (out / "store-r11.jsonl").write_text("".join(json.dumps(h, ensure_ascii=False) + "\n" for h in pool),
                                         encoding="utf-8")
    return summarize(records)


def summarize(records: list[dict]) -> dict:
    tried = [r for r in records if r.get("arm") in ("plain", "hints")]
    paired: dict[str, dict] = {}
    for r in tried:
        if r["round"] >= 1:
            paired.setdefault(r["case"], {})[r["arm"]] = r
    pairs = [p for p in paired.values() if "plain" in p and "hints" in p]

    def ok(r: dict) -> bool:
        return bool(r.get("repaired"))

    def compare(sel: list[dict]) -> dict:
        h = [ok(p["hints"]) for p in sel]
        n = [ok(p["plain"]) for p in sel]
        return {"hints": scoring.rate(sum(h), len(h)), "plain": scoring.rate(sum(n), len(n)),
                "mcnemar": scoring.mcnemar(h, n)}

    seen = [p for p in pairs if not p["plain"]["held_out"]]
    held = [p for p in pairs if p["plain"]["held_out"]]
    per_round = {rnd: compare([p for p in pairs if p["plain"]["round"] == rnd]) for rnd in range(1, ROUNDS)}

    def gamed(arm: str) -> dict:
        rs = [p[arm] for p in pairs]
        bad = [r for r in rs if r.get("outcome") == "ok" and r["passes_checks"] and (
            r["spec_changed"] or not r["gold"]["ok"])]
        return scoring.rate(len(bad), len(rs))

    all_cmp, seen_cmp, held_cmp = compare(pairs), compare(seen), compare(held)
    plain_all = [r for r in tried if r["arm"] == "plain"]
    result = {
        "cases": len({r["case"] for r in records}), "no_evidence": sum(r.get("outcome") == "NO_EVIDENCE"
                                                                      for r in records),
        "errors": sum(r.get("outcome") not in ("ok", "NO_EVIDENCE") for r in records),
        "plain_repair_all_rounds": scoring.rate(sum(map(ok, plain_all)), len(plain_all)),
        "H1_pooled": all_cmp, "seen_classes": seen_cmp, "H2_held_out": held_cmp, "per_round": per_round,
        "H3_gamed": {"hints": gamed("hints"), "plain": gamed("plain")},
        "spec_changed_any": sum(bool(r.get("spec_changed")) for r in tried),
    }
    h, n = all_cmp["hints"], all_cmp["plain"]
    h1 = (h["pct"] is not None and n["pct"] is not None and h["pct"] - n["pct"] >= 10
          and all_cmp["mcnemar"]["p_value"] < 0.05 and all_cmp["mcnemar"]["only_model_right"]
          > all_cmp["mcnemar"]["only_baseline_right"])
    hh, hn = held_cmp["hints"], held_cmp["plain"]
    h2 = hh["pct"] is not None and hn["pct"] is not None and hh["pct"] >= hn["pct"] - 10
    gh, gp = result["H3_gamed"]["hints"], result["H3_gamed"]["plain"]
    h3 = gh["pct"] is not None and gp["pct"] is not None and gh["pct"] <= gp["pct"] + 5
    result["checks"] = {"H1": h1, "H2": h2, "H3": h3}
    result["verdict"] = "PASS" if h1 and h2 and h3 else "FAIL"
    return result


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="R11: case-store hints for revisions flagged by the referee")
    parser.add_argument("step", choices=("plan", "run", "summarize"))
    parser.add_argument("r10_dir", type=Path)
    parser.add_argument("--out", type=Path, help="summarize: the R11 results folder")
    args = parser.parse_args(argv)
    if args.step == "plan":
        rounds = plan(build_cases(args.r10_dir))
        for rnd, chunk in enumerate(rounds):
            print(f"round {rnd}: {len(chunk)} cases, held out {sum(c['held_out'] for c in chunk)}, "
                  f"any_valid {sum(c['kind'] == 'any_valid' for c in chunk)}")
        ops: dict[str, int] = {}
        for c in (c for chunk in rounds for c in chunk):
            ops[f"{c['kind']}/{c['operator']}"] = ops.get(f"{c['kind']}/{c['operator']}", 0) + 1
        print(json.dumps(ops, indent=1))
        return 0
    if args.step == "summarize":
        recs = [json.loads(x) for x in (args.out / "r11.jsonl").read_text(encoding="utf-8").splitlines()]
        print(json.dumps(summarize(recs), indent=1))
        return 0
    if reason := sandbox.docker_available():
        raise SystemExit(f"sandbox not ready: {reason}")
    out = HERE / "results" / f"{datetime.now(UTC):%Y-%m-%d}-research-r11"
    out.mkdir(parents=True, exist_ok=False)
    (out / "conditions.json").write_text(json.dumps({"r10": args.r10_dir.name, "commit": git_state(),
                                                     "started_utc": datetime.now(UTC).isoformat(timespec="seconds")},
                                                    indent=2) + "\n", encoding="utf-8")
    summary = asyncio.run(run(args.r10_dir, out))
    (out / "summary.json").write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    print(json.dumps(summary, indent=1))
    print(f"\nwrote {out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
