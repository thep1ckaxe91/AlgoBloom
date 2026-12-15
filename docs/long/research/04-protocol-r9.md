# Protocol R9: đề nhiều đáp án và checker do AI viết

Ngày chốt: 15/12/2026, trước khi chạy. Quy tắc chung như [`00-protocol.md`](00-protocol.md).

## Bối cảnh

- Judge chấm bằng cách so token với output của reference (DMOJ `standard`). Đề có nhiều đáp án đúng, như 2-SAT trong R8b, chấm sai học sinh làm đúng.
- DMOJ trong image Judge (commit `1245dc4`) có:
  - checker `floats` với `precision`;
  - checker `bridged`: chạy chương trình checker trong cptbox, kiểu `testlib`, tham số `input output answer`, mã thoát 0 = AC, 1 = WA, 2 = PE, 3 = IE.
- Thay đổi đang thử (hợp đồng chỉ thêm):
  - Request có `output_kinds`, mặc định `["exact"]`.
  - Response có `output_kind`, `float_precision` và `checker_code` (Python 3, thứ tự testlib).
  - Prompt: chỉ có `exact` thì đề nhiều đáp án phải ép output duy nhất. Có `any_valid` thì viết checker.
- Bộ đánh giá kiểm checker theo 4 điều kiện:
  1. chấp nhận output của reference trên mọi test và output mẫu;
  2. từ chối sạch (mã 1/2) bản rỗng, bản cắt token cuối và bản đổi token đầu của output reference;
  3. chấp nhận lời giải đúng độc lập của `adversarial-solutions` trên mọi test;
  4. từ chối (trên ít nhất một test) mọi lời giải sai hợp lệ (compile được, qua sample) của `adversarial-solutions`.

## Mẫu

`evaluation/generate/requests-r9.json`: 13 yêu cầu chưa dùng, gồm 10 yêu cầu nhóm `multi` (2-SAT, xây dựng, đường đi, lập lịch, topo, matching…) và 3 yêu cầu nhóm `float`. `PROBLEM_LANGUAGE=vi`.

| Nhánh | Yêu cầu | `output_kinds` | Đo |
|---|---|---|---|
| A (chặn tạm) | 10 `multi` | không gửi (= `["exact"]`) | 7 kiểm tra; lời giải đúng độc lập qua hết test khi so token |
| B (checker) | 10 `multi` + 3 `float` | `["exact","any_valid","float"]` | loại khai báo; 4 điều kiện với đề `any_valid` |
| C (hồi quy) | 10 yêu cầu chuẩn (`requests.json`) | không gửi | 7 kiểm tra |

## Ngưỡng

- **A đạt:** ≥ 8/10 đề qua 7 kiểm tra **và** lời giải đúng độc lập được chấp nhận ở ≥ 80% số đề chạy `adversarial-solutions`.
- **B:**
  - Dưới 5 đề `any_valid`: không kết luận.
  - **Đạt** khi ≥ 70% số đề `any_valid` qua đủ 9 kiểm tra (7 + điều kiện 1, 2) và điều kiện 3, 4.
- **C đạt:** ≥ 9/10 đề qua 7 kiểm tra (như R7).
- Chỉ báo cáo:
  - số đề `any_valid` mà lời giải đúng sẽ bị `WA` nếu so token;
  - đề `float`;
  - đề `any_valid` hỏng kiểm tra sửa được sau 1 lần `revision`.

## Quyết định

| Kết quả | Làm gì |
|---|---|
| C không đạt | Gỡ các quy tắc `output_kind` khỏi prompt |
| A đạt | Giữ quy tắc ép output duy nhất (mặc định) |
| A không đạt | Vẫn giữ, ghi rõ rằng chỉ chặn được một phần; Judge nên chạy lời giải đúng độc lập để chuyển duyệt tay |
| B đạt | Đề xuất Nam nạp checker (`bridged`, `type: testlib`) và Khánh gửi `output_kinds` khi Judge sẵn sàng |
| B không đạt / không kết luận | Giữ trường trong hợp đồng nhưng ghi "chưa dùng"; Gateway không gửi `any_valid` |

Nếu chạm trần chi phí giữa chừng: kết luận trên các đề đã chạy xong, ghi số đề bị bỏ.

## R9b (15/12/2026, chốt trước khi chạy)

