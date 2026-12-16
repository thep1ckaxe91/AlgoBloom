"""R10: a blind brute-force referee, measured on seeded mutants of stored problems.

Protocol and thresholds: docs/long/research/07-protocol-r10.md (fixed before the run).
Step 1 (paid): one oracle call per sampled problem, saved to oracle.jsonl.
Step 2 (offline, repeatable): run references, brute forces, checkers and mutants in the sandbox.

    uv run python -m evaluation.research_r10 run            # both steps, new results folder
    uv run python -m evaluation.research_r10 evaluate DIR   # step 2 again on DIR/oracle.jsonl
"""

import argparse
import asyncio
import hashlib
import json
import os
import random
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from app.config import Settings
from app.llm_client import RetryPolicy
from app.main import _default_llm
from evaluation import checks, mutants, outputs, programs, sandbox, scoring
from evaluation.oracle import OracleWriter
from evaluation.run import _error, git_state

HERE = Path(__file__).resolve().parent
RESULTS = HERE / "results"
SMALL_TESTS = {"exact": 30, "any_valid": 20}
POOL_MUTATIONS = 8  # per small test, judged by the oracle (what production would use)
EXTRA_MUTATIONS = 20  # per small test, only to tell which checker mutants are wrong
MUTANTS_PER_PROBLEM = 5
REF_LIMIT_MS = 2000
BRUTE_LIMIT_MS = 5000
PY_LIMIT_MS = 10_000
CHECKER_LIMIT_MS = outputs.CHECKER_LIMIT_MS
EXACT_DRAW = 14
DRAW_SEED = 2026
R8B_BRUTE = ("fft-convolution-2800", "2-sat-2800", "geometry-sweep-3100")
CONCURRENCY = 3


# ---------------------------------------------------------------- sample


def _records(folder: str, name: str) -> list[dict]:
    path = RESULTS / folder / name
    return [json.loads(line) for line in path.read_text(encoding="utf-8").splitlines() if line.strip()]


def _item(folder: str, rec: dict) -> dict:
    key = f"{folder}/{rec.get('arm') or '-'}/{rec['id']}"
    return {"key": key, "id": rec["id"], "kind": outputs.kind_of(rec["problem"]), "problem": rec["problem"],
            "code": rec.get("code")}


def sample() -> list[dict]:
    """24 any_valid problems, the 9 R7 problems that passed, the 3 R8b problems checked by hand,
    and 14 more exact problems drawn with a fixed seed. Fixed before the run."""
    kinds = [("2026-12-15-research-kinds-r9", "kinds.jsonl"), ("2026-12-15-research-kinds-r9b", "kinds.jsonl"),
             ("2026-12-15-research-kinds-r9c", "kinds.jsonl")]
    any_valid, exact_pool = [], []
    for folder, name in kinds:
        for rec in _records(folder, name):
            if rec.get("outcome") != "ok" or not rec.get("problem"):
                continue
            kind = outputs.kind_of(rec["problem"])
            if kind == "any_valid":
                any_valid.append(_item(folder, rec))
            elif kind == "exact" and rec.get("passes_checks"):
                exact_pool.append(_item(folder, rec))
    fixed = [_item("2026-12-14-research-extreme", r) for r in _records("2026-12-14-research-extreme", "extreme.jsonl")
             if r.get("outcome") == "ok" and r.get("passes_checks")]
    for folder in ("2026-12-14-research-natural", "2026-12-14-research-natural-r8b"):
        for rec in _records(folder, "natural.jsonl"):
            if rec.get("outcome") != "ok" or not rec.get("problem") or not rec.get("passes_final"):
                continue
            item = _item(folder, rec)
            (fixed if folder.endswith("r8b") and rec["id"] in R8B_BRUTE else exact_pool).append(item)
    exact_pool.sort(key=lambda it: it["key"])
    drawn = random.Random(DRAW_SEED).sample(exact_pool, EXACT_DRAW)
    return sorted(any_valid, key=lambda it: it["key"]) + fixed + sorted(drawn, key=lambda it: it["key"])


# ---------------------------------------------------------------- sandbox helpers


def _seed(key: str) -> int:
    return int(hashlib.sha256(key.encode()).hexdigest()[:8], 16)


def _write(runner, name: str, data: bytes | str) -> Path:
    path = runner.workdir / name
    path.write_bytes(data.encode() if isinstance(data, str) else data)
    path.chmod(0o644)
    return path


