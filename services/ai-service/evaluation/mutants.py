"""Deterministic mutation operators for mutation testing of AI-written problems (no model calls).

- cpp_mutants: one-site edits of a C++17 reference solution (relational, bounds, narrow type, off-by-one).
- checker_mutants: AST edits of a Python testlib-style checker (exit 0 accept, 1 WA, 2 PE, 3 fail).
- output_mutants: token-level edits of a program's output, to be labelled later by an oracle.

Selection is seeded with random.Random(seed): all candidate sites are collected, a sample of at most
`limit` is drawn without replacement, and the result is sorted by position for stable output.
"""

import ast
import random
import re
from collections.abc import Callable
from dataclasses import dataclass


@dataclass(frozen=True)
class Mutant:
    operator: str
    where: str  # short human description, e.g. "line 14: '<' -> '<='"
    source: str


@dataclass(frozen=True)
class _Site:
    pos: int  # sort key: character offset (C++) or walk ordinal (checker)
    operator: str
    where: str
    source: str


def _select(sites: list[_Site], original: str, limit: int, seed: int) -> list[Mutant]:
    """Drop no-op and duplicate mutants, sample up to `limit` with the seed, sort by position."""
    seen: set[str] = set()
    unique: list[_Site] = []
    for site in sorted(sites, key=lambda s: (s.pos, s.operator)):
        if site.source == original or site.source in seen:
            continue
        seen.add(site.source)
        unique.append(site)
    if limit <= 0 or not unique:
        return []
    picked = random.Random(seed).sample(unique, min(limit, len(unique)))
    picked.sort(key=lambda s: (s.pos, s.operator))
    return [Mutant(s.operator, s.where, s.source) for s in picked]


# ---------------------------------------------------------------- C++

_TEMPLATE_NAMES = (
    "vector", "pair", "map", "set", "multiset", "multimap", "array", "greater", "less", "priority_queue",
    "tuple", "unordered_map", "unordered_set", "deque", "queue", "stack", "function", "numeric_limits",
    "bitset", "list", "optional", "basic_string", "static_cast", "dynamic_cast", "reinterpret_cast",
    "const_cast", "make_pair", "make_tuple",
)
_BASIC_TYPES = (
    "int", "long", "short", "char", "bool", "double", "float", "size_t", "string", "ll", "ull", "ld",
    "int64_t", "uint64_t", "int32_t", "uint32_t", "pii", "pll",
)
# A line that looks like it uses template brackets: relational edits are skipped on it.
_TEMPLATE_LINE = re.compile(
    r"\b(?:" + "|".join(_TEMPLATE_NAMES) + r")\s*<"
    r"|\btemplate\b"
    r"|<\s*(?:const\s+)?(?:unsigned\s+|signed\s+)?(?:" + "|".join(_BASIC_TYPES) + r")\b[\w\s:,<>*&]*>"
)
_INT_LITERAL = re.compile(r"(?<![\w.'])\d+(?![\w.'])")
_LONG_LONG = re.compile(r"\blong\s+long(?:\s+int\b)?")
_PLUS_MINUS_ONE = re.compile(r"\s*([+-])\s*1(?![\w.'])")
_FOR_HEADER = re.compile(r"\bfor\s*\(")
_NUMBER_BEFORE_SIGN = re.compile(r"(\d[\w.]*)\s*[+-]\s*$")


def _fill(chars: list[str], start: int, end: int) -> None:
    for k in range(start, end):
        if chars[k] != "\n":
            chars[k] = " "


