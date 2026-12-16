# Bàn giao: trọng tài, kho case và vòng sửa đề (cho Nam, Khánh, Sơn)

Ngày 15/12/2026. Phần AI Service (Long) đã xong ở hợp đồng 0.7.0, mọi thứ đều chỉ thêm: không gọi thì hành vi giữ nguyên. Phần Judge và Gateway dưới đây chỉ là **đề xuất**, người phụ trách quyết định. Số liệu: `09-ket-qua-r10-r11.md`.

## Đã làm ở #71–#74 (khác đề xuất)

Phần đề xuất bên dưới giữ nguyên để tham khảo. Code đã merge hoặc đang review khác ở các điểm sau:

- **Cờ của đề `any_valid`:** Judge chạy `valid_py` trên output của reference ở mỗi test nhỏ; từ chối thì gắn `ORACLE_REJECTS_REFERENCE`. Judge không chạy bước biến đổi output, nên không có cờ `CHECKER_DISAGREES_ORACLE`; mã này chỉ dùng trong số liệu R10/R11 (`evaluation/`).
- **Cờ của Judge:** `INPUT_INVALID`, `ORACLE_MISMATCH`, `ORACLE_REJECTS_REFERENCE` (`judge-worker/internal/contracts/oracle.go`). `oracle_status`: `checked`, `unusable`, `error`.
- **Tầng:**
  - xanh: verify qua, không cờ, chưa sửa lần nào, và nếu bật trọng tài thì `oracle_status` là `checked`;
  - vàng: verify qua nhưng có cờ, hoặc đã sửa, hoặc bật trọng tài mà trọng tài không kiểm được (`unusable`, `error`, hoặc `test-oracle` lỗi nên verify chạy không có trọng tài);
  - đỏ: verify thất bại.