- Bối cảnh: R9 nhánh B chỉ có 4 đề `any_valid`, nên không kết luận được. Từ commit "send the output kind rules only when a request allows them", `output_kind` trong schema gửi model bị giới hạn đúng các loại được phép.
- Mẫu mới: `evaluation/generate/requests-r9b.json`, 19 yêu cầu chưa dùng, tất cả gửi `output_kinds: ["exact","any_valid","float"]` (chỉ nhánh B):
  - 15 `multi`, thuộc các dạng mà model đã khai `any_valid` ở R9 (2-SAT, xây dựng, dựng cây, truy vết DP, hoán vị) và vài dạng cùng họ (tô màu, đường Euler, matching);
  - 4 `float`.
- Trần chi phí 3 USD (Long duyệt 15/12). Bộ theo dõi dừng ở 2,85 USD để tổng không vượt 3.
- Ngưỡng giống nhánh B của R9:
  - dưới 5 đề `any_valid`: không kết luận;
  - **đạt** khi ≥ 70% số đề `any_valid` qua đủ 9 kiểm tra và điều kiện 3, 4.
- Chỉ báo cáo:
  - số yêu cầu hỏng vì khai loại không được phép (kỳ vọng 0);
  - lời giải đúng không được chấp nhận là do checker (`WA`/`CF`) hay do chính chương trình (compile, sample, `RE`/`TLE`);
  - tỉ lệ qua 7 kiểm tra của đề khai `exact`;
  - đề `float`.
- Quyết định:
  - R9b đạt: đề xuất Judge nạp checker và Gateway gửi `output_kinds` (chỉ khi request gửi `any_valid`) khi Judge sẵn sàng.
  - Không đạt hoặc không kết luận: giữ "chưa dùng".

## R9c (15/12/2026, chốt trước khi chạy)

- Bối cảnh: R9b không đạt (4/10). Chạy lại offline trên 14 đề `any_valid` cũ (`evaluation/recheck_kinds.py`, không gọi model; chỉ là khám phá vì cùng mẫu) cho thấy:
  - mọi ca crash là do sandbox chỉ có stack 8 MB, trong khi Judge cho stack tới giới hạn bộ nhớ. Sau khi sửa, lời giải đúng được chấp nhận 13/13;
  - 5 lời giải sai còn lọt đều do test không chạm tới lỗi: 4 ca in đúng output reference trên mọi test, 1 ca in đáp án hợp lệ trên cả 32 test kiểm tay.
- Thay đổi so với R9b:
  - sandbox có stack như Judge (commit "give sandboxed programs the stack the Judge gives them");
  - schema gửi model có một biến thể cho mỗi loại, bắt buộc `checker_code` hoặc `float_precision` (commit "one schema variant per allowed output kind").
- Mẫu mới: `evaluation/generate/requests-r9c.json`, 19 yêu cầu chưa dùng (15 `multi`, 4 `float`), tất cả gửi `output_kinds: ["exact","any_valid","float"]`, `PROBLEM_LANGUAGE=vi`.
- Trần chi phí 3 USD (Long duyệt 15/12), dừng ở 2,85.
- Điều kiện 1, 2, 3 giữ nguyên. **Điều kiện 4 tách đôi:** mỗi lời giải sai hợp lệ phải bị loại ở ít nhất một test, **hoặc** in đúng output reference trên mọi test.
  - Ca in đúng output reference được tính là "test không chạm tới lỗi": đó là độ mạnh của test, không phải lỗi checker, và được báo cáo riêng.
  - Ca lời giải sai in output khác reference mà checker vẫn chấp nhận thì vẫn tính là trượt (thận trọng, vì không tự kiểm được đó có phải đáp án hợp lệ không).
- **Ngưỡng:** dưới 5 đề `any_valid` thì không kết luận; **đạt** khi ≥ 70% số đề `any_valid` qua đủ 9 kiểm tra, điều kiện 3 và điều kiện 4 bản tách (`all_four_r9c`).
- Chỉ báo cáo:
  - điều kiện 4 gốc (`all_four`) để so với R9b;
  - số ca test không chạm tới lỗi;
  - đầu ra hỏng schema (kỳ vọng 0);
  - đề `float`;
  - tỉ lệ qua 7 kiểm tra của đề `exact`.
- Quyết định:
  - **Đạt:** `any_valid` sẵn sàng phía AI. Đề xuất Nam nạp checker và Khánh gửi `output_kinds` khi Judge sẵn sàng. Độ mạnh của test là việc riêng.
  - **Không đạt / không kết luận:** giữ "chưa dùng".
