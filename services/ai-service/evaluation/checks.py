"""Run the programs inside one generate-problem response and report what works.

Checks (true/false; a note explains each false):
- limits_honoured: every tier keeps the teacher's time_limit_ms (the prompt forbids changing it)
- generator_runs: generator_code exits 0 with non-empty output for every tier's max_n (seeds 1, 2)
- generator_deterministic: the same seed twice gives the same test (checked on the second tier)
- reference_compiles: reference_solution_cpp compiles as C++17
- samples_match: the reference reproduces every sample output
- reference_runs_all_tiers: the reference exits 0 with output on every generated test (seeds 1, 2)
  within the teacher's time limit, measured on this machine / in the sandbox
- reference_within_memory: its peak memory stays under the teacher's memory_limit_mb

Only for output_kind any_valid (None otherwise; see evaluation/outputs.py for how outputs are graded):
- checker_accepts_reference: the checker accepts the reference output on every generated test and
  each sample output against itself
- checker_rejects_corrupted: the checker cleanly rejects (exit 1 or 2) an empty, a truncated and a
  garbled copy of the reference output on every generated test
For any_valid, samples_match asks the checker both ways (reference vs sample output); for float it
uses the float tolerance.

Flags (heuristics, reported but not failures):
- generator_scales: the largest tier's test is bigger than the smallest's (a generator that
  ignores N would make the tiers meaningless)
- reference_output_varies: the reference gives different answers for seeds 1 and 2 on the largest
  tier (a constant answer suggests a broken reference or trivial tests)

Passing does not prove the problem is correct (that needs an independent solution: the judge's
verification step), and random tests may not separate the target complexity from a naive one.
Model-written code runs through a runner: sandbox.DockerRunner (isolated) or LocalRunner (mock only).
"""

import tempfile
from pathlib import Path

from evaluation import outputs, programs, sandbox

GENERATOR_LIMIT_MS = 10_000
SAMPLE_LIMIT_MS = 5_000
SEEDS = (1, 2)
CHECKS = ("limits_honoured", "generator_runs", "generator_deterministic", "reference_compiles", "samples_match",
          "reference_runs_all_tiers", "reference_within_memory")
CHECKER_CHECKS = ("checker_accepts_reference", "checker_rejects_corrupted")
FLAGS = ("generator_scales", "reference_output_varies")


def applicable(result: dict) -> tuple[str, ...]:
    """The checks that count for a check_problem result: checker checks only when they ran."""
    return CHECKS + tuple(c for c in CHECKER_CHECKS if result.get(c) is not None)


def required_checks(problem: dict) -> tuple[str, ...]:
    """The 7 checks, plus the checker's two for output_kind any_valid."""
    return CHECKS + CHECKER_CHECKS if outputs.kind_of(problem) == "any_valid" else CHECKS


def _note(notes: dict, key: str, items: list[str]) -> None:
    if items:
        notes[key] = "; ".join(items)[:300]


