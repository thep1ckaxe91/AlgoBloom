#include <bits/stdc++.h>
using namespace std;

int main() {
    int n;
    if (scanf("%d", &n) != 1) return 0;
    vector<pair<long long, long long>> r(n);
    for (auto &x : r) scanf("%lld %lld", &x.first, &x.second);
    sort(r.begin(), r.end(), [](const auto &p, const auto &q) {
        bool gp = p.second >= p.first, gq = q.second >= q.first;
        if (gp != gq) return gp;
        if (gp) return p.first < q.first;
        return p.second > q.second;
    });
    long long cur = 0, need = 0;
    for (auto &[a, b] : r) { need = max(need, a - cur); cur += b - a; }
    printf("%lld\n", need);
    return 0;
}
