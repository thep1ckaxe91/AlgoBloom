# Changelog: internal AI contract

Contract: `openapi.yaml` (`info.version`) and `schemas/*.schema.json`. Only consumer: Core Gateway.
Rules: [docs/long/t15/02-lifecycle-va-versioning.md](../../docs/long/t15/02-lifecycle-va-versioning.md), section 2.
Minor = additive, Gateway needs no change. Major = breaking, needs a migration plan.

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
