# Kết quả bổ sung: R7, R8, R8b, R9, R9b và R9c (14–15/12/2026)

Protocol: [`02-protocol-bo-sung.md`](02-protocol-bo-sung.md), chốt trước khi chạy (commit "docs(long): pre-register R7 …", trước mọi commit kết quả). Hai lần chạy ghi commit `34b4760` (R7) và `a2a4055` (R8) của nhánh trước khi rebase; code giống hệt các commit cùng tên trên nhánh này. Chi phí: R7 0,63 USD (trần 1,5), R8 1,14 USD (trần 2).

| Hướng | Kết quả | Thay đổi |
|---|---|---|
| R7 Test cực trị trong generator | **Đạt** | Giữ quy tắc "seed chẵn → test xấu nhất" trong prompt sinh đề |
| R8 Tự sửa đề trên lỗi tự nhiên | **Không kết luận** (2 lỗi, cần ≥ 3) | Không đổi; `revision` giữ theo R3 |
| R8b Lỗi tự nhiên, 20 đề rất khó | **Đạt** (3/3 sửa xong) | `revision` có thêm bằng chứng trên lỗi tự nhiên |
| R9 Đề nhiều đáp án, checker | **Không đạt** (A, C không đạt; B không kết luận) | Quy tắc chỉ gửi khi request cho phép; `any_valid`, `float` chưa dùng |
| R9b Đề `any_valid` (19 yêu cầu mới) | **Không đạt** (đủ 4 điều kiện 4/10) | Giữ "chưa dùng"; không trượt điều kiện nào vì checker |
| R9c Sau khi sửa stack và schema (19 yêu cầu mới) | **Không đạt** (4/10) | Giữ "chưa dùng"; sandbox có stack như Judge, schema theo loại |

## R7. Test cực trị

10 yêu cầu chuẩn, sinh lại với quy tắc mới. Nguồn: `evaluation/results/2026-12-14-research-extreme/`.

| Chỉ số | Trước (R2, prompt cũ) | Sau (R7) | Ngưỡng |
|---|---|---|---|
| Đề qua đủ 7 kiểm tra | 10/10 (12/12) | 9/10 | ≥ 9/10 |
| Lời giải sai hợp lệ bị test bắt | 6/9 | **8/9** | ≥ 85% |
| Lời giải đúng độc lập qua hết test | 10/10 | 8/9 | ≥ 80% |
| Lời giải chậm vượt time limit ở tier lớn nhất | 9/10 | 8/9 | Chỉ báo cáo |

- Trước: cả 3 lời giải sai lọt test đều tràn `int` 32-bit. Sau: lời giải sai duy nhất lọt test là lỗi logic (giả sử khoảng cách tối đa 2 trong đồ thị), không còn tràn số.
- Đề `dp-binary-search-weak-dp-1800`: lời giải đúng độc lập lệch reference trên test. Đây là ca cần chuyển duyệt tay theo cách dùng đề xuất của `adversarial-solutions`.
- Đề `prefix-sums-1100` hỏng `samples_match` (reference không khớp sample).
- Giới hạn: đề sinh lại khác đề cũ, lời giải sai cũng khác; 10 đề không đủ để kết luận về mặt thống kê. Đây là cải tiến có đo trước/sau trên cùng 10 yêu cầu, không phải bằng chứng chặt.

## R8. Lỗi tự nhiên

10 yêu cầu khó (2200–2600). Nguồn: `evaluation/results/2026-12-14-research-natural/`.

- 8/10 đề qua đủ 7 kiểm tra ngay lần đầu.
- 2 đề hỏng tự nhiên, cả 2 qua đủ 7 kiểm tra sau **1** lần `revision`:
  - `segtree-lazy-2400`: reference không compile (`typeint_t` thay vì `typedef`).
  - `dp-data-structures-2600`: reference crash (`RE`) ở tier 4, seed 2, tức test cực trị của R7. Quy tắc R7 lộ ra lỗi, `revision` sửa được.
- Chỉ có 2 lỗi, dưới ngưỡng 3 nên không kết luận. Kèm lỗi `prefix-sums-1100` của R7 (không chạy sửa), hôm nay quan sát 3 lỗi tự nhiên trên 20 lần sinh.

## R8b. Lỗi tự nhiên trên đề rất khó

20 yêu cầu mới (độ khó 2600–3200). Protocol bổ sung chốt ngày 15/12, trước khi chạy. Nguồn: `evaluation/results/2026-12-14-research-natural-r8b/` (thư mục ghi ngày UTC).

