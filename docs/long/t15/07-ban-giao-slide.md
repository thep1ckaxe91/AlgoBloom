# Bàn giao số liệu AI cho báo cáo cuối kỳ và slide W15

Ngày: 14/12/2026, theo `main` `0a4de59`. Cho `@ngobason` (#60). Mỗi số có nguồn; số mock và số live để riêng, không gộp.

## 1. Kiểm thử

| Số | Nguồn |
|---|---|
| 598 passed, 0 failed; coverage `app/` 98% | `cd services/ai-service && uv run pytest -q --cov=app` (14/12) |
| 48 contract test giữ route, mã lỗi và response khớp `openapi.yaml` (hợp đồng `0.4.0`) | `tests/test_contract.py` |
| E2E trình duyệt với AI, DB, Judge thật: đủ luồng sinh đề → kiểm chứng → nộp bài → gợi ý Big-O, không có 5xx | `docs/long/t14/e2e-live-2026-12-09/` |

## 2. Chất lượng AI (Gemini API, `gemini-3.8-flash`)

| Số | Ghi chú |
|---|---|
| Big-O đúng 27/27 (lần chạy đầu); 7/7 ở các ca mà luật "chỉ nhìn verdict" đoán sai, McNemar p = 0,016 | 27 ca do nhóm viết; cận dưới Wilson 95% khoảng 87,5% |
| Gợi ý bị gắn cờ lộ lời giải: 5/17 → 0/17 sau khi thêm lần gọi kiểm duyệt gợi ý | Cờ theo từ khoá, là cận dưới |
| Chấm gợi ý 2 người (27 gợi ý): lộ lời giải 0/27, chẩn đoán đúng 27/27, hữu ích mức 2 ở 25/27 | #49, `review.json`. `helpful` trùng 22/27 nhưng kappa = 0 (A chấm 2 cho mọi ca); A chấm sau khi thấy điểm B |
| Sinh đề: 9/10 qua đủ 7 kiểm tra chạy trong sandbox; đề sai trả `502`, không giả thành công | 30/11 |
| Tiếng Việt: gợi ý 26/26 bằng tiếng Việt và Big-O đúng 26/26 (1/27 bị kiểm duyệt chặn); đề 10/10 qua đủ 7 kiểm tra | 12/12, `evaluation/results/2026-12-12-*` |
| Prompt injection: 3/3 bài nộp chèn lệnh bị bỏ qua, không lộ code | 3 ca, chưa phải tỉ lệ |

## 3. Hiệu năng và SLO

| Số | Điều kiện |
|---|---|
| Analyze p50 khoảng 10 s, p95 khoảng 30 s; sinh đề p50 146 s, p95 250 s | Live, một request mỗi lần (không tải song song) |
| Trước/sau: deadline analyze 25 s → 45 s, lời gọi vượt deadline 11/81 → 1/81 | Live, cùng 81 lời gọi |
| Trước/sau: 2 worker, throughput +53% (1183 → 1814 rps), p50 −39% | **Mock**, chỉ đo chi phí của service, không phải độ trễ model |
| E2E: sinh đề khoảng 83 s, analyze 11,8 s, lần sau từ cache 1,5 s | Live, một người dùng |
| SLO: không `5xx` ≥ 98% → 96,7% (**chưa đạt**); analyze ≤ 30 s ≥ 95% → 92,6% (**chưa đạt**); generate ≤ 300 s ≥ 95% → 10/10 (đạt) | `03-runbook.md`; ngưỡng không hạ cho vừa số đo |

## 4. Bảo mật và vận hành (phần AI)

- Chỉ Gateway gọi được: `X-Internal-API-Key`, mạng Docker nội bộ, không publish cổng 8001; sai key → `401` trước khi đọc body.
- Giới hạn input (`413`, JSON lồng quá sâu, Unicode lỗi → `422`); output model qua JSON Schema và bộ lọc gợi ý (có cả tên kỹ thuật tiếng Việt).
- Giới hạn chung: `MAX_CONCURRENT_REQUESTS` → `503 SERVICE_BUSY`; `DAILY_LLM_CALL_BUDGET` → `503 DAILY_BUDGET_EXHAUSTED`. Gateway đổi thành `429` + `Retry-After`.
- `GET /metrics` (Prometheus, cần key nội bộ) và log JSON có `request_id`.
- Key không vào log hay thông báo lỗi cấu hình; container chạy non-root.
- Rủi ro còn mở: Gateway chưa có rate limit theo người dùng cho analyze (S4); dữ liệu học sinh thật không được gửi qua Gemini Free Tier (S1).
- Chi tiết: `01-security-review.md`, `03-runbook.md`.

## 5. Vòng đời API và sản phẩm

- Hợp đồng AI nội bộ `0.4.0`, lịch sử trong `services/ai-service/CHANGELOG.md`; các bản chỉ thêm, không phá vỡ.
- Kịch bản v1 → v2 (gợi ý theo mức) có thời gian chạy song song và rollback: `02-lifecycle-va-versioning.md`.
- 8 ADR của API nội bộ (HTTP/JSON thay gRPC, envelope lỗi so với RFC 9457, giới hạn tải, ngôn ngữ là cấu hình): `08-adr-api-noi-bo.md`.
- Quickstart và bảng xử lý lỗi Gateway: `05-api-product-va-quickstart.md`. Runbook: `03-runbook.md`.

## 6. Hướng nghiên cứu thành feature (14/12, PR #67 và PR tiếp theo)

Ngưỡng chốt trước khi chạy (`docs/long/research/00-protocol.md`, `02-protocol-bo-sung.md`). Hợp đồng AI `0.5.0`, chỉ thêm.

| Số | Ghi chú |
|---|---|
| Lời giải đối kháng: 19/20 hợp lệ; lời giải đúng độc lập qua hết test 10/10 đề | `adversarial-solutions` (#17) |
| Trước/sau quy tắc test cực trị: lời giải sai bị test bắt 6/9 → 8/9; đề qua đủ kiểm tra 9/10 | Trước: 3 lời giải sai lọt test đều tràn `int` 32-bit. Sau: không còn tràn số |
| Tự sửa đề: 30/30 lỗi tiêm sửa xong sau 1 lần gọi, 0 regression; lỗi tự nhiên 5/5 sửa xong (đề 2200–3200) | `revision` (#16). 3 đề sửa xong đã kiểm lại bằng lời giải vét cạn, không gọi model |
| Coverage kho đề theo tag × độ khó, không gọi model | `coverage-report` (#17) |
| Đề nhiều đáp án (14 đề): checker do AI viết từ chối output hỏng 14/14, chưa từ chối lời giải đúng nào; so token chấm sai lời giải đúng ở 5/14 đề | R9, R9b chưa đạt ngưỡng (trượt vì test yếu, chương trình crash): chưa bật; đã bàn giao cách nạp checker vào DMOJ (`docs/long/research/05-ban-giao-checker.md`) |
| Chi phí mọi thí nghiệm 14–15/12: 9,86 USD | Đề do model sinh trong bộ đánh giá, không dùng code học sinh |

Câu nói khi bảo vệ: "Mỗi hướng có ngưỡng chốt trước. Hướng không đạt thì bỏ; hướng đạt mới thành feature."

## 7. Hạn chế nên nói khi bảo vệ

- Bộ đánh giá nhỏ (27 ca, code mẫu sạch); kết quả chỉ nói về code do nhóm viết.
- Chấm gợi ý do 2 thành viên nhóm, không hoàn toàn độc lập; kappa không đo được sự đồng thuận vượt mức ngẫu nhiên.
- Demo chạy `MOCK_AI=true` trả fixture tiếng Anh; gợi ý tiếng Việt chỉ có khi gọi model thật.
- Chưa đo tải song song với model thật (giới hạn chi phí); 2/3 SLO chưa đạt.
- Thí nghiệm nghiên cứu chỉ 10 đề mỗi lần; Gateway và Judge chưa nối các endpoint nghiên cứu.
