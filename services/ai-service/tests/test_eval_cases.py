"""evaluation/cases.py (the case store) and evaluation/seed_cases.py (building it from stored results)."""

import json
from pathlib import Path

import pytest

from evaluation import cases, checks, seed_cases
from evaluation.cases import Case


def make(**over) -> Case:
    data = {"id": "run/p1/SAMPLE_MISMATCH", "code": "SAMPLE_MISMATCH", "kind": "exact", "tags": ["dp"],
            "source": "run/p1", "failure": "sample 1: wrong output", "fixed": True, "fix": "changed: sample_cases",
            "confirmed_by": "sandbox", "added": "2026-12-14"}
    return Case(**(data | over))


# ---------- codes ----------

def test_codes_are_described_and_include_the_required_ones():
    required = {"GENERATOR_FAILED", "GENERATOR_NONDETERMINISTIC", "INPUT_INVALID", "REFERENCE_COMPILE_ERROR",
                "REFERENCE_RUNTIME_ERROR", "REFERENCE_TLE", "REFERENCE_MEMORY", "SAMPLE_MISMATCH", "LIMITS_INVALID",
                "ORACLE_MISMATCH", "CHECKER_REJECTS_REFERENCE", "CHECKER_ACCEPTS_CORRUPTED",
                "CHECKER_DISAGREES_ORACLE", "OUTPUT_KIND_INVALID", "SCHEMA_INVALID"}
    assert required <= set(cases.CODES)
    assert set(cases.CODES) == set(cases.DESCRIPTIONS)
    assert all(d and "\n" not in d for d in cases.DESCRIPTIONS.values())


def test_every_check_maps_to_a_code():
    for check in checks.CHECKS + checks.CHECKER_CHECKS:
        assert cases.code_for_check(check) in cases.CODES
    with pytest.raises(ValueError):
        cases.code_for_check("generator_scales")  # a flag, not a check


@pytest.mark.parametrize(("check", "note", "code"), [
    ("reference_runs_all_tiers", "tier 4 seed 2: TLE 2001ms / 2000ms", "REFERENCE_TLE"),
    ("reference_runs_all_tiers", "tier 4 seed 2: RE 51ms / 2500ms", "REFERENCE_RUNTIME_ERROR"),
    ("reference_runs_all_tiers", "tier 3 seed 1: empty 4ms / 2000ms", "REFERENCE_RUNTIME_ERROR"),
    ("reference_runs_all_tiers", "tier 1 seed 1: no test; tier 1 seed 2: no test", "GENERATOR_FAILED"),
    ("samples_match", "sample 1: wrong output", "SAMPLE_MISMATCH"),
    ("samples_match", "sample 1: RE; sample 2: TLE", "REFERENCE_TLE"),
    ("samples_match", "sample 1: RE", "REFERENCE_RUNTIME_ERROR"),
    ("generator_deterministic", "", "GENERATOR_NONDETERMINISTIC"),
    ("limits_honoured", "tier 4: 4000 ms instead of 2000 ms", "LIMITS_INVALID"),
    ("reference_within_memory", "tier 4 seed 1: 300000 KB > 262144 KB", "REFERENCE_MEMORY"),
    ("checker_accepts_reference", "", "CHECKER_REJECTS_REFERENCE"),
    ("checker_rejects_corrupted", "", "CHECKER_ACCEPTS_CORRUPTED"),
])
def test_code_for_check_uses_the_note(check, note, code):
    assert cases.code_for_check(check, note) == code


def test_code_for_judge():
    assert cases.code_for_judge("GENERATOR_EMPTY_OUTPUT") == "GENERATOR_FAILED"
    assert cases.code_for_judge("REFERENCE_EMPTY_OUTPUT") == "REFERENCE_RUNTIME_ERROR"
    assert cases.code_for_judge("REFERENCE_COMPILE_ERROR") == "REFERENCE_COMPILE_ERROR"
    message = "reference solution failed self-verification (status=TLE, score=0, verified_tiers=4/4)"
    assert cases.code_for_judge("REFERENCE_VERIFICATION_FAILED", message) == "REFERENCE_TLE"
    assert cases.code_for_judge("REFERENCE_VERIFICATION_FAILED") == "REFERENCE_VERIFICATION_FAILED"
    for bad in ("NOPE", "ZIP_WRITE_ERROR", "VERIFY_GRADER_ERROR"):
        with pytest.raises(ValueError):
            cases.code_for_judge(bad)


# ---------- Case ----------

def test_round_trip_dict():
    case = make(fixed=None, fix="")
    assert Case.from_dict(json.loads(json.dumps(case.to_dict()))) == case


