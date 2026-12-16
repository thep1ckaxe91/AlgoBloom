"""Write each revised problem's reference, samples and 300 random small tests under brute/work/."""

import json
import random
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import brute

WORK = HERE / "work"
KIND = {
    "fft-convolution-2800": "fft",
    "2-sat-2800": "sat",
    "geometry-sweep-3100": "geo",
}

for line in (HERE.parent / "natural.jsonl").read_text(encoding="utf-8").splitlines():
    r = json.loads(line)
    if r["id"] in KIND:
        (WORK / "t" / r["id"]).mkdir(parents=True, exist_ok=True)
        (WORK / f"{r['id']}.cpp").write_text(r["problem"]["reference_solution_cpp"])
        (WORK / f"{r['id']}.samples.json").write_text(
            json.dumps(r["problem"]["sample_cases"])
        )

rng = random.Random(20261215)
for pid, kind in KIND.items():
    samples = json.loads((WORK / f"{pid}.samples.json").read_text())
    tests = [s["input"] for s in samples] + [brute.gen(kind, rng) for _ in range(300)]
    for i, t in enumerate(tests):
        (WORK / "t" / pid / f"{i:03}.in").write_text(t)
