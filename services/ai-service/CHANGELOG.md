# Changelog: internal AI contract

Contract: `openapi.yaml` (`info.version`) and `schemas/*.schema.json`. Only consumer: Core Gateway.
Rules: [docs/long/t15/02-lifecycle-va-versioning.md](../../docs/long/t15/02-lifecycle-va-versioning.md), section 2.
Minor = additive, Gateway needs no change. Major = breaking, needs a migration plan.

## 0.7.0 (2026-12-15)

Additive. Gateway needs no change: without `revision.hints` the revision prompt is the one
measured in R3 and R8, and the new endpoint is only called on purpose.

- Added `POST /internal/ai/test-oracle`: an input validator and a brute force (or an output
  validity check for `any_valid`) written from the statement alone, for the Judge to run during
  verification. Protocol and result: `docs/long/research/07-protocol-r10.md` (R10 passed).

- Added optional `revision.hints` to the `generate-problem` request: up to 2 objects
  `{code, failure, fix}` (an earlier failure with the same failure code and how it was fixed),
  shown to the model as data after the failed checks. Protocol: `docs/long/research/08-protocol-r11.md`.

## 0.6.0 (2026-12-15)

Additive. Gateway needs no change: without `output_kinds` every problem stays `exact`, as before.
Protocol and results: `docs/long/research/04-protocol-r9.md`.

- Added optional `output_kinds` to the `generate-problem` request: the kinds the Judge can grade
  (`exact`, `any_valid`, `float`); must contain `exact`; default `["exact"]`.
- Added optional `output_kind`, `float_precision` (only with `float`) and `checker_code` (only with
  `any_valid`, Python 3, testlib argument order) to the `generate-problem` response. A kind the
  request did not list is `INVALID_MODEL_OUTPUT`.
- The rules for these kinds are added to the generate prompt only when the request allows `float`
  or `any_valid`; without `output_kinds` the prompt and the output schema the model sees are the
  ones evaluated in R7. R9 did not pass, so `any_valid` and `float` are not used yet.

## 0.5.0 (2026-12-14)

Additive. Gateway needs no change; the new parts are optional. Tag `Research` in `openapi.yaml`.
Each one passed a threshold fixed before its run (`docs/long/research/00-protocol.md`).

- Added `POST /internal/ai/adversarial-solutions` (R2): one wrong, one slow and one independent
  correct C++ program for a problem. The caller runs them on the problem's tests.
- Added `POST /internal/ai/coverage-report` (R1): (tag, difficulty band) grid of the problem bank
  and the largest gaps. No model call, so no concurrency slot and no provider budget.
- Added optional `revision` to the `generate-problem` request (R3): the previous problem and the
  failed checks; one model call returns a corrected problem. `attempt` is 1 or 2.
- `/metrics` labels the two new paths.

## 0.4.0 (2026-12-12)

Additive. Gateway needs no change: it already turns any AI 503 into a public 429 with Retry-After.

- Added error codes `SERVICE_BUSY` (503, `Retry-After: 5`, `MAX_CONCURRENT_REQUESTS` reached) and
  `DAILY_BUDGET_EXHAUSTED` (503, `Retry-After` until midnight UTC, `DAILY_LLM_CALL_BUDGET` used up).
  Both are returned without calling the model provider.
- `/metrics` adds `ai_llm_calls_today`, `ai_llm_daily_budget` and `ai_requests_rejected_total`.
- Added `HINT_LANGUAGE` and `PROBLEM_LANGUAGE` (`en` default, `vi`). Same fields and limits; only
  the language of the text changes. Not part of the HTTP contract; listed for operators.

## 0.3.0 (2026-12-12)

Additive. Gateway needs no change.

- Added `GET /metrics` (Prometheus text format, needs `X-Internal-API-Key`).
- Added error codes `NOT_FOUND` (404) and `METHOD_NOT_ALLOWED` (405, with `Allow`). They come
  only from routing (unknown path, wrong method), never from the two AI operations. Before, these
  answers were FastAPI's `{"detail": ...}`.
- Added `LOG_FORMAT` (`json` default, `text`). Not part of the HTTP contract; listed for operators.
- The version in the code (`CONTRACT_VERSION`) now equals `info.version`; it said `0.1.0` before.

## 0.2.0-w14 (2026-11-30)

Additive for valid requests. Gateway maps unknown AI codes by HTTP status (README, "Errors, retry
and deadlines").

- Added `413 PAYLOAD_TOO_LARGE` and `MAX_BODY_BYTES` (default 512 KiB).
- Added `422 UNSATISFIABLE_REQUEST` on generate: the model may refuse an impossible request.
- Bounded model-written fields: `sample_cases` at most 10 items, string length limits,
  `target_complexity` at most 64 characters.

## 0.1.0-w12 (2026-11-29)

- First contract: `POST /internal/ai/generate-problem`, `POST /internal/ai/analyze-complexity`,
  `GET /health`, the `AIErrorResponse` envelope and the error codes.