@pytest.mark.parametrize("over", [
    {"code": "NOT_A_CODE"}, {"id": ""}, {"id": "  "}, {"confirmed_by": "model"}, {"kind": "interactive"},
    {"failure": "x" * 301}, {"fix": "x" * 601}, {"added": "15/12/2026"}, {"fixed": 1}, {"tags": "dp"},
    {"source": ""},
])
def test_validation_errors(over):
    with pytest.raises(ValueError):
        make(**over)
    with pytest.raises(ValueError):
        Case.from_dict(make().to_dict() | over)


def test_from_dict_refuses_missing_and_unknown_fields():
    data = make().to_dict()
    with pytest.raises(ValueError):
        Case.from_dict({k: v for k, v in data.items() if k != "fixed"})
    with pytest.raises(ValueError):
        Case.from_dict(data | {"extra": 1})


# ---------- load / append ----------

def test_load_append_round_trip_and_duplicates(tmp_path):
    path = tmp_path / "store" / "cases.jsonl"
    assert cases.load(path) == []
    first, second = make(), make(id="run/p2/LIMITS_INVALID", code="LIMITS_INVALID", failure="tier 4: x",
                                 tags=["đồ thị"])
    cases.append(path, first)
    cases.append(path, second)
    assert cases.load(path) == [first, second]
    lines = path.read_text(encoding="utf-8").splitlines()
    assert len(lines) == 2 and "đồ thị" in lines[1]  # UTF-8, not escaped
    with pytest.raises(ValueError):
        cases.append(path, make(failure="another"))
    assert len(cases.load(path)) == 2


def test_load_reports_bad_lines(tmp_path):
    path = tmp_path / "cases.jsonl"
    path.write_text(json.dumps(make().to_dict()) + "\n" + json.dumps(make().to_dict()) + "\n", encoding="utf-8")
    with pytest.raises(ValueError, match="duplicate"):
        cases.load(path)
    path.write_text("{not json\n", encoding="utf-8")
    with pytest.raises(ValueError, match=":1:"):
        cases.load(path)


# ---------- hints_for / failure_rates ----------

def test_hints_for_order_kind_exclusion_and_fixed_only():
    store = [
        make(id="a", source="s/a", kind="exact", added="2026-12-10"),
        make(id="b", source="s/b", kind="exact", added="2026-12-14"),
        make(id="c", source="s/c", kind="any_valid", added="2026-12-15"),
        make(id="d", source="s/d", kind="any_valid", added="2026-12-12"),
        make(id="e", source="s/e", kind="any_valid", added="2026-12-16", fixed=False),
        make(id="f", source="s/f", kind="any_valid", added="2026-12-16", fixed=None),
        make(id="g", source="s/g", kind="any_valid", added="2026-12-16", code="LIMITS_INVALID"),
    ]
    assert [c.id for c in cases.hints_for(store, "SAMPLE_MISMATCH", "any_valid")] == ["c", "d"]
    assert [c.id for c in cases.hints_for(store, "SAMPLE_MISMATCH", "exact")] == ["b", "a"]
    assert [c.id for c in cases.hints_for(store, "SAMPLE_MISMATCH", "float", limit=3)] == ["c", "b", "d"]
    assert [c.id for c in cases.hints_for(store, "SAMPLE_MISMATCH", "any_valid", exclude_sources=("s/c",))] == \
        ["d", "b"]
    assert [c.id for c in cases.hints_for(store, "LIMITS_INVALID", "exact")] == ["g"]
    assert cases.hints_for(store, "REFERENCE_TLE", "exact") == []


def test_failure_rates():
    store = [make(id="1"), make(id="2", fixed=False), make(id="3", fixed=None),
             make(id="4", code="REFERENCE_TLE", fixed=None)]
    rates = cases.failure_rates(store)
    assert set(rates) == set(cases.CODES)
    assert rates["SAMPLE_MISMATCH"] == {"cases": 3, "fixed": 1, "not_fixed": 1, "not_tried": 1, "fix_rate": 0.5}
    assert rates["REFERENCE_TLE"] == {"cases": 1, "fixed": 0, "not_fixed": 0, "not_tried": 1, "fix_rate": None}
    assert rates["GENERATOR_FAILED"]["cases"] == 0


# ---------- fix_summary ----------

BEFORE = {"title": "T", "reference_solution_cpp": "#include <cstdio>\nint main(){\n  int x\n  return 0;\n}\n",
          "sample_cases": [{"input": "1\n", "output": "1\n"}], "generator_code": "print(1)\n"}


