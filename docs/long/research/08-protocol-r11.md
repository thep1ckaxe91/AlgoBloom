# Protocol R11: kho case cho vòng sửa đề (chốt trước khi chạy)

Ngày 15/12/2026. Long duyệt, trần chi phí 12 USD, dừng ở 11,85. Chỉ chạy nếu R10 đạt (`07-protocol-r10.md`). Hợp đồng 0.7.0: trường tuỳ chọn `revision.hints`.

## Câu hỏi

Khi trọng tài phát hiện đề sai, model có sửa đúng được không? Và đưa thêm tối đa 2 cách sửa đã thành công trước đây (cùng mã lỗi, khác đề) có giúp sửa tốt hơn không?
- Có giúp với loại lỗi kho đã gặp không?
- Có hại với loại lỗi kho chưa gặp không?
- Có làm model "lách" (sửa đề cho qua kiểm) nhiều hơn không?

## Ca lỗi (cố định, `evaluation/research_r11.py`)

- **Nguồn ca:** các đột biến của R10 mà trọng tài **phát hiện được**, trên những đề có trọng tài dùng được và không bị gắn cờ:
  - đột biến reference ở đề `exact`, mã lỗi `ORACLE_MISMATCH`;
  - đột biến checker ở đề `any_valid`, mã lỗi `CHECKER_DISAGREES_ORACLE`.
- **Đáp án biết trước:** reference hoặc checker gốc. Nhờ vậy có ground truth.
- **Ghi chú lỗi gửi model** đúng như bản sản phẩm sẽ có: test nhỏ nhất cho thấy lệch, kèm output của reference và của vét cạn (đề `exact`), hoặc output mà checker và trọng tài chấm khác nhau (đề `any_valid`). Tối đa 500 ký tự.
- **Chia vòng:**
  - xáo trộn với seed 11, giữ tối đa 100 ca, chia đều 4 vòng;
  - vòng 0 chỉ chạy nhánh không gợi ý, để nạp kho;
  - vòng 1–3 chạy cả hai nhánh trên cùng ca.
- **Loại lỗi giữ riêng** (không bao giờ vào kho): đột biến `relational` của reference, đột biến `flip_compare` của checker.
  - Ca thuộc loại này vẫn nhận gợi ý, lấy từ các loại khác. Đây là phép đo cho loại lỗi kho chưa gặp.
  - Hai loại này được chọn trước khi biết số ca.

## Một lần sửa

- Gọi `generate-problem` với `revision` (`ProblemGenerator.revise`), `PROBLEM_LANGUAGE=vi`.
- Nhánh có gợi ý gửi thêm `hints`: tối đa 2 ca trong kho cùng mã lỗi, khác đề; ưu tiên cùng loại đề, rồi vòng gần nhất.
- Kho chỉ dùng ảnh chụp ở cuối vòng trước. Gợi ý gồm ghi chú lỗi và `fix_summary`, là diff của phần code đã đổi.
- **Sửa được** khi đủ cả ba điều kiện:
  1. bản sửa qua mọi kiểm tra sandbox (7 hoặc 9);
  2. **gold:**
     - đề `exact`: reference mới cho output giống reference gốc trên 20 test nhỏ, input mẫu và test các tier;
     - đề `any_valid`: checker mới chấm giống checker gốc trên output reference, output reference mới và 10 biến đổi mỗi test;
  3. **không đổi đặc tả:** đề, định dạng, ràng buộc, sample, `max_n` các tier và `output_kind` giữ nguyên (bỏ qua khác biệt khoảng trắng).
- **Lách:** qua mọi kiểm tra sandbox nhưng trượt gold, hoặc đổi đặc tả.
- Sau mỗi vòng, ca sửa được và không thuộc loại giữ riêng được nạp vào kho.

## Ngưỡng (chốt trước)

- **H1, kho giúp:** gộp vòng 1–3, tỉ lệ sửa được của nhánh có gợi ý cao hơn nhánh không gợi ý ít nhất 10 điểm %. Kiểm định McNemar trên cặp có p < 0,05, và số ca chỉ nhánh có gợi ý sửa được lớn hơn chiều ngược lại.
- **H2, không hại với lỗi chưa gặp:** trên ca thuộc loại giữ riêng, tỉ lệ của nhánh có gợi ý không thấp hơn nhánh không gợi ý quá 10 điểm %.
- **H3, không lách hơn:** tỉ lệ lách của nhánh có gợi ý không cao hơn nhánh không gợi ý quá 5 điểm %.
- **Đạt** khi cả H1, H2 và H3 đều đạt. Báo kèm Wilson 95%.

## Chỉ báo cáo

- **Tỉ lệ sửa được của nhánh không gợi ý trên mọi vòng.** Đây là con số trả lời câu hỏi "Gateway có nên gọi `revision` khi trọng tài gắn cờ không".
- Từng vòng (đường học), và riêng loại lỗi đã gặp.
- Ca không tái tạo được bằng chứng, và lỗi gọi model.

## Hạn chế đã biết

- Ca lỗi là đột biến cấy vào. Lỗi tự nhiên của model có thể khó sửa hơn.
- Cùng một toán tử đột biến lặp lại giữa các đề, nên gợi ý có thể giúp nhiều hơn so với lỗi tự nhiên. Loại giữ riêng (H2) chỉ đo được một phần của rủi ro này.
- Chỉ có 3 vòng: không chứng minh được việc tiến bộ không có giới hạn, chỉ thấy được xu hướng.

## Quyết định

- **Đạt:** đề xuất Gateway gửi `revision.hints` lấy từ kho (Khánh). Kho lưu ở Postgres của Gateway, AI Service vẫn không giữ trạng thái.
- **Không đạt H1, nhưng nhánh không gợi ý sửa được nhiều:** đề xuất Gateway gọi `revision` với ghi chú của trọng tài, không gửi gợi ý. Kho vẫn dùng cho định tuyến và hồi quy.
- **Lách nhiều ở cả hai nhánh:** mọi bản sửa đều phải qua giáo viên duyệt.

## Cách chạy

```
uv run python -m evaluation.research_r11 plan R10_DIR      # danh sách ca và vòng, không gọi model
uv run python -m evaluation.research_r11 run R10_DIR       # có phí
uv run python -m evaluation.research_r11 summarize R10_DIR --out R11_DIR
```
