"""Build evaluation/store/cases.jsonl from the stored experiment results (read-only, no model call).

Usage (from services/ai-service): uv run python -m evaluation.seed_cases
Rewrites the store from scratch (sorted by id), so running it twice gives the same file.

What becomes a case (see cases.py): each failing check of a record that the sandbox actually ran,
one case per failure code, plus response-validation errors (output_kind, schema). Left out:
- checks that only failed because an earlier step did (no reference binary, no test, no output);
- records a later recheck (recheck.jsonl, same sandbox code as the Judge) shows passing;
- outcomes that say nothing about the problem (timeouts, refusals).
R3 (revise) faults were injected on purpose: those cases carry the tag "injected".
Runs before the sandbox got the Judge's stack (STACK_FIX_FOLDER) tag crashes "stack-8mb".
"""

import argparse
import json
import re
from collections import Counter
from pathlib import Path

from evaluation import checks
from evaluation.cases import MAX_FAILURE, Case, code_for_check, dumps, fix_summary

HERE = Path(__file__).resolve().parent
RESULTS = HERE / "results"
REQUESTS = HERE / "generate"
STORE = HERE / "store" / "cases.jsonl"
PATTERNS = ("2026-12-1[2-5]*research*/**/*.jsonl", "2026-12-12-*/generate.jsonl")
STACK_FIX_FOLDER = "2026-12-15-research-kinds-r9c"  # first run with the Judge's stack in the sandbox
AFTER_COMPILE = ("samples_match", "reference_runs_all_tiers", "reference_within_memory", *checks.CHECKER_CHECKS)
KIND_FIELDS = ("output_kind", "checker_code", "float_precision")


def result_files(root: Path) -> list[Path]:
    found = {p for pattern in PATTERNS for p in root.glob(pattern)}
    return sorted(p for p in found if not any(part.startswith(".") for part in p.relative_to(root).parts))


def request_tags(requests_dir: Path | None) -> dict[str, list[str]]:
    tags: dict[str, list[str]] = {}
    for path in sorted(requests_dir.glob("requests*.json")) if requests_dir else []:
        for item in json.loads(path.read_text(encoding="utf-8")):
            request = item.get("request", {})
            tags[item["id"]] = list(request.get("tags") or ([request["topic"]] if request.get("topic") else []))
    return tags


def confirmed(failed: list[str], notes: dict) -> list[str]:
    """The failing checks that ran and failed by themselves."""
    out = []
    for check in failed:
        if check in AFTER_COMPILE and "reference_compiles" in failed:
            continue  # never ran: no binary
        if check == "reference_within_memory" and not notes.get(check):
            continue  # false because the reference crashed or timed out, not because of memory
        if check in checks.CHECKER_CHECKS and not notes.get(check):
            continue  # no reference output to check
        if check == "generator_deterministic" and "generator_runs" in failed:
            continue  # the probe test may simply be missing
        if check == "reference_runs_all_tiers" and all(
                part.endswith(": no test") for part in notes.get(check, "").split("; ")):
            continue  # the generator's failure, already a case
        out.append(check)
    return out


def _kind_from(text: str) -> str:
    found = re.search(r"\b(any_valid|float|exact)\b", text)
    return found.group(1) if found else "exact"


def _fixed(rec: dict) -> bool | None:
    """Whether the revision in the record passed every check (None: no revision tried)."""
    if "fault" in rec:  # R3: one revision of an injected fault
        return bool(rec.get("fixed")) if rec.get("outcome") != "fault_not_detected" else None
    if "failed_first" in rec:  # R8: up to 2 revisions
        return bool(rec.get("passes_final")) if rec.get("attempts") else None
    if "revision" in rec:  # R9: one revision of a failed any_valid problem
        return rec["revision"].get("passes_checks") is True
    return None


def _fix(rec: dict) -> str:
    """fix_summary when the record holds the problem before and after the revision."""
    before = rec.get("problem_before") or (rec.get("problem") if "revision" in rec else None)
    after = rec.get("revision", {}).get("problem") or rec.get("problem_after")
    return fix_summary(before, after) if isinstance(before, dict) and isinstance(after, dict) else ""