def test_fix_summary_small_pair():
    after = BEFORE | {"reference_solution_cpp": BEFORE["reference_solution_cpp"].replace("int x\n", "int x;\n"),
                      "sample_cases": [{"input": "1\n", "output": "2\n"}]}
    text = cases.fix_summary(BEFORE, after)
    assert text == cases.fix_summary(BEFORE, after)  # deterministic
    assert text.splitlines()[0] == "changed: reference_solution_cpp, sample_cases"
    assert "-  int x" in text and "+  int x;" in text
    assert "generator_code" not in text
    assert cases.fix_summary(BEFORE, dict(BEFORE)) == "no field changed"


def test_fix_summary_limits_diff_and_length():
    after = BEFORE | {"generator_code": "".join(f"print({i})\n" for i in range(50)), "checker_code": "x = 1\n"}
    text = cases.fix_summary(BEFORE, after)
    assert len(text) <= cases.MAX_FIX
    gen, checker = text.split("generator_code:\n")[1].split("checker_code:\n")
    assert checker.splitlines()[-1] == "+x = 1"
    assert sum(line.startswith(("+", "-")) for line in gen.splitlines()) <= cases.MAX_DIFF_LINES
    assert "more changed lines" in gen


# ---------- seeding ----------

PROBLEM = {"title": "P", "reference_solution_cpp": "int main(){}\n", "generator_code": "print(1)\n",
           "sample_cases": [], "subtask_tiers": []}
ALL_PASS = {c: True for c in checks.CHECKS}