def _verdict(run: programs.RunResult) -> bool | None:
    """Checker-style exit codes: 0 accept, 1/2 reject, anything else unknown."""
    if run.status == "OK":
        return True
    if run.status == "RE" and run.exit_code in (1, 2):
        return False
    return None


def _same(kind: str, a: bytes, b: bytes, precision: int) -> bool:
    return outputs.floats_match(a, b, precision) if kind == "float" else programs.same_tokens(a, b)


def _clip(data: bytes, limit: int = 1500) -> str:
    text = data.decode("utf-8", "replace")
    return text if len(text) <= limit else text[:limit] + "…"


def _inputs(runner, problem: dict, small_n: int, count: int) -> dict[str, list[bytes]]:
    gen = _write(runner, "generator.py", problem["generator_code"])
    cmd = [runner.python, "-I", runner.path(gen)]
    tiers = sorted(problem["subtask_tiers"], key=lambda t: t["tier"])
    jobs = [([*cmd, str(small_n), str(seed)], b"", checks.GENERATOR_LIMIT_MS) for seed in range(1, count + 1)]
    jobs += [([*cmd, str(t["max_n"]), str(seed)], b"", checks.GENERATOR_LIMIT_MS) for t in tiers for seed in checks.SEEDS]
    runs = sandbox.run_many(runner, jobs)
    small = [r.stdout for r in runs[:count] if r.status == "OK" and r.stdout.strip()]
    tier = [r.stdout for r in runs[count:] if r.status == "OK" and r.stdout.strip()]
    samples = [c["input"].encode() for c in problem["sample_cases"]]
    return {"small": small, "tier": tier, "samples": samples}


def _validator(runner, code: str, inputs: dict[str, list[bytes]]) -> dict:
    path = _write(runner, "validator.py", code)
    out = {}
    for group, items in inputs.items():
        runs = sandbox.run_many(runner, [([runner.python, "-I", runner.path(path)], data, PY_LIMIT_MS)
                                         for data in items])
        out[group] = {"accepted": sum(r.status == "OK" for r in runs), "rejected": sum(r.status == "RE" for r in runs),
                      "other": sum(r.status not in ("OK", "RE") for r in runs), "of": len(items)}
    return out


def _run_binary(runner, binary: str, items: list[bytes], limit: int) -> list[programs.RunResult]:
    return sandbox.run_many(runner, [([binary], data, limit) for data in items])


# ---------------------------------------------------------------- exact


