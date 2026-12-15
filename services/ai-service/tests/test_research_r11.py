"""R11 harness: plan, spec guard, hint choice and the summary rules (no model, no Docker)."""

from evaluation import research_r11 as r11


def _case(n, kind="exact", op="bound_plus_one", key=None):
    return {"case": f"k{n}#0", "key": key or f"k{n}", "kind": kind, "index": 0, "operator": op, "where": "",
            "held_out": op == r11.HELD_OUT[kind]}


def test_plan_is_deterministic_and_disjoint():
    found = [_case(n) for n in range(10)]
    rounds = r11.plan(found)
    assert rounds == r11.plan(list(reversed(found)))
    assert len(rounds) == r11.ROUNDS and sorted(c["case"] for r in rounds for c in r) == sorted(c["case"] for c in found)


def test_spec_changed_ignores_whitespace_only():
    base = {"statement_md": "Cho  N.", "input_format_md": "a", "output_format_md": "b", "constraints_md": "c",
            "sample_cases": [{"input": "1\n", "output": "2\n"}], "subtask_tiers": [{"tier": 1, "max_n": 10}]}
    assert r11.spec_changed(base, base | {"statement_md": "Cho N.\n"}) == []
    assert r11.spec_changed(base, base | {"constraints_md": "d"}) == ["constraints_md"]
    assert r11.spec_changed(base, base | {"sample_cases": [{"input": "1", "output": "3"}]}) == ["sample_cases"]


def test_hints_skip_own_problem_and_prefer_kind_then_recent():
    pool = [{"case": "a#0", "key": "a", "kind": "exact", "code": "ORACLE_MISMATCH", "round": 0, "failure": "f",
             "fix": "x"},
            {"case": "b#0", "key": "b", "kind": "exact", "code": "ORACLE_MISMATCH", "round": 2, "failure": "f",
             "fix": "y"},
            {"case": "c#0", "key": "c", "kind": "any_valid", "code": "CHECKER_DISAGREES_ORACLE", "round": 2,
             "failure": "f", "fix": "z"}]
    got = r11.pick_hints(pool, _case(1, key="a"))
    assert [h["fix"] for h in got] == ["y"]
    assert [h["fix"] for h in r11.pick_hints(pool, _case(1, key="q"))] == ["y", "x"]
    assert r11.pick_hints(pool, _case(1, kind="any_valid", op="drop_reject", key="c")) == []


def _rec(case, rnd, arm, repaired, held=False, changed=(), gold_ok=True, passes=True):
    return {"case": case, "round": rnd, "arm": arm, "outcome": "ok", "held_out": held, "repaired": repaired,
            "passes_checks": passes, "spec_changed": list(changed), "gold": {"ok": gold_ok}}


def test_summary_rules():
    recs = []
    for n in range(20):  # hints repair 18, plain 6; disagreements all favour hints
        recs += [_rec(f"c{n}", 1, "hints", n < 18), _rec(f"c{n}", 1, "plain", n < 6)]
    recs += [_rec("h0", 2, "hints", True, held=True), _rec("h0", 2, "plain", True, held=True)]
    recs += [_rec("w0", 0, "plain", True)]
    s = r11.summarize(recs)
    assert s["checks"] == {"H1": True, "H2": True, "H3": True} and s["verdict"] == "PASS"
    gamed = recs + [_rec("g0", 3, "hints", False, changed=["statement_md"]), _rec("g0", 3, "plain", False)]
    gamed += [_rec(f"g{n}", 3, "hints", False, gold_ok=False) for n in range(1, 4)]
    gamed += [_rec(f"g{n}", 3, "plain", False, passes=False, gold_ok=False) for n in range(1, 4)]
    assert r11.summarize(gamed)["checks"]["H3"] is False