def _write(path: Path, records: list[dict]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text("".join(json.dumps(r, ensure_ascii=False) + "\n" for r in records), encoding="utf-8")


def _results(root: Path) -> None:
    _write(root / "2026-12-12-model-2" / "generate.jsonl", [
        {"id": "ok-1", "outcome": "ok", "checks": ALL_PASS | {"notes": {}}, "response": PROBLEM},
        {"id": "gen-1", "outcome": "ok", "response": PROBLEM,
         "checks": ALL_PASS | {"generator_runs": False, "generator_deterministic": False,
                               "notes": {"generator_runs": "N=10 seed=1: RE"}}}])
    _write(root / "2026-12-12-model-2" / "analyze.jsonl", [{"id": "ignored", "outcome": "ok", "checks": {}}])
    _write(root / "2026-12-14-research-revise" / "revise.jsonl", [
        {"id": "dp-1", "fault": "reference_compile", "outcome": "ok", "fixed": True,
         "failed_before": ["reference_compiles", "samples_match", "reference_runs_all_tiers",
                           "reference_within_memory"], "response": PROBLEM},
        {"id": "dp-1", "fault": "sample_output", "outcome": "fault_not_detected", "failed_before": []}])
    _write(root / "2026-12-14-research-natural" / "natural.jsonl", [
        {"id": "seg-1", "outcome": "ok", "failed_first": ["reference_runs_all_tiers", "reference_within_memory"],
         "notes_first": {"reference_runs_all_tiers": "tier 4 seed 2: TLE 2001ms / 2000ms"},
         "attempts": [{"attempt": 1, "failed": [], "notes": {}}], "passes_final": True, "problem": PROBLEM},
        {"id": "seg-2", "outcome": "ok", "failed_first": ["samples_match"],
         "notes_first": {"samples_match": "sample 1: wrong output"},
         "attempts": [{"attempt": 1, "failed": ["samples_match"], "notes": {}}], "passes_final": False},
        {"id": "seg-3", "outcome": "UPSTREAM_TIMEOUT", "attempts": []}])
    revised = PROBLEM | {"output_kind": "any_valid", "reference_solution_cpp": "int main(){return 0;}\n"}
    _write(root / "2026-12-15-research-kinds-r9c" / "kinds.jsonl", [
        {"arm": "B", "id": "k-1", "outcome": "ok", "output_kind": "any_valid",
         "checks": ALL_PASS | {"samples_match": False, "checker_accepts_reference": True,
                               "checker_rejects_corrupted": False},
         "notes": {"samples_match": "sample 1: wrong output",
                   "checker_rejects_corrupted": "tier 1 seed 1 empty: accepted"},
         "problem": PROBLEM | {"output_kind": "any_valid"}, "passes_checks": False,
         "revision": {"output_kind": "any_valid", "passes_checks": True, "failed": [], "problem": revised}},
        {"arm": "A", "id": "k-1", "outcome": "INVALID_MODEL_OUTPUT", "error": {"details": [
            {"field": "output_kind", "reason": "any_valid is not in the request's output_kinds"}]}},
        {"arm": "B", "id": "k-2", "outcome": "ok", "output_kind": "any_valid", "passes_checks": False,
         "checks": ALL_PASS | {"reference_runs_all_tiers": False, "checker_accepts_reference": True,
                               "checker_rejects_corrupted": True},
         "notes": {"reference_runs_all_tiers": "tier 4 seed 2: RE 5ms / 2000ms"}, "problem": PROBLEM}])
    _write(root / "2026-12-15-research-kinds-r9c" / "recheck.jsonl", [
        {"id": "k-2", "before_passes_checks": False, "passes_checks": True, "failed": [], "notes": {}}])
    _write(root / "2026-12-15-research-kinds-r9c" / ".cache" / "x.jsonl",
           [{"id": "hidden", "checks": {"samples_match": False}, "notes": {"samples_match": "x"}}])
    _write(root / "2026-12-16-research-later" / "natural.jsonl", [{"id": "out-of-range", "failed_first": ["x"]}])


def test_seed_from_synthetic_results(tmp_path):
    root, out, requests = tmp_path / "results", tmp_path / "store" / "cases.jsonl", tmp_path / "requests"
    _results(root)
    requests.mkdir()
    (requests / "requests.json").write_text(json.dumps([{"id": "seg-1", "request": {"tags": ["dp"]}},
                                                        {"id": "k-1", "request": {"topic": "2-sat"}}]),
                                            encoding="utf-8")
    found, skipped = seed_cases.seed(root, out, requests)
    by_id = {c.id: c for c in found}
    assert sorted(by_id) == [
        "2026-12-12-model-2/gen-1/GENERATOR_FAILED",
        "2026-12-14-research-natural/seg-1/REFERENCE_TLE",
        "2026-12-14-research-natural/seg-2/SAMPLE_MISMATCH",
        "2026-12-14-research-revise/dp-1~reference_compile/REFERENCE_COMPILE_ERROR",
        "2026-12-15-research-kinds-r9c/k-1~A/OUTPUT_KIND_INVALID",
        "2026-12-15-research-kinds-r9c/k-1~B/CHECKER_ACCEPTS_CORRUPTED",
        "2026-12-15-research-kinds-r9c/k-1~B/SAMPLE_MISMATCH",
    ]
    gen = by_id["2026-12-12-model-2/gen-1/GENERATOR_FAILED"]
    assert (gen.fixed, gen.fix, gen.added, gen.confirmed_by) == (None, "", "2026-12-12", "sandbox")
    seg = by_id["2026-12-14-research-natural/seg-1/REFERENCE_TLE"]
    assert (seg.fixed, seg.tags, seg.failure) == (True, ["dp"], "tier 4 seed 2: TLE 2001ms / 2000ms")
    assert by_id["2026-12-14-research-natural/seg-2/SAMPLE_MISMATCH"].fixed is False
    injected = by_id["2026-12-14-research-revise/dp-1~reference_compile/REFERENCE_COMPILE_ERROR"]
    assert injected.fixed is True and "injected" in injected.tags and injected.fix == ""
    kinds = by_id["2026-12-15-research-kinds-r9c/k-1~B/SAMPLE_MISMATCH"]
    assert (kinds.kind, kinds.fixed, kinds.tags, kinds.source) == (
        "any_valid", True, ["2-sat"], "2026-12-15-research-kinds-r9c/k-1~B")
    assert "reference_solution_cpp" in kinds.fix and "+int main(){return 0;}" in kinds.fix
    invalid = by_id["2026-12-15-research-kinds-r9c/k-1~A/OUTPUT_KIND_INVALID"]
    assert (invalid.kind, invalid.fixed, "validation" in invalid.tags) == ("any_valid", None, True)
    assert skipped["failed, but superseded by recheck.jsonl"] == 1
    assert skipped["outcome UPSTREAM_TIMEOUT"] == 1

    assert cases.load(out) == found
    first = out.read_bytes()
    seed_cases.seed(root, out, requests)
    assert out.read_bytes() == first  # idempotent


def test_confirmed_drops_consequential_failures():
    failed = ["reference_compiles", "samples_match", "reference_runs_all_tiers", "reference_within_memory"]
    assert seed_cases.confirmed(failed, {}) == ["reference_compiles"]
    assert seed_cases.confirmed(["reference_runs_all_tiers", "reference_within_memory"],
                                {"reference_runs_all_tiers": "tier 4 seed 2: RE"}) == ["reference_runs_all_tiers"]
    assert seed_cases.confirmed(["reference_within_memory"], {"reference_within_memory": "tier 4: 9 KB > 8 KB"}) == \
        ["reference_within_memory"]
    assert seed_cases.confirmed(["generator_runs", "generator_deterministic"], {}) == ["generator_runs"]
    assert seed_cases.confirmed(["generator_deterministic"], {}) == ["generator_deterministic"]
