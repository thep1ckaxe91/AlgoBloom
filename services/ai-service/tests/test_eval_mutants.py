"""evaluation/mutants.py: deterministic mutation operators (no model calls, no Docker)."""

import ast
import subprocess
import sys

import pytest

from evaluation.mutants import Mutant, checker_mutants, cpp_mutants, output_mutants

CPP = r"""#include <bits/stdc++.h>
using namespace std;
const long long MOD = 1e9 + 7;
int cnt[200005];
// keep a < b + 1 in this comment
/* and i <= n - 1 here */
int main() {
    int n;
    cin >> n;
    vector<int> a(n);
    long long sum = 0;
    for (int i = 0; i < n; i++) {
        cin >> a[i];
        sum += a[i];
    }
    string s = "x < y + 1";
    char c = '<';
    if (sum > 10) cout << sum + 1 << "\n";
    else cout << n - 1 << endl;
    return 0;
}
"""
CPP_OPERATORS = {"relational", "bound_plus_one", "bound_minus_one", "narrow_type", "drop_plus_minus_one"}

CHECKER = """import sys


def main():
    n = int(open(sys.argv[1]).read().split()[0])
    out = open(sys.argv[2]).read().split()
    if len(out) != n:
        print("wrong length")
        sys.exit(1)
    try:
        vals = [int(x) for x in out]
    except ValueError:
        sys.exit(2)
    seen = set()
    for v in vals:
        if v < 1 or v > n:
            print("out of range")
            sys.exit(1)
        if v in seen:
            print("repeated value")
            sys.exit(1)
        seen.add(v)
    sys.exit(0)


main()
"""
CHECKER_OPERATORS = {"drop_reject", "flip_compare", "accept_instead"}

OUTPUT = b"3\n1 2 3\n4 5 6 7\nyes\n"


# ---- C++


def test_cpp_mutants_are_deterministic():
    assert cpp_mutants(CPP, limit=5, seed=3) == cpp_mutants(CPP, limit=5, seed=3)
    assert cpp_mutants(CPP, limit=100) == cpp_mutants(CPP, limit=100, seed=9)  # all sites, any seed


def test_cpp_mutants_respect_limit_and_are_sorted():
    every = cpp_mutants(CPP, limit=100)
    some = cpp_mutants(CPP, limit=4, seed=1)
    assert len(some) == 4
    assert all(m in every for m in some)
    order = [every.index(m) for m in some]
    assert order == sorted(order)


def test_cpp_mutants_differ_and_are_unique():
    mutants = cpp_mutants(CPP, limit=100)
    assert all(isinstance(m, Mutant) for m in mutants)
    assert all(m.source != CPP for m in mutants)
    assert len({m.source for m in mutants}) == len(mutants)


def test_cpp_each_operator_fires():
    assert {m.operator for m in cpp_mutants(CPP, limit=100)} == CPP_OPERATORS


@pytest.mark.parametrize(
    "kept",
    [
        "#include <bits/stdc++.h>",
        "vector<int> a(n);",
        "cin >> n;",
        "cin >> a[i];",
        "// keep a < b + 1 in this comment",
        "/* and i <= n - 1 here */",
        'string s = "x < y + 1";',
        "char c = '<';",
        "int cnt[200005];",
        "1e9 + 7",
    ],
)
def test_cpp_mutants_leave_protected_text(kept):
    for m in cpp_mutants(CPP, limit=100):
        assert kept in m.source, m.where


def test_cpp_mutants_keep_stream_operators():
    for m in cpp_mutants(CPP, limit=100):
        assert m.source.count("<<") == CPP.count("<<"), m.where
        assert m.source.count(">>") == CPP.count(">>"), m.where


def test_cpp_expected_sites():
    wheres = {(m.operator, m.where) for m in cpp_mutants(CPP, limit=100)}
    assert ("relational", "line 12: '<' -> '<='") in wheres
    assert ("relational", "line 18: '>' -> '>='") in wheres
    assert ("bound_plus_one", "line 12: '0' -> '1'") in wheres
    assert ("bound_minus_one", "line 18: '10' -> '9'") in wheres
    assert ("narrow_type", "line 11: 'long long' -> 'int'") in wheres
    assert ("drop_plus_minus_one", "line 18: '+ 1' -> ''") in wheres
    assert ("drop_plus_minus_one", "line 19: '- 1' -> ''") in wheres
    # return 0 and sum = 0 are neither in a for header nor in a comparison
    assert not any(m.where.startswith("line 20:") for m in cpp_mutants(CPP, limit=100))


def test_cpp_one_change_per_mutant():
    for m in cpp_mutants(CPP, limit=100):
        changed = [a for a, b in zip(CPP.splitlines(), m.source.splitlines(), strict=True) if a != b]
        assert len(changed) == 1, m.where


def test_cpp_template_and_arrow_lines_untouched():
    src = (
        "vector<pair<int, int>> v;\n"
        "auto f = [](int x) -> int { return x; };\n"
        "map<int, long long> m;\n"
        "if (static_cast<int>(x) > 2) y = 1;\n"
        "template <class T> T mx(T a, T b) { return a > b ? a : b; }\n"
    )
    assert [m for m in cpp_mutants(src, limit=100) if m.operator == "relational"] == []


def test_cpp_no_sites():
    assert cpp_mutants("int main() { return 0; }\n") == []
    assert cpp_mutants(CPP, limit=0) == []