def check_problem(problem: dict, request: dict | None, runner_class: type) -> dict:
    """runner_class: sandbox.DockerRunner for model output; sandbox.LocalRunner only for our fixture."""
    result: dict = {name: False for name in required_checks(problem)} | {name: None for name in FLAGS}
    result |= {name: None for name in CHECKER_CHECKS if name not in result}
    notes: dict[str, str] = {}
    tiers = sorted(problem["subtask_tiers"], key=lambda t: t["tier"])
    requested_ms = request["time_limit_ms"] if request else programs.MAX_TIME_LIMIT_MS
    memory_kb = request["memory_limit_mb"] * 1024 if request else None

    over = [f"tier {t['tier']}: {t['time_limit_ms']} ms instead of {requested_ms} ms" for t in tiers
            if request and t["time_limit_ms"] != requested_ms or not request and t["time_limit_ms"] > requested_ms]
    result["limits_honoured"] = not over
    _note(notes, "limits_honoured", over)

    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        runner = runner_class(work)
        generator = runner.workdir / "generator.py"
        generator.write_text(problem["generator_code"], encoding="utf-8")
        generator.chmod(0o644)
        gen = [runner.python, "-I", runner.path(generator)]

        tests: dict[tuple[int, int], bytes] = {}
        failures = []
        for tier in tiers:
            for seed in SEEDS:
                run = runner.run([*gen, str(tier["max_n"]), str(seed)], b"", GENERATOR_LIMIT_MS)
                if run.status != "OK" or not run.stdout.strip():
                    failures.append(f"N={tier['max_n']} seed={seed}: {run.status if run.status != 'OK' else 'empty'}")
                else:
                    tests[(tier["tier"], seed)] = run.stdout
        result["generator_runs"] = not failures
        _note(notes, "generator_runs", failures)
        if tiers:
            probe = tiers[min(1, len(tiers) - 1)]
            first = tests.get((probe["tier"], SEEDS[0]))
            again = runner.run([*gen, str(probe["max_n"]), str(SEEDS[0])], b"", GENERATOR_LIMIT_MS)
            result["generator_deterministic"] = first is not None and again.stdout == first
            small, large = tests.get((tiers[0]["tier"], 1)), tests.get((tiers[-1]["tier"], 1))
            if small is not None and large is not None:
                result["generator_scales"] = len(large) > len(small)

        try:
            binary = runner.compile(problem["reference_solution_cpp"], "reference")
        except programs.CompileError as exc:
            notes["reference_compiles"] = str(exc)[-300:]
            return {**result, "notes": notes}
        result["reference_compiles"] = True
        grader = outputs.Grader(problem, runner)
        any_valid = grader.kind == "any_valid"

        mismatched = []
        for i, case in enumerate(problem["sample_cases"]):
            given, expected = case["input"].encode(), case["output"].encode()
            run = runner.run([binary], given, SAMPLE_LIMIT_MS)
            if run.status != "OK":
                mismatched.append(f"sample {i + 1}: {run.status}")
                continue
            verdicts = [grader.check(given, run.stdout, expected)]
            if any_valid:  # the sample output must be valid too
                verdicts.append(grader.check(given, expected, run.stdout))
            if failed := next((v.failure for v in verdicts if v.failure), None):
                mismatched.append(f"sample {i + 1}: {failed}")
            elif not all(v.accepted for v in verdicts):
                mismatched.append(f"sample {i + 1}: wrong output")
        result["samples_match"] = not mismatched
        _note(notes, "samples_match", mismatched)

        slow, heavy, answers, inputs = [], [], {}, {}
        for tier in tiers:
            limit = requested_ms if request else min(tier["time_limit_ms"], requested_ms)
            for seed in SEEDS:
                test = tests.get((tier["tier"], seed))
                if test is None:
                    slow.append(f"tier {tier['tier']} seed {seed}: no test")
                    continue
                run = runner.run([binary], test, limit)
                if run.status != "OK" or not run.stdout.strip():
                    slow.append(f"tier {tier['tier']} seed {seed}: "
                                f"{run.status if run.status != 'OK' else 'empty'} {run.time_ms}ms / {limit}ms")
                elif memory_kb is not None and run.memory_kb > memory_kb:
                    heavy.append(f"tier {tier['tier']} seed {seed}: {run.memory_kb} KB > {memory_kb} KB")
                answers[(tier["tier"], seed)] = run.stdout
                inputs[(tier["tier"], seed)] = test
        result["reference_runs_all_tiers"] = not slow
        result["reference_within_memory"] = not slow and not heavy
        _note(notes, "reference_runs_all_tiers", slow)
        _note(notes, "reference_within_memory", heavy)
        if tiers:
            top = tiers[-1]["tier"]
            if (top, 1) in answers and (top, 2) in answers:
                result["reference_output_varies"] = answers[(top, 1)] != answers[(top, 2)]
        if any_valid:
            _check_checker(grader, problem, inputs, answers, result, notes)
    return {**result, "notes": notes}


def _check_checker(grader: outputs.Grader, problem: dict, inputs: dict, answers: dict, result: dict,
                   notes: dict) -> None:
    """The checker accepts the reference and rejects broken copies of it (any_valid only)."""
    refused, accepted = [], []
    cases = [(f"tier {t} seed {s}", inputs[(t, s)], answers[(t, s)]) for t, s in sorted(answers)]
    cases += [(f"sample {i + 1}", c["input"].encode(), c["output"].encode())
              for i, c in enumerate(problem["sample_cases"])]
    for name, given, answer in cases:
        verdict = grader.check(given, answer, answer)
        if not verdict.accepted:
            refused.append(f"{name}: {verdict.failure or 'rejected the reference output'}")
        if name.startswith("sample"):
            continue
        for label, broken in outputs.corruptions(answer):
            verdict = grader.check(given, broken, answer)
            if verdict.accepted or verdict.failure:
                accepted.append(f"{name} {label}: {verdict.failure or 'accepted'}")
    result["checker_accepts_reference"] = bool(cases) and not refused
    result["checker_rejects_corrupted"] = bool(answers) and not accepted
    _note(notes, "checker_accepts_reference", refused)
    _note(notes, "checker_rejects_corrupted", accepted)
