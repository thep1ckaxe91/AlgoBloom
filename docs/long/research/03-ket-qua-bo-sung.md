# Kết quả bổ sung: R7 và R8 (14/12/2026)

Protocol: [`02-protocol-bo-sung.md`](02-protocol-bo-sung.md), chốt trước khi chạy (commit "docs(long): pre-register R7 …", trước mọi commit kết quả). Hai lần chạy ghi commit `34b4760` (R7) và `a2a4055` (R8) của nhánh trước khi rebase; code giống hệt các commit cùng tên trên nhánh này. Chi phí: R7 0,63 USD (trần 1,5), R8 1,14 USD (trần 2).

| Hướng | Kết quả | Thay đổi |
|---|---|---|
| R7 Test cực trị trong generator | **Đạt** | Giữ quy tắc "seed chẵn → test xấu nhất" trong prompt sinh đề |
| R8 Tự sửa đề trên lỗi tự nhiên | **Không kết luận** (2 lỗi, cần ≥ 3) | Không đổi; `revision` giữ theo R3 |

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

## Tổng chi phí ngày 14/12

R2 0,23 + R3 0,53 + R7 0,63 + R8 1,14 = **2,53 USD**.
