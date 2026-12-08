# E2E trình duyệt với AI thật (08–09/12/2026)

Kiểm thử end-to-end trên trình duyệt: Go Gateway `:8000` + PostgreSQL 16 + Redis 7 + Judge Workers + AI Service thật (`MOCK_AI=false`).

## Điều kiện chạy

| | |
|---|---|
| Code | `main` (`b483911`) + PR #52 (`7aed977`) + PR #53 (`1e6d9bc`), gộp tạm trên máy |
| Stack | `docker compose --profile full`, project `algobloom-e2e` (DB mới, không có cache mock) + Vite `:5173` |
| AI | Gemini API qua OpenRouter, `google/gemini-3.8-flash`, hint review bật, deadline 45 s / 300 s |
| Trình duyệt | Chromium headless (Playwright qua CDP), 1440×900 |
| Tài khoản | `teacher.e2e@example.test`, `student.e2e@example.test` (tạo mới qua UI) |
| Code nộp | Do nhóm viết (`code/`), không có code học sinh thật |
| Chi phí | 0.101 USD (2 generate + 1 analyze), trần 1 USD (`logs/spend.log`) |

## Kết quả

| Luồng | Kết quả | Ảnh |
|---|---|---|
| Đăng ký giáo viên / học sinh | 201, CORS `http://localhost:5173` | `01-*`, `05a-*` |
| Đăng nhập / đăng xuất (UI) | 200 / 204 | `05a-01` |
| Refresh rotation (API) | refresh 200; dùng lại refresh token cũ 401; sau logout 401 | — |
| CORS preflight (API) | 204, allow-origin đúng, expose `ETag`, `X-Request-ID`, `Retry-After` | — |
| Generate (two-pointers, 1200) | 202 → RUNNING → COMPLETED ~83 s (AI 79 s), verified, 4/4 tầng | `02-*` |
| Generate (greedy, 1200) → Mở đề | COMPLETED ~83 s (AI 78 s), mở "Mana Reservoir Activation", mục tiêu O(N log N) | `04-*` |
| Workspace mở đề theo UUID | 200 | `05b-*` |
| Nộp O(N²) (`code/naive-on2.cpp`) | TLE 60 điểm: tầng 1–3 AC, tầng 4 TLE (3014 ms), chấm ~12 s | `06-*` |
| Big-O analyze lần 1 (AI thật) | 200 sau 11.8 s (AI 10.8 s): O(N^2), gợi ý không nêu thuật toán | `07-01`, `07-02` |
| Big-O analyze lần 2 | 200 sau 1.5 s, nhãn **Cached**, AI không bị gọi lại | `07-03` |
| Nộp bài CE (`code/ce.cpp`) | CE 0 điểm; nút Phân tích bị khoá; API analyze trả 422 `VALIDATION_ERROR` | `08-*`, `08a-*` |
| Syntax Gate (Tree-sitter) | "Phát hiện 2 lỗi cú pháp" kèm dòng/cột, chặn nộp, không có `POST /submissions` | `09-*`, `09b-*` |
| Nộp O(N log N) (`code/sorted-onlogn.cpp`) | AC 100 điểm, tối đa 19 ms | `10-*` |
| `X-Request-ID` Gateway ↔ AI | Khớp cho cả 2 generate (ID của response 202) và analyze | `logs/network.jsonl`, `logs/docker-compose.log` |

- Không có HTTP 5xx; không có lỗi hay panic trong log container.
- Lần nộp O(N²) đầu tiên (cùng kết quả TLE 60) được nộp lại vì code dán bằng gõ phím bị Monaco tự thụt lề; ảnh `06-*` là lần nộp lại bằng clipboard. Log vẫn giữ cả hai lần.

## Ghi nhận

| Chủ | Ghi nhận |
|---|---|
| AI (Long) | Gợi ý trả tiếng Anh trong giao diện tiếng Việt: prompt chưa có tham số ngôn ngữ (sau MVP). |
| Frontend (Sơn) | Công thức `$N$`, `\le` hiện nguyên văn: đề do AI sinh dùng LaTeX, chưa render toán. |
| Frontend (Sơn) | Thiếu `favicon.ico` (404 duy nhất trong console). |

## File

- `screenshots/`: 31 ảnh theo thứ tự bước.
- `logs/network.jsonl`: mọi request trình duyệt → Gateway (method, path, status, `X-Request-ID`, CORS).
- `logs/timing.jsonl`, `logs/spend.log`, `logs/browser-console.jsonl`, `logs/docker-compose.log` (đã che key).
- `code/`: 3 bài nộp.
- `scripts/stack.sh`: dựng stack và canh trần chi phí (`OPENROUTER_API_KEY` lấy từ môi trường). `scripts/drive.mjs`: driver trình duyệt (log + ảnh từng bước).
