"""Research directions #16 (revise) and #17 (adversarial solutions): agents and summaries, offline."""

import asyncio
import json

import pytest

from app.agents import AdversarialSolver, ProblemGenerator, prompts
from app.errors import AIErrorCode, AIServiceError
from app.llm_client import RetryPolicy
from app.llm_client.mock import _fixture
from evaluation import research_live
from tests.conftest import GENERATE_REQUEST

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