def evaluate_exact(runner, item: dict, oracle: dict) -> dict:
    problem, key = item["problem"], item["key"]
    precision = problem.get("float_precision", 6)
    kind = item["kind"]
    small_n = min(oracle["small_max_n"], min(t["max_n"] for t in problem["subtask_tiers"]))
    inputs = _inputs(runner, problem, small_n, SMALL_TESTS["exact"])
    rec: dict[str, Any] = {"small_n": small_n, "inputs": {k: len(v) for k, v in inputs.items()},
                           "validator": _validator(runner, oracle["validator_py"], inputs)}
    ref = runner.compile(problem["reference_solution_cpp"], "reference")
    try:
        brute = runner.compile(oracle["brute_cpp"], "brute")
    except programs.CompileError as exc:
        return rec | {"usable": False, "why": f"brute does not compile: {str(exc)[-200:]}"}
    small = inputs["small"]
    ref_small = _run_binary(runner, ref, small, REF_LIMIT_MS)
    brute_small = _run_binary(runner, brute, small, BRUTE_LIMIT_MS)
    usable_idx = [i for i in range(len(small)) if ref_small[i].status == "OK" and brute_small[i].status == "OK"]
    agree = [i for i in usable_idx if _same(kind, ref_small[i].stdout, brute_small[i].stdout, precision)]
    mismatch = [i for i in usable_idx if i not in agree]
    brute_samples = _run_binary(runner, brute, inputs["samples"], BRUTE_LIMIT_MS)
    rec |= {"usable": len(usable_idx) * 2 >= max(1, len(small)), "tests_used": len(usable_idx),
            "brute_failed": sum(r.status != "OK" for r in brute_small),
            "mismatches": len(mismatch),
            "brute_matches_samples": sum(r.status == "OK" and _same(kind, r.stdout, c["output"].encode(), precision)
                                         for r, c in zip(brute_samples, problem["sample_cases"], strict=True)),
            "samples": len(problem["sample_cases"])}
    if mismatch:
        i = min(mismatch, key=lambda j: len(small[j]))
        rec["smallest_mismatch"] = {"input": _clip(small[i]), "reference": _clip(ref_small[i].stdout),
                                    "brute": _clip(brute_small[i].stdout)}
    if not rec["usable"]:
        rec["why"] = "brute failed on most small tests"
    # Mutants of the reference: wrong = differs from the original anywhere; detected by the referee
    # on a small test where the original agrees with the brute force; detected by the samples (old gate).
    tiers = inputs["tier"]
    tier_limit = 2 * max(t["time_limit_ms"] for t in problem["subtask_tiers"])
    ref_tier = _run_binary(runner, ref, tiers, tier_limit)
    rec["mutants"] = []
    for n, mut in enumerate(mutants.cpp_mutants(problem["reference_solution_cpp"], MUTANTS_PER_PROBLEM, _seed(key))):
        entry: dict[str, Any] = {"operator": mut.operator, "where": mut.where}
        try:
            binary = runner.compile(mut.source, f"mutant{n}")
        except programs.CompileError:
            rec["mutants"].append(entry | {"compiles": False})
            continue
        m_small = _run_binary(runner, binary, small, REF_LIMIT_MS)
        m_samples = _run_binary(runner, binary, inputs["samples"], REF_LIMIT_MS)
        m_tier = _run_binary(runner, binary, tiers, tier_limit)

        def differs(orig: programs.RunResult, got: programs.RunResult) -> bool:
            return orig.status == "OK" and (got.status != "OK" or not _same(kind, got.stdout, orig.stdout, precision))

        wrong_small = any(differs(ref_small[i], m_small[i]) for i in range(len(small)))
        entry |= {"compiles": True, "wrong_small": wrong_small,
                  "wrong_samples": any(r.status != "OK" or not _same(kind, r.stdout, c["output"].encode(), precision)
                                       for r, c in zip(m_samples, problem["sample_cases"], strict=True)),
                  "wrong_tier": any(differs(o, g) for o, g in zip(ref_tier, m_tier, strict=True)),
                  "detected_oracle": rec["usable"] and any(
                      m_small[i].status != "OK" or not _same(kind, m_small[i].stdout, brute_small[i].stdout, precision)
                      for i in agree)}
        entry["wrong"] = entry["wrong_small"] or entry["wrong_tier"] or entry["wrong_samples"]
        entry["detected_samples"] = entry["wrong_samples"]
        rec["mutants"].append(entry)
    return rec


# ---------------------------------------------------------------- any_valid


