import itertools

MOD = 998244353


def fft_brute(inp):
    t = inp.split()
    n, m, r = int(t[0]), int(t[1]), int(t[2])
    p = [int(x) for x in t[3 : 3 + n + 1]]
    from math import comb

    T = [[0] * (n + 1) for _ in range(n + 1)]
    for i in range(n + 1):
        inv = pow(comb(i + r, r) % MOD, MOD - 2, MOD)
        for j in range(i + 1):
            T[i][j] = comb(j + r - 1, r - 1) % MOD * inv % MOD

    def mul(A, B):
        k = len(A)
        return [
            [sum(A[i][x] * B[x][j] for x in range(k)) % MOD for j in range(k)]
            for i in range(k)
        ]

    R = [[int(i == j) for j in range(n + 1)] for i in range(n + 1)]
    while m:
        if m & 1:
            R = mul(R, T)
        T = mul(T, T)
        m >>= 1
    return " ".join(
        str(sum(p[i] * R[i][j] for i in range(n + 1)) % MOD) for j in range(n + 1)
    )


def sat_parse(inp):
    t = list(map(int, inp.split()))
    n, m = t[0], t[1]
    k = 2
    iv = []
    for i in range(n):
        iv.append(((t[k], t[k + 1]), (t[k + 2], t[k + 3])))
        k += 4
    cons = []
    for _ in range(m):
        cons.append(tuple(t[k : k + 4]))
        k += 4
    return n, iv, cons


def sat_valid(n, iv, cons, c):
    for i in range(n):
        for j in range(i + 1, n):
            a, b = iv[i][c[i]]
            x, y = iv[j][c[j]]
            if max(a, x) <= min(b, y):
                return False
    return all(not (c[u - 1] == p and c[v - 1] == q) for u, p, v, q in cons)


def sat_feasible(inp):
    n, iv, cons = sat_parse(inp)
    return any(sat_valid(n, iv, cons, c) for c in itertools.product((0, 1), repeat=n))


def sat_check(inp, out):
    """True if out is a correct answer for inp (any valid assignment)."""
    n, iv, cons = sat_parse(inp)
    tok = out.split()
    if not tok:
        return False
    if tok[0] == "NO":
        return not sat_feasible(inp)
    if tok[0] != "YES" or len(tok) != n + 1:
        return False
    return sat_valid(n, iv, cons, [int(x) for x in tok[1:]])


def geo_brute(inp):
    t = list(map(int, inp.split()))
    n = t[0]
    P = [(t[1 + 2 * i], t[2 + 2 * i]) for i in range(n)]
    cr = lambda a, b: a[0] * b[1] - a[1] * b[0]
    tot = 0
    for a, b, c in itertools.combinations(P, 3):
        d1, d2, d3 = cr(a, b), cr(b, c), cr(c, a)
        if (d1 > 0 and d2 > 0 and d3 > 0) or (d1 < 0 and d2 < 0 and d3 < 0):
            tot += abs(cr((b[0] - a[0], b[1] - a[1]), (c[0] - a[0], c[1] - a[1])))
    return str(tot % MOD)


def gen(kind, rng):
    if kind == "fft":
        n = rng.randint(0, 6)
        m = rng.choice([0, 1, 2, 3, rng.randint(4, 50), rng.randint(1, 10**18)])
        r = rng.choice([1, 2, 3, rng.randint(1, 10**6)])
        p = [rng.randrange(MOD) for _ in range(n)]
        p.append((1 - sum(p)) % MOD)
        return f"{n} {m} {r}\n{' '.join(map(str, p))}\n"
    if kind == "sat":
        n = rng.randint(1, 8)
        m = rng.randint(0, 6)
        span = rng.choice([10, 30, 100])
        lines = [f"{n} {m}"]
        for _ in range(n):
            iv = []
            for _ in range(2):
                l = rng.randint(1, span)
                r = rng.randint(l, min(span, l + rng.randint(0, 6)))
                iv += [l, r]
            lines.append(" ".join(map(str, iv)))
        for _ in range(m):
            u, v = rng.sample(range(1, n + 1), 2) if n > 1 else (1, 1)
            if n == 1:
                break
            lines.append(f"{u} {rng.randint(0, 1)} {v} {rng.randint(0, 1)}")
        lines[0] = f"{n} {len(lines) - 1 - n}"
        return "\n".join(lines) + "\n"
    if kind == "geo":
        n = rng.randint(3, 9)
        P = []
        R = rng.choice([5, 50, 10**9])
        while len(P) < n:
            q = (rng.randint(-R, R), rng.randint(-R, R))
            if q == (0, 0) or q in P or any(q[0] * o[1] - q[1] * o[0] == 0 for o in P):
                continue
            P.append(q)
        return f"{n}\n" + "\n".join(f"{x} {y}" for x, y in P) + "\n"
