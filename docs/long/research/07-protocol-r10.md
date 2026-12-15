# Protocol R10: trọng tài vét cạn viết mù, đo bằng lỗi cấy vào (chốt trước khi chạy)

Ngày 15/12/2026. Long duyệt, trần chi phí 3 USD, dừng ở 2,85. Bối cảnh và lựa chọn thiết kế: `06-quy-trinh-kiem-chung.md`.

## Câu hỏi

Một trọng tài do model viết **chỉ từ đề bài** (không thấy reference, generator, checker, output mẫu) có:
- bắt được lỗi đã biết trước trong reference (đề `exact`) và trong checker (đề `any_valid`) không;
- báo động giả ít không?

Lỗi đã biết trước được cấy bằng script cố định, không do model sinh. Nhờ vậy có ground truth mà không cần người làm trọng tài.

## Mẫu (cố định, `evaluation/research_r10.py:sample`)

- 24 đề `any_valid`: mọi đề `any_valid` đã lưu của R9, R9b, R9c.
- 26 đề `exact`:
  - 9 đề R7 qua kiểm tra;
  - 3 đề R8b đã kiểm bằng vét cạn viết tay (`fft-convolution-2800`, `2-sat-2800`, `geometry-sweep-3100`);
  - 14 đề rút ngẫu nhiên (seed 2026) từ các đề `exact` còn lại đã qua kiểm tra (R8, R8b, R9, R9b, R9c).
- Hạn chế: một số đề đã được xem tay khi phân tích R9; phương pháp mới chưa từng chạy trên chúng.

## Cách làm

1. **Gọi trọng tài** (có phí, 1 lượt mỗi đề, `evaluation/oracle.py`). Model chỉ thấy đề, định dạng, ràng buộc, input mẫu và `output_kind`. Model trả về:
   - `validator_py`: kiểm input;
   - `small_max_n`: N lớn nhất mà vét cạn chạy kịp;
   - `brute_cpp` cho đề `exact`, hoặc `valid_py` cho đề `any_valid` (kiểm một output có đúng không, tự vét cạn khi đề hỏi tối ưu hoặc hỏi có tồn tại hay không).

   Kết quả lưu vào `oracle.jsonl`. Bước 2 chạy lại offline được mà không tốn phí.
2. **Test nhỏ:** chạy `generator_code` với N = min(`small_max_n`, `max_n` của tier 1):
   - đề `exact`: seed 1–30;
   - đề `any_valid`: seed 1–20.

   Seed chẵn sinh test worst-case (quy tắc R7). Thêm input mẫu, và test các tier (seed 1, 2) để xác định đột biến sai.
3. **Đề `exact`:**
   - so `brute_cpp` với reference trên test nhỏ, tính trên các test mà cả hai cùng chạy xong;
   - 1 test lệch trở lên thì gắn cờ;
   - trọng tài **không dùng được** khi không compile, hoặc chạy được dưới một nửa số test nhỏ.
4. **Đề `any_valid`:**
   - tập ứng viên của mỗi test nhỏ gồm: output reference, output các lời giải đối kháng đã lưu (nếu có), và 8 biến đổi token của output reference (`mutants.output_mutants`);
   - `valid_py` gắn nhãn đúng/sai cho từng ứng viên; checker chấm cùng tập;
   - gắn cờ khi `valid_py` từ chối output reference, hoặc checker và `valid_py` chấm khác nhau ở một ứng viên trở lên;
   - trọng tài **không dùng được** khi gắn nhãn được dưới một nửa số ứng viên.
