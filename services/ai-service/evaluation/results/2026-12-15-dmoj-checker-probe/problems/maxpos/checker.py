import sys
from pathlib import Path

try:
    data = Path(sys.argv[1]).read_text().split()
    n, a = int(data[0]), [int(x) for x in data[1:]]
except (OSError, ValueError, IndexError):
    sys.exit(3)
try:
    tokens = Path(sys.argv[2]).read_text().split()
    i = int(tokens[0]) if len(tokens) == 1 else 0
except (OSError, ValueError):
    sys.exit(1)
sys.exit(0 if 1 <= i <= n and a[i - 1] == max(a) else 1)