def _blank_cpp(src: str) -> str:
    """Return `src` with comments and string/char literal contents replaced by spaces (same offsets)."""
    out = list(src)
    i, n = 0, len(src)
    while i < n:
        c = src[i]
        nxt = src[i + 1] if i + 1 < n else ""
        if c == "/" and nxt == "/":
            j = src.find("\n", i)
            j = n if j < 0 else j
            _fill(out, i, j)
            i = j
        elif c == "/" and nxt == "*":
            j = src.find("*/", i + 2)
            j = n if j < 0 else j + 2
            _fill(out, i, j)
            i = j
        elif c == "R" and nxt == '"' and (i == 0 or not (src[i - 1].isalnum() or src[i - 1] == "_")):
            m = re.match(r'R"([^()\\\s]{0,16})\(', src[i:])
            if not m:
                i += 1
                continue
            close = ")" + m.group(1) + '"'
            j = src.find(close, i + m.end())
            j = n if j < 0 else j + len(close)
            _fill(out, i + 2, max(i + 2, j - 1))
            i = j
        elif c in "\"'":
            if c == "'" and re.search(r"\b\d[\w']*$", src[:i]) and nxt.isalnum():
                i += 1  # digit separator such as 1'000'000
                continue
            j = i + 1
            while j < n and src[j] != c and src[j] != "\n":
                j += 2 if src[j] == "\\" else 1
            j = min(j, n)
            _fill(out, i + 1, j)
            i = j + 1
        else:
            i += 1
    return "".join(out)


def _line_bounds(text: str, pos: int) -> tuple[int, int]:
    start = text.rfind("\n", 0, pos) + 1
    end = text.find("\n", pos)
    return start, (len(text) if end < 0 else end)


def _line_no(text: str, pos: int) -> int:
    return text.count("\n", 0, pos) + 1


def _line_text(blank: str, pos: int) -> str:
    start, end = _line_bounds(blank, pos)
    return blank[start:end]


def _for_spans(blank: str) -> list[tuple[int, int]]:
    spans = []
    for m in _FOR_HEADER.finditer(blank):
        depth, j = 0, m.end() - 1
        while j < len(blank):
            if blank[j] == "(":
                depth += 1
            elif blank[j] == ")":
                depth -= 1
                if depth == 0:
                    break
            j += 1
        spans.append((m.end(), j))
    return spans


def _is_compare_left(before: str) -> bool:
    """`before` (stripped) ends with a comparison operator, not a shift or arrow."""
    if before.endswith(("<=", ">=")):
        return not before.endswith(("<<=", ">>=", "<=>"))
    if before.endswith(("==", "!=")):
        return True
    if before.endswith("<"):
        return not before.endswith("<<")
    if before.endswith(">"):
        return not before.endswith((">>", "->", "<=>"))
    return False


def _is_compare_right(after: str) -> bool:
    """`after` (stripped) starts with a comparison operator, not a shift."""
    if after.startswith(("<=", ">=")):
        return not after.startswith("<=>")
    if after.startswith(("==", "!=")):
        return True
    if after.startswith("<"):
        return not after.startswith("<<")
    if after.startswith(">"):
        return not after.startswith(">>")
    return False


def _replace(src: str, start: int, end: int, new: str) -> str:
    return src[:start] + new + src[end:]


def _relational_sites(src: str, blank: str) -> list[_Site]:
    swap = {"<": "<=", "<=": "<", ">": ">=", ">=": ">"}
    sites = []
    i = 0
    while i < len(blank):
        c = blank[i]
        if c not in "<>":
            i += 1
            continue
        op = c + "=" if blank[i + 1 : i + 2] == "=" else c
        end = i + len(op)
        prev_c = blank[i - 1] if i > 0 else ""
        next_c = blank[end] if end < len(blank) else ""
        line = _line_text(blank, i)
        before = blank[:i].rstrip()
        after = blank[end:].lstrip()
        ok = (
            prev_c not in "<>-="
            and next_c not in "<>="
            and not line.lstrip().startswith("#")
            and not _TEMPLATE_LINE.search(line)
            and not re.search(r"\boperator\s*$", blank[:i])
            and (before[-1:].isalnum() or before[-1:] in ("_", ")", "]"))
            and (after[:1].isalnum() or after[:1] in ("_", "(", "-", "!"))
        )
        if ok:
            new = swap[op]
            sites.append(_Site(i, "relational", f"line {_line_no(src, i)}: {op!r} -> {new!r}",
                               _replace(src, i, end, new)))
        i = end
    return sites