5. **Đột biến**, tối đa 5 mỗi đề, chọn bằng seed cố định theo đề (`evaluation/mutants.py`):
   - **Reference** (C++):
     - Toán tử: đổi `<`/`<=`, `>`/`>=`; ±1 một hằng số trong `for` hoặc trong phép so sánh; `long long` thành `int`; bỏ `+ 1`/`- 1`.
     - Đột biến **sai ở N nhỏ**: output khác reference gốc trên một test nhỏ hoặc một input mẫu.
     - Đột biến **phát hiện được**: output khác vét cạn trên một test nhỏ mà ở đó reference gốc khớp vét cạn.
     - Baseline: đột biến trượt sample (kiểm tra `samples_match` hiện có).
   - **Checker** (Python, `ast`):
     - Toán tử: bỏ một nhánh từ chối; đổi một phép so sánh trong điều kiện; đổi một lệnh exit từ chối thành chấp nhận.
     - Đột biến **sai**: chấm khác checker gốc trên ít nhất một ứng viên. Ứng viên lấy từ tập trên cộng thêm 20 biến đổi mỗi test, phần thêm chỉ dùng để xác định đột biến sai.
     - Đột biến **phát hiện được**: chấm khác `valid_py` trên một ứng viên của tập chuẩn mà ở đó checker gốc khớp `valid_py`.
     - Baseline (kiểm tra cũ): đột biến từ chối output reference, hoặc chấp nhận một output bị làm hỏng (`outputs.corruptions`).
6. **Phân xử bằng tay** mọi đề bị gắn cờ trên đề **chưa đột biến**, ghi vào `adjudication.json` theo đúng một trong bốn kết luận:
   - `reference_wrong`;
   - `checker_wrong`;
   - `statement_ambiguous`: đề viết mơ hồ hoặc đề `exact` mà có nhiều đáp án;
   - `oracle_wrong`.

   Ba loại đầu là lỗi thật của đề. Chỉ loại cuối là báo động giả.

## Ngưỡng (chốt trước, không đổi sau khi chạy)

- **P1:** trọng tài phát hiện **≥ 80%** đột biến checker sai. Mẫu số gồm cả đề có trọng tài không dùng được; ở các đề đó, đột biến tính là không phát hiện.
- **P2:** trọng tài phát hiện **≥ 80%** đột biến reference sai ở N nhỏ. Mẫu số tính như P1.
- **P3:** tỉ lệ đề báo động giả **≤ 20%** trên 50 đề. Báo động giả gồm: bị gắn cờ và phân xử là `oracle_wrong`, hoặc trọng tài không dùng được.
- **Đạt** khi cả P1, P2, P3 đều đạt. Mỗi chỉ số báo kèm Wilson 95%.

## Chỉ báo cáo

- Baseline của P1 và P2 (kiểm tra cũ) trên cùng các đột biến.
- Đột biến reference chỉ sai ở N lớn: trọng tài không thể bắt; phần này do test worst-case lo.
- Số đột biến tương đương: không sai ở đâu.
- Lỗi thật tìm được: ba loại phân xử đầu.
- Trên tập ứng viên đã gắn nhãn:
  - tỉ lệ checker chấm oan và chấp nhận sai;
  - tỉ lệ so token chấm oan.
- Validator: số input mẫu, input nhỏ và input tier bị từ chối.
- Trọng tài có khớp với 3 vét cạn viết tay của R8b không.
- Chi phí.

## Quyết định

- **Đạt:**
  - đưa trọng tài vào AI Service thành endpoint riêng (không đụng `generate-problem`, hợp đồng 0.7.0 chỉ thêm);
  - đề xuất Judge chạy nó ở bước verify (Nam);
  - chạy R11 (kho case cho vòng sửa đề, trần 12 USD đã duyệt).
- **Không đạt:** báo cáo lớp nào yếu. Không đưa vào sản phẩm, không chạy R11 theo thiết kế này.

## Cách chạy

```
uv run python -m evaluation.research_r10 run              # gọi trọng tài rồi chạy sandbox
uv run python -m evaluation.research_r10 evaluate DIR     # chạy lại sandbox, không tốn phí
uv run python -m evaluation.research_r10 summarize DIR    # tính lại tóm tắt sau khi phân xử
```

Một container chạy một lô job, và mỗi job vẫn đi qua launcher với giới hạn riêng (`sandbox.run_many`). Cách này chỉ dùng cho nghiên cứu, không dùng cho Judge.