- 16/20 đề qua đủ 7 kiểm tra ngay lần đầu. 1 đề hết thời gian chờ model (`UPSTREAM_TIMEOUT`), không sửa được.
- 3 đề hỏng tự nhiên, cả 3 đều ở `samples_match`. Cả 3 qua đủ 7 kiểm tra sau tối đa 2 lần sửa (2 đề sửa lần 1, 1 đề lần 2). **Đạt**: 3/3 (CI95 43,8–100%).
- Gộp R8 + R8b: 5/5 lỗi tự nhiên sửa xong; 24/30 đề qua ngay.
- Kiểm tra độc lập, không gọi model: tự viết lời giải vét cạn cho 3 đề đã sửa (`brute/`).
  - Output mẫu sau khi sửa đều đúng.
  - Reference khớp lời giải vét cạn trên 303/303, 303/303 và 302/302 test nhỏ ngẫu nhiên.
  - Vậy "sửa" là sửa thật, không phải đổi output mẫu cho khớp một reference sai.
  - Bộ test vét cạn đủ mạnh: đề 2-SAT có 206 ca YES và 97 ca NO, đáp án đột biến bị bắt 303/303.
- Giới hạn: mới chỉ 3 lỗi, khoảng tin cậy rộng; độ đúng mới kiểm bằng vét cạn trên N nhỏ.

### Phát hiện phụ: đề có nhiều đáp án

- Đề `2-sat-2800` cho phép "in ra bất kỳ phương án nào".
- Judge (`runner.BuildInitYAML`) không khai báo checker, nên DMOJ dùng checker mặc định so token. Học sinh in một phương án hợp lệ khác reference sẽ bị chấm `WA`.
- Bảy kiểm tra của bộ đánh giá không bắt được lỗi này. Lời giải đúng độc lập của `adversarial-solutions` sẽ lệch reference, nên đề được chuyển duyệt tay như cách dùng đề xuất.
- Tần suất: 1/39 đề sinh ngày 14–15/12.
- Hướng sửa (chưa làm, chưa đo):
  - thêm vào prompt sinh đề quy tắc "output phải duy nhất; nếu nhiều đáp án thì quy định chọn đáp án nào";
  - hoặc Judge hỗ trợ checker riêng.

## R9. Đề nhiều đáp án và checker do AI viết

Protocol: [`04-protocol-r9.md`](04-protocol-r9.md), chốt trước khi chạy. Nguồn: `evaluation/results/2026-12-15-research-kinds-r9/`.

- Lần chạy chạm trần chi phí và dừng sau 29/33 yêu cầu: nhánh C thiếu 4 đề. Chi 2,61 USD (trần 2,5; bộ theo dõi kiểm 15 giây một lần nên vượt 0,11).
- `summary.json` tính lại từ `kinds.jsonl` bằng cùng hàm `summarize_kinds`.

| Nhánh | Kết quả | Ngưỡng | Kết luận |
|---|---|---|---|
| A: 10 đề nhiều đáp án, chỉ `exact` | 6/10 qua 7 kiểm tra; lời giải đúng độc lập được chấp nhận 5/6 | ≥ 8/10 và ≥ 80% | **Không đạt** |
| B: 10 nhiều đáp án + 3 số thực, cho phép mọi loại | `any_valid` 4/10, `float` 0/3; đủ 4 điều kiện 3/4 | ≥ 5 đề `any_valid`, ≥ 70% | **Không kết luận** |
| C: đề chuẩn | 5/6 qua 7 kiểm tra (4 đề chưa chạy) | ≥ 9/10 | **Không đạt** |

**Phát hiện:**

- **Model không tuân thủ danh sách loại được phép.** Ở nhánh A, 3/10 đề model vẫn khai `any_valid` dù request chỉ cho `exact`. AI Service chặn đúng như thiết kế (`INVALID_MODEL_OUTPUT`), nên Judge không nhận đề không chấm được, nhưng yêu cầu đó thất bại. Chỉ ghi luật trong prompt là không đủ.
- **Checker do AI viết hoạt động tốt ở phần đo được:**
  - 4/4 checker chấp nhận output reference trên mọi test và từ chối sạch bản rỗng, bản cắt và bản đổi token.
  - Ở 2/4 đề, lời giải đúng độc lập in đáp án khác reference: so token sẽ chấm `WA`, checker chấm đúng.
  - Đề duy nhất không đủ 4 điều kiện (2-SAT) là vì lời giải "đúng" độc lập bị crash ở tier 4, không phải lỗi checker.
- **Đề số thực:** cả 3 yêu cầu `float`, model đều chọn `exact` (in số nguyên/phân số mod, hoặc làm tròn cố định). Chưa đo được `float`.
- **Nhánh C:**
  - 1 đề hỏng `samples_match` (`binary-search-1400`), cùng kiểu lỗi tự nhiên đã gặp ở R7 (1/10).
  - Thiếu 4 đề do chạm trần, nên đây là bằng chứng yếu. Theo protocol vẫn tính là không đạt.

