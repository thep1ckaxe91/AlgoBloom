# Runbook — AI Pedagogical Service

Ngày: 30/11/2026, cập nhật 12/12/2026 (log JSON, `/metrics`, SLO). Dùng khi demo hoặc vận hành `services/ai-service`. Mỗi lỗi có dấu hiệu, cách kiểm tra và cách xử lý.

## Kiểm tra nhanh

```bash
curl -s http://ai-service:8001/health          # {"status":"ok","service":"algobloom-ai-service","mock_ai":...}
docker inspect -f '{{.State.Health.Status}}' <container>   # algobloom-ai-service trong compose của PR #33
docker logs --since 10m <container> | grep -E ' -> (4|5)[0-9][0-9] |provider'
# Từ một container trong mạng ai_net (key lấy từ biến môi trường, không gõ trực tiếp):
curl -s -H "X-Internal-API-Key: $INTERNAL_API_KEY" http://ai-service:8001/metrics
```

Từ `0.3.0`, mỗi dòng log là một object JSON (`LOG_FORMAT=json`, mặc định). Trường `msg` giữ nguyên dòng text cũ, nên lệnh `grep` ở trên vẫn dùng được. Access log có thêm các trường `request_id`, `method`, `path`, `status`, `duration_ms`. Đặt `LOG_FORMAT=text` để quay lại dạng text.

Lọc các request lỗi của analyze:

```bash
docker logs --since 1h <container> 2>&1 | jq -c 'select(.path=="/internal/ai/analyze-complexity" and .status>=500) | {ts, status, duration_ms, request_id}'
```

Gateway gửi `X-Request-ID` thì có thể đối chiếu log hai bên theo id đó.

## Sự cố thường gặp

| Dấu hiệu | Nguyên nhân thường gặp | Kiểm tra | Xử lý |
|---|---|---|---|
| Container thoát với exit code 3, log có `ai-service: invalid configuration` | Thiếu `INTERNAL_API_KEY` (`Field required`); `MOCK_AI=false` mà không có `GEMINI_API_KEY` (`Value error`); `GEMINI_BASE_URL` không phải https; `GEMINI_MODEL` có ký tự lạ (`String should match pattern`) | Các dòng ngay dưới `invalid configuration` (không chứa giá trị secret) | Sửa biến môi trường, khởi động lại |
| Mọi request trả `401 UNAUTHORIZED` | Key của Gateway và AI service khác nhau | So `INTERNAL_API_KEY` ở hai service (không in ra log) | Đặt cùng một giá trị, khởi động lại cả hai |
| Nhiều `503 UPSTREAM_RATE_LIMITED` | Hết quota Gemini Free Tier | Log `provider unavailable after N retries status=429` (N < 3 nếu `Retry-After` vượt deadline) | Chờ theo `Retry-After`; giảm tải; chuyển `LLM_PROVIDER=openrouter` (trả phí, cùng model) hoặc khi demo chuyển `MOCK_AI=true` (dữ liệu mock trùng example trong spec) |
| `503 UPSTREAM_UNAVAILABLE` | Gemini lỗi 5xx hoặc mất mạng | Log `status=500/502/503/504/None` | Thử lại sau; nếu kéo dài, chuyển `LLM_PROVIDER=openrouter` hoặc `MOCK_AI=true` |
| `504 UPSTREAM_TIMEOUT` | Model trả lời chậm hơn deadline | Thời gian trong access log gần 45 s (analyze) hoặc 300 s (generate) | Đặt `GEMINI_THINKING_LEVEL=LOW` để giảm độ trễ; kiểm tra timeout HTTP của Gateway lớn hơn deadline |
| `500 INTERNAL_ERROR`, log `provider rejected request status=400/401/403/404` | Gemini key sai hoặc bị thu hồi, sai model ID | Thông điệp provider trong log (đã cắt 200 ký tự) | Kiểm tra key và `GEMINI_MODEL`, đổi key nếu cần |
| `502 INVALID_MODEL_OUTPUT` tăng đột biến | Model đổi hành vi (đổi phiên bản, bị chặn, hết token, gợi ý lộ lời giải) | `details[].field`/`reason` trong response; `model_version` | Ghim `GEMINI_MODEL`; nếu `MAX_TOKENS` thì tăng `GEMINI_MAX_OUTPUT_TOKENS`; nếu do `guards` thì xem lại prompt |
| `413 PAYLOAD_TOO_LARGE` | Gateway gửi body > 512 KiB | Kích thước bài nộp | Gateway nên chặn input học sinh trước; chỉ tăng `MAX_BODY_BYTES` khi có lý do |

