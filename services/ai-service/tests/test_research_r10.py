"""R10 harness: the fixed sample and the summary rules (no model, no Docker)."""

from evaluation import research_r10 as r10


def test_sample_is_fixed_and_balanced():
    items = r10.sample()
    assert len(items) == 50
    assert sum(i["kind"] == "any_valid" for i in items) == 24
    assert len({i["key"] for i in items}) == 50
    assert [i["key"] for i in items] == [i["key"] for i in r10.sample()]
    assert {k for k in r10.R8B_BRUTE} <= {i["id"] for i in items}


def _av(key, *, usable=True, rejects=0, disagree=0, mutants=()):
    return {"key": key, "kind": "any_valid", "usable": usable, "oracle_rejects_reference": rejects,
            "checker_disagrees": disagree, "mutants": list(mutants), "confusion": {}}


def _ex(key, *, usable=True, mismatches=0, mutants=()):
    return {"key": key, "kind": "exact", "usable": usable, "mismatches": mismatches, "mutants": list(mutants)}


def test_summary_counts_and_verdict():
    cm = {"wrong": True, "detected_oracle": True, "detected_old": False}
    rm = {"compiles": True, "wrong": True, "wrong_small": True, "wrong_samples": False, "detected_oracle": True,
          "detected_samples": False}
    large_only = rm | {"wrong_small": False, "detected_oracle": False}
    records = [_av("a", mutants=[cm, cm | {"detected_oracle": False}]), _av("b", disagree=2),
               _ex("c", mutants=[rm, large_only]), _ex("d", mismatches=1), _ex("e", usable=False)]
    pending = r10.summarize(records, {}, {})
    assert pending["verdict"] == "PENDING" and pending["adjudication_pending"] == ["b", "d"]
    done = r10.summarize(records, {}, {"b": {"verdict": "checker_wrong"}, "d": {"verdict": "oracle_wrong"}})
    assert done["P1_checker_mutants_detected"]["count"] == 1 and done["P1_checker_mutants_detected"]["of"] == 2
    assert done["P2_reference_mutants_detected"]["of"] == 1
    assert done["reference_mutants_wrong_only_large"] == 1
    assert done["P3_false_alarms"]["count"] == 2  # d (oracle wrong) and e (unusable)
    assert done["real_problems_found"] == {"b": "checker_wrong"}
    assert done["verdict"] == "FAIL"  # P1 is 50%


def test_flagged():
    assert r10.flagged(_av("x", rejects=1)) and r10.flagged(_ex("y", usable=False))
    assert not r10.flagged(_av("z")) and not r10.flagged(_ex("w"))
