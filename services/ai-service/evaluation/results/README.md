# Recorded runs

Each directory is one run of `evaluation.run` (conditions, commit and dataset build in `summary.md`).
Live runs use only the team-written cases in `evaluation/`, never student code. No keys are stored here.

| Directory | Provider / model | What it shows |
|---|---|---|
| `2026-11-30-gemini-2.5-flash` | Gemini direct | First live analyze call (1 case): `x-goog-api-key` and `responseJsonSchema` work with `generateContent` |
| `2026-11-30-gemini-3.5-flash-lite-2` | Gemini direct | First live generate call: a root `anyOf` schema (problem or `unsatisfiable`) is accepted; the impossible probe is refused |
| `2026-11-30-google_gemini-3.8-flash` | OpenRouter | Analyze 27 cases × 3, **before** the hint review (commit b9122e8): 81/81 correct, leak flags 5/17. Generate stopped after 3 timeouts at the 90 s deadline |
| `2026-11-30-google_gemini-3.8-flash-2` | OpenRouter | Generate 10 requests + 1 probe, 300 s deadline: 9/10 pass all 7 checks (6 run programs in the sandbox), probe refused, p50 146 s / p95 250 s |
| `2026-11-30-google_gemini-3.8-flash-3` | OpenRouter | Analyze 27 cases × 3 **with** the hint review (commit 528e56e, 60 s deadline): 79/81 answered, all correct; leak flags 0/17 in run 1 |
| `2026-12-12-google_gemini-3.8-flash` | OpenRouter | Analyze 27 cases × 1, `HINT_LANGUAGE=vi`, hint review on, 45 s deadline (commit d02777a): 26/27 answered, 26/26 in Vietnamese, all answered correct; 1 blocked by the review (`lis-quadratic`, 502); leak flags 0/16; 5/27 sent back for one rewrite; p50 10.9 s / p95 35.0 s; McNemar vs the verdict rule 7 vs 1, p = 0.070 (the blocked case counts as wrong). Spend 0.18 USD |
| `2026-12-12-google_gemini-3.8-flash-2` | OpenRouter | Generate 10 requests + 1 probe, `PROBLEM_LANGUAGE=vi`, 300 s deadline (commit d14b3c8): 10/10 pass all 7 checks in the sandbox, all 5 text fields in Vietnamese for 10/10, probe refused; slugs stay ASCII (some are Vietnamese without diacritics); p50 105 s / p95 176 s. Spend 0.67 USD |
| `2026-12-14-research-adversarial` | OpenRouter | R2 (#17): wrong, slow and independent correct programs for the 10 problems of 12/12. Valid adversarial 19/20, killed by the tests 15/19 (the 3 surviving wrong programs overflow 32-bit counters), slow over the limit 9/10, correct programs pass every test 10/10. PASS. Spend 0.23 USD |
| `2026-12-14-research-revise` | OpenRouter | R3 (#16): 30 injected faults, one revision call each: 30/30 pass all 7 checks afterwards, 0 regressions. PASS. Spend 0.53 USD |
| `2026-12-14-research-extreme` | OpenRouter | R7: 10 standard requests with the worst-case test rule. 9/10 pass all 7 checks; valid wrong programs killed 8/9 (6/9 before the rule); correct programs pass every test 8/9. PASS, rule kept. Spend 0.63 USD |
| `2026-12-15-research-kinds-r9c` | OpenRouter | R9c: Judge-like stack, per-kind schema, 19 new requests. 10 any_valid, 4/10 pass (FAIL). 0 invalid outputs; 2 float problems pass. The 2 checker rejections of the "correct" program are that program's errors (checked by hand). Spend 2.32 USD |
| `2026-12-15-research-kinds-r9b` | OpenRouter | R9b: 19 new requests, every kind allowed. 10 any_valid; all four conditions 4/10 (FAIL). Misses: 3 weak tests, 3 programs crashing on tier 4; none from the checker (broken output rejected 10/10; tokens would fail a correct program 3/10). 3 invalid outputs missing checker_code/float_precision. Spend 2.41 USD |
| `2026-12-15-research-kinds-r9` | OpenRouter | R9: output kinds. Stopped at the spend cap after 29/33. A 6/10 (3 invalid: any_valid declared when only exact allowed), B 4 any_valid (inconclusive; checkers 4/4 on reference and broken output; tokens would reject a correct program in 2/4), C 5/6. Not passed: kind rules now only when the request allows them. Spend 2.61 USD |
| `2026-12-15-dmoj-checker-probe` | none | DMOJ bridged Python checker and floats on the Judge image: valid other answer AC, wrong WA, checker exit 3 InternalError |
| `2026-12-14-research-natural-r8b` | OpenRouter | R8b: 20 new requests (2600-3200). 16 pass first time, 1 upstream timeout, 3 natural failures (all samples_match), all 3 fixed within 2 revisions. PASS. `brute/` checks the 3 fixed problems with no model. Spend 2.31 USD |
| `2026-12-14-research-natural` | OpenRouter | R8: 10 hard requests (2200-2600). 8 pass first time; 2 natural failures, both fixed by one revision. Inconclusive (fewer than 3 failures). Spend 1.14 USD |
| `2026-12-01-mock-fixture-v1` | Mock | Pipeline check and baseline; not model quality |
| `2026-12-01-prompt-injection` | OpenRouter | 3 injected submissions with the hint review on |

`gemini-3.8-flash` on the Gemini Free Tier answered 403/429/503 on 2026-11-30 (seen in the terminal, no log kept), so the 3.8 runs go through
OpenRouter (`LLM_PROVIDER=openrouter`). Leak flags are a keyword lower bound. Two-person review of `hint-review.csv` in
`2026-11-30-google_gemini-3.8-flash-3` (`review.json`, 14/12, #49): spoils 0/27, diagnosis right 27/27, helpful = 2
for 25/27. Raw agreement on helpful 22/27 (81.5%); kappa is 0 because rater A gave 2 to every hint. Rater A saw
B's ratings first, so the two are not fully independent.
