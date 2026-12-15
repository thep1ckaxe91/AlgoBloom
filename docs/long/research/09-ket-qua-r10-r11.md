# Kết quả R10 và R11 (15/12/2026)

Protocol: `07-protocol-r10.md`, `08-protocol-r11.md`, cả hai chốt trước khi chạy. Nguồn số liệu: `services/ai-service/evaluation/results/2026-12-15-research-r10/` và `…-r11/`.

## R10: trọng tài vét cạn viết mù. **Đạt**

Mẫu 50 đề đã lưu (24 `any_valid`, 26 `exact`), mỗi đề 1 lượt gọi. Chi phí 0,69 USD, khoảng 0,014 USD mỗi đề.

| Chỉ số | Trọng tài | Kiểm tra cũ (cùng đột biến) | Ngưỡng |
|---|---|---|---|
| P1: đột biến checker bị phát hiện | **89/95 = 93,7%** (Wilson 86,9–97,1) | 56/95 = 58,9% | ≥ 80% |
| P2: đột biến reference bị phát hiện | **69/75 = 92,0%** (83,6–96,3) | sample: 60/75 = 80,0% | ≥ 80% |
| P3: đề báo động giả | **1/50 = 2,0%** (0,4–10,5) | — | ≤ 20% |

**Chi tiết theo loại đột biến** (phát hiện / sai):
- checker:
  - `flip_compare`: 46/46;
  - `accept_instead`: 29/30;
  - `drop_reject`: 14/19 (điều kiện bị bỏ thường không gặp ở test nhỏ);
- reference:
  - `bound_plus_one`: 18/19;
  - `bound_minus_one`: 15/16;
  - `drop_plus_minus_one`: 18/20;
  - `relational`: 15/17;
  - `narrow_type`: 3/3.
- Không có đột biến reference nào chỉ sai ở N lớn. Đột biến tương đương (không sai ở đâu): 25 checker, 47 reference.

**Trọng tài so với checker trên 3 888 output đã gắn nhãn** (đề `any_valid`):
- checker từ chối oan **0/965** output đúng;
- checker chấp nhận sai **83/2 923** output sai. Tất cả đều cùng một kiểu: đáp án đúng bị in lặp thêm một dòng (xem dưới);
- **so token từ chối oan 460/965 output đúng (47,7%).** Đây là bằng chứng mạnh nhất rằng đề nhiều đáp án cần checker.

### 10 đề bị gắn cờ, đã phân xử tay (`adjudication.json`)

| Đề | Kết luận | Chi tiết |
|---|---|---|
| 6 đề `any_valid` (`r9-2sat-2200`, `r9b-2sat-2000`, `r9b-2sat-dfs-2400`, `r9b-coloring-1800`, `r9c-dp-strings-restore-1900`, `r9c-scheduling-construct-1800`) | checker sai, nhẹ | Checker chấp nhận đáp án đúng có in lặp thêm dòng cuối. Theo quy ước testlib, output thừa là lỗi trình bày. Ảnh hưởng nhỏ |
| `dp-binary-search-weak-dp-1800` (R7) | sai loại đề | Đề cho sai số 1e-6 nhưng chấm bằng so token. 30/30 đáp án của vét cạn nằm trong sai số, chỉ khác số chữ số in ra. Cần `output_kind: float` |
| `2-sat-2800` (R8b) | sai loại đề | Đề cho in bất kỳ phương án hợp lệ nhưng chấm bằng so token. Ở 15/15 test lệch, cả hai phương án đều hợp lệ (kiểm bằng checker viết tay của R8b). Cần `any_valid` |
| `geometry-sweep-3100` (R8b) | **generator vi phạm đề** | Test worst-case (seed chẵn) đặt điểm trên đa giác đều có cặp đối xứng, thẳng hàng với gốc toạ độ, trái với đảm bảo của đề. Validator từ chối 15/30 input nhỏ và 3/6 input tier. Kiểm tay R8b chỉ dùng test ngẫu nhiên nên bỏ sót |
| `r9-scheduling-1500` | báo động giả (vét cạn không compile), nhưng **generator vi phạm đề** | Validator từ chối 15/30 input nhỏ và 3/6 input tier: hạn chót tới 9e9, trong khi đề cho ≤ 1e9 |

- `r9b-coloring-1800`: validator còn bắt 1 input có cạnh lặp, đề cấm. Đã kiểm tay.
- **Lỗi thật: 9/50 đề đã qua mọi kiểm tra cũ.** Hai lỗi generator đều đến từ test worst-case mà quy tắc R7 thêm vào: tăng độ mạnh của test có thể sinh input sai luật. Validator là lớp chặn đúng chỗ này.
- **Lệch so với protocol:** loại kết luận "generator vi phạm đề" không có trong danh sách 4 loại đã chốt. Loại này rõ ràng không phải `oracle_wrong`, nên được tính là lỗi thật. P3 không đổi.