**Đã làm theo quyết định chốt trước** (C không đạt thì gỡ quy tắc khỏi prompt):

- Request không có `output_kinds`: prompt và schema gửi model giống hệt bản đã đánh giá ở R7 (kiểm bằng test).
- Request có `output_kinds`:
  - quy tắc chỉ được thêm vào khi đó;
  - `output_kind` trong schema gửi model bị giới hạn đúng các loại được phép (structured output), nên lỗi "khai loại không được phép" của nhánh A không thể xảy ra nữa.
- `any_valid` và `float` chưa dùng. Hợp đồng 0.6.0 giữ các trường (chỉ thêm); bộ đánh giá checker và bộ thử DMOJ giữ lại.

## R9b. Thêm đề `any_valid`

Protocol: mục R9b trong [`04-protocol-r9.md`](04-protocol-r9.md), chốt trước khi chạy. Nguồn: `evaluation/results/2026-12-15-research-kinds-r9b/`.

19 yêu cầu mới, đều cho phép mọi loại. Chạy hết, không chạm trần; chi 2,41 USD.

- Khai loại:
  - 10 `any_valid`, 5 `exact`, 0 `float`;
  - 1 yêu cầu hết thời gian chờ model;
  - 3 yêu cầu hỏng schema: khai `any_valid` mà thiếu `checker_code` (1), khai `float` mà thiếu `float_precision` (2).
- Khai loại không được phép: 0 (schema giới hạn loại có tác dụng).
- **Kết quả chính: 4/10 đề `any_valid` đủ 4 điều kiện (40%, CI95 16,8–68,7%), dưới ngưỡng 70%. Không đạt.**

Phân tích 6 đề trượt. Không đề nào trượt vì checker:

| Đề | Trượt điều kiện | Nguyên nhân |
|---|---|---|
| `dp-restore-1600` | 4 (lời giải sai không bị bắt) | Lời giải sai in phân hoạch khác reference; checker kiểm đủ điều kiện, nên đó có thể là đáp án hợp lệ khác. Test ngẫu nhiên không chạm tới chỗ greedy sai |
| `permutation-1700`, `permutation-math-2000` | 4 | Output của lời giải sai trùng output reference trên mọi test: test không chạm tới lỗi |
| `2sat-2000`, `2sat-dfs-2400` | 3 (lời giải đúng không được chấp nhận) | Lời giải đúng độc lập (và cả lời giải sai, chậm) `RE` ở tier 4. Có thể do đệ quy sâu với stack 8 MB của sandbox (chưa kiểm) |
| `coloring-1800` | 1, 7 kiểm tra | Reference `RE` ở tier 4, nên output rỗng và checker từ chối đúng. Sửa xong sau 1 lần `revision` |

Riêng phần checker:
- chấp nhận output reference ở mọi chỗ reference chạy được;
- từ chối sạch output hỏng 10/10;
- không từ chối output nào của lời giải đúng;
- ở 3/10 đề, so token sẽ chấm `WA` một lời giải đúng.

Đề khai `exact`: 5/5 qua 7 kiểm tra.

**Kết luận R9 + R9b:**
- Theo protocol, `any_valid` và `float` vẫn **chưa dùng**.
- Bằng chứng hiện có ủng hộ cơ chế checker, gộp hai lần đo trên 14 đề `any_valid`:
  - output hỏng bị từ chối 14/14;
  - chưa lần nào checker từ chối output của một lời giải đúng;
  - so token sẽ chấm sai lời giải đúng ở 5/14 đề.
- Điều kiện 3 và 4 trượt vì test yếu và chương trình bị crash. Đây là hai vấn đề chung của mọi đề, không riêng `any_valid`.

**Việc còn lại nếu làm tiếp** (chưa làm, chưa đo):
1. Schema gửi model dùng `anyOf` theo loại, để `checker_code` và `float_precision` bắt buộc đúng loại. Việc này chặn được 3 lỗi schema.
2. Kiểm stack của sandbox so với Judge (đệ quy sâu ở tier 4).
3. Tách điều kiện 4 khỏi độ mạnh của test: chấm thêm lời giải sai trên test do `adversarial-solutions` chỉ ra.

## R9c. Sửa stack và schema, đo lại

Protocol: mục R9c trong [`04-protocol-r9.md`](04-protocol-r9.md), chốt trước khi chạy. Nguồn: `evaluation/results/2026-12-15-research-kinds-r9c/`. Chi 2,32 USD.

