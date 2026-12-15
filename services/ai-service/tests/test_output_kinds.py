"""output_kinds (request) and output_kind / float_precision / checker_code (response)."""

import asyncio
import json

import pytest

from app import schemas
from app.agents import ProblemGenerator, prompts
from app.agents.problem_generator import _model_output_schema
from app.errors import AIErrorCode, AIServiceError
from app.llm_client import RetryPolicy
from app.llm_client.mock import _fixture
from tests.conftest import AUTH, GENERATE_REQUEST
from tests.test_research_agents import Scripted

CHECKER = "import sys\nsys.exit(0 if open(sys.argv[2]).read().split() else 1)\n"


def _problem(**fields):
    data = json.loads(_fixture("generate_problem")) | fields
    return {k: v for k, v in data.items() if v is not None}


def _rules(problem):
    return {(d.field, d.reason) for d in schemas.output_kind_rules(problem)}


@pytest.mark.parametrize("fields", [
    {},
    {"output_kind": "exact"},
    {"output_kind": "float", "float_precision": 6},
    {"output_kind": "any_valid", "checker_code": CHECKER},
])
def test_consistent_kinds_pass(fields):
    problem = _problem(**fields, model_version="m")
    assert schemas.validate(schemas.GENERATE_RESPONSE, problem) == []
    assert schemas.generate_business_rules(problem) == []


@pytest.mark.parametrize(("fields", "field"), [
    ({"output_kind": "any_valid"}, "checker_code"),
    ({"checker_code": CHECKER}, "checker_code"),
    ({"output_kind": "float"}, "float_precision"),
    ({"output_kind": "exact", "float_precision": 6}, "float_precision"),
    ({"output_kind": "any_valid", "checker_code": "print('always accept')  # no argv"}, "checker_code"),
])
def test_inconsistent_kinds_fail(fields, field):
    assert field in {f for f, _ in _rules(_problem(**fields))}


def _generate(answer, request):
    llm = Scripted(json.dumps(answer))
    return asyncio.run(ProblemGenerator(llm, RetryPolicy(max_retries=0, base_backoff_ms=1), 90_000).run(request))


def test_generator_rejects_a_kind_the_request_did_not_allow():
    answer = _problem(output_kind="any_valid", checker_code=CHECKER, model_version=None)
    with pytest.raises(AIServiceError) as exc:
        _generate(answer, GENERATE_REQUEST)  # default: exact only
    assert exc.value.code is AIErrorCode.INVALID_MODEL_OUTPUT
    assert "output_kind" in {d.field for d in exc.value.details}


def test_generator_accepts_an_allowed_kind():
    answer = _problem(output_kind="any_valid", checker_code=CHECKER, model_version=None)
    out = _generate(answer, GENERATE_REQUEST | {"output_kinds": ["exact", "any_valid"]})
    assert out["output_kind"] == "any_valid" and out["checker_code"] == CHECKER


@pytest.mark.parametrize("kinds", [["any_valid"], ["exact", "exact"], ["exact", "text"], []])
def test_request_output_kinds_are_validated(make_client, kinds):
    llm = Scripted()
    r = make_client(llm=llm).post("/internal/ai/generate-problem", headers=AUTH,
                                  json=GENERATE_REQUEST | {"output_kinds": kinds})
    assert r.status_code == 422
    assert any(d["field"].startswith("output_kinds") for d in r.json()["error"]["details"])
    assert llm.requests == []


def test_request_output_kinds_reach_the_model(make_client):
    llm = Scripted(_fixture("generate_problem"))
    r = make_client(llm=llm).post("/internal/ai/generate-problem", headers=AUTH,
                                  json=GENERATE_REQUEST | {"output_kinds": ["exact", "float"]})
    assert r.status_code == 200, r.text
    assert '"output_kinds"' in llm.requests[0].user and "output_kind" not in r.json()


def test_default_prompt_and_schema_are_unchanged_by_output_kinds():
    assert "output_kind" not in prompts.generate_system("en")
    fields = _model_output_schema()["anyOf"][0]["properties"]
    assert not {"output_kind", "float_precision", "checker_code"} & set(fields)


def test_kind_rules_and_fields_follow_the_request():
    system = prompts.generate_system("en", ("exact", "any_valid", "float"))
    assert "lexicographically smallest" in system
    assert "checker.py <input_file> <output_file> <answer_file>" in system
    exact, real, refusal = _model_output_schema(("exact", "float"))["anyOf"]
    assert exact["properties"]["output_kind"]["enum"] == ["exact"] and "float_precision" not in exact["properties"]
    assert real["properties"]["output_kind"]["enum"] == ["float"] and "float_precision" in real["required"]
    assert "checker_code" not in real["properties"] and "unsatisfiable" in refusal["properties"]
    every = _model_output_schema(("exact", "any_valid", "float"))["anyOf"]
    assert "checker_code" in every[1]["required"] and len(every) == 4


def test_model_sees_kind_fields_only_when_allowed():
    llm = Scripted(_fixture("generate_problem"), _fixture("generate_problem"))
    generator = ProblemGenerator(llm, RetryPolicy(max_retries=0, base_backoff_ms=1), 90_000)
    asyncio.run(generator.run(GENERATE_REQUEST))
    asyncio.run(generator.run(GENERATE_REQUEST | {"output_kinds": ["float", "exact"]}))
    first, second = (r.output_schema["anyOf"] for r in llm.requests)
    assert "output_kind" not in first[0]["properties"]
    assert [v["properties"]["output_kind"]["enum"] for v in second[:2]] == [["exact"], ["float"]]
    assert "output_kind" not in llm.requests[0].system and "float_precision" in llm.requests[1].system


# ---------------------------------------------------------------- 0.7.0 revision hints


def test_revise_prompt_unchanged_without_hints():
    from app.agents import prompts

    req, prev, fails = {"tags": ["dp"]}, {"title": "T", "model_version": "m"}, [{"check": "samples_match", "note": "x"}]
    import re

    def same(text: str) -> str:  # fences carry a random id per call
        return re.sub(r"[0-9a-f]{12,}", "ID", text)

    plain = same(prompts.revise_user(req, prev, fails))
    assert same(prompts.revise_user(req, prev, fails, None)) == plain
    assert same(prompts.revise_user(req, prev, fails, [])) == plain
    assert "PAST_FIXES" not in plain
    hinted = same(prompts.revise_user(req, prev, fails, [{"code": "SAMPLE_MISMATCH", "failure": "f", "fix": "d"}]))
    assert hinted.startswith(plain) and "PAST_FIXES" in hinted and prompts.HINTS_NOTE in hinted


def test_request_schema_accepts_hints_and_limits_them():
    from app import schemas

    base = {"tags": ["dp"], "difficulty": "medium", "time_limit_ms": 1000, "memory_limit_mb": 256}
    hint = {"code": "ORACLE_MISMATCH", "failure": "small test differs", "fix": "- a\n+ b"}
    rev = {"attempt": 1, "previous_problem": {}, "failures": [{"check": "samples_match", "note": "x"}]}
    fields = lambda body: {d.field for d in schemas.validate(schemas.GENERATE_REQUEST, body)}  # noqa: E731
    ok = fields(base | {"revision": rev | {"hints": [hint]}})
    assert not any(f.startswith("revision") for f in ok)
    assert any(f.startswith("revision") for f in fields(base | {"revision": rev | {"hints": [hint] * 3}}))
    assert any(f.startswith("revision") for f in fields(base | {"revision": rev | {"hints": [hint | {"code": "x"}]}}))