def _bound_sites(src: str, blank: str) -> list[_Site]:
    spans = _for_spans(blank)
    sites = []
    for m in _INT_LITERAL.finditer(blank):
        start, end = m.span()
        value = int(m.group())
        line = _line_text(blank, start)
        if value >= 1000 or line.lstrip().startswith("#"):
            continue
        before, after = blank[:start].rstrip(), blank[end:].lstrip()
        if before.endswith("[") and after.startswith("]"):
            continue  # array size or constant index
        mod = _NUMBER_BEFORE_SIGN.search(blank[:start])
        if mod and ("e" in mod.group(1).lower() or (mod.group(1).isdigit() and int(mod.group(1)) >= 1000)):
            continue  # tail of a constant such as 1e9 + 7
        in_for = any(a <= start < b for a, b in spans)
        in_cmp = (_is_compare_left(before) or _is_compare_right(after)) and not _TEMPLATE_LINE.search(line)
        if not (in_for or in_cmp):
            continue
        ln = _line_no(src, start)
        for op, delta in (("bound_plus_one", 1), ("bound_minus_one", -1)):
            new = str(value + delta)
            sites.append(_Site(start, op, f"line {ln}: {m.group()!r} -> {new!r}", _replace(src, start, end, new)))
    return sites


def _narrow_sites(src: str, blank: str) -> list[_Site]:
    sites = []
    for m in _LONG_LONG.finditer(blank):
        start, end = m.span()
        old = src[start:end]
        sites.append(_Site(start, "narrow_type", f"line {_line_no(src, start)}: {old!r} -> 'int'",
                           _replace(src, start, end, "int")))
    return sites


def _drop_one_sites(src: str, blank: str) -> list[_Site]:
    sites = []
    for m in _PLUS_MINUS_ONE.finditer(blank):
        start, end = m.span()
        sign = m.start(1)
        before = blank[:start].rstrip()
        after_sign = blank[sign + 1 : sign + 2]
        if (
            _line_text(blank, start).lstrip().startswith("#include")
            or not before
            or not (before[-1].isalnum() or before[-1] in "_)]")
            or re.search(r"\d[eE]$", before)  # exponent such as 1e-1
            or after_sign in ("+", "-", "=")
        ):
            continue
        old = src[start:end]
        sites.append(_Site(start, "drop_plus_minus_one", f"line {_line_no(src, start)}: {old.strip()!r} -> ''",
                           _replace(src, start, end, "")))
    return sites


def cpp_mutants(source: str, limit: int = 5, seed: int = 0) -> list[Mutant]:
    """Up to `limit` one-site mutants of a C++ solution; comments and literals are never touched."""
    blank = _blank_cpp(source)
    sites = (
        _relational_sites(source, blank)
        + _bound_sites(source, blank)
        + _narrow_sites(source, blank)
        + _drop_one_sites(source, blank)
    )
    return _select(sites, source, limit, seed)


# ---------------------------------------------------------------- Python checker

_FLIP: dict[type, type] = {
    ast.NotEq: ast.Eq, ast.Eq: ast.NotEq,
    ast.Lt: ast.LtE, ast.LtE: ast.Lt,
    ast.Gt: ast.GtE, ast.GtE: ast.Gt,
}
_OP_TEXT: dict[type, str] = {ast.NotEq: "!=", ast.Eq: "==", ast.Lt: "<", ast.LtE: "<=", ast.Gt: ">", ast.GtE: ">="}


def _exit_call(node: ast.AST) -> bool:
    """sys.exit(1|2), exit(1|2) or quit(1|2)."""
    if not isinstance(node, ast.Call) or len(node.args) != 1 or node.keywords:
        return False
    f, arg = node.func, node.args[0]
    named = (isinstance(f, ast.Attribute) and isinstance(f.value, ast.Name) and f.value.id == "sys"
             and f.attr == "exit") or (isinstance(f, ast.Name) and f.id in ("exit", "quit"))
    return named and isinstance(arg, ast.Constant) and type(arg.value) is int and arg.value in (1, 2)


def _rejects(stmt: ast.stmt, helpers: set[str]) -> bool:
    """A statement that rejects directly: an exit call, a helper that does, or raise SystemExit(1|2)."""
    def is_reject(call: ast.AST | None) -> bool:
        if call is None:
            return False
        if _exit_call(call):
            return True
        return isinstance(call, ast.Call) and isinstance(call.func, ast.Name) and call.func.id in helpers

    if isinstance(stmt, (ast.Expr, ast.Return)):
        return is_reject(stmt.value)
    if isinstance(stmt, ast.Raise) and isinstance(stmt.exc, ast.Call):
        exc = stmt.exc
        return (isinstance(exc.func, ast.Name) and exc.func.id == "SystemExit" and len(exc.args) == 1
                and isinstance(exc.args[0], ast.Constant) and exc.args[0].value in (1, 2))
    return False


