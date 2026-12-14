# Kết quả các hướng nghiên cứu của Long (14/12/2026)

Protocol và ngưỡng: [`00-protocol.md`](00-protocol.md), chốt trước khi chạy (commit "docs(long): pre-register the protocol for the research directions", trước mọi commit kết quả). Không đổi ngưỡng sau khi thấy kết quả.
Chi phí gọi model thật: 0,76 USD (R2 0,23 + R3 0,53), trần 4 USD.
Các lần chạy ghi commit `39de5d0` (R2) và `a4aee22` (R3) của nhánh trước khi rebase; code AI Service giống hệt các commit cùng tên trên nhánh này.

## Tóm tắt

| Hướng | Issue | Kết quả | Thành feature? |
|---|---|---|---|
| R1 Coverage kho đề | #17 | **Đạt** | Có: `POST /internal/ai/coverage-report` |
| R2 Lời giải đối kháng | #17 | **Đạt** | Có: `POST /internal/ai/adversarial-solutions` |
| R3 Tự sửa đề | #16 | **Đạt** | Có: trường tuỳ chọn `revision` của `generate-problem` |

Hợp đồng nội bộ lên `0.5.0`, chỉ thêm. Gateway không phải sửa nếu chưa dùng.

R4 (#18), R5 (#19) và R6 (#21) trong protocol không thuộc PR này: không có code hay kết quả đi kèm.

## R1. Coverage

- Kho mẫu: thứ tự ô thiếu khớp với tính tay, cả khi có phân bố mục tiêu lẫn khi mặc định đều.
- Một đề nhiều phiên bản chỉ đếm một lần (bản mới nhất). Kết quả không đổi khi đảo thứ tự đầu vào.
- Không gọi model. Bằng chứng: `tests/test_learning_coverage.py`.

## R2. Lời giải đối kháng

10 đề tiếng Việt ngày 12/12, mỗi đề một lần gọi. Nguồn: `evaluation/results/2026-12-14-research-adversarial/`.

| Chỉ số | Kết quả | Ngưỡng |
|---|---|---|
| Lời giải đối kháng hợp lệ (compile, qua sample) | 19/20 (95%; Wilson 76–99%) | ≥ 70% |
| Lời giải chậm vượt time limit ở tier lớn nhất | 9/10 | ≥ 60% |
| Lời giải đúng độc lập qua hết test | 10/10 đề | ≥ 8/10 |
| Bộ test bắt được (kill rate) | 15/19 (79%); sai logic 6/9, chậm 9/10 | Chỉ báo cáo |

- Cả 3 lời giải sai còn sống đều dùng `int` 32-bit cho đáp số lớn (tràn số). Bộ test do model sinh thiếu ca cho đáp số cực đại. Đây là lỗi thật của đề, không phải lỗi của cách đo.
- Lời giải đúng độc lập khớp reference ở 10/10 đề: kiểm tra chéo reference, không phụ thuộc generator.

## R3. Tự sửa đề

30 lỗi tiêm (3 loại × 10 đề). Nguồn: `evaluation/results/2026-12-14-research-revise/`.

| Chỉ số | Kết quả | Ngưỡng |
|---|---|---|
| Qua đủ 7 kiểm tra sau 1 lần sửa | 30/30 (Wilson 88,6–100%) | ≥ 70% |
| Có kiểm tra khác bị hỏng sau khi sửa | 0/30 | ≤ 10% |
| Giữ tiêu đề và đề bài | 30/30; độ giống đề bài 1,0 | Chỉ báo cáo |

- Thời gian mỗi lần sửa: p50 25 s, chậm nhất 88 s.
- Giới hạn: lỗi tiêm rõ ràng và chỉ có một lỗi mỗi đề. Lần chạy 30/11 và 12/12 không có đề hỏng kiểm tra một cách tự nhiên, nên chưa đo được trên lỗi thật.

## Phần DoD chưa làm (thuộc thành viên khác)

- #16: trạng thái job theo vòng sửa, chống trùng, duyệt của giáo viên trước khi publish nằm ở Gateway (Khánh) và Frontend (Sơn). AI Service đã stateless, nhận `revision.attempt` tối đa 2.
- #17: chạy lời giải đối kháng trong sandbox của Judge và lưu `quality_score` (Nam, Khánh). Chưa làm phát hiện đề trùng và tập mutant held-out.

## Gợi ý tích hợp cho nhóm (tham khảo)

- Gateway (Khánh): khi Judge báo verify thất bại và `attempt < 2`, gọi lại `generate-problem` với `revision` rồi đẩy lại `verify_jobs`; gọi `coverage-report` với các đề đã publish để gợi ý giáo viên tag và độ khó tiếp theo.
- Judge (Nam): sau verify, chạy 3 chương trình từ `adversarial-solutions` trên test của đề. Lời giải sai còn sống → thêm test có đáp số cực đại. Lời giải đúng lệch reference → chuyển duyệt tay.
- Frontend (Sơn): hiện ô thiếu của `coverage-report` trong Studio và trạng thái "đang sửa đề (lần 1/2)".
