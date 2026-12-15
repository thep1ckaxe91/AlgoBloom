# Bàn giao: chấm đề nhiều đáp án (output kinds, hợp đồng AI 0.6.0)

Phần AI Service đã xong. Phần Judge (Nam) và Gateway (Khánh) dưới đây chỉ để tham khảo; tuỳ hai người quyết định.

## Vì sao cần

- Judge so token với output của reference (DMOJ `standard`).
- Đề "in một phương án hợp lệ bất kỳ" (2-SAT, đường đi, xây dựng) hoặc đáp án số thực chấm `WA` cho học sinh làm đúng. Ví dụ thật: đề 2-SAT ở R8b.

## AI Service trả gì (0.6.0, chỉ thêm)

| Trường | Khi nào | Ý nghĩa |
|---|---|---|
| request `output_kinds` | tuỳ chọn, mặc định `["exact"]` | Loại mà Judge chấm được. Không gửi thì hành vi như cũ |
| response `output_kind` | tuỳ chọn, vắng = `exact` | `exact`, `float` hoặc `any_valid` |
| `float_precision` | chỉ khi `float` | Chấp nhận sai số tuyệt đối hoặc tương đối 10^-p |
| `checker_code` | chỉ khi `any_valid` | Python 3: `checker.py <input> <output> <answer>` (output = học sinh, answer = output reference); thoát 0 = đúng, 1 = sai, 3 = lỗi checker |

AI Service không bao giờ trả loại nằm ngoài `output_kinds` của request (nếu có thì đó là `502 INVALID_MODEL_OUTPUT`).

## Judge (tham khảo cho Nam)

Đã thử trên image Judge (DMOJ `1245dc4`), không gọi model: `services/ai-service/evaluation/results/2026-12-15-dmoj-checker-probe/` (`sh run.sh`).

`init.yml` theo `output_kind`:

```yaml
# any_valid: checker.py nằm trong thư mục đề, cạnh init.yml (không nằm trong data.zip)
checker:
  name: bridged
  args:
    files: checker.py
    lang: PY3
    type: testlib

# float
checker:
  name: floats
  args:
    precision: 6   # = float_precision

# exact: không thêm gì (standard)
```

- Kết quả thử:
  - đáp án hợp lệ khác reference: AC;
  - đáp án sai: WA;
  - checker thoát mã 3: `InternalError`, không có verdict;
  - `floats`: lệch 1e-8 thì AC, lệch 0.1 thì WA.
- Checker chạy trong cptbox. Giới hạn mặc định là `generator_time_limit` 20 s và 512 MB; có thể đặt `time_limit` trong `args`. `judge.yml` đã có `python3`, nên executor `PY3` có sẵn.
- `runner.BuildInitYAML` cần thêm khối `checker`. `verify_jobs` cần nhận `output_kind`, `float_precision`, `checker_code`.
- Bước tự kiểm reference đã chạy qua `init.yml`, nên checker cũng được kiểm "chấp nhận reference" trên mọi test mà không tốn thêm gì.
- `InternalError` không in dòng `Test case`. `ParseDMOJOutput` đang fail closed, nên nên báo lỗi hệ thống (không phải `WA`) và chuyển đề sang duyệt tay.

## Gateway (tham khảo cho Khánh)

- Bảng đề lưu `output_kind` (mặc định `exact`), `float_precision` và `checker_code`. `checker_code` ẩn với học sinh, giống `reference_solution_cpp`.
- Chuyển ba trường này sang `verify_jobs`.
- Chỉ gửi `output_kinds: ["exact","float","any_valid"]` khi Judge đã nạp checker. Trước đó không gửi, để mọi đề vẫn là `exact`.

## Kết quả đo

R9 (15/12) chưa đạt: `any_valid` mới có 4 đề, chưa đủ kết luận, và chưa có đề `float`. Chi tiết ở `03-ket-qua-bo-sung.md`, mục R9.
- Trên 4 đề `any_valid`:
  - checker chấp nhận reference và từ chối output hỏng 4/4;
  - ở 2/4 đề, so token sẽ chấm `WA` một lời giải đúng.
- R9b (19 yêu cầu mới) cũng không đạt: 4/10 đề `any_valid` đủ 4 điều kiện. Không đề nào trượt vì checker. Gộp 14 đề: checker từ chối output hỏng 14/14, chưa từ chối lời giải đúng nào, còn so token sẽ chấm sai lời giải đúng ở 5/14 đề. Đề trượt là do test yếu và chương trình crash ở tier 4.
- R9c (sau khi sửa stack của sandbox và schema theo loại) vẫn không đạt: 4/10. Qua 24 đề `any_valid`, checker từ chối output hỏng 24/24 và chưa có lỗi nào đã xác nhận, còn so token sẽ chấm sai lời giải đúng ở 8/24 đề. Chỗ yếu là trọng tài của phép đo (lời giải đối kháng, test ngẫu nhiên), không phải checker.
- Chưa nên bật `any_valid` tự động. Nếu bật sớm: đề `any_valid` phải qua giáo viên duyệt trước khi publish.
- Phần Judge ở trên vẫn dùng được, vì nó chỉ đọc trường `output_kind` khi có.
