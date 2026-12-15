# Kiểm chứng đề AI sinh (một đáp án và nhiều đáp án): tổng quan và đề xuất R10

Ngày 15/12/2026. Phạm vi: AI Service và bộ đánh giá (Long). Các phần thuộc Judge (Nam) và Gateway (Khánh) chỉ là đề xuất.

Ký hiệu: **[BC]** có bằng chứng (số đo nội bộ hoặc nguồn đã đọc); **[SL]** suy luận, chưa đo.

## 0. Tóm tắt

- Thực tiễn ra đề (Polygon/testlib, gói đề ICPC/Kattis) không tin một lời giải đơn lẻ. Một đề được coi là xong khi có đủ:
  - validator kiểm input;
  - checker;
  - nhiều lời giải đã gắn nhãn kết quả mong đợi (AC, WA, TLE);
  - lời giải vét cạn để stress test.

  Pipeline hiện tại đã có checker và lời giải gắn nhãn, nhưng **thiếu validator input** và **thiếu vét cạn độc lập**.
- Các nghiên cứu LLM sinh test và sinh đề gần đây (CodeContests+, HardTests, AutoCode, rStar-Coder, Klear-CodeTest) đều dùng **đối chiếu chéo nhiều thành phần**. AutoCode gần với AlgoBloom nhất: so reference với vét cạn trên N nhỏ, theo bài báo nâng tỉ lệ reference đúng từ 86% lên 94%. **[BC, nguồn ngoài]**
- Lỗi của các thành phần do cùng một model viết thường tương quan với nhau (Knight & Leveson 1986; Kim et al. 2025). Vì vậy khi hai thành phần **khớp nhau thì chưa chứng minh được là đúng**; khi **lệch nhau thì là tín hiệu tốt để chuyển giáo viên**. **[BC, nguồn ngoài]**
- Ba lần đo R9 không đạt ngưỡng, chủ yếu vì trọng tài của phép đo yếu. Sau khi kiểm tay, cả 24 đề `any_valid` **chưa có lỗi checker nào được xác nhận**. **[BC, nội bộ]**
- Đề xuất R10 đổi cách đo: không đòi checker hoàn hảo, mà đo **khả năng phát hiện lỗi đã biết trước**.
  - Lỗi biết trước được tạo bằng cách cấy lỗi (mutation) vào reference và checker.
  - Trọng tài mới là vét cạn viết "mù": model chỉ thấy đề bài, không thấy reference.
  - Chạy trên 50 đề đã lưu, không sinh đề mới. Ước 1,5–2,5 USD, đề xuất trần 3 USD.

## 1. Bằng chứng nội bộ (R7 → R9c)

| Kết quả | Nguồn |
|---|---|
| Test worst-case khi seed chẵn: loại lời giải sai từ 6/9 lên 8/9 | R7, `03-ket-qua-bo-sung.md` |
| Vét cạn viết tay, khoảng 300 test mỗi đề, khớp reference ở 3/3 đề khó | R8b |
| Checker AI từ chối output bị làm hỏng: 24/24 đề `any_valid` | R9, R9b, R9c |
| Chưa có lỗi checker nào được xác nhận. 4 ca nghi ngờ ở R9c đều đã kiểm tay: 2 ca lời giải "đúng" thực ra sai, 2 ca output được chấp nhận là hợp lệ | R9c, kiểm sau khi chạy |
| So token chấm oan lời giải đúng ở 8/24 đề | R9, R9b, R9c |
| Lời giải đối kháng "đúng" sai hoặc chậm ở 3/10 đề R9c | R9c |
| Test không chạm tới lỗi của lời giải sai: nhiều ca, kiểm tay tới 32 test | R9b, R9c |
| Ràng buộc qua prompt không đủ: model vẫn khai `any_valid` khi không được phép ở 3/10 đề. Ràng buộc qua schema: 0 đầu ra hỏng | R9, R9c |