def evaluate_any_valid(runner, item: dict, oracle: dict) -> dict:
    problem, key = item["problem"], item["key"]
    small_n = min(oracle["small_max_n"], min(t["max_n"] for t in problem["subtask_tiers"]))
    inputs = _inputs(runner, problem, small_n, SMALL_TESTS["any_valid"])
    rec: dict[str, Any] = {"small_n": small_n, "inputs": {k: len(v) for k, v in inputs.items()},
                           "validator": _validator(runner, oracle["validator_py"], inputs)}
    ref = runner.compile(problem["reference_solution_cpp"], "reference")
    small = inputs["small"]
    ref_runs = _run_binary(runner, ref, small, REF_LIMIT_MS)
    tests = [(i, small[i], ref_runs[i].stdout) for i in range(len(small)) if ref_runs[i].status == "OK"]
    # Candidate outputs per test: reference, the stored adversarial programs, token edits of the reference.
    adversaries = []
    for n, sol in enumerate(item.get("code") or []):
        try:
            adversaries.append((sol["kind"], runner.compile(sol["code_cpp"], f"adv{n}")))
        except programs.CompileError:
            pass
    adv_out = {name: _run_binary(runner, binary, [t[1] for t in tests], REF_LIMIT_MS) for name, binary in adversaries}
    pool, extra = [], []  # (test index, source, output)
    for j, (i, _, answer) in enumerate(tests):
        seen = {answer}
        pool.append((j, "reference", answer))
        for name, runs in adv_out.items():
            if runs[j].status == "OK" and runs[j].stdout not in seen:
                seen.add(runs[j].stdout)
                pool.append((j, name, runs[j].stdout))
        for op, out in mutants.output_mutants(answer, POOL_MUTATIONS, _seed(key) + i):
            if out not in seen:
                seen.add(out)
                pool.append((j, op, out))
        for op, out in mutants.output_mutants(answer, POOL_MUTATIONS + EXTRA_MUTATIONS, _seed(key) + 1000 + i):
            if out not in seen:
                seen.add(out)
                extra.append((j, op, out))
    files_in = [_write(runner, f"t{j}.in", t[1]) for j, t in enumerate(tests)]
    files_ans = [_write(runner, f"t{j}.ans", t[2]) for j, t in enumerate(tests)]
    everything = pool + extra
    files_out = [_write(runner, f"c{k}.out", c[2]) for k, c in enumerate(everything)]

    def judge(script: Path, candidates: range) -> list[bool | None]:
        jobs = [([runner.python, "-I", runner.path(script), runner.path(files_in[everything[k][0]]),
                  runner.path(files_out[k]), runner.path(files_ans[everything[k][0]])], b"", CHECKER_LIMIT_MS)
                for k in candidates]
        return [_verdict(r) for r in sandbox.run_many(runner, jobs)]

    valid = _write(runner, "valid.py", oracle["valid_py"])
    jobs = [([runner.python, "-I", runner.path(valid), runner.path(files_in[c[0]]), runner.path(files_out[k])], b"",
             PY_LIMIT_MS) for k, c in enumerate(pool)]
    labels = [_verdict(r) for r in sandbox.run_many(runner, jobs)]
    checker = _write(runner, "checker.py", problem["checker_code"])
    original = judge(checker, range(len(everything)))
    known = [k for k in range(len(pool)) if labels[k] is not None]
    rec |= {"tests_used": len(tests), "pool": len(pool), "extra": len(extra), "labelled": len(known),
            "usable": len(tests) * 2 >= max(1, len(small)) and len(known) * 2 >= max(1, len(pool))}
    ref_rejected = [k for k in known if pool[k][1] == "reference" and labels[k] is False]
    disagree = [k for k in known if original[k] is not None and original[k] != labels[k]]
    rec |= {"oracle_rejects_reference": len(ref_rejected), "checker_disagrees": len(disagree),
            "checker_failed": sum(v is None for v in original),
            "confusion": _confusion(labels, original, known,
                                    [programs.same_tokens(c[2], tests[c[0]][2]) for c in pool])}
    if not rec["usable"]:
        rec["why"] = "referee unusable on most small tests"
    for name, ks in (("oracle_rejects_reference_example", ref_rejected), ("checker_disagrees_example", disagree)):
        if ks:
            k = min(ks, key=lambda x: len(tests[pool[x][0]][1]))
            rec[name] = {"input": _clip(tests[pool[k][0]][1]), "reference": _clip(tests[pool[k][0]][2]),
                         "candidate": _clip(pool[k][2]), "source": pool[k][1], "oracle": labels[k],
                         "checker": original[k]}
    # Checker mutants: wrong = a verdict differs from the original checker on any candidate (pool or extra);
    # detected by the referee = differs from the oracle on a pool candidate where the original agrees with it;
    # detected by the old checks = rejects a reference output or accepts a corrupted one.
    corrupt = [(j, out) for j, t in enumerate(tests) for _, out in outputs.corruptions(t[2])]
    files_bad = [_write(runner, f"bad{k}.out", out) for k, (_, out) in enumerate(corrupt)]
    rec["mutants"] = []
    for n, mut in enumerate(mutants.checker_mutants(problem["checker_code"], MUTANTS_PER_PROBLEM, _seed(key))):
        script = _write(runner, f"mutant{n}.py", mut.source)
        verdicts = judge(script, range(len(everything)))
        bad = [_verdict(r) for r in sandbox.run_many(runner, [
            ([runner.python, "-I", runner.path(script), runner.path(files_in[j]), runner.path(files_bad[k]),
              runner.path(files_ans[j])], b"", CHECKER_LIMIT_MS) for k, (j, _) in enumerate(corrupt)])]
        wrong = any(original[k] is not None and verdicts[k] != original[k] for k in range(len(everything)))
        rec["mutants"].append({
            "operator": mut.operator, "where": mut.where, "wrong": wrong,
            "wrong_pool": any(original[k] is not None and verdicts[k] != original[k] for k in range(len(pool))),
            "detected_oracle": rec["usable"] and any(verdicts[k] != labels[k] for k in known
                                                     if original[k] == labels[k]),
            "detected_old": any(verdicts[k] is not True for k in range(len(pool)) if pool[k][1] == "reference")
            or any(v is True for v in bad)})
    return rec


