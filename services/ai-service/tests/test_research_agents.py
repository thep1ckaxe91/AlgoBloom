"""Research directions #16 (revise) and #17 (adversarial solutions): agents and summaries, offline."""

import asyncio
import json

import pytest

from app.agents import AdversarialSolver, ProblemGenerator, prompts
from app.errors import AIErrorCode, AIServiceError
from app.llm_client import RetryPolicy
from app.llm_client.mock import _fixture
from evaluation import research_live
from tests.conftest import AUTH, GENERATE_REQUEST

CODE = "#include <cstdio>\nint main(){return 0;}\n"


class Scripted:
    model_version = "scripted"

    def __init__(self, *answers):
        self.answers = list(answers)
        self.requests = []

    async def complete_json(self, request):
        self.requests.append(request)
        return self.answers.pop(0)


def _policy():
    return RetryPolicy(max_retries=0, base_backoff_ms=1)


def _solutions(*kinds):
    return json.dumps({"solutions": [{"kind": k, "explanation": f"{k} one", "code_cpp": CODE} for k in kinds]})


def _problem():
    data = json.loads(_fixture("generate_problem"))
    data["model_version"] = "old"
    return data


def test_revise_sends_previous_problem_and_failures_fenced():
    llm = Scripted(_fixture("generate_problem"))
    failures = [{"check": "samples_match", "note": "sample 1: wrong output"}]
    out = asyncio.run(ProblemGenerator(llm, _policy(), 90_000).revise(GENERATE_REQUEST, _problem(), failures))
    user = llm.requests[0].user
    assert out["model_version"] == "scripted"
    assert "BEGIN PREVIOUS_PROBLEM" in user and "BEGIN CHECK_FAILURES" in user
    assert "samples_match" in user and '"model_version"' not in user
    assert llm.requests[0].system == prompts.generate_system("en")


def test_revise_output_is_validated_like_generate():
    llm = Scripted(json.dumps({"title": "x"}))
    with pytest.raises(AIServiceError) as exc:
        asyncio.run(ProblemGenerator(llm, _policy(), 90_000).revise(GENERATE_REQUEST, _problem(), []))
    assert exc.value.code is AIErrorCode.INVALID_MODEL_OUTPUT


def test_adversary_hides_reference_and_generator():
    llm = Scripted(_solutions("wrong", "slow", "correct"))
    problem = _problem()
    out = asyncio.run(AdversarialSolver(llm, _policy(), 90_000).run(problem, 1000))
    user = llm.requests[0].user
    assert problem["reference_solution_cpp"] not in user and problem["generator_code"] not in user
    assert problem["statement_md"][:40] in user and '"time_limit_ms": 1000' in user
    assert [s["kind"] for s in out["solutions"]] == ["wrong", "slow", "correct"]


@pytest.mark.parametrize("kinds", [("wrong", "wrong", "correct"), ("wrong", "slow")])
def test_adversary_needs_one_of_each_kind(kinds):
    llm = Scripted(_solutions(*kinds))
    with pytest.raises(AIServiceError) as exc:
        asyncio.run(AdversarialSolver(llm, _policy(), 90_000).run(_problem(), 1000))
    assert exc.value.code is AIErrorCode.INVALID_MODEL_OUTPUT


def test_inject_breaks_exactly_one_thing():
    problem, request = _problem(), dict(GENERATE_REQUEST)
    bad = research_live.inject(problem, request, "sample_output")
    assert bad["sample_cases"][0]["output"] != problem["sample_cases"][0]["output"]
    assert bad["reference_solution_cpp"] == problem["reference_solution_cpp"]
    bad = research_live.inject(problem, request, "tier_time_limit")
    assert bad["subtask_tiers"][-1]["time_limit_ms"] == 2 * request["time_limit_ms"]
    bad = research_live.inject(problem, request, "reference_compile")
    assert bad["reference_solution_cpp"].count(";") == problem["reference_solution_cpp"].count(";") - 1
    assert problem == _problem()  # original untouched


def _sol(kind, *, compiles=True, samples=True, killed=False, tle=False):
    return {"kind": kind, "compiles": compiles, "passes_samples": samples, "killed": killed, "tle_largest_tier": tle}


def test_summarize_adversarial_thresholds():
    ok = {"outcome": "ok", "solutions": [_sol("wrong", killed=True), _sol("slow", killed=True, tle=True),
                                         _sol("correct")]}
    records = [ok] * 8 + [{"outcome": "INVALID_MODEL_OUTPUT"}] * 2
    res = research_live.summarize_adversarial(records)
    assert res["adversarial_valid"]["count"] == 16 and res["adversarial_valid"]["of"] == 20
    assert res["kill_rate_all"]["pct"] == 100.0
    assert res["pass"] == {"adversarial_valid >= 70%": True, "slow TLE at largest tier >= 60% of valid slow": True,
                           "correct control passes all tests on >= 8/10": True}


