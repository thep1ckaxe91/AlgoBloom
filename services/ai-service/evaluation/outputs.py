"""Grade one output against the reference answer the way the judge would, by the problem's output_kind.

- exact (or absent): same whitespace-separated tokens (DMOJ `standard`).
- float: DMOJ `floats`, default error mode: each token within absolute or relative error
  10^-float_precision; tokens that are not numbers must match exactly.
- any_valid: the problem's checker_code in the sandbox, testlib order
  `checker.py <input_file> <output_file> <answer_file>` (output = contestant, answer = reference).
  Exit 0 accepts, 1 or 2 rejects; anything else (exit 3, a crash signal, a timeout) is a checker
  failure. A Python exception also exits 1, so a crash on bad output looks like a rejection.
"""

import itertools
import math
from dataclasses import dataclass
from pathlib import Path

from evaluation import programs

KINDS = ("exact", "any_valid", "float")
CHECKER_LIMIT_MS = 5_000
_REJECT_CODES = (1, 2)


@dataclass(frozen=True)
class Verdict:
    accepted: bool
    failure: str | None = None  # the checker itself failed: neither a clean accept nor a clean reject


def kind_of(problem: dict) -> str:
    return problem.get("output_kind") or "exact"


def floats_match(output: bytes, answer: bytes, precision: int) -> bool:
    """DMOJ `floats` with error_mode default (empty lines ignored)."""
    out_lines = [line for line in output.splitlines() if line.strip()]
    ans_lines = [line for line in answer.splitlines() if line.strip()]
    if len(out_lines) != len(ans_lines):
        return False
    eps = 10.0 ** -precision
    for out_line, ans_line in zip(out_lines, ans_lines, strict=True):
        out_tokens, ans_tokens = out_line.split(), ans_line.split()
        if len(out_tokens) != len(ans_tokens):
            return False
        for o, a in zip(out_tokens, ans_tokens, strict=True):
            try:
                want = float(a)
            except ValueError:
                if o != a:
                    return False
                continue
            try:
                got = float(o)
            except ValueError:
                return False
            if math.isnan(got) or not (abs(got - want) <= eps or abs(want) >= eps and abs(1.0 - got / want) <= eps):
                return False
    return True


def corruptions(answer: bytes) -> list[tuple[str, bytes]]:
    """Outputs a checker must reject whatever the problem: empty, last token cut, first token garbled."""
    tokens = answer.split()
    cases = [("empty", b""), ("garbled_first_token", b" ".join([b"#", *tokens[1:]]) + b"\n")]
    if len(tokens) >= 2:
        cases.append(("truncated", b" ".join(tokens[:-1]) + b"\n"))
    return cases


class Grader:
    """One per problem and runner; any_valid writes checker.py into the runner's work directory."""

    def __init__(self, problem: dict, runner):
        self.kind = kind_of(problem)
        self.precision = problem.get("float_precision", 6)
        self.runner = runner
        self._ids = itertools.count()
        if self.kind == "any_valid":
            self.checker = Path(runner.workdir) / "checker.py"
            self.checker.write_text(problem["checker_code"], encoding="utf-8")
            self.checker.chmod(0o644)

    def check(self, test_input: bytes, output: bytes, answer: bytes) -> Verdict:
        if self.kind == "float":
            return Verdict(floats_match(output, answer, self.precision))
        if self.kind != "any_valid":
            return Verdict(programs.same_tokens(output, answer))
        n = next(self._ids)
        files = []
        for suffix, data in (("in", test_input), ("out", output), ("ans", answer)):
            path = Path(self.runner.workdir) / f"check{n}.{suffix}"
            path.write_bytes(data)
            path.chmod(0o644)
            files.append(path)
        try:
            run = self.runner.run([self.runner.python, "-I", self.runner.path(self.checker),
                                   *(self.runner.path(f) for f in files)], b"", CHECKER_LIMIT_MS)
        finally:
            for f in files:
                f.unlink(missing_ok=True)
        if run.status == "OK":
            return Verdict(True)
        if run.status == "RE" and run.exit_code in _REJECT_CODES:
            return Verdict(False)
        return Verdict(False, f"checker {run.status} exit {run.exit_code}")