def _confusion(labels, checker, known, same) -> dict:
    """Counts on the oracle-labelled pool: checker and token comparison against the oracle."""
    out = {"valid": 0, "invalid": 0, "checker_rejects_valid": 0, "checker_accepts_invalid": 0,
           "token_rejects_valid": 0}
    for k in known:
        if labels[k]:
            out["valid"] += 1
            out["checker_rejects_valid"] += checker[k] is False
            out["token_rejects_valid"] += not same[k]
        else:
            out["invalid"] += 1
            out["checker_accepts_invalid"] += checker[k] is True
    return out


# ---------------------------------------------------------------- run


def evaluate(item: dict, oracle: dict) -> dict:
    with tempfile.TemporaryDirectory() as tmp:
        runner = sandbox.DockerRunner(Path(tmp))
        try:
            body = (evaluate_any_valid if item["kind"] == "any_valid" else evaluate_exact)(runner, item, oracle)
        except programs.CompileError as exc:
            body = {"usable": False, "why": f"reference does not compile here: {str(exc)[-200:]}", "mutants": []}
    return {"key": item["key"], "kind": item["kind"]} | body


def flagged(rec: dict) -> bool:
    if not rec.get("usable"):
        return True
    if rec["kind"] == "any_valid":
        return rec["oracle_rejects_reference"] > 0 or rec["checker_disagrees"] > 0
    return rec["mismatches"] > 0


def summarize(records: list[dict], oracles: dict[str, dict], adjudication: dict[str, dict]) -> dict:
    def rate(hit: int, n: int) -> dict:
        return scoring.rate(hit, n)

    av = [m for r in records if r["kind"] == "any_valid" for m in r.get("mutants", []) if m["wrong"]]
    ex_small = [m for r in records if r["kind"] != "any_valid" for m in r.get("mutants", [])
                if m.get("compiles") and (m["wrong_small"] or m["wrong_samples"])]
    ex_all = [m for r in records if r["kind"] != "any_valid" for m in r.get("mutants", [])
              if m.get("compiles") and m["wrong"]]
    flags = [r for r in records if flagged(r)]
    judged = {k: v for k, v in adjudication.items() if k in {r["key"] for r in flags}}
    false_alarm = [r for r in flags if not r.get("usable") or judged.get(r["key"], {}).get("verdict") == "oracle_wrong"]
    pending = [r["key"] for r in flags if r.get("usable") and r["key"] not in judged]
    conf = {k: sum(r.get("confusion", {}).get(k, 0) for r in records)
            for k in ("valid", "invalid", "checker_rejects_valid", "checker_accepts_invalid", "token_rejects_valid")}
    result = {
        "problems": len(records), "any_valid": sum(r["kind"] == "any_valid" for r in records),
        "oracle_calls_failed": [k for k, o in oracles.items() if "error" in o],
        "usable": sum(bool(r.get("usable")) for r in records),
        "P1_checker_mutants_detected": rate(sum(m["detected_oracle"] for m in av), len(av)),
        "P1_old_checks_detected": rate(sum(m["detected_old"] for m in av), len(av)),
        "P2_reference_mutants_detected": rate(sum(m["detected_oracle"] for m in ex_small), len(ex_small)),
        "P2_samples_detected": rate(sum(m["detected_samples"] for m in ex_small), len(ex_small)),
        "reference_mutants_all_wrong_detected": rate(sum(m["detected_oracle"] for m in ex_all), len(ex_all)),
        "reference_mutants_wrong_only_large": sum(1 for m in ex_all if not (m["wrong_small"] or m["wrong_samples"])),
        "equivalent_mutants": {"checker": sum(1 for r in records if r["kind"] == "any_valid"
                                              for m in r.get("mutants", []) if not m["wrong"]),
                               "reference": sum(1 for r in records if r["kind"] != "any_valid"
                                                for m in r.get("mutants", []) if m.get("compiles") and not m["wrong"])},
        "flagged": [r["key"] for r in flags],
        "P3_false_alarms": rate(len(false_alarm), len(records)),
        "adjudication_pending": pending,
        "real_problems_found": {k: v["verdict"] for k, v in judged.items() if v["verdict"] != "oracle_wrong"},
        "checker_vs_oracle": conf,
    }
    p1, p2, p3 = (result["P1_checker_mutants_detected"], result["P2_reference_mutants_detected"],
                  result["P3_false_alarms"])
    passed = (p1["pct"] is not None and p1["pct"] >= 80 and p2["pct"] is not None and p2["pct"] >= 80
              and p3["pct"] is not None and p3["pct"] <= 20)
    result["verdict"] = "PENDING" if pending else "PASS" if passed else "FAIL"
    return result