### Hạn chế

- Đột biến là lỗi cấy vào, không phải lỗi tự nhiên của model.
- Trọng tài và đề do cùng một model viết; các phép đo trên vẫn có thể bỏ sót lỗi hiểu sai đề giống nhau.
- Một số đề đã được xem tay khi phân tích R9.

## R11: kho case cho vòng sửa đề. **Không đạt H1**

- **Thiết lập:**
  - 100 lỗi lấy từ các đột biến mà trọng tài R10 bắt được, chia thành 4 vòng;
  - mỗi lần sửa nhận ghi chú của trọng tài, gồm test nhỏ nhất gây lệch;
  - nhánh có gợi ý nhận thêm 2 bản sửa đúng từ kho, lấy ở các vòng trước;
  - 5 ca không dựng được bằng chứng; 3 lần gọi lỗi (2 timeout, 1 output sai schema).
- **Chi phí:** 7,88 USD.

| Giả thuyết | Có gợi ý | Không gợi ý | Kết quả |
|---|---|---|---|
| H1: gộp vòng 1–3 | 60/72 = 83,3% (73,1–90,2) | 57/72 = 79,2% (68,4–86,9) | **Không đạt**: +4,1 điểm, McNemar 6 so với 3, p = 0,51 |
| Lỗi đã có trong kho | 43/48 = 89,6% | 39/48 = 81,2% | p = 0,22 (phụ, không chốt trước) |
| H2: loại giữ riêng | 17/24 = 70,8% | 18/24 = 75,0% | Đạt (−4,2 điểm, ngưỡng −10) |
| H3: lách (đổi đề) | 11/72 = 15,3% | 13/72 = 18,1% | Đạt |

- **Theo vòng, có gợi ý / không gợi ý:**
  - vòng 1: 19/24 và 18/24;
  - vòng 2: 21/25 và 19/25;
  - vòng 3: 20/23 và 20/23.
  - Kho lớn dần qua các vòng nhưng không thấy hiệu ứng tăng theo.
- **Vòng sửa không gợi ý** (cả 4 vòng): sửa được **74/95 = 77,9%** (68,6–85,1) lỗi mà trọng tài bắt được.

### Vì sao bản sửa bị loại

Có 30 bản bị loại trên 164 lần sửa có kết quả (cả 4 vòng):
- 2 bản trượt kiểm tra sandbox;
- **28 bản qua mọi kiểm tra và chạy giống đề gốc trên test của đề gốc, nhưng model đã tự viết lại đề.** Cụ thể:
  - đề bài: 12 lần;
  - sample: 11;
  - định dạng output: 6;
  - ràng buộc: 5;
  - định dạng input: 2.
- Prompt sửa đề đã cấm việc này. Model vẫn làm ở 15–18% số lần sửa, tập trung ở vài đề (`r9-tree-construct-1900` 5 lần, `li-chao-tree-3200` 4 lần).
- Nếu bỏ qua điều kiện đổi đề, 141/144 bản sửa ở vòng 1–3 đã qua kiểm tra và khớp đáp án gốc. Phần khó của vòng sửa là **giữ nguyên đề**, không phải sửa code.
- **Hạn chế:**
  - "đổi đề" được tính bằng so văn bản sau khi chuẩn hoá khoảng trắng, nên có thể gồm cả sửa câu chữ vô hại;
  - bản sửa đầy đủ không được lưu, chỉ lưu diff của code, nên chưa phân loại tay được.

### Quyết định theo protocol (nhánh "không đạt H1, nhánh không gợi ý sửa được nhiều")

1. Gateway gọi `revision` với ghi chú của trọng tài, **không gửi `revision.hints`**. Trường này giữ trong hợp đồng 0.7.0 (tuỳ chọn, không ảnh hưởng gì khi không gửi).
2. Gateway (hoặc AI Service) **từ chối bản sửa có đổi đề**, gồm đề bài, định dạng, ràng buộc và sample, rồi chuyển giáo viên. Không có bước này, gần 1/5 số đề "đã sửa" sẽ là đề khác với đề đã duyệt.
3. Kho case vẫn dùng cho định tuyến (tỉ lệ lỗi theo mã và theo tag) và hồi quy, không dùng làm gợi ý trong prompt.

## Tổng chi phí nghiên cứu

12,18 USD (đến R9c) + 0,69 (R10) + 7,88 (R11) = **20,75 USD**.
