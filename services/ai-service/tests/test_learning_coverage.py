import random

from app.learning import coverage

BANK = [
    {"id": "a", "version": 1, "tags": ["dp"], "difficulty": 1300},
    {"id": "a", "version": 2, "tags": ["dp", "math"], "difficulty": 1350},
    {"id": "b", "tags": ["dp"], "difficulty": 900},
    {"id": "c", "tags": ["graphs"], "difficulty": 1700},
    {"id": "d", "version": 3, "tags": ["math"], "difficulty": 2050},
    {"id": "d", "version": 2, "tags": ["graphs"], "difficulty": 800},
]


def _cells(result):
    return {(c["tag"], c["band"]): c["have"] for c in result["grid"]}


def test_default_bands_and_labels():
    result = coverage.report(BANK)
    assert result["bands"] == ["800-1199", "1200-1599", "1600-1999", "2000-2399", "2400+"]


def test_latest_version_counts_once():
    result = coverage.report(BANK)
    cells = _cells(result)
    assert cells[("dp", "1200-1599")] == 1  # a v1 and a v2 are one problem
    assert cells[("math", "1200-1599")] == 1  # tags of the latest version
    assert cells[("graphs", "800-1199")] == 0  # d v2 is older than d v3, even listed later
    assert cells[("math", "2000-2399")] == 1
    assert result["totals"]["problems"] == 4
    assert result["totals"]["duplicate_versions_dropped"] == 2


def test_string_versions_compare_numerically_and_ties_keep_the_later_entry():
    bank = [{"id": "x", "version": "v10", "tags": ["dp"], "difficulty": 900},
            {"id": "x", "version": "v2", "tags": ["math"], "difficulty": 900},
            {"id": "y", "version": 1, "tags": ["dp"], "difficulty": 900},
            {"id": "y", "version": 1, "tags": ["greedy"], "difficulty": 900}]
    cells = _cells(coverage.report(bank))
    assert cells[("dp", "800-1199")] == 1  # x v10 (not v2); y's first entry lost the tie
    assert cells[("greedy", "800-1199")] == 1
    assert ("math", "800-1199") not in cells  # math only appears in an older version


def test_unpublished_latest_version_is_left_out():
    bank = [{"id": "x", "version": 1, "tags": ["dp"], "difficulty": 900, "published": True},
            {"id": "x", "version": 2, "tags": ["dp"], "difficulty": 900, "published": False},
            {"id": "y", "tags": ["dp"], "difficulty": 950}]
    result = coverage.report(bank)
    assert result["totals"]["problems"] == 1
    assert _cells(result)[("dp", "800-1199")] == 1


def test_duplicate_tag_and_unbanded_difficulty():
    bank = [{"id": "x", "tags": ["dp", "dp"], "difficulty": 900},
            {"id": "y", "tags": ["dp"], "difficulty": 500}]
    result = coverage.report(bank)
    assert _cells(result)[("dp", "800-1199")] == 1
    assert result["totals"]["unbanded"] == 1


def test_given_target_order_matches_hand_computation():
    target = {"dp": {"1600-1999": 3, "800-1199": 2}, "graphs": 1}
    result = coverage.report(BANK, target=target, top_k=None)
    got = [(g["tag"], g["band"], g["have"], g["target"], g["deficit"]) for g in result["gaps"]]
    # dp 1600 0/3; dp 800 has b (1/2); graphs: c at 1600 covers one of five bands; math has no target.
    assert got == [("dp", "1600-1999", 0, 3, 3), ("dp", "800-1199", 1, 2, 1), ("graphs", "800-1199", 0, 1, 1),
                   ("graphs", "1200-1599", 0, 1, 1), ("graphs", "2000-2399", 0, 1, 1), ("graphs", "2400+", 0, 1, 1)]
    assert result["totals"]["total_deficit"] == 8
    assert result["target"]["kind"] == "given"
    assert "missing 3" in result["gaps"][0]["reason"]


def test_uniform_target_is_ceil_of_assignments_per_cell():
    # 5 tag assignments over 3 tags x 5 bands -> ceil(5 / 15) = 1
    result = coverage.report(BANK)
    assert result["target"] == {"kind": "uniform", "per_cell": 1}
    assert result["totals"]["cells_with_gap"] == 15 - 5


def test_top_k_limits_gaps_not_totals():
    result = coverage.report(BANK, top_k=2)
    assert len(result["gaps"]) == 2
    assert result["totals"]["cells_with_gap"] == 10


def test_deterministic_under_shuffle():
    expected = coverage.report(BANK, target=2)
    for seed in range(5):
        shuffled = BANK[:]
        random.Random(seed).shuffle(shuffled)
        # only the d entries tie-break by position, and their versions differ
        assert coverage.report(shuffled, target=2) == expected


def test_custom_bands_and_empty_bank():
    result = coverage.report([{"id": "x", "tags": ["dp"], "difficulty": 1000}], bands=[(0, 1499), (1500, None)])
    assert result["bands"] == ["0-1499", "1500+"]
    assert [g["band"] for g in result["gaps"]] == ["1500+"]
    empty = coverage.report([])
    assert empty["gaps"] == [] and empty["totals"]["problems"] == 0