def test_summarize_revise_ignores_undetected_faults():
    records = [{"outcome": "ok", "fault": "sample_output", "fixed": True, "regressions": [], "title_kept": True}] * 7
    records += [{"outcome": "ok", "fault": "tier_time_limit", "fixed": False, "regressions": ["samples_match"]}]
    records += [{"outcome": "fault_not_detected", "fault": "reference_compile"}]
    res = research_live.summarize_revise(records)
    assert res["fixed"]["of"] == 8 and res["fixed"]["count"] == 7 and res["fault_not_detected"] == 1
    assert res["pass"] == {"fixed >= 70%": True, "regression <= 10%": False}


# --- generate-problem with revision (#16) ------------------------------------------------------
def _revision_body(**overrides):
    revision = {"attempt": 1, "previous_problem": json.loads(_fixture("generate_problem")) | {"model_version": "m"},
                "failures": [{"check": "samples_match", "note": "sample 1: wrong output"}]} | overrides
    return dict(GENERATE_REQUEST) | {"revision": revision}


def test_generate_with_revision_calls_revise(make_client):
    llm = Scripted(_fixture("generate_problem"))
    r = make_client(llm=llm).post("/internal/ai/generate-problem", headers=AUTH, json=_revision_body())
    assert r.status_code == 200, r.text
    assert "BEGIN CHECK_FAILURES" in llm.requests[0].user
    assert '"revision"' not in llm.requests[0].user  # the request block holds only the teacher's fields


@pytest.mark.parametrize(("overrides", "field"), [
    ({"attempt": 3}, "revision.attempt"),
    ({"failures": []}, "revision.failures"),
    ({"previous_problem": {"title": "x"}}, "revision.previous_problem.slug"),
])
def test_generate_revision_is_validated(make_client, overrides, field):
    llm = Scripted()
    r = make_client(llm=llm).post("/internal/ai/generate-problem", headers=AUTH, json=_revision_body(**overrides))
    assert r.status_code == 422
    assert field in {d["field"] for d in r.json()["error"]["details"]}
    assert llm.requests == []


# --- R7 / R8 summaries ---------------------------------------------------------------------------
def test_generate_prompt_asks_for_extreme_tests_on_even_seeds():
    assert "When seed is even" in prompts.generate_system("en")
    assert "When seed is even" in prompts.generate_system("vi")


def test_summarize_extreme_thresholds():
    sols = [_sol("wrong", killed=True), _sol("slow", killed=True, tle=True), _sol("correct")]
    records = [{"outcome": "ok", "passes_checks": True, "solutions": sols}] * 9
    records += [{"outcome": "ok", "passes_checks": False}]
    res = research_live.summarize_extreme(records)
    assert res["passes_checks"]["count"] == 9 and res["adversarial_runs"] == 9
    assert res["wrong_killed"]["pct"] == 100.0
    assert all(res["pass"].values())


def test_summarize_natural_needs_three_failures():
    ok = {"outcome": "ok", "failed_first": [], "attempts": [], "passes_final": True}
    bad_fixed = {"outcome": "ok", "failed_first": ["samples_match"], "attempts": [{"attempt": 1}],
                 "passes_final": True}
    bad_left = {"outcome": "ok", "failed_first": ["samples_match"], "attempts": [{}, {}], "passes_final": False}
    two = research_live.summarize_natural([ok, bad_fixed, bad_left, {"id": "x", "outcome": "INVALID_MODEL_OUTPUT"}])
    assert two["verdict"].startswith("INCONCLUSIVE") and two["not_revisable"] == {"x": "INVALID_MODEL_OUTPUT"}
    three = research_live.summarize_natural([bad_fixed, bad_fixed, bad_left])
    assert three["verdict"] == "PASS" and three["fixed_on_attempt"] == {1: 2, 2: 0}
    assert research_live.summarize_natural([bad_left, bad_left, bad_fixed])["verdict"] == "FAIL"


def test_requests_option_is_for_natural_and_kinds_only():
    with pytest.raises(SystemExit):
        research_live.main(["extreme", "--requests", "x.json"])


def test_request_files_are_disjoint():
    gen = research_live.HERE / "generate"
    files = [gen / "requests.json", research_live.HARD_REQUESTS, gen / "requests-r8b.json", research_live.R9_REQUESTS,
             research_live.R9B_REQUESTS, research_live.R9C_REQUESTS]
    ids = [pid for f in files for pid, _ in research_live._requests(f)]
    assert len(ids) == len(set(ids)) == 91