async def call_oracles(items: list[dict], out: Path) -> dict[str, dict]:
    settings = Settings(internal_api_key=os.environ.get("INTERNAL_API_KEY") or "unused-by-evaluation")
    if settings.mock_ai:
        raise SystemExit("live experiment: set MOCK_AI=false")
    llm = _default_llm(settings)
    writer = OracleWriter(llm, RetryPolicy(max_retries=settings.max_retries, base_backoff_ms=settings.base_backoff_ms),
                          settings.generate_deadline_ms)
    sem = asyncio.Semaphore(CONCURRENCY)
    found: dict[str, dict] = {}

    async def one(item: dict) -> None:
        async with sem:
            try:
                rec = await writer.run(item["problem"], item["kind"])
            except Exception as exc:  # noqa: BLE001  (recorded per problem)
                rec = {"error": _error(exc)}
            found[item["key"]] = rec
            with (out / "oracle.jsonl").open("a", encoding="utf-8") as f:
                f.write(json.dumps({"key": item["key"]} | rec, ensure_ascii=False) + "\n")
            print(f"oracle {item['key']:70} {'ERR' if 'error' in rec else 'ok'}", flush=True)

    try:
        await asyncio.gather(*(one(it) for it in items))
    finally:
        if hasattr(llm, "aclose"):
            await llm.aclose()
    (out / "conditions.json").write_text(json.dumps({
        "model_version": llm.model_version, "provider": settings.llm_provider, "commit": git_state(),
        "started_utc": datetime.now(UTC).isoformat(timespec="seconds")}, indent=2) + "\n", encoding="utf-8")
    return found


def evaluate_dir(out: Path, items: list[dict]) -> dict:
    oracles = {}
    for line in (out / "oracle.jsonl").read_text(encoding="utf-8").splitlines():
        rec = json.loads(line)
        oracles[rec.pop("key")] = rec
    path = out / "r10.jsonl"
    path.unlink(missing_ok=True)

    def one(item: dict) -> dict:
        oracle = oracles.get(item["key"], {"error": "missing"})
        rec = ({"key": item["key"], "kind": item["kind"], "usable": False, "why": "oracle call failed", "mutants": []}
               if "error" in oracle else evaluate(item, oracle))
        print(f"evaluated {item['key']:70} usable={rec.get('usable')} flagged={flagged(rec)}", flush=True)
        return rec

    with ThreadPoolExecutor(CONCURRENCY) as pool:
        records = list(pool.map(one, items))
    path.write_text("".join(json.dumps(rec, ensure_ascii=False) + "\n" for rec in records), encoding="utf-8")
    adj_path = out / "adjudication.json"
    adjudication = json.loads(adj_path.read_text(encoding="utf-8")) if adj_path.exists() else {}
    summary = summarize(records, oracles, adjudication)
    (out / "summary.json").write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    print(json.dumps(summary, indent=1, ensure_ascii=False))
    return summary


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="R10: blind brute-force referee on seeded mutants")
    parser.add_argument("step", choices=("run", "evaluate", "summarize"))
    parser.add_argument("dir", nargs="?", type=Path)
    args = parser.parse_args(argv)
    if reason := sandbox.docker_available():
        raise SystemExit(f"sandbox not ready: {reason}")
    items = sample()
    if args.step == "run":
        out = RESULTS / f"{datetime.now(UTC):%Y-%m-%d}-research-r10"
        out.mkdir(parents=True, exist_ok=False)
        asyncio.run(call_oracles(items, out))
        evaluate_dir(out, items)
        print(f"\nwrote {out}")
    elif args.step == "evaluate":
        evaluate_dir(args.dir, items)
    else:
        records = [json.loads(x) for x in (args.dir / "r10.jsonl").read_text(encoding="utf-8").splitlines()]
        oracles = {json.loads(x)["key"]: json.loads(x) for x in
                   (args.dir / "oracle.jsonl").read_text(encoding="utf-8").splitlines()}
        adj_path = args.dir / "adjudication.json"
        adjudication = json.loads(adj_path.read_text(encoding="utf-8")) if adj_path.exists() else {}
        summary = summarize(records, oracles, adjudication)
        (args.dir / "summary.json").write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n",
                                               encoding="utf-8")
        print(json.dumps(summary, indent=1, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main())
