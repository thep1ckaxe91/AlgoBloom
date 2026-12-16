# ADR cho API nội bộ của AI Service

Ngày: 12/12/2026. Phạm vi: `services/ai-service` và hợp đồng `services/ai-service/openapi.yaml` (`0.4.0`). Các ADR chung của nhóm nằm trong `docs/adr-summary.md`. Tài liệu này chỉ ghi các quyết định của AI Service.

Mỗi ADR có: bối cảnh, quyết định, lý do, đánh đổi.

## ADR-L1: HTTP/JSON và JSON Schema, không dùng gRPC, GraphQL hoặc SOAP

**Bối cảnh.** AI Service có một consumer duy nhất là Gateway. Có hai thao tác cố định: sinh đề và phân tích Big-O. Một lời gọi model mất khoảng 10 s (analyze, trung vị) đến 250 s (sinh đề, p95), theo `04-performance.md`.

**Quyết định.** Dùng HTTP/1.1, body JSON, hợp đồng OpenAPI 3.1. Body request và response được định nghĩa bằng JSON Schema trong `schemas/`.

**Lý do.**
- Cùng một JSON Schema được dùng ở ba chỗ: kiểm tra request, gửi cho model làm structured output (`app/agents/base.py`, `output_schema`) và kiểm tra output của model. gRPC cần thêm file `.proto` và một bước chuyển đổi sang JSON Schema cho model.
- Thời gian gọi model lớn hơn thời gian serialize JSON hàng nghìn lần. Lợi ích hiệu năng của gRPC không đáng kể ở đây.
- GraphQL hợp với client cần chọn trường linh hoạt. Ở đây chỉ có hai thao tác với input và output cố định.
- SOAP cần WSDL và XML. Model không trả XML theo schema tốt bằng JSON.
- Gateway (Go) và AI Service (FastAPI) đều hỗ trợ HTTP/JSON sẵn. Có thể kiểm tra bằng `curl`, Postman và Prism mock.

**Đánh đổi.** Không có code sinh tự động cho kiểu dữ liệu. Contract test (`tests/test_contract.py`) bù lại: route, mã lỗi, schema của mọi status và mọi example phải khớp với `openapi.yaml`.

## ADR-L2: Đường dẫn dạng thao tác (`/internal/ai/generate-problem`)

**Bối cảnh.** Bài giảng khuyên dùng danh từ trong URL. Hai đường dẫn của AI Service chứa động từ.

**Quyết định.** Giữ `POST /internal/ai/generate-problem` và `POST /internal/ai/analyze-complexity`.

**Lý do.**
- AI Service không lưu trạng thái. Không có resource để `GET`, sửa hoặc xoá. Job, đề và `ai_cache` thuộc Gateway.
- Mỗi thao tác là một phép tính: input vào, kết quả ra. Đây là "custom method" theo cách gọi trong *API Design Patterns* (Geewax). Tên động từ mô tả đúng phép tính.
- Tiền tố `/internal/` cho biết API không dành cho trình duyệt. Cổng 8001 chỉ có trong mạng `ai_net`.

**Đánh đổi.** Không theo quy ước `:verb` của Google, vì đây là API nội bộ có một consumer. Nếu cần lưu kết quả phân tích thành resource, resource đó thuộc API public của Gateway (ví dụ `/submissions/{id}/analysis`).

## ADR-L3: Version nằm trong `info.version`, không nằm trên đường dẫn

**Quyết định.** Đường dẫn hiện tại không có `v1`. Version nằm trong `info.version` của `openapi.yaml` và trong `CHANGELOG.md`. Hằng `CONTRACT_VERSION` trong code phải bằng `info.version` (contract test kiểm tra).

**Lý do.**
- Có một consumer, triển khai cùng lúc trong một file compose. Thay đổi không phá vỡ (tăng minor) không cần Gateway sửa.
- Thay đổi phá vỡ dùng đường dẫn mới `/internal/ai/v2/...` chạy song song với đường dẫn cũ. Kế hoạch nằm ở `02-lifecycle-va-versioning.md`, mục 3. Đường dẫn không có số được coi là v1.

**Đánh đổi.** Header hoặc log không ghi version. Khi có v2, `/metrics` đếm request theo đường dẫn, nên tách được lượng gọi v1 và v2 để quyết định ngày gỡ v1.

## ADR-L4: Envelope lỗi riêng, ánh xạ được sang RFC 9457

**Bối cảnh.** RFC 9457 (Problem Details, thay RFC 7807) định nghĩa `application/problem+json` với `type`, `title`, `status`, `detail`, `instance`.

**Quyết định.** Giữ envelope `{"error": {code, message, details, request_id, retryable}}`. Envelope này giống `ErrorResponse` của API public, thêm `retryable`. Mọi lỗi dùng envelope này, kể cả `404 NOT_FOUND` và `405 METHOD_NOT_ALLOWED` (từ `0.3.0`).

