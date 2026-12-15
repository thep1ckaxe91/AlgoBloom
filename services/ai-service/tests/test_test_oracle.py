"""Test oracle (contract 0.7.0): what the model sees and the per-kind output rules."""

import asyncio
import json

import pytest

from app.agents import TestOracle
from app.agents import oracle as mod
from app.errors import AIServiceError
from app.llm_client import RetryPolicy
from tests.conftest import AUTH, ORACLE_REQUEST, FixedLLM

PROBLEM = ORACLE_REQUEST["problem"] | {"reference_solution_cpp": "SECRET_REF", "generator_code": "SECRET_GEN",
                                       "checker_code": "SECRET_CHK"}


def _run(text, problem=PROBLEM):
    agent = TestOracle(FixedLLM(text), RetryPolicy(max_retries=0, base_backoff_ms=1), 30_000)
    return asyncio.run(agent.run(problem))


def test_model_never_sees_code_or_sample_outputs():
    shown = mod.user(PROBLEM, "exact")
    assert "SECRET" not in shown and PROBLEM["sample_cases"][0]["output"].strip() not in shown.split("sample_inputs")[1]
    assert "sample_inputs" in shown


def test_kind_decides_the_program():
    assert "brute_cpp" in mod.schema("exact")["required"] and "valid_py" in mod.schema("any_valid")["required"]
    out = _run(json.dumps({"validator_py": "import sys\nsys.exit(0)\n", "small_max_n": 8, "approach": "all subsets",
                           "brute_cpp": "int main() { return 0; } // brute"}))
    assert out["output_kind"] == "exact" and out["model_version"] == "fixed-test"


@pytest.mark.parametrize("extra", [{"valid_py": "import sys\nsys.exit(0)  # valid"}, {}])
def test_wrong_program_for_kind_is_invalid_output(extra):
    body = {"validator_py": "import sys\nsys.exit(0)\n", "small_max_n": 8, "approach": "x"} | extra
    with pytest.raises(AIServiceError):
        _run(json.dumps(body))


def test_endpoint_with_mock(client):
    r = client.post("/internal/ai/test-oracle", headers=AUTH, json=ORACLE_REQUEST)
    assert r.status_code == 200 and r.json()["output_kind"] == "exact" and "brute_cpp" in r.json()
