# Sơ đồ luồng AI Service

![Luồng giáo viên, phần dùng chung và luồng học sinh](ai-service-io.png)

- `ai-service-io.png`: hình xuất; `ai-service-io.drawio`: bản sửa được bằng draw.io.
- Trên: luồng giáo viên (7 layer). Giữa: phần dùng chung (AI Service, PostgreSQL, Redis, Judge Worker, Gemini API). Dưới: luồng học sinh (6 layer).
- Mỗi endpoint của AI Service một màu đường; xám là chấm bài, đỏ là vòng sửa.
- Nét đứt nâu kết thúc bằng chấm: thành phần đọc/ghi phần dùng chung; chữ nâu nghiêng ghi đọc/ghi gì.
- Chỉ Gateway vào PostgreSQL; Judge Worker chỉ dùng Redis và `/data/problems`; AI Service không giữ trạng thái.

## Mã đường

| Mã | Từ → đến | Nhận / gửi |
|---|---|---|
| T1 | Giáo viên → Hỏi kho đề | xin báo cáo chỗ thiếu đề |
| T2 | Hỏi kho đề → Coverage | POST /coverage-report: problems[] (id, tags, độ khó) |
| T3 | Coverage → Giáo viên xem | gaps[]: tag, dải độ khó, có / cần / thiếu |
| T4 | Giáo viên → Tạo job sinh đề | POST /problems/generate: tags, độ khó → job_id |
| T5 | Tạo job → Generator | POST /generate-problem: tags, độ khó, giới hạn |
| T6 | Gateway → Oracle | Gateway gửi POST /test-oracle: đề + input mẫu, giấu lời giải |
| T7 | Gateway → Adversary | Gateway gửi POST /adversarial-solutions: đề, time limit |
| T8 | Generator → Verify | Gateway lưu đề (VERIFYING) rồi XADD verify_jobs: code, 4 tầng, oracle |
| T9 | Oracle → Verify | trọng tài: validator + brute (giải trâu để đối chiếu) |
| T10 | Adversary → Thử bộ test | 3 code sai, chậm, đúng chạy trên bộ test |
| T11 | Verify → Sửa đề | test lỗi hoặc trọng tài nghi ngờ → gửi lỗi để sửa |
| T12 | Sửa đề → Verify | code mới, giữ oracle → verify_jobs attempt+1 |
| T13 | Verify → Quyết định | verify_results → xanh: xuất bản · vàng: chờ duyệt · đỏ: loại |
| T14 | Chờ duyệt → Xuất bản | APPROVE |
| T15 | Chờ duyệt → Loại | REJECT |
| T16 | Thử bộ test → Verify | lời giải sai/chậm còn qua test → cờ cho Verify |
| S1 | Học sinh → Nhận bài nộp | POST /submissions: mã, ngôn ngữ, đề → job_id |
| S2 | Nhận bài → Hàng đợi chấm | XADD judge_jobs: mã, 4 tầng, giới hạn |
| S3 | Hàng đợi → Chấm 4 tầng | chạy từng tầng test trong sandbox |
| S4 | Chấm → Kết quả | judge_results: verdict, điểm, timings → web poll 2 s |
| S5 | Học sinh → Nhận yêu cầu phân tích | POST /submissions/{id}/analyze |
| S6 | Nhận yêu cầu → Lọc 4 lớp | qua 4 lớp → mã, verdict, timings |
| S7 | Lọc → Analyzer | POST /analyze-complexity: mã, verdict, timings |
| S8 | Analyzer → Guard + Reviewer | bản phân tích → regex + reviewer |
| S9 | Reviewer → Gợi ý | Big-O, điểm nghẽn, gợi ý, ≤4 câu hỏi |
| S10 | Lọc → Gợi ý (cache) | trùng (đề, SHA-256 mã chuẩn hoá): trả ai_cache, không gọi AI |
| S11 | Reviewer → Analyzer (viết lại) | reviewer báo lộ → viết lại 1 lần |

Bên trong AI Service: 1 kiểm X-Internal-API-Key (401); 2 tối đa 8 request cùng lúc (503); 3 kiểm kích thước, JSON Schema (413/422); 4 chọn agent theo route; 5 prompt, dữ liệu bọc rào nonce; 6 thử lại có jitter trong deadline; 7 ngân sách gọi theo ngày; 8 Gemini → kiểm schema + luật (502).