- **Hàng giáo viên duyệt** (`PROBLEM_REVIEW_ENABLED`, #74) chỉ nhận tầng vàng (`PENDING_REVIEW`). Tầng đỏ giữ `FAILED` như trước, không vào hàng duyệt.
- **Bản sửa đổi đề** (chặn đổi đề) bị bỏ; kết quả verify trước đó được giữ: đề có cờ vẫn ở tầng vàng, đề lỗi sandbox vẫn ở tầng đỏ.

## Luồng đề xuất

1. **Gateway** gọi `generate-problem` như hiện nay.
2. **Gateway** gọi `POST /internal/ai/test-oracle` với `{"problem": <đề vừa sinh>}`.
   - Nhận về `validator_py`, `small_max_n`, và `brute_cpp` (đề `exact`, `float`) hoặc `valid_py` (đề `any_valid`).
   - Gắn các trường này vào verify job.
3. **Judge**, ở bước verify:
   - chạy `validator_py` trên mọi input đã sinh;
   - sinh thêm test nhỏ, so reference (hoặc checker) với trọng tài;
   - trả kết quả kèm cờ.
4. **Gateway** xử lý theo cờ:
   - lỗi sửa được thì gọi `revision`, tối đa 2 lần; bỏ bản sửa có đổi đề;
   - còn lại thì gắn tầng vàng hoặc đỏ để giáo viên xem;
   - mọi kết quả ghi vào kho case.
5. **Giáo viên** duyệt đề tầng vàng và đỏ; đề có cờ hiện kèm test nhỏ nhất gây lệch. Đây là bước mới: hiện nay `ApplyVerifyResult` (`gateway/internal/repo/orchestration.go`) chuyển đề verified thẳng sang `PUBLISHED`.

## Judge (Nam)

Đề xuất thêm vào `VerifyJobMessage`, đều tuỳ chọn:

```json
"oracle": {"validator_py": "...", "small_max_n": 12, "brute_cpp": "...", "valid_py": null, "output_kind": "exact"}
```

Và thêm vào `VerifyResultMessage`, cũng tuỳ chọn:

```json
"oracle_flags": [{"code": "ORACLE_MISMATCH", "note": "input ... | reference ... | brute force ..."}]
```

Các bước trong `verify/handler.go`, sau khi đã sinh test các tier:

| Bước | Cách chạy | Cờ khi sai |
|---|---|---|
| Validator | Chạy `validator_py` (PY3, trong cptbox như mọi code AI) trên mọi input của các tier; exit khác 0 là sai | `INPUT_INVALID`, kèm input nhỏ nhất bị từ chối |
| Test nhỏ | Chạy generator với N = min(`small_max_n`, `max_n` tier 1), seed 1–30 | — |
| Đề `exact` | Compile `brute_cpp`; chạy brute force (giới hạn 5 s) và reference trên test nhỏ; so token. Đề `float`: so theo `precision` | `ORACLE_MISMATCH`, kèm test nhỏ nhất |
| Đề `any_valid` | Mỗi test nhỏ: lấy output reference và vài biến đổi của nó (đổi chỗ, ±1, xoá hoặc lặp dòng). Chạy `valid_py input output` và checker trên cùng output, rồi so | `CHECKER_DISAGREES_ORACLE`, kèm output gây lệch |
| Trọng tài hỏng | `brute_cpp` không compile, hoặc chạy được dưới một nửa số test nhỏ | Không gắn cờ đề; ghi `oracle_unusable` |

- **Không chặn publish.** Cờ chỉ đưa đề vào hàng giáo viên xem. R10 có 1/50 báo động giả, sinh ra khi brute force không compile.
- **Code tham chiếu** (Python, cùng logic): `services/ai-service/evaluation/research_r10.py`:
  - `evaluate_exact`;
  - `evaluate_any_valid`;
  - biến đổi output: `evaluation/mutants.py:output_mutants`.
- **Checker `any_valid`:** R10 thấy 6/24 checker chấp nhận output có in thừa dòng sau đáp án. Nếu nạp checker theo `05-ban-giao-checker.md`, nên để bridge từ chối output thừa (quy ước testlib), hoặc chờ prompt được sửa (Long).

## Gateway (Khánh)

- **Gọi `test-oracle`** ngay sau `generate-problem`, có timeout riêng; lỗi thì bỏ qua, không chặn luồng sinh đề.
- **Sửa đề** (đã có sẵn ở AI Service từ R3): khi verify trả cờ `ORACLE_MISMATCH`, `CHECKER_DISAGREES_ORACLE`, hoặc lỗi sandbox (compile, runtime, TLE):
  - gọi `generate-problem` với `revision: {attempt, previous_problem, failures: [{check: "oracle_agrees", note}]}`;
  - verify lại; tối đa 2 lần;
  - bản sửa đổi đề, ràng buộc hoặc sample thì không nhận, chuyển giáo viên (R11: gần 1/5 số bản sửa).
- **`revision.hints`:** không gửi (R11, xem dưới).
- **Kho case** (Postgres, migration mới). Mỗi dòng gồm:
  - `id`, `problem_id`, `code`, `kind`, `tags`;
  - `failure` (≤ 300 ký tự), `fixed` (true/false/null), `fix` (diff, ≤ 600 ký tự);
  - `confirmed_by` (sandbox/oracle/hand/teacher), `created_at`.

  Định nghĩa mã lỗi: `services/ai-service/evaluation/cases.py`, có cả ánh xạ từ mã lỗi của Judge.
- **Định tuyến:**
  - xanh: không cờ;
  - vàng: có cờ hoặc đã sửa;
  - đỏ: verify thất bại sau 2 lần sửa.
  - Tỉ lệ lỗi theo mã lỗi và theo tag (`failure_rates`) dùng để quyết định nhóm đề nào luôn vào tầng vàng.

## Giao diện duyệt (Sơn, Khánh)

- Hiện tầng xanh/vàng/đỏ, mã lỗi và test nhỏ nhất gây lệch.
- Nút "báo lỗi đề" cho học sinh. Báo cáo được xác nhận thì vào kho case (`confirmed_by: teacher`).

## Kết quả R11 (vòng sửa đề và gợi ý từ kho)

Chi tiết ở `09-ket-qua-r10-r11.md`.
- **Sửa đề có ích:** không cần gợi ý, một lần sửa đã sửa được 74/95 = 77,9% lỗi mà trọng tài bắt được.
- **Gợi ý từ kho không giúp có ý nghĩa** (+4 điểm, p = 0,51), nên Gateway **không gửi `revision.hints`**.
- **Bắt buộc có chặn đổi đề.** 28/30 bản sửa bị loại là do model tự viết lại đề, sample hoặc ràng buộc. Gateway so các trường này trước và sau khi sửa:
  - `statement_md`, `input_format_md`, `output_format_md`, `constraints_md`;
  - `sample_cases` (input và output);
  - `subtask_tiers`, `output_kind`.

  So sau khi chuẩn hoá khoảng trắng. Nếu khác thì bỏ bản sửa và đưa bản gốc vào tầng đỏ. Code tham chiếu: `evaluation/research_r11.py:spec_changed`.