## Đổi ngôn ngữ gợi ý và đề

`HINT_LANGUAGE` đổi ngôn ngữ của nhận xét, gợi ý và câu hỏi dẫn dắt. `PROBLEM_LANGUAGE` đổi ngôn ngữ của đề sinh ra. Giá trị: `vi` (mặc định trong compose) hoặc `en` (mặc định của service khi chạy riêng).

Kết quả đánh giá với `vi` (12/12, `evaluation/results/2026-12-12-*`):

- Gợi ý: 26/27 ca có trả lời, 26/26 bằng tiếng Việt, Big-O đúng 26/26, cờ lộ lời giải 0/16. 1 ca bị kiểm duyệt chặn.
- Đề: 10/10 qua đủ 7 bước kiểm tra trong sandbox, cả 5 phần chữ bằng tiếng Việt. Yêu cầu không hợp lệ vẫn bị từ chối.

1. Đặt biến trong `.env` của repo, ví dụ `HINT_LANGUAGE=en`.
2. Khởi động lại AI Service: `docker compose --profile full up -d ai-service`.
3. Xoá cache AI của Gateway. Gateway tìm cache theo đề và mã băm của code, không theo ngôn ngữ, nên bài nộp cũ vẫn nhận gợi ý bằng ngôn ngữ cũ.

    **CHÚ Ý:** Lệnh sau xoá toàn bộ kết quả phân tích đã lưu. Mỗi bài nộp sẽ gọi Gemini API lại một lần khi học sinh xin gợi ý.

    ```bash
    docker exec algobloom-postgres psql -U algobloom -d algobloom -c "DELETE FROM ai_cache;"
    ```

4. Kiểm tra: xin gợi ý cho một bài nộp. Log AI Service có dòng `ai-service ready ... hint_language=en`.

## Giới hạn tải và ngân sách gọi model

- `MAX_CONCURRENT_REQUESTS` (mặc định 8): số request AI xử lý cùng lúc. Request thứ 9 nhận ngay `503 SERVICE_BUSY`, Gateway trả `429` cho trình duyệt.
- `DAILY_LLM_CALL_BUDGET` (mặc định 0, tắt): số lần gọi Gemini API trong một ngày UTC. Retry, kiểm duyệt gợi ý và viết lại gợi ý đều tính. Một lần analyze có kiểm duyệt dùng 2 lần gọi, hoặc 4 nếu gợi ý phải viết lại (chưa tính retry).
- Trước buổi demo: đặt `DAILY_LLM_CALL_BUDGET`, ví dụ 500, để chặn hoá đơn bất ngờ.
- Theo dõi trên `/metrics`: `ai_llm_calls_today`, `ai_llm_daily_budget`, `ai_requests_rejected_total`.
- Bộ đếm nằm trong process: khởi động lại container thì bộ đếm ngày về 0.

| Dấu hiệu | Nguyên nhân | Xử lý |
|---|---|---|
| Nhiều `503 SERVICE_BUSY` | Quá nhiều học sinh xin gợi ý cùng lúc | Chờ; nếu Gemini còn quota thì tăng `MAX_CONCURRENT_REQUESTS` |
| `503 DAILY_BUDGET_EXHAUSTED` | Hết ngân sách gọi model trong ngày | Chờ tới 0 giờ UTC (7 giờ sáng giờ Việt Nam), tăng ngân sách, hoặc bật `MOCK_AI=true` khi demo |

## Đổi key

1. Tạo key mới (Gemini: trong AI Studio; key nội bộ: chuỗi ngẫu nhiên ≥ 32 ký tự).
2. Key nội bộ: cập nhật đồng thời cho Gateway và AI service, khởi động lại cả hai. Không có giai đoạn chấp nhận hai key, nên làm lúc ít tải.
3. Gemini key: cập nhật `GEMINI_API_KEY`, khởi động lại AI service, gọi thử mỗi endpoint một lần, rồi thu hồi key cũ.
4. Không dán key vào issue, PR, log hay chat.

## Phương án dự phòng khi demo

- Mất mạng hoặc hết quota: `MOCK_AI=true` cho kết quả tất định, trùng example trong `openapi.yaml`; ghi rõ là mock khi trình bày.
- AI service hỏng hẳn: Gateway có thể trỏ sang Prism mock (`npx @stoplight/prism-cli@5 mock services/ai-service/openapi.yaml -p 4011`).

