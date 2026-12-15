"""Case store: confirmed failures of AI-written problems and whether a revision fixed them.

One case = one failure code seen on one problem, confirmed by running it (sandbox, oracle) or by a
person (hand, teacher). Stored as JSONL, one case per line. Used for:
- hints_for: up to 2 past successful fixes with the same code, shown to the model when it revises;
- failure_rates: counts per code, for routing;
- a regression set.
"""

import difflib
import json
import re
from dataclasses import asdict, dataclass, fields
from datetime import date
from pathlib import Path

from evaluation import outputs

DESCRIPTIONS: dict[str, str] = {
    "GENERATOR_FAILED": "The generator crashed, timed out or printed nothing for some tier.",
    "GENERATOR_NONDETERMINISTIC": "The generator printed a different test for the same N and seed.",
    "INPUT_INVALID": "An input validator rejected a generated input.",
    "REFERENCE_COMPILE_ERROR": "The reference solution does not compile.",
    "REFERENCE_RUNTIME_ERROR": "The reference crashed or printed nothing on a generated test.",
    "REFERENCE_TLE": "The reference went over the time limit on a generated test.",
    "REFERENCE_MEMORY": "The reference went over the memory limit on a generated test.",
    "SAMPLE_MISMATCH": "The reference does not reproduce a sample output (or the checker refuses it).",
    "LIMITS_INVALID": "A tier's time limit differs from the requested one.",
    "ORACLE_MISMATCH": "The reference differs from an independent brute force on a small test.",
    "CHECKER_REJECTS_REFERENCE": "The checker rejects the reference output (any_valid).",
    "CHECKER_ACCEPTS_CORRUPTED": "The checker accepts, or fails on, a broken copy of the reference output.",
    "CHECKER_DISAGREES_ORACLE": "The checker's verdict differs from an independent check of the output.",
    "OUTPUT_KIND_INVALID": "The output_kind is not allowed by the request, or a field it needs is missing.",
    "SCHEMA_INVALID": "The response fails schema or field validation for another reason.",
    "REFERENCE_VERIFICATION_FAILED": "The Judge's self-check of the reference failed for a reason it does not name.",
}
CODES: tuple[str, ...] = tuple(DESCRIPTIONS)
KINDS: tuple[str, ...] = outputs.KINDS
CONFIRMED_BY = ("sandbox", "oracle", "hand", "teacher")
MAX_FAILURE = 300
MAX_FIX = 600
MAX_DIFF_LINES = 20
CODE_FIELDS = ("reference_solution_cpp", "generator_code", "checker_code")

_BY_CHECK = {
    "limits_honoured": "LIMITS_INVALID",
    "generator_runs": "GENERATOR_FAILED",
    "generator_deterministic": "GENERATOR_NONDETERMINISTIC",
    "reference_compiles": "REFERENCE_COMPILE_ERROR",
    "samples_match": "SAMPLE_MISMATCH",
    "reference_runs_all_tiers": "REFERENCE_RUNTIME_ERROR",
    "reference_within_memory": "REFERENCE_MEMORY",
    "checker_accepts_reference": "CHECKER_REJECTS_REFERENCE",
    "checker_rejects_corrupted": "CHECKER_ACCEPTS_CORRUPTED",
}
# Judge (judge-worker/internal/verify/handler.go) codes that describe the problem, not the worker.
_BY_JUDGE = {
    "REFERENCE_COMPILE_ERROR": "REFERENCE_COMPILE_ERROR",
    "GENERATOR_FAILED": "GENERATOR_FAILED",
    "GENERATOR_EMPTY_OUTPUT": "GENERATOR_FAILED",
    "REFERENCE_RUNTIME_ERROR": "REFERENCE_RUNTIME_ERROR",
    "REFERENCE_EMPTY_OUTPUT": "REFERENCE_RUNTIME_ERROR",
    "REFERENCE_VERIFICATION_FAILED": "REFERENCE_VERIFICATION_FAILED",
}
_JUDGE_INFRA = ("INVALID_VERIFY_JOB", "WORKER_MISCONFIGURED", "WORKER_IO_ERROR", "ZIP_WRITE_ERROR",
                "ZIP_CLOSE_ERROR", "INIT_YAML_ERROR", "STORAGE_WRITE_ERROR", "VERIFY_GRADER_ERROR")