# ---- checker


def test_checker_mutants_deterministic_compile_and_differ():
    mutants = checker_mutants(CHECKER, limit=100)
    assert mutants == checker_mutants(CHECKER, limit=100, seed=5)
    assert checker_mutants(CHECKER, limit=3, seed=2) == checker_mutants(CHECKER, limit=3, seed=2)
    assert len(checker_mutants(CHECKER, limit=3, seed=2)) == 3
    baseline = ast.unparse(ast.parse(CHECKER))
    for m in mutants:
        compile(m.source, "<mutant>", "exec")
        assert m.source != baseline
    assert len({m.source for m in mutants}) == len(mutants)


def test_checker_each_operator_fires():
    mutants = checker_mutants(CHECKER, limit=100)
    assert {m.operator for m in mutants} == CHECKER_OPERATORS
    drops = [m for m in mutants if m.operator == "drop_reject"]
    assert len(drops) == 3  # length, range and repeat checks
    flips = {m.where for m in mutants if m.operator == "flip_compare"}
    assert {"line 7: '!=' -> '=='", "line 16: '<' -> '<='", "line 16: '>' -> '>='"} <= flips
    accepts = [m for m in mutants if m.operator == "accept_instead"]
    assert len(accepts) == 4  # three sys.exit(1) and one sys.exit(2)


def test_checker_drop_reject_handles_elif_and_helper():
    code = (
        "import sys\n"
        "def wa(msg):\n"
        "    print(msg)\n"
        "    sys.exit(1)\n"
        "x = int(sys.argv[1])\n"
        "if x < 0:\n"
        "    wa('negative')\n"
        "elif x > 9:\n"
        "    exit(2)\n"
    )
    drops = [m for m in checker_mutants(code, limit=100) if m.operator == "drop_reject"]
    assert len(drops) == 2
    first = next(m for m in drops if "x < 0" in m.where)
    assert "x > 9" in first.source and "x < 0" not in first.source  # the elif survives


def _run(tmp_path, code: str, name: str, n: int, output: str) -> int:
    path = tmp_path / name
    path.write_text(code)
    (tmp_path / "in.txt").write_text(f"{n}\n")
    (tmp_path / "out.txt").write_text(output)
    (tmp_path / "ans.txt").write_text(" ".join(str(i) for i in range(1, n + 1)) + "\n")
    args = [sys.executable, "-I", str(path), *(str(tmp_path / f) for f in ("in.txt", "out.txt", "ans.txt"))]
    return subprocess.run(args, check=False, capture_output=True, timeout=30).returncode


def test_checker_drop_reject_accepts_what_original_rejects(tmp_path):
    bad = "1 1 2\n"
    assert _run(tmp_path, CHECKER, "orig.py", 3, "3 1 2\n") == 0
    assert _run(tmp_path, CHECKER, "orig.py", 3, bad) == 1
    drops = [m for m in checker_mutants(CHECKER, limit=100) if m.operator == "drop_reject"]
    codes = {m.where: _run(tmp_path, m.source, f"m{k}.py", 3, bad) for k, m in enumerate(drops)}
    assert 0 in codes.values(), codes


def test_checker_syntax_error_raises():
    with pytest.raises(SyntaxError):
        checker_mutants("if :\n")


# ---- outputs


def _key(data: bytes) -> list[list[bytes]]:
    rows = [line.split() for line in data.split(b"\n")]
    while rows and not rows[-1]:
        rows.pop()
    return rows


def test_output_mutants_deterministic_distinct_and_limited():
    first = output_mutants(OUTPUT, limit=10, seed=4)
    assert first == output_mutants(OUTPUT, limit=10, seed=4)
    assert len(first) == 10
    keys = [_key(data) for _, data in first]
    assert _key(OUTPUT) not in keys
    assert len({tuple(map(tuple, k)) for k in keys}) == len(keys)
    assert len(output_mutants(OUTPUT, limit=3, seed=4)) == 3


def test_output_mutants_cover_operators_on_multiline():
    names = {name for seed in range(5) for name, _ in output_mutants(OUTPUT, limit=30, seed=seed)}
    assert names == {
        "swap_tokens", "swap_lines", "reverse_line", "reverse_line_tail", "inc_number", "dec_number",
        "delete_line", "duplicate_line", "replace_token", "delete_token",
    }


def test_output_mutants_format():
    for _, data in output_mutants(b"1  2\t3\r\n4 5\n", limit=20, seed=1):
        assert b"\t" not in data and b"  " not in data and b"\r" not in data
        assert data == b"" or data.endswith(b"\n")


def test_output_mutants_line_structure_counts():
    # same tokens on different lines is a different output
    results = {data for _, data in output_mutants(b"1 2\n3\n", limit=50, seed=0)}
    assert b"1 2\n3\n" not in results
    assert any(_key(d) != _key(b"1 2\n3\n") and sorted(d.split()) == [b"1", b"2", b"3"] for d in results)


def test_output_mutants_single_token():
    results = output_mutants(b"5\n", limit=10, seed=0)
    assert dict(results).keys() <= {"inc_number", "dec_number", "delete_line", "duplicate_line", "delete_token"}
    datas = {data for _, data in results}
    assert {b"6\n", b"4\n", b"5\n5\n"} <= datas
    assert b"5\n" not in datas


def test_output_mutants_empty():
    assert output_mutants(b"") == []
    assert output_mutants(b"\n \n") == []