## Theo dõi sau triển khai

- Tỉ lệ `5xx` theo status (`502`/`503`/`504`): `ai_http_requests_total` trên `/metrics`. Theo `model_version`: xem log.
- Thời gian phản hồi p95 của mỗi endpoint: histogram `ai_http_request_duration_seconds` trên `/metrics`, hoặc trường `duration_ms` trong log JSON.
- Số lần `provider rejected` (thường là lỗi cấu hình).
- Bộ nhớ container: khoảng 45 MiB cho 1 worker, 115 MiB cho 2 worker (đo ngày 30/11/2026 với mock).

## SLO và error budget

Áp dụng khi chạy với Gemini API thật. Cửa sổ đo: 30 ngày trượt. Nguồn: `/metrics` của AI Service. Cột "Đo được" lấy từ các lần chạy live ngày 30/11/2026, mỗi lúc một request (`services/ai-service/evaluation/results/`, thư mục `…-flash-2` và `…-flash-3`).

| SLI | SLO | Đo được 30/11 | Trạng thái |
|---|---|---|---|
| Tỉ lệ request analyze và generate **không** trả `5xx` | ≥ 98% | analyze 79/81 (97,5%); generate 9/10. Gộp: 88/91 (96,7%) | **Chưa đạt** |
| Tỉ lệ request analyze trả lời trong 30 s | ≥ 95% | 75/81 (92,6%); p95 30,2 s | **Chưa đạt** |
| Tỉ lệ request generate trả lời trong 300 s | ≥ 95% | 10/10; p95 250 s | Đạt |

Nguyên nhân các lỗi đo được:
- Analyze: 2 lỗi `502`. Bước kiểm duyệt gợi ý chặn câu trả lời (`review_blocked`). Đây là chặn có chủ đích: thà báo lỗi còn hơn đưa gợi ý lộ lời giải.
- Analyze: lần đo dùng deadline 60 s. Với deadline 45 s hiện tại, thêm 1 request (46,3 s) sẽ thành `504`, tức 78/81.
- Generate: 1 lỗi `502 INVALID_MODEL_OUTPUT` (output sai schema).

Lý do chọn ngưỡng:
- 98%, không phải 99%: mọi request phụ thuộc Gemini API bên ngoài, và Gemini có lúc giới hạn tốc độ hoặc chậm hơn deadline.
- 30 s cho analyze: học sinh chờ đồng bộ, và Gateway hết giờ ở 60 s. Mục tiêu p95 < 10 s trong `05-api-product-va-quickstart.md` là mục tiêu cải tiến, chưa phải cam kết.
- 300 s cho generate: bằng deadline. Generate chạy nền, giáo viên theo dõi job.
- Ngưỡng không được hạ xuống cho vừa số đo. Hai SLO chưa đạt là việc cần làm tiếp.

`4xx` không tính là lỗi của service: đó là request sai của caller (`401`, `413`, `422`).

**Error budget.** 2% số request trong 30 ngày. Ví dụ: 1000 request thì được phép 20 request lỗi `5xx`.

Chính sách:
1. Dùng hết 50% budget trong 7 ngày: xem bảng sự cố ở trên và tìm nguyên nhân theo status (`503` thường là quota, `504` là model chậm).
2. Dùng hết budget: dừng đổi model và prompt. Chỉ merge thay đổi sửa độ tin cậy cho đến khi tỉ lệ quay lại dưới ngưỡng.
3. Khi demo mà budget đang cạn: bật `MOCK_AI=true` và nói rõ là mock.

Truy vấn PromQL (khi nhóm có Prometheus; cấu hình scrape phải gửi header `X-Internal-API-Key`):

```promql
# Tỉ lệ không lỗi 5xx, 30 ngày
1 - sum(increase(ai_http_requests_total{path=~"/internal/ai/.*",status=~"5.."}[30d]))
  / sum(increase(ai_http_requests_total{path=~"/internal/ai/.*"}[30d]))

# Tỉ lệ analyze trả lời trong 30 s
sum(increase(ai_http_request_duration_seconds_bucket{path="/internal/ai/analyze-complexity",le="30.0"}[30d]))
  / sum(increase(ai_http_request_duration_seconds_count{path="/internal/ai/analyze-complexity"}[30d]))
```

Hạn chế: số liệu tính theo từng process và mất khi container khởi động lại. `increase()` xử lý được việc bộ đếm về 0, nhưng nếu không có Prometheus lưu lại thì chỉ xem được số liệu từ lần khởi động gần nhất.
