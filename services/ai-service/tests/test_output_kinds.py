"""output_kinds (request) and output_kind / float_precision / checker_code (response)."""

import asyncio
import json

import pytest

from app import schemas
from app.agents import ProblemGenerator, prompts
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


def test_prompt_explains_kinds_and_the_checker_contract():
    system = prompts.generate_system("en")
    assert "absent means [\"exact\"]" in system and "lexicographically smallest" in system
    assert "checker.py <input_file> <output_file> <answer_file>" in system