Kết luận nội bộ:
- Lời giải đối kháng đo được **độ mạnh của test** (lời giải sai có bị loại không).
- Nó không đo được **tính đúng của reference hay checker**, vì chính lời giải "đúng" cũng sai được.

## 2. Tài liệu và thực tiễn (câu hỏi 1)

| Nguồn | Cách làm | Kết quả chính | Áp dụng cho AlgoBloom |
|---|---|---|---|
| [testlib](https://github.com/MikeMirzayanov/testlib), [testlib trên Codeforces](https://codeforces.com/testlib) | Validator kiểm từng test; checker theo quy ước testlib; Polygon có chỗ khai test cho chính validator và checker | Thực tiễn ra đề Codeforces | Thiếu validator input. Checker nên có bộ test riêng, gồm output đúng và sai đã gắn nhãn |
| [Gói đề ICPC/Kattis](https://icpc.io/problem-package-format), [problemtools](https://github.com/Kattis/problemtools) | Bắt buộc validator input; output validator; các thư mục `submissions/accepted`, `wrong_answer`, `time_limit_exceeded`; `verifyproblem` chạy mọi lời giải và đối chiếu kết quả mong đợi | Thực tiễn ICPC | Lời giải đối kháng của ta chính là ý này, nhưng ở đó do người viết, còn ở ta do model viết |
| [DMOJ checkers](https://docs.dmoj.ca/#/problem_format/checkers) | `standard`, `floats`, `bridged` (testlib) | Đã kiểm trên image Judge (`05-ban-giao-checker.md`) | Đường nạp checker đã sẵn |
| [AlphaCode / CodeContests](https://arxiv.org/abs/2203.07814) | Thêm test bằng cách biến đổi input có sẵn | Tỉ lệ chấp nhận nhầm lời giải sai (false positive) giảm từ 30–60% xuống khoảng 4% | Test yếu là vấn đề phổ biến, không riêng ta |
| [Large Language Monkeys](https://arxiv.org/abs/2407.21787) | Phân tích test của CodeContests | Một số input biến đổi vi phạm ràng buộc đề, làm lời giải đúng bị chấm sai | Lý do cần validator input cho output của `generator_code` |
| [CodeContests+](https://arxiv.org/abs/2506.05817) | Các agent Generator, Validator, Checker do LLM viết. Đo TPR (tỉ lệ lời giải đúng được chấp nhận) và TNR (tỉ lệ lời giải sai bị loại) trên 10 166 đề, 1,72 triệu bài nộp | Bộ test hơn CodeContests. Theo bản tóm tắt, chưa đọc nguyên văn: lỗi checker tập trung ở đề nhiều đáp án, chủ yếu là từ chối đáp án đúng | Đo checker theo hai chiều (TPR, TNR) là cách làm đã có tiền lệ |
| [HardTests](https://arxiv.org/abs/2505.24098) | Lọc test do LLM sinh bằng lời giải chuẩn của người | Precision và recall của bộ test tăng; với đề khó, chênh lệch precision tới 40 điểm | Ta không có lời giải của người: cần trọng tài thay thế |
| [AutoCode](https://arxiv.org/abs/2510.12803) | LLM viết 3 checker ứng viên rồi chọn cái đúng nhiều nhất trên 40 tình huống có verdict mong đợi; validator chọn tương tự. Đề mới được kiểm bằng so `std` với `brute` trên test nhỏ | Độ khớp với verdict chính thức 91,1% (FPR 3,7%, FNR 14,1%; 7 538 đề, o3). So với brute loại 27% đề, tỉ lệ reference đúng tăng từ 86% lên 94% | Cách gần nhất với AlgoBloom. Có bằng chứng ngoài cho vét cạn N nhỏ |
| [rStar-Coder](https://arxiv.org/abs/2505.21297) | Nhiều lời giải chạy trên cùng input, lấy output đa số | Giả định: lời giải sai thường sai khác nhau | Rẻ, nhưng giả định bị phản bác một phần (2 dòng dưới) |
| [CodeT](https://arxiv.org/abs/2207.10397) | Chọn code theo mức đồng thuận giữa code và test cùng do model sinh | pass@1 trên HumanEval tăng từ 47,0% lên 65,8% | Đồng thuận có ích để xếp hạng, không phải bằng chứng đúng |
| [Klear-CodeTest](https://arxiv.org/abs/2508.05710) | Chỉ nhận input khi hai lời giải chuẩn cho cùng output | Tránh phải tin validator do LLM viết | Cùng tinh thần so khác nhau rồi chuyển |
| [Knight & Leveson 1986](https://doi.org/10.1109/TSE.1986.6312924) | 27 phiên bản viết độc lập từ một đặc tả | Số lần nhiều phiên bản cùng hỏng cao hơn nhiều so với giả định độc lập | "Viết độc lập" không đảm bảo lỗi độc lập, kể cả khi người viết |
| [Kim et al. 2025](https://arxiv.org/abs/2506.07962) | Đo lỗi chung giữa các LLM | Trên một bảng xếp hạng, hai model cùng sai thì 60% trường hợp sai cùng đáp án. Model cùng hãng tương quan mạnh hơn | Lỗi tương quan khi cùng một model viết reference, lời giải đúng và checker |
| [Metamorphic testing](https://doi.org/10.1145/3143561), [QuickCheck](https://doi.org/10.1145/351240.351266), Differential testing (McKeeman 1998) | Kiểm quan hệ giữa các lần chạy, kiểm thuộc tính trên input ngẫu nhiên, so hai bản cài đặt | Kỹ thuật kinh điển cho bài toán không có oracle | Biến đổi giữ tính hợp lệ (câu hỏi 2), stress test (câu hỏi 1) |
| [Mutation testing (Jia & Harman 2011)](https://doi.org/10.1109/TSE.2010.62) | Cấy lỗi nhỏ, đo tỉ lệ bộ kiểm phát hiện được | Thước đo chuẩn cho chất lượng bộ test | **Cách có ground truth không cần người**: dùng cho R10 |

## 3. Trả lời các câu hỏi

### 3.1. Kiểm reference, generator, checker khi không có lời giải chuẩn (câu hỏi 1)

Có 5 lớp, mỗi lớp bắt một loại lỗi khác nhau:

1. **Validator input** (`validator_code`). Kiểm mọi input do `generator_code` sinh ra đúng ràng buộc của `constraints_md`, ví dụ là cây, giá trị trong giới hạn.
   - Bắt được: generator sinh sai, làm reference "đúng" trên input không hợp lệ.
   - Đã có trong Polygon, ICPC và CodeContests+. **[BC ngoài]**
   - Với ta chưa đo. **[SL]**
2. **Stress test với vét cạn mù trên N nhỏ.**
   - Model viết `brute` trong một lần gọi riêng, chỉ thấy đề bài.
   - Với đề `exact`: so output của brute với reference trên vài trăm test nhỏ.
   - Bắt được: reference sai logic, hiểu sai đề khác cách hiểu của brute.
   - Bỏ sót: lỗi chỉ xuất hiện ở N lớn (tràn số, độ phức tạp), và lỗi hiểu sai đề giống nhau ở cả hai. Test worst-case của R7 bù phần N lớn.
   - Bằng chứng: AutoCode (86% → 94%) **[BC ngoài]**; R8b làm tay 3/3 **[BC nội bộ, mẫu nhỏ]**.
3. **Kiểm checker bằng tập output đã gắn nhãn** (`any_valid`). Chi tiết ở 3.2.
4. **Lời giải đối kháng.** Giữ lại để đo độ mạnh của test, không dùng làm trọng tài cho tính đúng. **[BC nội bộ]**
5. **Mutation testing cho chính bộ kiểm.** Cấy lỗi vào reference hoặc checker, rồi xem các lớp 1–4 có phát hiện không. Đây là cách đo chất lượng bộ kiểm có ground truth mà không cần người. **[BC ngoài, phương pháp chuẩn]**

### 3.2. Kiểm checker theo hai chiều khi không vét cạn được không gian output (câu hỏi 2)

- **Nguyên tắc:** đưa checker về bài toán phân loại trên một tập output **đã gắn nhãn**, rồi đo cả hai chiều. Nhãn lấy từ một trọng tài độc lập trên N nhỏ.
- **Trọng tài `brute_valid(input, output)`:**
  - viết mù, chỉ thấy đề;
  - tính đáp án tối ưu bằng vét cạn, rồi kiểm output có đúng định dạng, khả thi và đạt tối ưu không;
  - trên N nhỏ có thể vét cạn, nên dễ viết đúng hơn checker (checker phải chạy nhanh ở N lớn). **[SL]**
- **Nguồn output ứng viên:**
  - output của reference và của 3 lời giải đối kháng;
  - **biến đổi tự động theo token**, không cần code riêng cho từng đề: đổi chỗ 2 token, đổi chỗ 2 dòng, đảo một dòng, tăng/giảm 1 một token, xoá hoặc lặp một dòng, thay một token bằng token khác trong output.
  - Có biến đổi giữ tính hợp lệ (ví dụ đổi chỗ trong hoán vị vẫn có thể đúng), có biến đổi làm hỏng. Trọng tài quyết định nhãn, nên không cần biết trước biến đổi nào giữ tính hợp lệ. Đây là cách sinh output hợp lệ khác reference mà không cần quan hệ metamorphic viết tay. **[SL]**
  - Nếu N đủ nhỏ để liệt kê (ví dụ hoán vị N ≤ 8), trọng tài liệt kê hết. **[SL]**
- **Bảng nhầm lẫn cho từng đề:**
  - chấm oan: checker từ chối output trọng tài cho là hợp lệ;
  - chấp nhận sai: checker chấp nhận output trọng tài cho là sai.
  - Chỗ checker và trọng tài lệch nhau thì **kiểm tay để phân xử**, ghi lại ai sai.
- **Chọn trong nhiều checker ứng viên** (như AutoCode): tốn thêm lượt gọi. Nên để sau R10, khi đã có tập gắn nhãn để chọn. **[SL]**
- **Mẫu "giá trị + chứng chỉ":** dòng đầu là giá trị tối ưu, phần sau là phương án.
  - Checker chỉ cần so giá trị với reference, rồi kiểm phương án khả thi.
  - Các đề cây và ghép cặp ở R9c đã theo mẫu này, và checker của chúng đúng khi kiểm tay.
  - Rủi ro chuyển về reference: giá trị sai thì vẫn sai, như đề `exact`.
  - Đề xuất thêm thành quy tắc prompt cho đề tối ưu `any_valid`. Chưa đo. **[SL]**

### 3.3. Giảm lỗi tương quan (câu hỏi 3)

| Cách | Hiệu quả | Bằng chứng |
|---|---|---|
| Gọi riêng, chỉ đưa đề, không đưa reference, checker hay output mẫu | Bỏ hiệu ứng mỏ neo vào code đã có | [SL] |
| Vai khác: "viết lời giải chậm nhất mà hiển nhiên đúng" | Vét cạn ít chỗ để sai hơn lời giải tối ưu | [SL], AutoCode cho rằng brute "rất khó sai" |
| Model khác họ làm trọng tài, **chỉ trong bộ đánh giá**, model sản phẩm giữ nguyên | Giảm tương quan nhưng không triệt tiêu | [BC ngoài]: Kim et al. cho thấy model cùng hãng tương quan mạnh hơn |
| Coi khớp nhau là "chưa thấy lỗi", lệch nhau là "chuyển giáo viên" | Đúng với tính chất của lỗi tương quan | [BC ngoài]: Knight & Leveson |
| Mutation testing để đo bộ kiểm | Lỗi cấy vào không do model tạo, nên không tương quan với model | [BC ngoài, phương pháp] |

### 3.4. Thước đo so với baseline so token (câu hỏi 4)

- Mức output, trên tập output đã gắn nhãn của từng đề:
  - **tỉ lệ chấm oan** (FRR): output hợp lệ bị từ chối;
  - **tỉ lệ chấp nhận sai** (FAR): output sai được chấp nhận.
  - Baseline so token: FAR bằng 0, FRR bằng tỉ lệ output hợp lệ khác reference. Checker hữu ích khi FRR giảm rõ mà FAR vẫn gần 0.
- Mức đề: tỉ lệ đề có checker 0 chấm oan và 0 chấp nhận sai, sau khi kiểm tay phân xử. Báo khoảng Wilson 95%.
- Mức bộ kiểm (mutation): tỉ lệ đột biến không tương đương bị phát hiện (kill rate), so giữa pipeline hiện tại và pipeline có thêm trọng tài mù.
- Mức sản phẩm:
  - **tải giáo viên**: tỉ lệ đề bị chuyển vì có cảnh báo;
  - **báo động giả**: tỉ lệ đề bị cảnh báo mà kiểm tay không thấy lỗi.
- Không nên đòi "qua cả 4 điều kiện" như R9. Điều kiện đó trộn độ đúng của checker với độ mạnh của test và độ đúng của lời giải đối kháng. **[BC nội bộ]**

### 3.5. Quy trình cho sản phẩm (câu hỏi 5), bản đề xuất

| Tầng | Chạy khi | Tự động? | Kết quả |
|---|---|---|---|
| 0. Schema, compile, sample, generator, độ phức tạp, worst-case (đã có) | Mọi đề | Có | Trượt thì `revision`, vẫn trượt thì báo lỗi |
| 1. Validator input (mới) | Mọi đề | Có | Trượt thì `revision` |
| 2. Vét cạn mù trên N nhỏ (mới) | Mọi đề | Có | Lệch reference hoặc checker thì gắn cờ "cần xem", kèm test nhỏ nhất gây lệch |
| 3. Lời giải đối kháng (đã có) | Tuỳ chọn | Có | Báo độ mạnh của test, không chặn |
| 4. Giáo viên duyệt (đã có) | Mọi đề | Không | Đề có cờ hiện cảnh báo và test gây lệch. Đề `any_valid` luôn phải duyệt checker |

- **Chi phí** **[SL, ước từ số nội bộ]**:
  - R9c tốn 2,32 USD cho 19 yêu cầu, tức khoảng 0,12 USD mỗi đề, gồm sinh đề, 3 lời giải đối kháng và đôi khi một lần `revision`;
  - mỗi tầng 1 hoặc 2 thêm một lượt gọi, khoảng 0,02–0,05 USD;
  - thời gian sandbox thêm vài giây mỗi đề.
- **Việc của Judge (Nam), đề xuất:** đã có `05-ban-giao-checker.md`; thêm việc chạy `validator_code` khi tạo test nếu nhóm muốn.
- **Việc của Gateway (Khánh), đề xuất:** hiện cờ và test gây lệch ở màn duyệt của giáo viên; chỉ gửi `output_kinds` khi Judge sẵn sàng.

## 4. Bảng so sánh phương án

| Phương án | Bắt được | Bỏ sót | Chi phí mỗi đề | Cài đặt | Ai làm |
|---|---|---|---|---|---|
| A. Hiện tại: 7/9 kiểm tra và lời giải đối kháng | Lỗi compile, sample lệch, test yếu (một phần) | Reference sai mà sample cũng sai giống; checker sai khi lời giải đối kháng cũng sai | ~0,12 USD (có đối kháng) | Đã có | Long |
| B. Validator input | Generator vi phạm ràng buộc | Validator cũng hiểu sai ràng buộc | +1 trường trong lượt sinh, ~0 | Nhỏ: hợp đồng thêm trường, sandbox chạy | Long; Judge tuỳ chọn (Nam) |
| C. Vét cạn mù N nhỏ, đề `exact` | Reference sai logic, hiểu đề khác brute | Lỗi chỉ ở N lớn; hiểu sai giống nhau | +0,02–0,05 USD | Trung bình | Long |
| D. Trọng tài `brute_valid` và output biến đổi, đề `any_valid` | Checker quá dễ hoặc quá khó trên N nhỏ | Lỗi checker chỉ ở N lớn; trọng tài hiểu sai giống checker | +0,02–0,05 USD | Trung bình | Long |
| E. Mutation testing (đo bộ kiểm) | Đo được B–D bắt bao nhiêu lỗi | Đột biến tương đương; lỗi lớn kiểu hiểu sai đề | 0 (offline) | Trung bình | Long |
| F. Mẫu giá trị + chứng chỉ | Checker đơn giản hơn, giá trị so token | Giá trị tối ưu sai trong reference | 0 | Nhỏ (prompt) | Long |
| G. Nhiều checker ứng viên, chọn theo tập gắn nhãn | Checker lỗi ngẫu nhiên | Lỗi chung của mọi ứng viên | +2 checker mỗi đề | Trung bình | Long, sau R10 |
| H. Model khác làm trọng tài (chỉ ở bộ đánh giá) | Giảm lỗi tương quan | Lỗi chung giữa các model | Tuỳ model | Nhỏ | Long, cần duyệt riêng |
| I. Bật `any_valid` với giáo viên duyệt bắt buộc | Mọi lỗi giáo viên thấy | Giáo viên khó đọc checker | Thời gian giáo viên | Nhỏ | Nam (checker), Khánh (UI) |

## 5. Đề xuất R10 (bản nháp, chỉ chốt khi Long duyệt)

**Mục tiêu:** đo xem vét cạn mù (C, D) phát hiện được bao nhiêu lỗi đã biết trước, và báo động giả bao nhiêu, trước khi đưa vào sản phẩm.

**Mẫu:** đề đã lưu, không sinh đề mới.
- 24 đề `any_valid` (R9, R9b, R9c).
- 26 đề `exact`: 10 đề R7, 3 đề khó R8b đã có vét cạn viết tay (dùng để đối chiếu trọng tài), 13 đề chọn ngẫu nhiên có seed từ R8b và R9c.
- Hạn chế: một số đề đã được kiểm tay trong lúc phân tích. Phương pháp mới chưa từng chạy trên các đề này.

**Cách làm:**
1. Mỗi đề 1 lượt gọi "trọng tài mù", với `PROBLEM_LANGUAGE` giữ như lúc sinh.
   - Input: đề, định dạng, ràng buộc và input mẫu, **không** kèm output mẫu, reference hay checker.
   - Output:
     - đề `exact`: `brute_cpp`;
     - đề `any_valid`: `brute_valid_py` (exit 0 nếu output hợp lệ và tối ưu);
     - kèm `small_max_n`.
2. Test nhỏ: `generator_code` với N ≤ `small_max_n`, 200 seed.
3. Đề `exact`: so `brute_cpp` với reference.
4. Đề `any_valid`:
   - tập ứng viên gồm output reference, output của 3 lời giải đối kháng, và 30 biến đổi token mỗi test;
   - gắn nhãn bằng `brute_valid_py`;
   - so với checker và với so token.
5. Đột biến, cấy bằng script cố định, chốt trước, không do model sinh:
   - **reference** (C++): đổi toán tử so sánh, ±1 hằng số hoặc cận vòng lặp, `long long` thành `int`. Tối đa 5 đột biến mỗi đề, chọn theo seed cố định. Một đột biến chỉ tính khi output của nó khác reference gốc trên ít nhất một test, gồm cả test tier.
   - **checker** (Python, dùng `ast`): xoá một nhánh `sys.exit(1)` hoặc đổi một phép so sánh. Tối đa 5 mỗi đề. Đột biến tính là "sai" khi chấp nhận một output mà checker gốc từ chối trên tập ứng viên. Đột biến không lệch được coi là tương đương, kiểm tay một mẫu.
6. Mọi chỗ lệch trên đề **chưa đột biến**: Long kiểm tay, ghi bên nào sai.

**Ngưỡng chốt trước:**
- P1: lớp D phát hiện ≥ 80% đột biến checker không tương đương.
- P2: lớp C phát hiện ≥ 80% đột biến reference đã xác định là sai.
  - Báo riêng phần đột biến chỉ lộ ở N lớn.
  - So với pipeline hiện tại (sample và lời giải "đúng" độc lập) trên cùng các đột biến.
- P3: trên đề chưa đột biến, tỉ lệ đề báo động giả (lệch mà kiểm tay không thấy lỗi) ≤ 20%.
- Trọng tài không dùng được (không compile, quá thời gian trên N nhỏ) tính là trượt ở P3.
- Kèm Wilson 95% cho P1–P3. Không đổi ngưỡng sau khi chạy.

**Chỉ báo cáo, không làm điều kiện:**
- lỗi thật tìm được trên đề chưa đột biến;
- FRR và FAR của checker so với so token;
- chi phí mỗi đề;
- trọng tài khớp với 3 vét cạn viết tay của R8b không.

**Quyết định:**
- **Đạt cả P1–P3:**
  - đưa tầng 1–2 vào AI Service với cờ cảnh báo, trả về trong response (hợp đồng tăng bản minor);
  - đề xuất bật `any_valid` với giáo viên duyệt bắt buộc (Nam nạp checker, Khánh hiện cờ).
- **Không đạt:** giữ nguyên; báo cáo lớp nào yếu.

**Chi phí:**
- 50 lượt gọi trọng tài, ước 1,5–2,5 USD;
- đề xuất trần 3 USD, dừng ở 2,85;
- đột biến và sandbox chạy offline, không tốn phí.

**Không thuộc R10:**
- model khác làm trọng tài (phương án H, cần duyệt riêng);
- nhiều checker ứng viên (G);
- validator input (B): làm riêng, không tốn phí đo, vì chỉ cần thêm trường và kiểm bằng test có sẵn.

## 6. Nguồn

- testlib: https://github.com/MikeMirzayanov/testlib
- testlib trên Codeforces (hướng dẫn validator, checker): https://codeforces.com/testlib
- ICPC problem package format: https://icpc.io/problem-package-format ; problemtools: https://github.com/Kattis/problemtools
- DMOJ checkers: https://docs.dmoj.ca/#/problem_format/checkers
- Li et al. 2022, AlphaCode: https://arxiv.org/abs/2203.07814
- Brown et al. 2024, Large Language Monkeys: https://arxiv.org/abs/2407.21787
- CodeContests+ 2025 (ByteDance Seed, Peking University): https://arxiv.org/abs/2506.05817
- HardTests 2025: https://arxiv.org/abs/2505.24098
- AutoCode 2025: https://arxiv.org/abs/2510.12803
- rStar-Coder 2025: https://arxiv.org/abs/2505.21297
- Chen et al. 2022, CodeT: https://arxiv.org/abs/2207.10397
- Klear-CodeTest 2025: https://arxiv.org/abs/2508.05710
- Knight & Leveson 1986, IEEE TSE 12(1): https://doi.org/10.1109/TSE.1986.6312924
- Kim et al. 2025, Correlated Errors in LLMs (ICML): https://arxiv.org/abs/2506.07962
- Chen et al. 2018, Metamorphic Testing review (ACM CSUR): https://doi.org/10.1145/3143561
- Claessen & Hughes 2000, QuickCheck: https://doi.org/10.1145/351240.351266
- McKeeman 1998, Differential Testing for Software (Digital Technical Journal)
- Jia & Harman 2011, mutation testing survey (IEEE TSE): https://doi.org/10.1109/TSE.2010.62

Ghi chú về nguồn:
- Các chi tiết của AutoCode và CodeContests+ lấy từ bản HTML trên arXiv, chỉ đọc được một phần. Những ý ghi "theo bản tóm tắt" chưa đối chiếu nguyên văn.
- Bài McKeeman không kèm link vì chưa tìm được bản chính thức để kiểm.
