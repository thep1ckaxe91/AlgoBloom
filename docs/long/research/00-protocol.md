# Protocol đánh giá các hướng nghiên cứu của Long (#15–#19, #21)

Ngày chốt: 14/12/2026, trước khi chạy bất kỳ thí nghiệm nào dưới đây. Ngưỡng không đổi sau khi thấy kết quả. Kết quả âm vẫn ghi lại.

Quy tắc chung:
- Chỉ dùng đề và code do nhóm viết hoặc do model sinh trong bộ đánh giá. Không dùng code học sinh thật.
- Gọi model thật: OpenRouter `google/gemini-3.8-flash`, có trần chi phí (Long duyệt 14/12), script tự dừng khi vượt trần.
- Chương trình do model viết chỉ chạy trong sandbox Docker của `evaluation/`.
- Hướng **đạt** thì thành feature trong AI Service: endpoint nội bộ mới hoặc trường tuỳ chọn, chỉ thêm, không phá vỡ hợp đồng. Hướng **không đạt** thì ghi kết quả và dừng.
- Phần Gateway, Judge, Frontend không làm ở đây. Ghi chú tham khảo cho Khánh, Nam, Sơn.

## R1. Coverage (#17, phần coverage)

- Câu hỏi: từ thống kê kho đề (tag × độ khó), chỉ ra được tổ hợp còn thiếu không?
- Cách làm: hàm tất định, không gọi model. Đầu vào: danh sách đề đã publish (tags, difficulty) và phân bố mục tiêu tuỳ chọn. Đầu ra: các ô (tag, dải độ khó) thiếu nhiều nhất, kèm số hiện có, số mục tiêu và lý do.
- Đạt khi: test trên kho mẫu cho đúng thứ tự thiếu đã tính tay; đề trùng tag và độ khó không bị đếm hai lần theo phiên bản.

## R2. Lời giải đối kháng (#17, phần adversarial)

- Câu hỏi: model có sinh được lời giải sai hợp lệ (qua sample nhưng sai hoặc chậm) để đo độ mạnh của bộ test không?
- Mẫu: 10 đề tiếng Việt đã qua đủ 7 kiểm tra ngày 12/12 (`evaluation/results/2026-12-12-google_gemini-3.8-flash-2`). Mỗi đề một lần gọi, xin 3 lời giải: 1 sai logic hoặc thiếu biên (kỳ vọng `WA`), 1 chậm hơn `target_complexity` (kỳ vọng `TLE`), 1 lời giải đúng viết độc lập (đối chứng).
- Chạy trong sandbox trên sample và test của 4 tier (seed 1, 2), so với reference.
- Chỉ số:
  - hợp lệ: compile và qua mọi sample;
  - bị bắt: sai output hoặc vượt time limit trên ít nhất một test;
  - kill rate = bị bắt / hợp lệ, tách theo loại `WA` và `TLE`;
  - đối chứng: lời giải đúng độc lập phải qua hết test (false rejection) và khớp reference (kiểm tra chéo reference).
- Đạt khi:
  - ≥ 70% lời giải đối kháng (20 lời giải) hợp lệ;
  - ≥ 60% lời giải `TLE` hợp lệ thật sự vượt time limit ở tier lớn nhất;
  - lời giải đối chứng qua hết test ở ≥ 8/10 đề.

## R3. Tự sửa đề (#16)

- Câu hỏi: khi đề không qua kiểm tra sandbox, gửi lại lỗi cho model một lần thì đề có qua hết 7 kiểm tra không?
- Mẫu:
  - 10 đề của R2, mỗi đề tiêm 3 loại lỗi tất định: (a) sửa output của sample 1; (b) đổi `time_limit_ms` của tier cuối; (c) xoá một dấu `;` trong reference cho lỗi compile. Tổng 30 lần sửa.
  - Lỗi tự nhiên: đề không qua kiểm tra trong lần chạy 30/11 (`…-flash-2`), nếu có.
- Mỗi lần sửa: một lần gọi model với đề cũ và ghi chú lỗi của kiểm tra, rồi chạy lại 7 kiểm tra.
- Chỉ số: tỉ lệ sửa xong (qua đủ 7 kiểm tra sau 1 lần sửa), có Wilson 95%; số kiểm tra trước đó qua mà sau khi sửa lại hỏng (regression); đề sửa có giữ tags, giới hạn của giáo viên không.
- Đạt khi: sửa xong ≥ 70% trên 30 ca tiêm lỗi và regression ≤ 10%.
- Giới hạn: lỗi tiêm dễ hơn lỗi tự nhiên; kết quả chỉ nói về cơ chế sửa, không nói về tỉ lệ đề sai thật.

## R4. Hiệu chỉnh độ khó (#18)

- Câu hỏi: ước lượng độ khó từ lịch sử nộp bài có tốt hơn tỉ lệ AC thô khi người giỏi chọn bài khó (selection bias) không?
- Chưa có dữ liệu học sinh thật, nên chỉ mô phỏng. Kết quả không chứng minh gì về lớp học thật.
- Mô phỏng: 20 seed; mỗi seed 200 người học, 30 đề; năng lực và độ khó theo mô hình Rasch; người giỏi có xác suất chọn bài khó cao hơn; mỗi người thử 5–25 lần.
- Phương pháp: Rasch (1PL) ước lượng đồng thời năng lực và độ khó, prior theo độ khó giáo viên đặt, khoảng tin cậy 90% từ Fisher information.
- Mức nền: tỉ lệ AC thô (làm mịn Laplace); độ khó giáo viên đặt.
- Chỉ số: log loss trên 20% lượt thử cuối (chia theo thời gian); tương quan hạng với độ khó thật; độ phủ của khoảng 90%.
- Đạt khi: Rasch có log loss thấp hơn AC thô ở ≥ 16/20 seed và độ phủ khoảng 90% nằm trong 85–95%.
- Cổng dữ liệu: dưới 10 người học khác nhau trên một đề thì trả `INSUFFICIENT_DATA` và giữ độ khó giáo viên.

## R5. Gợi ý bài theo người học (#19)

- Câu hỏi: chính sách dựa trên độ khó đã hiệu chỉnh có đưa bài "vừa sức" hơn lộ trình tĩnh không?
- Mô phỏng trên cùng mô hình R4 (không đo kết quả học tập).
- Chính sách: chọn bài đã publish, chưa giải, xác suất giải dự đoán gần 0,65, ưu tiên tag chưa làm; mỗi bước tăng độ khó tối đa 200; người mới (dưới 3 lượt) dùng lộ trình tĩnh.
- Mức nền: lộ trình tĩnh theo độ khó giáo viên.
- Chỉ số: tỉ lệ gợi ý trong vùng vừa sức (xác suất giải thật 0,4–0,85); số gợi ý không hợp lệ (đã giải, chưa publish); tỉ lệ lặp; số tag phủ; bước nhảy độ khó.
- Đạt khi: tỉ lệ vừa sức cao hơn lộ trình tĩnh ở ≥ 16/20 seed, 0 gợi ý không hợp lệ, không bước nào vượt 200.

## R6. Nghiên cứu với người (#21)

- Chưa có người tham gia, chưa có consent. Ghi **pending**, không tuyên bố kết quả.
- Protocol nghiên cứu người dùng để làm sau: chưa thuộc lần này.
