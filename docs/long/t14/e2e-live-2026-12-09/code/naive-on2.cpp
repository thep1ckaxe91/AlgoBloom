#include <bits/stdc++.h>
using namespace std;

int main() {
    int n;
    if (scanf("%d", &n) != 1) return 0;
    vector<long long> a(n), b(n);
    for (int i = 0; i < n; i++) scanf("%lld %lld", &a[i], &b[i]);
    vector<char> used(n, 0);
    long long cur = 0, need = 0;
    for (int step = 0; step < n; step++) {
        int best = -1;
        for (int i = 0; i < n; i++) {
            if (used[i]) continue;
            if (best < 0) { best = i; continue; }
            bool gi = b[i] >= a[i], gb = b[best] >= a[best];
            if (gi != gb) { if (gi) best = i; }
            else if (gi) { if (a[i] < a[best]) best = i; }
            else { if (b[i] > b[best]) best = i; }
        }
        used[best] = 1;
        need = max(need, a[best] - cur);
        cur += b[best] - a[best];
    }
    printf("%lld\n", need);
    return 0;
}
