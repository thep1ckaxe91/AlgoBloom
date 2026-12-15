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

## R11: kho case cho vòng sửa đề

(đang chạy)