# DMOJ status in a REFERENCE_VERIFICATION_FAILED message ("status=TLE"), as normalized by the Judge.
_BY_DMOJ_STATUS = {"TLE": "REFERENCE_TLE", "MLE": "REFERENCE_MEMORY", "RE": "REFERENCE_RUNTIME_ERROR",
                   "CE": "REFERENCE_COMPILE_ERROR"}


def _segments(note: str) -> list[str]:
    """The detail after 'label:' in each '; '-joined item of a check note."""
    return [part.split(":", 1)[1].strip() if ":" in part else part.strip() for part in note.split("; ") if part]


def code_for_check(check: str, note: str = "") -> str:
    """The failure code for a failing check of evaluation/checks.py (the note refines a few)."""
    if check not in _BY_CHECK:
        raise ValueError(f"unknown check: {check!r}")
    details = _segments(note)
    if check == "reference_runs_all_tiers":
        if details and all(d == "no test" for d in details):
            return "GENERATOR_FAILED"  # the generator gave no test to run on
        return "REFERENCE_TLE" if re.search(r"\bTLE\b|\btime\b", note, re.IGNORECASE) else "REFERENCE_RUNTIME_ERROR"
    if check == "samples_match" and details:
        statuses = {d.split()[0] for d in details}
        if statuses <= {"RE", "TLE"}:  # the reference did not finish on a sample
            return "REFERENCE_TLE" if "TLE" in statuses else "REFERENCE_RUNTIME_ERROR"
    return _BY_CHECK[check]


def code_for_judge(error_code: str, message: str = "") -> str:
    """The failure code for a Judge verify error_code; the message names the status for
    REFERENCE_VERIFICATION_FAILED. Worker or storage errors are not problem failures."""
    if error_code in _JUDGE_INFRA:
        raise ValueError(f"{error_code} is a Judge worker error, not a problem failure")
    if error_code not in _BY_JUDGE:
        raise ValueError(f"unknown Judge error code: {error_code!r}")
    if error_code == "REFERENCE_VERIFICATION_FAILED":
        found = re.search(r"status=([A-Z]+)", message)
        if found and found.group(1) in _BY_DMOJ_STATUS:
            return _BY_DMOJ_STATUS[found.group(1)]
    return _BY_JUDGE[error_code]


@dataclass
class Case:
    id: str
    code: str
    kind: str
    tags: list[str]
    source: str
    failure: str
    fixed: bool | None
    fix: str
    confirmed_by: str
    added: str

    def __post_init__(self) -> None:
        if not isinstance(self.id, str) or not self.id.strip():
            raise ValueError("case id is empty")
        if self.code not in CODES:
            raise ValueError(f"{self.id}: unknown code {self.code!r}")
        if self.kind not in KINDS:
            raise ValueError(f"{self.id}: unknown kind {self.kind!r}")
        if not isinstance(self.tags, list) or not all(isinstance(t, str) for t in self.tags):
            raise ValueError(f"{self.id}: tags must be a list of strings")
        if not isinstance(self.source, str) or not self.source.strip():
            raise ValueError(f"{self.id}: source is empty")
        if not isinstance(self.failure, str) or len(self.failure) > MAX_FAILURE:
            raise ValueError(f"{self.id}: failure must be a string of at most {MAX_FAILURE} chars")
        if not (self.fixed is None or isinstance(self.fixed, bool)):
            raise ValueError(f"{self.id}: fixed must be true, false or null")
        if not isinstance(self.fix, str) or len(self.fix) > MAX_FIX:
            raise ValueError(f"{self.id}: fix must be a string of at most {MAX_FIX} chars")
        if self.confirmed_by not in CONFIRMED_BY:
            raise ValueError(f"{self.id}: confirmed_by must be one of {CONFIRMED_BY}")
        try:
            date.fromisoformat(self.added)
        except (TypeError, ValueError):
            raise ValueError(f"{self.id}: added must be an ISO date, got {self.added!r}") from None

    def to_dict(self) -> dict:
        return asdict(self)

    @classmethod
    def from_dict(cls, data: dict) -> "Case":
        names = [f.name for f in fields(cls)]
        if not isinstance(data, dict):
            raise TypeError("a case must be a JSON object")
        if missing := [n for n in names if n not in data]:
            raise ValueError(f"case {data.get('id')!r}: missing {missing}")
        if extra := sorted(set(data) - set(names)):
            raise ValueError(f"case {data.get('id')!r}: unknown fields {extra}")
        return cls(**{n: data[n] for n in names})


