# Thiết kế tầng văn phong (Voice Layer)

> Trạng thái: thiết kế chốt bản v2 (2026-07-12 đã tiếp thu review bên ngoài: bổ sung ngữ nghĩa ghi đè, ngữ nghĩa đường dẫn, thứ tự ghép, entry eval, giao thức thống kê đánh giá), **có thể triển khai**.
> Độ ưu tiên: đi trước việc tiến hóa mặt điều khiển (docs/engine-arbiter.md) — "mùi AI" là nỗi đau người dùng đang rất bức thiết.

## I. Bối cảnh và định nghĩa vấn đề

Người dùng phản hồi nội dung sinh ra "nặng mùi AI". Sau khi rà soát, kết luận: **vấn đề không phải kiến thức văn phong gắn quá chặt với quy trình, mà là vòng lặp cải tiến đứt ở hai chỗ**:

1. **Sửa một lần là phải biên dịch lại** — tài sản ngữ nghĩa văn phong (anti-ai-tone.md, tiêu chuẩn viết trong writer.md, styles/*.md) đều `go:embed`, chỉnh một câu chữ cũng phải build và phát hành lại;
2. **Không có vòng đo lường riêng cho văn phong** — sửa xong chỉ biết dựa vào cảm giác người đọc, không có đối chiếu trước/sau khách quan, tối ưu thành ra huyền học.

## II. Kiểm kê hiện trạng (tài sản liên quan văn phong gồm năm tầng)

| Tầng | Vị trí | Hiện trạng | Người dùng chỉnh được |
|----|------|------|---------|
| Tiêu chí ngữ nghĩa | `assets/references/anti-ai-tone.md` | writer tránh + editor dùng làm bằng chứng, năm nhóm cấu trúc/dùng từ/miêu tả/đối thoại/nhịp điệu | ❌ nhúng cứng |
| Tiêu chuẩn viết | `assets/prompts/writer.md` §Tiêu chuẩn viết | trộn chung một tệp nhúng với giao thức thực thi | ❌ |
| Phong cách cài sẵn | `assets/styles/*.md` (4 cái) | cfg.Style chọn một điểm, nối vào prompt writer | ❌ và không thêm mới được |
| Quy tắc máy móc | `internal/rules` | từ mỏi/cụm cấm/số chữ, commit kiểm tra bắt buộc | ✅ đã có ghi đè ba tầng (lưu ý: "cấp dự án" của nó gắn với **cwd**, xem 3.4) |
| Sở thích lúc chạy | hành động `rules` của Arbiter | ngôn ngữ tự nhiên → cấu trúc, có hiệu lực qua các lần khởi động | ✅ |

Ngoài ra có hai hạ tầng then chốt: **stylestat** (thống kê tic câu cấp toàn sách, đưa ngược cho writer làm "gương câu cửa miệng", thuần mã nên không ảo giác) và **`OverridePrompt` của eval** (hạ tầng A/B prompt đã có).

Kết luận: khả năng điều chỉnh của tầng máy móc và nguyên liệu đo lường đã sẵn, khoảng trống tập trung ở **tầng ngữ nghĩa không ghi đè được** và **vòng đo lường chưa nhắm vào văn phong**.

## III. Thiết kế

### 3.1 Nguyên tắc cốt lõi

**Tách "viết thế nào" (văn phong) khỏi "phối hợp thế nào" (giao thức): phần trước được dữ liệu hóa, ghi đè được; phần sau vẫn nhúng khi biên dịch.**

### 3.2 Tách writer.md: điền lại tại chỗ bằng placeholder

Mục tiêu chuẩn viết của writer.md nằm ở **giữa** tệp (sau giao thức thực thi, trước tính liên tục nhân vật phụ), không thể đơn giản nối vào đuôi. Dùng phương án placeholder:

- `writer.md` (giao thức, nhúng): giữ giao thức thực thi / tiếp tục sau gián đoạn / viết lại và trau chuốt / khế ước chương / mô tả cơ chế sở thích người dùng / **toàn bộ mục số chữ (kể cả gợi ý cách viết)** / tính liên tục nhân vật phụ / tham số commit; vị trí mục tiêu chuẩn viết cũ được thay bằng **một** placeholder `{{VOICE}}`
- `voice.md` (văn phong, ghi đè được): toàn bộ mục tiêu chuẩn viết (khử mùi AI / đa dạng mẫu câu / tiền tình không thuật lại)

Gợi ý về số chữ ở lại tệp giao thức (tiếp thu review 2026-07-12): nó gắn chặt với việc thực thi khế ước số chữ, tách ra sẽ cần placeholder thứ hai, biến Voice thành định dạng nhiều mảnh — không đáng cho một đoạn kỹ thuật hiếm ai muốn ghi đè; sở thích về số chữ của người dùng đi qua user_rules. Giữ nguyên tên tệp `writer.md` (`OverridePrompt` của eval lấy tên tệp làm khóa, đổi tên chỉ tốn công đấu dây).

**Thứ tự ghép bắt buộc tương thích từng byte với hiện trạng.** Hiện trạng là `writer.md → simulationGuidance → style` (assets/load.go:84 + agents/build.go:247), nên hàm lắp ráp duy nhất là:

```go
// Entry duy nhất cho production, eval, test; điền {{VOICE}} tại chỗ bảo đảm tách không mất mát
func BuildWriterPrompt(protocolTemplate, voice, simulationGuidance, style string) string
// = replace(protocolTemplate, "{{VOICE}}", voice) + simulationGuidance + style
```

Bài học đi trước: comment của `WithSimulationGuidance` đã ghi lại cái bẫy "baseline có bao bọc, variant không → A/B không tương đương"; đường lắp ráp phân nhánh là mảnh đất của loại sự cố đó, nên gom về một hàm duy nhất.

### 3.3 Mô hình ghi đè: ngữ nghĩa theo từng tài sản (không mập mờ)

| Tài sản | Ngữ nghĩa ghi đè | Lý do |
|------|---------|------|
| `voice.md` | **Nối thêm**: giữ bản tích hợp, bản toàn cục/bản của sách nối vào thành đoạn có đánh dấu | Thay cả tệp sẽ khiến người dùng kẹt vĩnh viễn ở bản tích hợp cũ; nhu cầu thường gặp là tinh chỉnh chứ không viết lại |
| `anti-ai-tone.md` | **Nối thêm** (như trên) | Nhu cầu thường gặp là bổ sung tiêu chí; người muốn lật đổ tiêu chí tích hợp là cực hiếm, không thiết kế cho họ |
| `styles/<name>.md` | **Cùng tên thì thay cả tệp**; tên tệp mới là thêm phong cách | Phong cách là giọng tổng thể, gộp hai phong cách vô nghĩa |
| `genres/<name>/style-references.md` | Cùng tên thì thay cả tệp; style tùy chỉnh không có reference thì **được phép để trống, không lùi về default** (tham chiếu sai còn tệ hơn không có) | như trên |
| user_rules | Ưu tiên cao nhất lúc chạy (giữ nguyên) | — |

Ghép theo ngữ nghĩa nối thêm có đánh dấu ranh giới tường minh:

```
## Văn phong mặc định của dự án
...
## Ghi đè văn phong toàn cục của người dùng (các yêu cầu dưới đây ưu tiên hơn mặc định của dự án)
...
## Ghi đè văn phong của cuốn sách này (các yêu cầu dưới đây ưu tiên hơn toàn bộ phần trên)
...
```

**Ranh giới trung thực**: "cái sau thắng" trong ngữ nghĩa nối thêm là chỉ dẫn độ ưu tiên cho LLM, không phải bảo đảm máy móc — văn phong là nội dung mang tính khuyến nghị, chấp nhận được; ràng buộc cần bảo đảm máy móc thì đi qua tầng rules (ở đó mới là ghi đè thật). Ranh giới này được ghi vào tài liệu người dùng.

`arc-templates.md` thuộc mặt phẳng lập kế hoạch (nhào nặn cấu trúc truyện chứ không phải giọng văn), **không vào whitelist v1**, ghi lại để bàn sau.

### 3.4 Ngữ nghĩa đường dẫn: cấp sách gắn outputDir, không gắn cwd

```
Cấp sách  <outputDir>/style/     >   toàn cục  ~/.ainovel/style/   >   mặc định tích hợp (embed dự phòng)
```

- Gắn outputDir khiến Voice **đi theo sách**: đổi thư mục mà khôi phục cùng cuốn sách vẫn tải cùng văn phong; đường dẫn giải nhất quán trên Docker/headless/TUI; nhiều sách dùng chung cwd không nhiễu nhau
- Chữ ký `assets.Load` nhận tường minh gốc giải (outputDir), **bên trong không đọc cwd**
- Chú ý khác biệt với tầng rules: `./.ainovel/rules` của rules gắn với cwd (quy ước sẵn có ở internal/rules/loader.go, thiết kế này không động đến); tài liệu người dùng nói rõ ngữ nghĩa hai bên khác nhau — rules là "cấp dự án", voice là "cấp sách"

Cấu trúc đầy đủ thư mục người dùng:

```
<outputDir>/style/            (~/.ainovel/style/ cùng cấu trúc)
  voice.md                    đoạn nối thêm
  anti-ai-tone.md             đoạn nối thêm
  styles/
    xianxia.md                thêm mới hoặc thay theo tên
  genres/
    xianxia/
      style-references.md     tùy chọn
```

Tên style là tên tệp, kiểm theo `[a-z0-9-]+`, từ chối ký tự đường dẫn.

### 3.5 Vì sao mở cho người dùng là an toàn

Các bất biến của giao thức đều nằm ở **tầng sự kiện**: draft đi trước check, commit bắt buộc kiểm quy tắc máy móc, vượt số chữ bị chặn, checkpoint lũy đẳng — không nằm trong prompt. Người dùng có sửa voice.md vô lý đến đâu, guard và tiền đề công cụ vẫn có hiệu lực, kết quả xấu nhất là văn khó đọc, máy trạng thái không hỏng.

### 3.6 Thời điểm có hiệu lực và entry của eval

- v1 giải lúc khởi động, **khởi động lại mới có hiệu lực** (khôi phục sau gián đoạn chính xác đến từng bước, chi phí khởi động lại gần bằng không; không làm hot reload)
- eval thêm **entry variant riêng cho voice** (như `Bundle.OverrideVoice(raw)`), bên trong đi cùng đường `BuildWriterPrompt` — cấm làm A/B văn phong bằng cách ghi đè cả writer.md (sẽ kéo theo giao thức, và giao thức của baseline/variant có thể không bằng nhau)

## IV. Vòng đo lường: bộ đánh giá văn phong

```
Sửa voice/anti-ai-tone
  → bộ đánh giá văn phong (case cố định, eval voice-variant A/B)      ← phần duy nhất thêm mới
  → đối chiếu chỉ số stylestat (chỉ số cứng tính xác định)
  + LLM judge chấm điểm từng mục theo tiêu chí anti-ai-tone, có dẫn chứng (giai đoạn đầu chỉ báo cáo, không làm hard gate)
```

Giao thức thống kê (đầu vào cố định chỉ bảo đảm **so sánh được**, không bảo đảm tái lập):

- baseline/variant khóa cùng mô hình và tham số suy luận
- mỗi case lặp N≥3 lần, báo cáo trung bình, phương sai và mẫu gốc
- judge chấm mù (không lộ danh tính baseline/variant)
- case phủ đề tài × kiểu chương (mở đầu / tiến triển thường / cao trào / khép lại)

## V. Rõ ràng không làm (chống thiết kế quá mức)

- Không mở prompt giao thức cho người dùng cuối (`OverridePrompt` giữ làm năng lực nội bộ của eval)
- Không hot reload khi đang chạy
- Không mở mẫu regex của stylestat làm cấu hình người dùng (điểm mở rộng của tầng máy móc đã có: fatigue_words/forbidden_phrases của rules)
- Không làm chợ/cơ chế chia sẻ phong cách (chép thư mục style là chia sẻ được rồi)
- arc-templates không vào whitelist v1

## VI. Các bước triển khai và nghiệm thu

1. Tách writer.md (placeholder `{{VOICE}}`) + hàm lắp ráp duy nhất `BuildWriterPrompt`
2. Bộ giải ba tầng: `assets.Load(outputDir, style)` + ngữ nghĩa theo tài sản (bảng 3.3) + gộp liệt kê styles; unit test phủ độ ưu tiên/dự phòng khi thiếu/đánh dấu ranh giới nối thêm
3. Entry `OverrideVoice` cho eval
4. Tài liệu người dùng: cấu trúc thư mục, ngữ nghĩa từng tài sản, khác biệt ngữ nghĩa đường dẫn giữa rules và voice, ví dụ
5. Bộ đánh giá văn phong (có thể lùi thành việc độc lập)

**Tiêu chuẩn nghiệm thu**: ① khi không có tệp ghi đè nào, đầu ra `BuildWriterPrompt` **giống từng byte** so với trước khi tách; ② độ ưu tiên ba tầng và ngữ nghĩa nối thêm/thay thế có unit test dạng bảng; ③ thêm `styles/xianxia.md` thì `style: xianxia` dùng được ngay; ④ A/B voice của eval đi cùng đường lắp ráp với production (có test chứng minh); ⑤ toàn bộ test và hồi quy sim đều xanh.

## VII. Quan hệ với việc tiến hóa mặt điều khiển

Hoàn toàn trực giao (mặt nội dung vs mặt điều khiển), không phụ thuộc triển khai. Thứ tự thỏa thuận: **tầng văn phong → bộ đánh giá văn phong → Engine/Arbiter (triển khai theo quyết nghị §Tám trong tài liệu của nó)**.
