"""Coverage of a problem bank over (tag, difficulty band) cells, and the largest gaps.

Each problem id counts once, at its latest version: re-publishing a problem with new tags or a new
difficulty must not count it twice. A problem with several tags counts once in each of its tag
cells. Problems with "published": false are skipped (a missing flag means published, since callers
usually pass the published bank). Difficulties below the lowest band are counted as unbanded.

Target: an int (same for every cell) or {tag: int | {band_label: int}}; cells it does not name have
target 0. Default: uniform over the tags seen x bands, ceil(tag assignments / cells), at least 1.
Gaps (deficit = target - have > 0) are sorted by deficit, then tag, then band order.
"""

import math
import re
from typing import Any

METHOD_VERSION = "coverage-v1"
DEFAULT_BANDS: list[tuple[int, int | None]] = [(800, 1199), (1200, 1599), (1600, 1999), (2000, 2399), (2400, None)]


def band_label(band: tuple[int, int | None]) -> str:
    low, high = band
    return f"{low}+" if high is None else f"{low}-{high}"


def _band_index(difficulty: int, bands: list[tuple[int, int | None]]) -> int | None:
    for index, (low, high) in enumerate(bands):
        if difficulty >= low and (high is None or difficulty <= high):
            return index
    return None


def _version_key(version: Any) -> tuple:
    """Order versions: missing < numbers; strings compare by their digit groups ("v2" < "v10")."""
    if version is None:
        return (0, ())
    if isinstance(version, (int, float)):
        return (1, (version,))
    digits = tuple(int(part) for part in re.findall(r"\d+", str(version)))
    return (1, digits) if digits else (2, (str(version),))


def latest_versions(problems: list[dict]) -> tuple[list[dict], int]:
    """One entry per id, the highest version (the later entry wins a tie); also the number dropped."""
    latest: dict[Any, tuple[tuple, int, dict]] = {}
    for position, problem in enumerate(problems):
        key = (_version_key(problem.get("version")), position)
        current = latest.get(problem["id"])
        if current is None or key > current[:2]:
            latest[problem["id"]] = (*key, problem)
    kept = sorted(latest.values(), key=lambda item: str(item[2]["id"]))
    return [item[2] for item in kept], len(problems) - len(kept)


def _target_for(target: Any, tag: str, label: str) -> int:
    if isinstance(target, int):
        return target
    value = target.get(tag, 0)
    return value if isinstance(value, int) else int(value.get(label, 0))


def report(problems: list[dict], *, bands: list[tuple[int, int | None]] | None = None,
           target: int | dict[str, Any] | None = None, top_k: int | None = 10) -> dict[str, Any]:
    bands = list(bands or DEFAULT_BANDS)
    labels = [band_label(band) for band in bands]
    unique, dropped = latest_versions(problems)
    unique = [p for p in unique if p.get("published", True)]

    have: dict[tuple[str, int], int] = {}
    tags: set[str] = set()
    unbanded = 0
    for problem in unique:
        index = _band_index(int(problem["difficulty"]), bands)
        if index is None:
            unbanded += 1
            continue
        for tag in sorted(set(problem.get("tags", []))):  # a tag listed twice still counts once
            tags.add(tag)
            have[(tag, index)] = have.get((tag, index), 0) + 1

    if target is None:
        cells = len(tags) * len(bands)
        uniform = max(1, math.ceil(sum(have.values()) / cells)) if cells else 0
        target, target_kind = uniform, "uniform"
    else:
        target_kind = "given"
        if isinstance(target, dict):
            tags |= set(target)

    grid = []
    for tag in sorted(tags):
        for index, label in enumerate(labels):
            count, wanted = have.get((tag, index), 0), _target_for(target, tag, label)
            grid.append({"tag": tag, "band": label, "band_index": index, "have": count, "target": wanted,
                         "deficit": max(0, wanted - count)})

    gaps = sorted((cell for cell in grid if cell["deficit"] > 0),
                  key=lambda cell: (-cell["deficit"], cell["tag"], cell["band_index"]))
    shown = gaps if top_k is None else gaps[:top_k]
    return {
        "bands": labels,
        "target": {"kind": target_kind, "per_cell": target if isinstance(target, int) else None},
        "gaps": [{"tag": c["tag"], "band": c["band"], "have": c["have"], "target": c["target"],
                  "deficit": c["deficit"],
                  "reason": f"{c['have']} of {c['target']} target problems tagged {c['tag']} "
                            f"at difficulty {c['band']} (missing {c['deficit']})"} for c in shown],
        "grid": [{k: c[k] for k in ("tag", "band", "have", "target", "deficit")} for c in grid],
        "totals": {"problems": len(unique), "duplicate_versions_dropped": dropped, "unbanded": unbanded,
                   "tags": len(tags), "cells": len(grid), "cells_with_gap": len(gaps),
                   "total_have": sum(c["have"] for c in grid), "total_deficit": sum(c["deficit"] for c in gaps)},
    }
