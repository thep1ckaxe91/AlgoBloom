"""evaluation/outputs.py and the any_valid checks in evaluation/checks.py (team-written code, LocalRunner)."""

import json

import pytest

from app.llm_client.mock import _fixture
from evaluation import checks, outputs, sandbox

LOCAL = sandbox.LocalRunner
REQUEST = {"tags": ["implementation"], "difficulty": 1200, "time_limit_ms": 2000, "memory_limit_mb": 256}

# "Print any position of a maximum": several correct outputs per input.
GENERATOR = """import random, sys
n, seed = int(sys.argv[1]), int(sys.argv[2])
rng = random.Random(seed)
print(n)
print(" ".join(str(rng.randint(1, 5)) for _ in range(n)))
"""
REFERENCE = """#include <cstdio>
int main(){int n;scanf("%d",&n);int best=0,pos=1;for(int i=1;i<=n;i++){int x;scanf("%d",&x);if(x>best){best=x;pos=i;}}
printf("%d\\n",pos);}
"""
CHECKER = """import sys
try:
    data = open(sys.argv[1]).read().split()
    n, a = int(data[0]), [int(x) for x in data[1:]]
except Exception:
    sys.exit(3)
try:
    tokens = open(sys.argv[2]).read().split()
    if len(tokens) != 1:
        sys.exit(1)
    i = int(tokens[0])
except Exception:
    sys.exit(1)
sys.exit(0 if 1 <= i <= n and a[i - 1] == max(a) else 1)
"""


def _problem(**fields):
    base = json.loads(_fixture("generate_problem"))
    base |= {"generator_code": GENERATOR, "reference_solution_cpp": REFERENCE,
             "sample_cases": [{"input": "3\n1 5 5\n", "output": "3\n"}],
             "output_kind": "any_valid", "checker_code": CHECKER}
    for t in base["subtask_tiers"]:
        t["time_limit_ms"] = REQUEST["time_limit_ms"]
    return {k: v for k, v in (base | fields).items() if v is not None}


def test_floats_match_follows_dmoj_default():
    assert outputs.floats_match(b"0.3333334\n", b"0.333333333\n", 6)
    assert not outputs.floats_match(b"0.334\n", b"0.333333333\n", 6)
    assert outputs.floats_match(b"1000000.5\n", b"1000000.0\n", 6)  # relative error 5e-7
    assert outputs.floats_match(b"YES 1.0\n\n", b"YES 1.0000001\n", 6)
    assert not outputs.floats_match(b"NO 1.0\n", b"YES 1.0\n", 6)
    assert not outputs.floats_match(b"nan\n", b"1.0\n", 6)
    assert not outputs.floats_match(b"1.0 2.0\n", b"1.0\n", 6)


def test_corruptions_are_never_the_answer():
    cases = dict(outputs.corruptions(b"YES\n0 1 1\n"))
    assert cases == {"empty": b"", "garbled_first_token": b"# 0 1 1\n", "truncated": b"YES 0 1\n"}
    assert "truncated" not in dict(outputs.corruptions(b"42\n"))


def test_any_valid_problem_passes_with_a_sound_checker():
    result = checks.check_problem(_problem(), REQUEST, LOCAL)
    assert all(result[c] for c in checks.applicable(result)), result["notes"]
    assert checks.applicable(result) == checks.CHECKS + checks.CHECKER_CHECKS


def test_exact_grading_would_reject_the_other_valid_sample():
    result = checks.check_problem(_problem(output_kind=None, checker_code=None), REQUEST, LOCAL)
    assert result["samples_match"] is False and result["checker_accepts_reference"] is None
    assert checks.applicable(result) == checks.CHECKS


def test_a_checker_that_accepts_everything_is_caught():
    lax = "import sys\nsys.argv\nsys.exit(0)\n"
    result = checks.check_problem(_problem(checker_code=lax), REQUEST, LOCAL)
    assert result["checker_accepts_reference"] is True
    assert result["checker_rejects_corrupted"] is False
    assert "accepted" in result["notes"]["checker_rejects_corrupted"]


def test_a_crashing_checker_is_a_failure_not_a_rejection():
    broken = "import sys\nsys.argv\nsys.exit(3)\n"
    result = checks.check_problem(_problem(checker_code=broken), REQUEST, LOCAL)
    assert result["checker_accepts_reference"] is False
    assert result["checker_rejects_corrupted"] is False
    assert "exit 3" in result["notes"]["checker_accepts_reference"]


@pytest.mark.parametrize(("output", "accepted"), [(b"2\n", True), (b"3\n", True), (b"1\n", False), (b"", False)])
def test_grader_runs_the_checker(tmp_path, output, accepted):
    grader = outputs.Grader(_problem(), LOCAL(tmp_path))
    verdict = grader.check(b"3\n1 5 5\n", output, b"2\n")
    assert verdict == outputs.Verdict(accepted)
    assert sorted(p.name for p in tmp_path.iterdir()) == ["checker.py"]  # per-call files removed


@pytest.mark.skipif(sandbox.docker_available() is not None, reason="sandbox image not available")
def test_any_valid_checks_run_in_the_sandbox():
    result = checks.check_problem(_problem(), REQUEST, sandbox.DockerRunner)
    assert all(result[c] for c in checks.applicable(result)), result["notes"]
