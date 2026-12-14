# AI service như một sản phẩm — giá trị, chỉ số, quickstart cho Gateway

Ngày: 30/11/2026. Consumer duy nhất của AI service là **Gateway** (Khánh); người hưởng lợi cuối là giáo viên và học sinh dùng AlgoBloom. Các response trong mục 3 lấy từ service chạy thật trên máy với `MOCK_AI=true`, không phải từ Gemini.

## 1. Giá trị cho consumer

| Consumer | Họ cần | AI service đưa ra |
|---|---|---|
| Gateway (dev) | Một hợp đồng ổn định để sinh đề và phân tích bài, không phải tự gọi LLM | Hai endpoint có JSON Schema; lỗi chuẩn hoá (`code`, `retryable`, `Retry-After`); mock tất định để tích hợp sớm |
| Giáo viên | Đề mới theo tag, độ khó, điểm yếu của lớp, có test 4 tầng | `generate-problem`: đề, sample, generator Python nhận `N`/`seed`, lời giải C++; từ chối rõ ràng nếu yêu cầu mâu thuẫn |
| Học sinh | Hiểu vì sao bị TLE mà không bị lộ lời giải | `analyze-complexity`: Big-O ước lượng từ code và timings, gợi ý Socratic, tối đa 4 câu hỏi dẫn dắt; bộ lọc chặn gợi ý lộ code |

## 2. Use case và chỉ số thành công

