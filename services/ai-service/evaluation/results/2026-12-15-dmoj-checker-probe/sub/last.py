n = int(input()); a = list(map(int, input().split())); m = max(a)
print(max(i + 1 for i in range(n) if a[i] == m))