**Trước khi chạy: chạy lại offline trên 14 đề cũ** (`recheck.jsonl` trong thư mục R9 và R9b; chỉ là khám phá vì cùng mẫu):
- Sandbox có stack 8 MB, còn Judge cho stack tới giới hạn bộ nhớ: đệ quy sâu 10^6 tầng crash trong sandbox nhưng AC trên Judge. Đã sửa.
- Sau khi sửa: lời giải đúng được chấp nhận 13/13; reference đề tô màu qua ngay lần đầu.
- 5 lời giải sai còn lọt đều do test không chạm tới lỗi. Đề `dp-restore-1600` đã kiểm tay 32 test: output đều hợp lệ.

**Kết quả R9c:**
- Khai loại: 10 `any_valid`, 10 `exact` (6/6 đề `exact` thuộc nhóm `multi` qua 7 kiểm tra), 2 `float`; 1 yêu cầu hết thời gian chờ.
- Đầu ra hỏng schema: 0. Schema theo loại có tác dụng.
- Lần đầu có đề `float`: 2/2 qua đủ kiểm tra, lời giải đúng được chấp nhận.
- Checker:
  - chấp nhận reference 10/10;
  - từ chối output hỏng 10/10;
  - ở 3/10 đề, so token sẽ chấm sai lời giải đúng.
- **Kết quả chính: 4/10 đề `any_valid` đạt (điều kiện 4 bản tách; bản gốc 3/10). Không đạt.**

| Đề | Trượt vì | Kiểm tay |
|---|---|---|
| `permutation-1600` | checker từ chối lời giải "đúng" | Lời giải "đúng" sai: sample N=6, A=1, B=3, nó in `6 1 2 3 4 5` (B=2). Checker đúng |
| `constructive-graphs-2100` | checker từ chối lời giải "đúng" | Lời giải "đúng" sai: cây 4 đỉnh cần 2 cặp, nó in 1 đường. Checker đúng |
| `matching-2000` | lời giải đúng `TLE` | Lỗi chương trình |
| `2sat-1900` | output mẫu lệch ở lần đầu, sửa xong sau 1 lần `revision` | Không chạy lời giải đối kháng sau khi sửa |
| `constructive-bitmasks-1900`, `tree-construct-1600` | lời giải sai in output khác reference, checker chấp nhận | Đọc tay checker (15/12, sau khi chạy): kiểm đủ tính hợp lệ (hoán vị và AND > 0; đường đi đơn, phủ mỗi cạnh đúng một lần, K bằng reference). Output được chấp nhận là đáp án hợp lệ; lỗi của lời giải sai (N = 1; ghép đường ngược chiều) không bị test chạm tới. Checker đúng |

## Kết luận về đề nhiều đáp án (R9, R9b, R9c)

- **Theo protocol: không đạt, `any_valid` chưa dùng.** Hợp đồng 0.6.0 giữ các trường; mặc định không đổi gì.
- **24 đề `any_valid` qua 3 lần đo:**
  - checker từ chối output hỏng 24/24;
  - chưa có lần nào checker sai **đã được xác nhận**: 2 lần "từ chối lời giải đúng" đều là lời giải đó sai;
  - 2 ca chấp nhận output khác reference ở R9c: đọc tay thì checker kiểm đủ, output đó hợp lệ.
  - Nếu trọng tài là kiểm tay thay cho lời giải đối kháng (sau khi chạy, không thay kết quả theo protocol): R9c không có đề nào trượt vì checker.
- **So token sẽ chấm sai lời giải đúng ở 8/24 đề.** Đây là lý do vấn đề cần được giải quyết.
- **Vì sao không đạt ngưỡng:** 4 điều kiện dựa vào lời giải đối kháng và test ngẫu nhiên để làm trọng tài, mà chính chúng không đủ tin cậy:
  - lời giải "đúng" độc lập sai hoặc chậm ở 3/10 đề R9c;
  - test thường không chạm tới lỗi của lời giải sai.
  Muốn đo được chất lượng checker cần một trọng tài tốt hơn, ví dụ lời giải vét cạn cho N nhỏ như đã làm tay ở R8b. Đó là một dự án riêng.
- **Hướng dùng thực tế nếu nhóm muốn bật sớm:** Judge nạp checker (`05-ban-giao-checker.md`), còn đề `any_valid` bắt buộc qua giáo viên duyệt trước khi publish. Bộ đánh giá hiện có (9 kiểm tra và lời giải đối kháng) dùng làm cảnh báo cho giáo viên, không dùng làm cổng tự động.

## Tổng chi phí

- 14/12: R2 0,23 + R3 0,53 + R7 0,63 + R8 1,14 = 2,53 USD.
- 15/12: R8b 2,31 USD (trần 3), R9 2,61 USD (trần 2,5), R9b 2,41 USD (trần 3), R9c 2,32 USD (trần 3).
- Tổng: **12,18 USD**.