def load(path: Path | str) -> list[Case]:
    """All cases in a JSONL file (none if it does not exist yet)."""
    path = Path(path)
    if not path.exists():
        return []
    cases, seen = [], set()
    for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        if not line.strip():
            continue
        try:
            case = Case.from_dict(json.loads(line))
        except (ValueError, TypeError) as exc:  # bad JSON or a bad case
            raise ValueError(f"{path}:{number}: {exc}") from None
        if case.id in seen:
            raise ValueError(f"{path}:{number}: duplicate id {case.id!r}")
        seen.add(case.id)
        cases.append(case)
    return cases


def dumps(case: Case) -> str:
    return json.dumps(case.to_dict(), ensure_ascii=False)


def append(path: Path | str, case: Case) -> None:
    """Add one case; refuses an id already in the file."""
    path = Path(path)
    if any(c.id == case.id for c in load(path)):
        raise ValueError(f"duplicate id {case.id!r}")
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("a", encoding="utf-8") as f:
        f.write(dumps(case) + "\n")


def hints_for(cases: list[Case], code: str, kind: str, limit: int = 2,
              exclude_sources: tuple[str, ...] | list[str] | set[str] = ()) -> list[Case]:
    """Past successful fixes for this code: same kind first, then the most recent."""
    if code not in CODES:
        raise ValueError(f"unknown code {code!r}")
    excluded = set(exclude_sources)
    found = [c for c in cases if c.fixed is True and c.code == code and c.source not in excluded]
    found.sort(key=lambda c: c.id)  # ties stay in a fixed order
    found.sort(key=lambda c: c.added, reverse=True)
    found.sort(key=lambda c: c.kind != kind)
    return found[:max(limit, 0)]


def failure_rates(cases: list[Case]) -> dict[str, dict]:
    """Per code: how many cases, and how many a revision fixed, did not fix, or was not tried on."""
    rates: dict[str, dict] = {}
    for code in CODES:
        mine = [c for c in cases if c.code == code]
        fixed = sum(c.fixed is True for c in mine)
        not_fixed = sum(c.fixed is False for c in mine)
        rates[code] = {"cases": len(mine), "fixed": fixed, "not_fixed": not_fixed,
                       "not_tried": sum(c.fixed is None for c in mine),
                       "fix_rate": round(fixed / (fixed + not_fixed), 3) if fixed + not_fixed else None}
    return rates


def _diff(before: str, after: str) -> list[str]:
    """Changed lines of a unified diff (no context), at most MAX_DIFF_LINES of them."""
    lines, changed = [], 0
    for line in difflib.unified_diff(before.splitlines(), after.splitlines(), lineterm="", n=0):
        if line.startswith(("---", "+++")):
            continue
        if line.startswith("@@"):
            if changed < MAX_DIFF_LINES:  # a hunk header only when some of its lines will show
                lines.append(line)
            continue
        changed += 1
        if changed <= MAX_DIFF_LINES:
            lines.append(line)
    if changed > MAX_DIFF_LINES:
        lines.append(f"... {changed - MAX_DIFF_LINES} more changed lines")
    return lines


def fix_summary(before: dict, after: dict) -> str:
    """What a revision changed: the top-level fields, then a short diff of each changed program."""
    changed = sorted(k for k in set(before) | set(after) if before.get(k) != after.get(k))
    if not changed:
        return "no field changed"
    parts = ["changed: " + ", ".join(changed)]
    for name in CODE_FIELDS:
        if name in changed:
            parts.append(f"{name}:")
            parts.extend(_diff(before.get(name) or "", after.get(name) or ""))
    text = "\n".join(parts)
    return text if len(text) <= MAX_FIX else text[:MAX_FIX - 3] + "..."
