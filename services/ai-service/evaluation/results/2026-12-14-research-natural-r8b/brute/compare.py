"""Compare the reference outputs (from run.sh) and the sample outputs with brute force."""

import json
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import brute

WORK = HERE / "work"
for pid, fn in [
    ("fft-convolution-2800", brute.fft_brute),
    ("2-sat-2800", None),
    ("geometry-sweep-3100", brute.geo_brute),
]:
    samples = json.loads((WORK / f"{pid}.samples.json").read_text())
    bad_ref, bad_sample = [], []
    files = sorted((WORK / "t" / pid).glob("*.in"))
    for i, f in enumerate(files):
        inp, out = f.read_text(), f.with_suffix(".out").read_text()
        if fn is None:  # several valid assignments: check validity, not equality
            ok = brute.sat_check(inp, out)
            if i < len(samples) and not brute.sat_check(inp, samples[i]["output"]):
                bad_sample.append(i)
        else:
            want = fn(inp)
            ok = out.split() == want.split()
            if i < len(samples) and samples[i]["output"].split() != want.split():
                bad_sample.append(i)
        if not ok:
            bad_ref.append(f.name)
    print(
        f"{pid}: wrong sample outputs {bad_sample}; reference wrong on {len(bad_ref)}/{len(files)} {bad_ref[:5]}"
    )
