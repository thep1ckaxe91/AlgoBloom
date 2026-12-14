# Kết quả bổ sung: R7, R8 và R8b (14–15/12/2026)

Protocol: [`02-protocol-bo-sung.md`](02-protocol-bo-sung.md), chốt trước khi chạy (commit "docs(long): pre-register R7 …", trước mọi commit kết quả). Hai lần chạy ghi commit `34b4760` (R7) và `a2a4055` (R8) của nhánh trước khi rebase; code giống hệt các commit cùng tên trên nhánh này. Chi phí: R7 0,63 USD (trần 1,5), R8 1,14 USD (trần 2).

| Hướng | Kết quả | Thay đổi |
|---|---|---|
| R7 Test cực trị trong generator | **Đạt** | Giữ quy tắc "seed chẵn → test xấu nhất" trong prompt sinh đề |
| R8 Tự sửa đề trên lỗi tự nhiên | **Không kết luận** (2 lỗi, cần ≥ 3) | Không đổi; `revision` giữ theo R3 |
| R8b Lỗi tự nhiên, 20 đề rất khó | **Đạt** (3/3 sửa xong) | `revision` có thêm bằng chứng trên lỗi tự nhiên |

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

## Tổng chi phí

- 14/12: R2 0,23 + R3 0,53 + R7 0,63 + R8 1,14 = 2,53 USD.
- 15/12: R8b 2,31 USD (trần 3).
- Tổng: **4,84 USD**.
