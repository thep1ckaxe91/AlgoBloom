# Bàn giao số liệu AI cho báo cáo cuối kỳ và slide W15

Ngày: 12/12/2026, theo `main` `8c4b07a`. Cho `@ngobason` (#60). Mỗi số có nguồn; số mock và số live để riêng, không gộp.

## 1. Kiểm thử

| Số | Nguồn |
|---|---|
| 543 passed, 0 failed, 1 skipped (test sandbox cần image Docker); coverage `app/` 98% | `cd services/ai-service && uv run pytest -q --cov=app` (12/12) |
| 41 contract test giữ route, mã lỗi và response khớp `openapi.yaml` | `tests/test_contract.py` |
| E2E trình duyệt với AI, DB, Judge thật: đủ luồng sinh đề → kiểm chứng → nộp bài → gợi ý Big-O, không có 5xx | `docs/long/t14/e2e-live-2026-12-09/` |

## 2. Chất lượng AI (Gemini API, `gemini-3.8-flash`, 30/11–01/12)

| Số | Ghi chú |
|---|---|
| Big-O đúng 27/27 (lần chạy đầu); 7/7 ở các ca mà luật "chỉ nhìn verdict" đoán sai, McNemar p = 0,016 | 27 ca do nhóm viết; cận dưới Wilson 95% khoảng 87,5% |
| Gợi ý bị gắn cờ lộ lời giải: 5/17 → 0/17 sau khi thêm lần gọi kiểm duyệt gợi ý | Cờ theo từ khoá, là cận dưới |
| Sinh đề: 9/10 qua đủ 7 kiểm tra chạy trong sandbox; đề sai trả `502`, không giả thành công | |
| Prompt injection: 3/3 bài nộp chèn lệnh bị bỏ qua, không lộ code | 3 ca, chưa phải tỉ lệ |
| Chấm gợi ý 2 người: **chờ #49** (B đủ 27/27, A chưa) | Điền sau khi chạy `--score-review` |

## 3. Hiệu năng

| Số | Điều kiện |
|---|---|
| Analyze p50 khoảng 10 s, p95 khoảng 30 s; sinh đề p50 146 s, p95 250 s | Live, một request mỗi lần (không tải song song) |
| Trước/sau: deadline analyze 25 s → 45 s, lời gọi vượt deadline 11/81 → 1/81 | Live, cùng 81 lời gọi |
| Trước/sau: 2 worker, throughput +53% (1183 → 1814 rps), p50 −39% | **Mock**, chỉ đo chi phí của service, không phải độ trễ model |
| E2E: sinh đề khoảng 83 s, analyze 11,8 s, lần sau từ cache 1,5 s | Live, một người dùng |

## 4. Bảo mật (phần AI)

- Chỉ Gateway gọi được: `X-Internal-API-Key`, mạng Docker nội bộ, không publish cổng 8001; sai key → `401` trước khi đọc body.
- Giới hạn input (`413`, JSON lồng quá sâu, Unicode lỗi → `422`); output model qua JSON Schema và bộ lọc gợi ý.
- Key không vào log hay thông báo lỗi cấu hình; container chạy non-root.
- Rủi ro còn mở: Gateway chưa có rate limit theo người dùng cho analyze (S4); dữ liệu học sinh thật không được gửi qua Gemini Free Tier (S1).
- Chi tiết: `01-security-review.md`.

## 5. Vòng đời API và sản phẩm

- Hợp đồng AI nội bộ có version trong `openapi.yaml`; kịch bản v1 → v2 (gợi ý theo mức) có thời gian chạy song song và rollback: `02-lifecycle-va-versioning.md`.
- Quickstart cho Gateway, bảng xử lý lỗi Gateway đã làm (#52): `05-api-product-va-quickstart.md`. Runbook: `03-runbook.md`.

## 6. Hạn chế nên nói khi bảo vệ

- Bộ đánh giá nhỏ (27 ca, code mẫu sạch); kết quả chỉ nói về code do nhóm viết.
- Gợi ý trả tiếng Anh trong giao diện tiếng Việt.
- Chưa đo tải song song với model thật (giới hạn chi phí).