| Use case | Chỉ số | Mục tiêu đề xuất | Đo ở đâu |
|---|---|---|---|
| Giáo viên tạo đề | Tỉ lệ đề sinh ra qua được bước kiểm chứng của judge | ≥ 70% ở MVP | Gateway (job `COMPLETED` / `FAILED`, đề `PUBLISHED`) |
| Học sinh xin gợi ý | Tỉ lệ `502 INVALID_MODEL_OUTPUT` của analyze | < 5% | Access log AI service |
| Học sinh xin gợi ý | p95 thời gian analyze với Gemini thật | < 10 s (deadline 45 s) | Access log. Live 30/11: p95 khoảng 30 s, **chưa đạt** |
| Tiết kiệm quota | Tỉ lệ cache hit `ai_cache` | ≥ 50% khi cả lớp nộp cùng bài | Gateway |
| Chất lượng gợi ý | Gợi ý bị đánh giá là "lộ lời giải" khi chấm tay | 0 trên 27 gợi ý của bộ đánh giá | `evaluation/`: hai người chấm `hint-review.csv`, `--score-review`. Chấm 14/12 (#49): 0/27 (**đạt**) |
| Học sinh xin gợi ý | Big-O đúng so với luật "chỉ nhìn verdict" (27 ca, kèm số ca đúng trên 7 ca luật sai) | Model hơn luật theo kiểm định McNemar cặp đôi (p < 0,05) | `evaluation/` (`uv run python -m evaluation.run`). Live 30/11: 7/7, McNemar p = 0,016 (**đạt**) |
| Giáo viên tạo đề | Đề qua hết kiểm tra chương trình trong sandbox (giới hạn, generator, sample, thời gian, bộ nhớ) | ≥ 70% trên 10 yêu cầu | `evaluation/`, trước bước kiểm chứng của Judge. Live 30/11: 9/10 (**đạt**) |

Các mục tiêu là đề xuất để nhóm chốt, chưa phải kết quả đã đạt. SLO đã chốt cho AI Service (tỉ lệ không lỗi, thời gian trả lời) và error budget nằm ở `03-runbook.md`, mục "SLO và error budget".

## 3. Quickstart cho dev Gateway

### 3.1. Chạy service

```bash
cd services/ai-service
uv sync
INTERNAL_API_KEY=change-me MOCK_AI=true uv run uvicorn app.main:app --port 8001
# hoặc Docker:
docker build -t algobloom-ai-service . && docker run --rm -p 8001:8001 -e INTERNAL_API_KEY=change-me algobloom-ai-service
```

Gọi model thật: thêm `-e MOCK_AI=false -e GEMINI_API_KEY=...`. Mock cho cùng dữ liệu với Prism (`npx @stoplight/prism-cli@5 mock services/ai-service/openapi.yaml -p 4011`).

### 3.2. Xác thực

Mọi `POST /internal/ai/*` cần header `X-Internal-API-Key: <INTERNAL_API_KEY>` (cùng giá trị ở Gateway và AI service). Nên gửi thêm `X-Request-ID` (≤ 128 ký tự `A-Za-z0-9._:-`); AI service trả lại id đó ở header và `error.request_id`. `GET /health` không cần key.

### 3.3. Ví dụ request và response

Các lệnh dưới chạy từ thư mục `services/ai-service` (tiếp theo mục 3.1).

Thành công (`200`, mock):

```bash
curl -s -X POST localhost:8001/internal/ai/analyze-complexity \
  -H 'X-Internal-API-Key: change-me' -H 'X-Request-ID: req-demo-200' -H 'Content-Type: application/json' \
  -d @../../docs/long/t12/examples/analyze-complexity.request.json
```
```json
{"detected_complexity":"O(N^2)","target_complexity":"O(N log N)",
 "bottleneck_summary":"The nested loop over j < i performs about N^2 / 2 comparisons. ...",
 "socratic_hint":"For every i, your inner loop re-scans all earlier positions. ...",
 "guiding_questions":["What work does the inner loop over j repeat that earlier iterations already did?", "..."],
 "model_version":"mock-fixture-v1"}
```

Thiếu key (`401`):
```bash
curl -s -X POST localhost:8001/internal/ai/analyze-complexity -H 'Content-Type: application/json' -d '{}'
```
```json
{"error":{"code":"UNAUTHORIZED","message":"Missing or invalid internal API key.","details":[],"request_id":"req-7bd4b2c532cb4393bfc3091f21283294","retryable":false}}
```

Sai schema (`422`):
```bash
curl -s -X POST localhost:8001/internal/ai/generate-problem -H 'X-Internal-API-Key: change-me' \
  -H 'X-Request-ID: req-demo-422' -H 'Content-Type: application/json' \
  -d '{"tags":[],"difficulty":5000,"time_limit_ms":2000,"memory_limit_mb":256}'
```
```json
{"error":{"code":"VALIDATION_ERROR","message":"Request body failed schema validation.","details":[{"field":"difficulty","reason":"5000 is greater than the maximum of 3500"},{"field":"tags","reason":"[] should be non-empty"}],"request_id":"req-demo-422","retryable":false}}
```

Body quá lớn (`413`):
```bash
head -c 600000 /dev/zero | tr '\0' ' ' | curl -s -X POST localhost:8001/internal/ai/analyze-complexity \
  -H 'X-Internal-API-Key: change-me' -H 'X-Request-ID: req-demo-413' -H 'Content-Type: application/json' --data-binary @-
```
```json
{"error":{"code":"PAYLOAD_TOO_LARGE","message":"Request body is too large.","details":[{"field":"body","reason":"must be at most 524288 bytes"}],"request_id":"req-demo-413","retryable":false}}
```

Hết quota Gemini (`503`, ví dụ trong `openapi.yaml`; mock không sinh ra lỗi này):
```http
HTTP/1.1 503 Service Unavailable
Retry-After: 15

{"error":{"code":"UPSTREAM_RATE_LIMITED","message":"Model provider rate limit persisted after 3 retries.","details":[{"field":"retry_after_seconds","reason":"15"}],"request_id":"req-9a8b7c6d-2006","retryable":true}}
```

### 3.4. Cách Gateway xử lý lỗi (đã làm ở #52, `main` `8c4b07a`)

| Nhận từ AI service | Analyze (đồng bộ) | Generate (job nền) |
|---|---|---|
| `200` | Lưu `ai_cache` (mock và live tách theo `model_version`), trả học sinh | Lưu đề `VERIFYING`, gửi `verify_jobs` cho Judge |
| `503` (`UPSTREAM_RATE_LIMITED`, `UPSTREAM_UNAVAILABLE`) | Public `429 RATE_LIMITED` kèm `Retry-After` (mặc định 15 s nếu AI không gửi) | Job `FAILED` với mã của AI |
| `422 UNSATISFIABLE_REQUEST` | — | Job `FAILED`; giáo viên thấy câu cố định "could not generate a problem matching the requested constraints", không thấy `reason` của model |
| `502`, `504`, `401`, `413`, `422 VALIDATION_ERROR`, `500` | Public `500 INTERNAL_ERROR` | Job `FAILED` với mã của AI và câu cố định theo mã |

- Gateway không trả `error.details` hay thông điệp của AI ra API public (`publicJobErrorMessage`, `writeOrchestrationError`).
- Timeout HTTP của Gateway lớn hơn deadline của AI service: 60 s / 320 s so với 45 s / 300 s.
- Gateway gửi `X-Request-ID` sang AI; E2E 08–09/12 thấy ID khớp ở cả generate và analyze.
- Khác đề xuất ban đầu: lý do từ chối (`UNSATISFIABLE_REQUEST.details[].reason`) không hiện cho giáo viên; có thể thêm sau nếu cần.

## 4. Luồng tích hợp

```
Giáo viên ── POST /api/v1/problems/generate ──> Gateway ── 202 + jobId
Gateway ── POST /internal/ai/generate-problem (X-Internal-API-Key, X-Request-ID=jobId) ──> AI service
AI service ── 200 đề + generator + reference ──> Gateway ── verify_jobs (Redis) ──> Judge
Judge ── verify_results ──> Gateway ── job COMPLETED (đề PUBLISHED) / FAILED
Giáo viên ── GET /api/v1/jobs/{jobId} (polling) ──> Gateway

Học sinh ── POST /api/v1/submissions/{id}/analyze ──> Gateway: kiểm tra quyền, ai_cache
   cache miss ── POST /internal/ai/analyze-complexity ──> AI service ── 200 gợi ý ──> Gateway lưu cache ──> học sinh
```

Đã chạy thật trên trình duyệt với AI, DB và Judge thật (08–09/12): sinh đề khoảng 83 s đến `COMPLETED`, analyze lần đầu 11,8 s, lần sau từ cache 1,5 s. Bằng chứng: [`../t14/e2e-live-2026-12-09/`](../t14/e2e-live-2026-12-09/README.md).

## 5. Hướng phát triển

- Sau MVP: vòng tự sửa khi output sai (#16) và agent kiểm tra phản biện bằng test đột biến (#17); hiệu chỉnh độ khó từ phản hồi thật (#18, #19).
- Tìm lời giải dạng cây: sinh vài hướng giải độc lập, kiểm chứng bằng chạy thử với brute force trên test nhỏ, dùng để tự kiểm chứng đề và đi theo hướng ý tưởng của học sinh. Hướng này tham khảo các công trình đã công bố như PlanSearch (arXiv 2409.03733), ALGO (arXiv 2305.14591), LATS (arXiv 2310.04406) và CodeT (arXiv 2207.10397).
- Gợi ý theo mức (mức 1 → 3) cần đổi hợp đồng; xem kịch bản v1 → v2 trong `02-lifecycle-va-versioning.md`.