def _failures(rec: dict, rechecked: dict[str, dict]) -> tuple[list[tuple[str, str]], str]:
    """(code, note) pairs for one record, or a reason to skip it."""
    if "fault" in rec:
        if rec.get("outcome") == "fault_not_detected":
            return [], "fault not detected"
        found = confirmed(rec.get("failed_before", []), {})
        return [(code_for_check(c), f"injected fault {rec['fault']}: {c} failed") for c in found], ""
    if "failed_first" in rec:
        notes = rec.get("notes_first", {})
        return [(code_for_check(c, notes.get(c, "")), notes.get(c, f"{c} failed"))
                for c in confirmed(rec["failed_first"], notes)], ""
    if "before_passes_checks" in rec:  # recheck.jsonl
        notes = rec.get("notes", {})
        return [(code_for_check(c, notes.get(c, "")), notes.get(c, f"{c} failed"))
                for c in confirmed(rec.get("failed", []), notes)], ""
    if isinstance(rec.get("checks"), dict):
        notes = rec.get("notes") or rec["checks"].get("notes") or {}
        failed = [c for c in (*checks.CHECKS, *checks.CHECKER_CHECKS) if rec["checks"].get(c) is False]
        if failed and rec["id"] in rechecked and rec.get("output_kind") == "any_valid":
            return [], "failed, but superseded by recheck.jsonl"
        return [(code_for_check(c, notes.get(c, "")), notes.get(c, f"{c} failed"))
                for c in confirmed(failed, notes)], ""
    if rec.get("outcome") == "INVALID_MODEL_OUTPUT":
        found = []
        for detail in rec.get("error", {}).get("details", []):
            code = "OUTPUT_KIND_INVALID" if detail.get("field") in KIND_FIELDS else "SCHEMA_INVALID"
            found.append((code, f"{detail.get('field')}: {detail.get('reason')}"))
        return found, "" if found else "invalid output without details"
    if rec.get("outcome") == "ok":
        return [], "no checks in the record (adversarial run)"
    return [], f"outcome {rec.get('outcome')}"


def _read(path: Path) -> list[dict]:
    return [json.loads(line) for line in path.read_text(encoding="utf-8").splitlines() if line.strip()]


def _key(rec: dict, path: Path) -> str:
    variant = rec.get("fault") or rec.get("arm") or ("recheck" if path.stem == "recheck" else "")
    return f"{rec['id']}~{variant}" if variant else rec["id"]


def build(root: Path, requests_dir: Path | None = REQUESTS) -> tuple[list[Case], Counter]:
    """Cases from every result file under root, and a count of what was skipped and why."""
    tags = request_tags(requests_dir)
    cases: dict[str, Case] = {}
    skipped: Counter = Counter()
    for path in result_files(root):
        folder = path.relative_to(root).parts[0]
        records = _read(path)
        recheck = path.with_name("recheck.jsonl")
        rechecked = {} if path.stem == "recheck" or not recheck.exists() else {r["id"]: r for r in _read(recheck)}
        for rec in records:
            if "id" not in rec:
                skipped["no id"] += 1
                continue
            failures, reason = _failures(rec, rechecked)
            if not failures:
                skipped[reason or "passed, or failed only as a consequence"] += 1
                continue
            problem = rec.get("problem") or rec.get("response") or {}
            kind = rec.get("output_kind") or problem.get("output_kind")
            if path.stem == "recheck":
                kind = kind or "any_valid"  # recheck_kinds only reruns any_valid problems
            if rec.get("outcome") == "INVALID_MODEL_OUTPUT":
                kind = _kind_from(" ".join(note for _, note in failures))
            source = f"{folder}/{_key(rec, path)}"
            base_tags = list(tags.get(rec["id"], []))
            base_tags += ["injected"] if "fault" in rec else []
            base_tags += ["validation"] if rec.get("outcome") == "INVALID_MODEL_OUTPUT" else []
            fixed = None if path.stem == "recheck" else _fixed(rec)  # a stored revision ran in the old sandbox
            merged: dict[str, list[str]] = {}
            for code, note in failures:
                merged.setdefault(code, []).append(note.strip())
            for code, notes in merged.items():
                case_tags = base_tags + (["stack-8mb"] if code == "REFERENCE_RUNTIME_ERROR"
                                         and folder < STACK_FIX_FOLDER else [])
                case = Case(id=f"{source}/{code}", code=code, kind=kind or "exact", tags=case_tags, source=source,
                            failure="; ".join(notes)[:MAX_FAILURE], fixed=fixed,
                            fix=_fix(rec) if fixed is not None else "",
                            confirmed_by="sandbox", added=folder[:10])
                if case.id in cases:
                    raise ValueError(f"duplicate case id {case.id}")
                cases[case.id] = case
    return sorted(cases.values(), key=lambda c: c.id), skipped


def seed(root: Path, out: Path, requests_dir: Path | None = REQUESTS) -> tuple[list[Case], Counter]:
    """Rewrite the store at out from the results under root."""
    found, skipped = build(root, requests_dir)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text("".join(dumps(c) + "\n" for c in found), encoding="utf-8")
    return found, skipped


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--results", type=Path, default=RESULTS)
    parser.add_argument("--out", type=Path, default=STORE)
    args = parser.parse_args(argv)
    found, skipped = seed(args.results, args.out)
    print(f"wrote {len(found)} cases to {args.out}")
    for title, counts in (("per code", Counter(c.code for c in found)),
                          ("per folder", Counter(c.source.split("/")[0] for c in found)),
                          ("fixed", Counter(str(c.fixed) for c in found)),
                          ("tags", Counter(t for c in found for t in c.tags if t in ("injected", "validation",
                                                                                     "stack-8mb"))),
                          ("records skipped", skipped)):
        print(f"\n{title}:")
        for name, n in sorted(counts.items()):
            print(f"  {name:45} {n}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