**Lý do.** Gateway dùng chung một parser cho lỗi public và lỗi AI. Đổi sang RFC 9457 phải đổi cả hai hợp đồng. Việc này thuộc API public (Khánh), nên để cho v2 của nhóm.

**Ánh xạ:**

| RFC 9457 | Envelope AlgoBloom |
|---|---|
| `type` | `code` (ví dụ `UPSTREAM_TIMEOUT`); có thể thành URI `https://…/errors/upstream-timeout` |
| `title` | Tên ngắn của `code` |
| `status` | HTTP status của response |
| `detail` | `message` |
| `instance` | `request_id` (trùng header `X-Request-ID`) |
| Trường mở rộng | `details[]` (`field`, `reason`) và `retryable` |

## ADR-L5: Chỉ có liveness `/health`, không có `/ready` riêng

**Quyết định.** `GET /health` là liveness, không cần key. Không thêm `/ready`.

**Lý do.**
- AI Service không có cơ sở dữ liệu, hàng đợi hoặc cache riêng.
- `app.preflight` kiểm tra cấu hình và JSON Schema **trước khi** uvicorn mở cổng. App cũng được dựng xong trước khi nhận request. Vì vậy, khi `/health` trả lời thì service đã sẵn sàng.
- Phụ thuộc duy nhất là Gemini API. Kiểm tra Gemini trong probe sẽ tốn tiền, tốn quota và có thể bị giới hạn tốc độ. Nếu compose khởi động lại container vì Gemini lỗi thì cũng không sửa được lỗi.
- Tình trạng của Gemini xem trên `/metrics`: tỉ lệ `503` và `504` theo đường dẫn.

**Đánh đổi.** Khi Gemini hỏng, `/health` vẫn trả `200`. Runbook (`03-runbook.md`) dùng `/metrics` và log để phát hiện.

## ADR-L6: `/metrics` viết tay, không dùng thư viện Prometheus

**Quyết định.** `app/metrics.py` xuất 3 metric RED theo định dạng text của Prometheus: `ai_http_requests_total`, `ai_http_request_duration_seconds` (histogram), `ai_http_requests_in_flight`. Endpoint cần `X-Internal-API-Key`.

**Lý do.** Chỉ cần 3 metric. Không thêm dependency, không đổi `uv.lock`. Nhãn `path` chỉ có 2 đường dẫn AI và `other`, nên số chuỗi thời gian có giới hạn.

**Đánh đổi.** Số liệu tính theo từng process. Mặc định `WEB_CONCURRENCY=1` nên không sao. Khi chạy nhiều worker, cần chuyển sang `prometheus_client` ở chế độ multiprocess.

## ADR-L7: Giới hạn tải và ngân sách nằm trong AI Service

**Bối cảnh.** Gateway chưa giới hạn số lần phân tích của mỗi học sinh. Mỗi bản code khác nhau tạo một lần gọi Gemini API có tính phí.

**Quyết định.** AI Service tự giới hạn bằng hai biến: `MAX_CONCURRENT_REQUESTS` (mặc định 8) và `DAILY_LLM_CALL_BUDGET` (mặc định tắt). Vượt giới hạn thì trả `503` kèm `Retry-After` và không gọi model.

**Lý do.**
- AI Service là nơi duy nhất biết số lần gọi model thật, kể cả retry và kiểm duyệt gợi ý.
- Gateway đã đổi mọi `503` từ AI thành `429` kèm `Retry-After`. Không phải sửa Gateway.
- Từ chối ngay tốt hơn xếp hàng: request xếp hàng vẫn tiêu deadline 45 s của học sinh.

**Đánh đổi.** Đây là giới hạn chung cho cả hệ thống, không theo từng học sinh. Một học sinh gửi nhiều lần vẫn có thể dùng hết ngân sách của cả lớp. Giới hạn theo người dùng vẫn cần làm ở Gateway. Bộ đếm theo process và về 0 khi khởi động lại.

## ADR-L8: Ngôn ngữ là cấu hình, không phải trường của request

**Quyết định.** `HINT_LANGUAGE` và `PROBLEM_LANGUAGE` là biến môi trường. Request không có trường ngôn ngữ.

**Lý do.** Cả lớp dùng một ngôn ngữ. Không phải đổi hợp đồng, Gateway và frontend không phải sửa. Service mặc định `en`, giữ nguyên prompt phân tích đã đánh giá ngày 30/11 (prompt sinh đề thêm quy tắc test cực trị ngày 14/12, R7). Compose đặt `vi` sau lần đánh giá ngày 12/12: gợi ý 26/26 bằng tiếng Việt và Big-O đúng 26/26; đề 10/10 qua đủ 7 bước kiểm tra.

**Đánh đổi.** Không chọn ngôn ngữ theo từng người dùng. Muốn vậy thì thêm trường tuỳ chọn `language` vào request (thay đổi không phá vỡ). Cache của Gateway không tách theo ngôn ngữ, nên đổi ngôn ngữ phải xoá `ai_cache` (`03-runbook.md`).