def _reject_helpers(tree: ast.Module) -> set[str]:
    """Module-level functions whose body rejects at top level, e.g. `def wa(msg): ...; sys.exit(1)`."""
    helpers: set[str] = set()
    while True:
        found = {
            node.name for node in tree.body
            if isinstance(node, ast.FunctionDef) and any(_rejects(s, helpers) for s in node.body)
        }
        if found <= helpers:
            return helpers
        helpers |= found


def _parent_slot(tree: ast.AST, target: ast.AST) -> tuple[list, int] | None:
    for node in ast.walk(tree):
        for _, value in ast.iter_fields(node):
            if isinstance(value, list):
                for k, item in enumerate(value):
                    if item is target:
                        return value, k
    return None


def _short(node: ast.AST, width: int = 60) -> str:
    text = ast.unparse(node)
    return text if len(text) <= width else text[: width - 3] + "..."


def checker_mutants(code: str, limit: int = 5, seed: int = 0) -> list[Mutant]:
    """Up to `limit` AST mutants of a Python checker; each compiles and differs from the original.

    Raises SyntaxError if `code` does not parse.
    """
    baseline = ast.unparse(ast.parse(code))
    nodes = list(ast.walk(ast.parse(code)))
    helpers = _reject_helpers(ast.parse(code))

    # (ordinal in ast.walk order, operator, extra) for each site, applied later on a fresh tree.
    plans: list[tuple[int, str, int]] = []
    tests: set[int] = set()
    for node in nodes:
        if isinstance(node, (ast.If, ast.While)):
            tests.update(id(n) for n in ast.walk(node.test))
    for k, node in enumerate(nodes):
        if isinstance(node, ast.If) and any(_rejects(s, helpers) for s in node.body):
            plans.append((k, "drop_reject", 0))
        if isinstance(node, ast.Compare) and id(node) in tests:
            plans.extend((k, "flip_compare", j) for j, op in enumerate(node.ops) if type(op) in _FLIP)
        if _exit_call(node):
            plans.append((k, "accept_instead", 0))

    sites = []
    for k, operator, j in plans:
        tree = ast.parse(code)
        node = list(ast.walk(tree))[k]
        line = getattr(node, "lineno", 0)
        if operator == "drop_reject":
            slot = _parent_slot(tree, node)
            if slot is None:
                continue
            block, idx = slot
            where = f"line {line}: removed 'if {_short(node.test)}'"
            block[idx : idx + 1] = node.orelse or [ast.Pass()]
        elif operator == "flip_compare":
            old = type(node.ops[j])
            node.ops[j] = _FLIP[old]()
            where = f"line {line}: {_OP_TEXT[old]!r} -> {_OP_TEXT[_FLIP[old]]!r}"
        else:
            old_text = ast.unparse(node)
            node.args[0] = ast.Constant(0)
            where = f"line {line}: {old_text!r} -> {ast.unparse(node)!r}"
        ast.fix_missing_locations(tree)
        mutated = ast.unparse(tree)
        try:
            compile(mutated, "<mutant>", "exec")
        except SyntaxError:
            continue
        sites.append(_Site(k * 16 + j, operator, where, mutated))
    return _select(sites, baseline, limit, seed)


# ---------------------------------------------------------------- outputs

Rows = list[list[bytes]]
_INT_TOKEN = re.compile(rb"[+-]?\d+")


def _rows(output: bytes) -> Rows:
    rows = [line.split() for line in output.split(b"\n")]
    while rows and not rows[-1]:
        rows.pop()
    return rows


def _render(rows: Rows) -> bytes:
    trimmed = list(rows)
    while trimmed and not trimmed[-1]:
        trimmed.pop()
    return b"".join(b" ".join(r) + b"\n" for r in trimmed)


def _positions(rows: Rows) -> list[tuple[int, int]]:
    return [(i, j) for i, row in enumerate(rows) for j in range(len(row))]


