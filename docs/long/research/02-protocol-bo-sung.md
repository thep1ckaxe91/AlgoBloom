# Protocol bổ sung: R7 và R8

Ngày chốt: 14/12/2026, trước khi chạy. Quy tắc chung như [`00-protocol.md`](00-protocol.md). Trần chi phí: R7 1,5 USD, R8 2 USD (Long duyệt 14/12).

## R7. Test cực trị trong generator (sửa điểm yếu R2 tìm ra)

- Bối cảnh: ở R2, cả 3 lời giải sai lọt test đều tràn `int` 32-bit. Test ngẫu nhiên không tạo đáp số cực đại.
- Thay đổi: thêm một quy tắc vào prompt sinh đề. Khi `seed` chẵn, `generator_code` in test xấu nhất cho `N` đó (giá trị lớn nhất, cấu trúc làm đáp số lớn nhất). Seed lẻ vẫn ngẫu nhiên. Judge dùng seed `tier*1000 + k`, nên mỗi tier có seed chẵn.
- Mẫu: 10 yêu cầu của `evaluation/generate/requests.json` (không tính probe), `PROBLEM_LANGUAGE=vi`, sinh lại với prompt mới. Đề qua đủ 7 kiểm tra thì chạy R2 trên đề đó (seed 1, 2 như cũ).
- Mức so sánh: R2 ngày 14/12 (prompt cũ): lời giải sai bị bắt 6/9.
- Đạt khi cả ba:
  - đề qua đủ 7 kiểm tra ≥ 9/10;
  - lời giải sai hợp lệ bị bắt ≥ 85%;
  - lời giải đúng độc lập qua hết test ≥ 80% số đề đã chạy R2.
- Đạt thì giữ quy tắc trong prompt; không đạt thì bỏ quy tắc.
- Giới hạn: đề sinh lại khác đề cũ, lời giải sai cũng khác; với 10 đề, chênh lệch nhỏ không có ý nghĩa thống kê.

## R8. Tự sửa đề trên lỗi tự nhiên (bổ sung R3)

- Bối cảnh: R3 chỉ đo trên lỗi tiêm.
- Mẫu: 10 yêu cầu khó (độ khó 2200–2600, tag nâng cao) trong `evaluation/generate/requests-hard.json`, `PROBLEM_LANGUAGE=vi`, prompt đang dùng sau quyết định R7.
- Mỗi đề: chạy 7 kiểm tra. Hỏng kiểm tra nào thì gọi `revise` (lần 1), kiểm tra lại; vẫn hỏng thì lần 2. Đề trả lỗi schema (`INVALID_MODEL_OUTPUT`) hoặc từ chối thì không sửa được, đếm riêng.
- Đạt khi: có ≥ 3 đề hỏng kiểm tra tự nhiên **và** ≥ 50% số đó qua đủ 7 kiểm tra sau tối đa 2 lần sửa.
- Dưới 3 đề hỏng: **không kết luận** (ghi số đếm), feature `revision` giữ nguyên theo R3.
