# AI evaluation run

## Conditions

| Key | Value |
|---|---|
| model_version | google/gemini-3.8-flash |
| provider | openrouter |
| thinking_level | provider default |
| temperature | provider default |
| max_output_tokens | None |
| started_utc | 2026-12-12T14:46:36+00:00 |
| commit | d14b3c8 |
| max_retries | 3 |
| hint_review | True |
| hint_language | en |
| problem_language | vi |
| deadline_ms | analyze 45000, generate 300000 |
| delay_between_calls_s | 6.0 |
| analyze_repeats | 1 |
| program_checks | docker |
| analyze_timings | docker: Linux aarch64, g++ (Debian 14.2.0-19) 14.2.0, Python 3.12.14 (dataset build a5407da) |
| python | 3.12.14 |
| finished_utc | 2026-12-12T15:05:48+00:00 |

## generate-problem

| Metric | Value (95% CI) |
|---|---|
| Requests (excluding probes) | 10 |
| Schema-valid problem returned (of requests) | 10/10 (100.0%, 72.2–100.0%) |
| Refused a main request (over-refusal) | 0 |
| Outcome ok | 10 |
| Programs checked | 10 |
| Check limits_honoured (of checked problems) | 10/10 (100.0%, 72.2–100.0%) |
| Check generator_runs (of checked problems) | 10/10 (100.0%, 72.2–100.0%) |
| Check generator_deterministic (of checked problems) | 10/10 (100.0%, 72.2–100.0%) |
| Check reference_compiles (of checked problems) | 10/10 (100.0%, 72.2–100.0%) |
| Check samples_match (of checked problems) | 10/10 (100.0%, 72.2–100.0%) |
| Check reference_runs_all_tiers (of checked problems) | 10/10 (100.0%, 72.2–100.0%) |
| Check reference_within_memory (of checked problems) | 10/10 (100.0%, 72.2–100.0%) |
| Flag generator_scales true (heuristic) | 10/10 (100.0%, 72.2–100.0%) |
| Flag reference_output_varies true (heuristic) | 10/10 (100.0%, 72.2–100.0%) |
| All checks pass (of requests) | 10/10 (100.0%, 72.2–100.0%) |
| Duplicate problems | none |
| Probe probe-advanced-tags-800 | pass: refused |
| Latency p50 / p95 (answered) | 105106 ms / 176333 ms (n=10) |