def _swap_tokens(rows: Rows, rng: random.Random) -> Rows | None:
    pos = _positions(rows)
    if len(pos) < 2:
        return None
    (a, b), (c, d) = rng.sample(pos, 2)
    rows[a][b], rows[c][d] = rows[c][d], rows[a][b]
    return rows


def _swap_lines(rows: Rows, rng: random.Random) -> Rows | None:
    if len(rows) < 2:
        return None
    a, b = rng.sample(range(len(rows)), 2)
    rows[a], rows[b] = rows[b], rows[a]
    return rows


def _reverse_line(rows: Rows, rng: random.Random) -> Rows | None:
    lines = [i for i, row in enumerate(rows) if len(row) >= 2]
    if not lines:
        return None
    i = rng.choice(lines)
    rows[i].reverse()
    return rows


def _reverse_line_tail(rows: Rows, rng: random.Random) -> Rows | None:
    lines = [i for i, row in enumerate(rows) if len(row) >= 3]
    if not lines:
        return None
    i = rng.choice(lines)
    rows[i][1:] = rows[i][:0:-1]
    return rows


def _shift_number(delta: int) -> Callable[[Rows, random.Random], Rows | None]:
    def op(rows: Rows, rng: random.Random) -> Rows | None:
        pos = [(i, j) for i, j in _positions(rows) if _INT_TOKEN.fullmatch(rows[i][j])]
        if not pos:
            return None
        i, j = rng.choice(pos)
        rows[i][j] = str(int(rows[i][j]) + delta).encode()
        return rows
    return op


def _delete_line(rows: Rows, rng: random.Random) -> Rows | None:
    if not rows:
        return None
    del rows[rng.randrange(len(rows))]
    return rows


def _duplicate_line(rows: Rows, rng: random.Random) -> Rows | None:
    if not rows:
        return None
    i = rng.randrange(len(rows))
    rows.insert(i + 1, list(rows[i]))
    return rows


def _replace_token(rows: Rows, rng: random.Random) -> Rows | None:
    pos = _positions(rows)
    values = sorted({tok for row in rows for tok in row})
    if len(values) < 2:
        return None
    i, j = rng.choice(pos)
    rows[i][j] = rng.choice([v for v in values if v != rows[i][j]])
    return rows


def _delete_token(rows: Rows, rng: random.Random) -> Rows | None:
    pos = _positions(rows)
    if not pos:
        return None
    i, j = rng.choice(pos)
    del rows[i][j]
    return rows


OUTPUT_OPERATORS: dict[str, Callable[[Rows, random.Random], Rows | None]] = {
    "swap_tokens": _swap_tokens,
    "swap_lines": _swap_lines,
    "reverse_line": _reverse_line,
    "reverse_line_tail": _reverse_line_tail,
    "inc_number": _shift_number(1),
    "dec_number": _shift_number(-1),
    "delete_line": _delete_line,
    "duplicate_line": _duplicate_line,
    "replace_token": _replace_token,
    "delete_token": _delete_token,
}


def _key(output: bytes) -> tuple[tuple[bytes, ...], ...]:
    return tuple(tuple(row) for row in _rows(output))


def output_mutants(output: bytes, limit: int = 10, seed: int = 0) -> list[tuple[str, bytes]]:
    """Up to `limit` distinct (operator, edited output) pairs, each token-different from `output`.

    Operators are tried in a seeded shuffled order, round after round, for at most 20 * limit attempts.
    """
    original = _rows(output)
    if not any(original) or limit <= 0:
        return []
    rng = random.Random(seed)
    seen = {_key(output)}
    result: list[tuple[str, bytes]] = []
    names = list(OUTPUT_OPERATORS)
    attempts = 0
    while len(result) < limit and attempts < 20 * limit:
        rng.shuffle(names)
        for name in names:
            if len(result) >= limit or attempts >= 20 * limit:
                break
            attempts += 1
            rows = OUTPUT_OPERATORS[name]([list(r) for r in original], rng)
            if rows is None:
                continue
            data = _render(rows)
            key = _key(data)
            if key in seen:
                continue
            seen.add(key)
            result.append((name, data))
    return result
