DMOJ checker probe on the Judge image (15/12/2026, DMOJ commit `1245dc4`), no model call.

- `maxpos`: "print any position of a maximum"; `checker: {name: bridged, args: {files: checker.py, lang: PY3, type: testlib}}`.
  `checker.py` sits in the problem directory next to `init.yml` (not in `data.zip`).
- `broken`: same, checker always exits 3.
- `avg`: `checker: {name: floats, args: {precision: 6}}`.

Result of `sh run.sh`:

| Problem | Submission | Verdict |
|---|---|---|
| maxpos | `last.py` (valid answer, not the reference's) | AC, AC |
| maxpos | `wrong.py` | WA |
| broken | `last.py` | `InternalError: checker failed assertion` (no verdict) |
| avg | `avg.py` (error 1e-8) | AC |
| avg | `avgwrong.py` (error 0.1) | WA |