def test_r9c_condition_four_separates_unreached_bugs():
    def rec(exact):
        wrong = _sol("wrong", killed=False) | {"tests": [{"status": "OK", "exact": exact}]}
        return _r9("B", "any_valid") | {"solutions": [wrong, _sol("slow", killed=True), _sol("correct")]}
    res = research_live.summarize_kinds([rec("OK")] * 4 + [rec("WA")])
    b = res["B_checker"]
    assert b["all_four"]["count"] == 0 and b["all_four_r9c"]["count"] == 4 and b["wrong_unreached_by_tests"] == 4
    assert res["verdict"] == {"B": "FAIL", "B_r9c": "PASS"}  # 4/5 = 80%


def test_r9b_plan_is_arm_b_only_and_summary_skips_missing_arms():
    plan = research_live.r9_plan(research_live.R9B_REQUESTS)
    assert len(plan) == 19 and {a for a, *_ in plan} == {"B"}
    records = [_r9("B", "any_valid")] * 5 + [_r9("B", "any_valid", correct_ok=False)]
    records += [{"arm": "B", "id": "z", "group": "multi", "outcome": "INVALID_MODEL_OUTPUT",
                 "error": {"details": [{"field": "output_kind", "reason": "x"}]}}]
    res = research_live.summarize_kinds(records)
    assert res["verdict"] == {"B": "PASS", "B_r9c": "PASS"} and res["B_checker"]["invalid_kind"] == 1
    assert res["B_checker"]["correct_not_accepted_because"] == {"program": 1}


def test_r9_plan_arms():
    plan = research_live.r9_plan()
    arms = {a: [p for p in plan if p[0] == a] for a in "ABC"}
    assert (len(arms["A"]), len(arms["B"]), len(arms["C"])) == (10, 13, 10)
    assert all("output_kinds" not in req for _, _, _, req in arms["A"] + arms["C"])
    assert all(req["output_kinds"] == ["exact", "any_valid", "float"] for _, _, _, req in arms["B"])


def _r9(arm, kind="exact", *, passes=True, correct_ok=True, wrong_killed=True, exact_wa=False, group="multi"):
    tests = [{"status": "OK"} | ({"exact": "WA"} if exact_wa else {})]
    sols = [_sol("wrong", killed=wrong_killed), _sol("slow", killed=True, tle=True),
            _sol("correct", killed=not correct_ok) | {"tests": tests}]
    rec = {"arm": arm, "id": "x", "group": group, "outcome": "ok", "output_kind": kind, "passes_checks": passes,
           "checks": {"checker_accepts_reference": passes, "checker_rejects_corrupted": passes}}
    return rec | ({"solutions": sols} if passes and arm != "C" else {})


def test_summarize_kinds_verdicts():
    records = [_r9("A")] * 9 + [_r9("A", correct_ok=False)]
    records += [_r9("B", "any_valid", exact_wa=True)] * 5 + [_r9("B", "any_valid", wrong_killed=False)]
    records += [_r9("B", "any_valid", passes=False) | {"revision": {"passes_checks": True}}]
    records += [_r9("B")] * 3 + [_r9("B", "float", group="float")] * 3
    records += [_r9("C")] * 9 + [{"arm": "C", "id": "y", "group": "standard", "outcome": "UPSTREAM_TIMEOUT"}]
    res = research_live.summarize_kinds(records)
    assert res["A_exact_only"]["correct_accepted"]["count"] == 9
    b = res["B_checker"]
    assert b["any_valid"] == 7 and b["all_four"]["count"] == 5 and b["exact_would_reject_correct"] == 5
    assert b["revised_after_failed_checks"] == "1/1" and b["kinds_float_group"] == {"float": 3}
    assert res["verdict"] == {"A": "PASS", "B": "PASS", "C": "PASS", "B_r9c": "PASS"}  # 5/7 = 71%
    few = research_live.summarize_kinds([_r9("B", "any_valid")] * 4)
    assert few["verdict"]["B"].startswith("INCONCLUSIVE")


def test_r9_request_finds_the_stored_request():
    assert research_live.r9_request({"arm": "B", "id": "r9b-2sat-2000"})["output_kinds"] == research_live.ALL_KINDS
    assert "output_kinds" not in research_live.r9_request({"arm": "A", "id": "r9-2sat-2200"})
    with pytest.raises(KeyError):
        research_live.r9_request({"arm": "B", "id": "nope"})
