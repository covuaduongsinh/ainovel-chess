# Đường ống nhập ngữ nghĩa cho tiểu thuyết bên ngoài

> Trạng thái: đã triển khai (v1, `internal/host/imp`; vớt tiền tố bị cắt cụt nằm ở Giai đoạn ba·bổ sung)
> Ngày: 2026-07-15
> Mục tiêu: để việc nhập tiểu thuyết bên ngoài vừa liên tục hưởng lợi từ năng lực mô hình nâng cấp, vừa có các bảo đảm kỹ thuật: không mất văn bản, thất bại chẩn đoán được, crash khôi phục được và việc phát hành kiểm chứng được.
> Chỉnh sửa: thứ tự SourceUnit theo giá trị số `(Line, Part)` (§7.3/§8.3); vớt tiền tố bị cắt cụt hạ xuống thành tối ưu hiệu năng làm sau và bắt buộc quan sát được (§9.5/§13.3/§19); bậc mô hình của các hàm ngữ nghĩa mở thành núm chỉnh (§13.1/§17).
> Chỉnh sửa 2026-07-16: núm chỉnh bậc mô hình được hiện thực thành cấu hình roles `import_segment/import_analyze/import_synthesize` (§13.1); chia lại bằng ngôn ngữ tự nhiên được hiện thực bằng `--guide` cùng đầu vào ngữ nghĩa `guidance.txt` trong workspace (§18.3); thất bại ngữ nghĩa thống nhất lưu phản hồi thô vào failures/ (§14.2); xác nhận cách chia hỗ trợ cho qua một lần bằng `y` trong panel (§8.4); lần nhập chưa hoàn tất được chủ động nhắc lúc khởi động (§18.2). Chế độ JSON Schema (§13.2 cấp 1) tạm chưa triển khai, đánh dấu chờ cải tạo đồng bộ với các điểm gọi mô hình khác trong repo.

## 1. Một câu

Nhập không phải "dùng regex cắt văn bản rồi để mô hình nhả cả cuốn JSON một lần", cũng không phải một Import Agent chạy tự do; nó là một **đường ống biên dịch ngữ nghĩa nhiều giai đoạn**:

> Mô hình lo hiểu ngữ nghĩa mở, mã lo tọa độ, độ phủ, kiểu, hash, thứ tự và lũy đẳng; toàn bộ sản phẩm ngữ nghĩa được xác minh xong trong workspace độc lập rồi mới phát hành vào trạng thái chính thức của sách.

```text
Văn bản bên ngoài
  → đọc và chuẩn hóa tính xác định
  → LLM nhận diện ranh giới chương/tập/văn bản phụ
  → mã kiểm phủ toàn văn
  → người dùng xác nhận cách chia (có thể ủy quyền tường minh tự chấp nhận)
  → LLM trích sự kiện từng chương theo lô chương liên tiếp
  → LLM tổng hợp phân tầng ngữ nghĩa cả sách
  → mã lắp ráp và xác minh Foundation
  → phát hành lũy đẳng Foundation và chương
  → mặc định tạm dừng một lần; chỉ khi tường minh --continue mới tiếp sức theo cổng thường lệ
```

## 2. Vì sao phải tái cấu trúc

Bản triển khai cũ là:

```text
Cắt chương bằng regex
  → nhét toàn bộ chính văn chương một lần vào ReverseFoundation
  → mô hình xuất một lần premise / characters / world_rules / đại cương mọi chương / compass
  → ghi ngay vào Foundation chính thức
  → đọc lại đúng chính văn đó từng chương, phân tích rồi commit
```

Nó có bốn vấn đề mang tính cấu trúc.

### 2.1 Cắt chương đang liệt kê ngữ nghĩa mở

Tiêu đề chương không có cú pháp đóng. Cứ thêm regex "Chương N", "Quyển N", "Chapter N" chỉ phủ được các định dạng đã từng thấy, không phủ được tiêu đề tự đặt của tác giả, dàn trang hỗn hợp, phân cấp tập–chương và định dạng tương lai.

Nghiêm trọng hơn, cách cắt cũ khiến ranh giới không khớp biến mất luôn khỏi kết quả, và có thể lặng lẽ bỏ văn bản trước tiêu đề đầu, chương rỗng và nội dung bị đoán là nhiễu cuối sách. Mã không thể chứng minh những nội dung đó đáng bỏ.

### 2.2 Đầu vào và đầu ra của lời gọi Foundation tăng tuyến tính theo số chương

`ReverseFoundation` vừa hiểu cả sách vừa sinh đại cương mọi chương: đầu vào chứa toàn bộ chính văn, đầu ra chứa cấu trúc chi tiết từng chương. 54 chương đã có thể cắt cụt JSON; tăng `max_tokens` chỉ đẩy điểm thất bại sang sách dài hơn.

### 2.3 Trạng thái chính thức đã bị sửa trước khi thất bại

Foundation và chương được phát hành vừa phân tích vừa ghi. Khi bước sau thất bại, người dùng nhận một trạng thái sách chính thức nửa đã nhập nửa chưa phân tích. `from=N` cũ chỉ giả định người dùng biết khôi phục từ đâu, không chứng minh được tệp nguồn, kết quả chia và các chương đã có còn nhất quán.

### 2.4 Nhiều kết luận ngữ nghĩa bị viết cứng

Phương án cũ còn cố định:

- chính văn nhập chỉ có thể là một tập;
- chỉ được chia thành 1–3 cung;
- chọn short/mid/long theo ngưỡng 25/80 của số chương đã nhập;
- thiên về ép tạo `open_threads` để được viết tiếp;
- mỗi chương phải có nhân vật, số sự kiện cố định và loại móc câu cố định.

Đây đều không phải sự kiện chứng minh được một cách máy móc từ định dạng tệp; phải do mô hình phán đoán theo chính văn, hoặc do người dùng nói rõ ý định.

## 3. Mục tiêu và phi mục tiêu

### 3.1 Mục tiêu

1. **Hiểu được định dạng mở**: không yêu cầu người dùng sửa tiểu thuyết theo định dạng tiêu đề tích hợp, cũng không yêu cầu viết regex.
2. **Toàn văn có nơi có chốn**: mọi đoạn văn bản nguồn không rỗng phải thuộc về một chương hoặc vùng phụ rõ ràng, cấm mất im lặng.
3. **Quy mô kiểm soát được**: không còn một lời gọi đọc cả sách và xuất mọi đối tượng chương; chia đoạn, lô chương theo hai ngân sách và tổng hợp theo khoảng đều có biên đầu vào/đầu ra cục bộ, đầu ra toàn cục chỉ tăng theo độ phức tạp ngữ nghĩa thật như nhân vật, tập, cung.
4. **Thất bại không làm bẩn**: trước khi phân tích ngữ nghĩa và kiểm Foundation xong, không ghi trạng thái sáng tác chính thức.
5. **Khôi phục chính xác**: khôi phục dựa vào snapshot nguồn và `InputDigest` của sản phẩm, không dựa `from=N` hay trí nhớ người dùng.
6. **Lợi ích mô hình đi thẳng tới đích**: mô hình mạnh hơn cải thiện trực tiếp nhận diện ranh giới, trích sự kiện, phân tập cung và phán đoán viết tiếp mà không phải thêm luật Go.
7. **Tái dùng ngữ nghĩa commit chính thức**: phát hành chương tiếp tục dùng PendingCommit, checkpoint và lũy đẳng theo digest của `commit_chapter`.
8. **Quan sát đầy đủ**: tiến độ, danh tính mô hình, lượng dùng, phản hồi thất bại thô và lỗi cuối đều có nơi ghi rõ ràng.
9. **Tương tác và tự động cùng tồn tại**: mặc định để người dùng xác nhận ranh giới ngữ nghĩa rủi ro cao, đồng thời cung cấp ủy quyền tường minh khi không người trông; đường tự động không dựa vào đoán im lặng.

### 3.2 Phi mục tiêu

- Không dựng Coordinator hay vòng lặp Agent chung.
- Không dựng framework Workflow/PolicyEngine/đồ thị nhiệm vụ chung.
- Không tự sửa hay viết lại nguyên văn của người dùng.
- Không làm cơ sở dữ liệu, truy hồi vector hay song song phân tán cho việc nhập.
- Không hỗ trợ gộp mờ một tiểu thuyết khác vào sách đã có.
- Không triển khai di chuyển trạng thái `from=N` cũ hay tương thích song song hai đường.
- Không mở rộng EPUB/PDF trong RFC này; bản đầu chỉ nhận txt/md, tầng đọc giữ cục bộ, sau này thay được mà không đổi hợp đồng phía sau.

## 4. Ranh giới trách nhiệm

| Câu hỏi | Thuộc về | Lý do |
|---|---|---|
| Giải mã byte, chuẩn hóa xuống dòng | Go | Định dạng tệp và chuyển đổi tính xác định |
| Vị trí nguồn nào là tiêu đề chương, tiêu đề tập hay văn bản phụ | LLM | Ngữ nghĩa mở, không liệt kê vét cạn được |
| Tiêu đề ứng với vị trí nguồn ổn định nào | Go | SourceUnit, neo nguyên văn và dải byte kiểm chứng máy móc được |
| Chương nào xảy ra chuyện gì | LLM | Hiểu ngữ nghĩa văn chương |
| Nhân vật, quy tắc thế giới, phục bút và quan hệ quy nạp thế nào | LLM | Quy nạp ngữ nghĩa xuyên chương |
| Biên tập/cung, truyện đã khép chưa, cấp lập kế hoạch | LLM | Tùy hình thái tự sự, không tùy ngưỡng cố định |
| Dải chương có tăng dần, không chồng, phủ hết không | Go | Bất biến chứng minh được |
| Kiểu JSON, enum đóng, số chương tham chiếu có hợp lệ không | Go | Hợp đồng có kiểu |
| Có được tái dùng phân tích đã có không | Host/Workspace | Đầu vào ngữ nghĩa thật tái dựng được cùng `InputDigest` mới được tái dùng |
| Khi nào ghi trạng thái sách chính thức | Host/Store | Giao thức phát hành và khôi phục crash |
| Có được ủy quyền tiếp tục theo cách chia hiện tại không | Người dùng/Intent | Xác nhận tương tác hoặc `--yes` tường minh, mã không lén trả lời thay |

Lời gọi LLM ở đây không phải mặt điều khiển Arbiter, cũng không phải vòng sáng tác Worker. Chúng là các **hàm ngữ nghĩa** có biên rõ: sự kiện có kiểu vào, kết quả ngữ nghĩa có kiểu ra, Host kiểm tra rồi thực thi.

## 5. Kiến trúc tổng thể

```text
[TUI / Headless]
       │ /import <path> / tự ủy quyền / xác nhận / hủy
[Host]
       │ độc chiếm vòng đời nhập, sự kiện, runtime mô hình
[imp.Runner]
       ├── LoadState → NextAction (chỉ suy từ sự kiện trong workspace)
       ├── Source     đọc, giải mã, chuẩn hóa, snapshot
       ├── Segment    chiếu cấu trúc → LLM nhận diện ranh giới → kiểm độ phủ
       ├── Analyze    lô liên tiếp theo hai ngân sách → tạm lưu sự kiện từng chương
       ├── Synthesize quy nạp phân tầng → BookSynthesis
       ├── Validate   lắp ráp và xác minh Foundation trọn vẹn
       └── Publish    Foundation chính thức → commit_chapter
               │
[workspace meta/import]        [Store chính thức]
snapshot nguồn/cách chia/      Progress/Checkpoint/Artifact/PendingCommit
phân tích/kết quả tổng hợp
```

Runner là bộ điều phối giai đoạn xác định bình thường, không có quyền quyết định tự do. Mỗi lần nó chỉ thực hiện một hành động do `NextAction` suy ra, xong thì đọc lại sự kiện.

## 6. Workspace và suy trạng thái

Sự kiện trong quá trình nhập nằm dưới thư mục sách:

```text
meta/import/
├── manifest.json
├── intent.json
├── source.txt
├── guidance.txt          # khi có: hướng dẫn chia bằng ngôn ngữ tự nhiên của người dùng (--guide), là đầu vào ngữ nghĩa của segmentation
├── segmentation.json
├── confirmation.json
├── analyses/
│   ├── 000001.json
│   ├── 000002.json
│   └── ...
├── range-digests/
│   ├── 000001-000050.json
│   └── ...
├── synthesis.json
├── story-resolution.json
└── failures/
    ├── last.json
    └── last-response.txt
```

Bản đầu giữ lại workspace. Nó vừa là căn cứ khôi phục, vừa là hồ sơ kiểm toán việc nhập; không thêm cơ chế tự dọn hay lưu trữ lịch sử.

`intent.json` lưu ủy quyền tường minh của người dùng lúc khởi động nhập (tự xác nhận, chọn trước trạng thái truyện uncertain, có bỏ Hold hoàn thành không). Đây là ý định người dùng vẫn phải tuân sau khôi phục, không phải trạng thái giai đoạn đoán được từ sản phẩm; tạo xong thì Runner không lặng lẽ sửa.

### 6.1 Manifest

```go
type ImportManifest struct {
	Version          int    `json:"version"`
	SourceName       string `json:"source_name"`
	RawSHA256        string `json:"raw_sha256"`
	NormalizedSHA256 string `json:"normalized_sha256"`
	Encoding         string `json:"encoding"`
	SizeBytes        int64  `json:"size_bytes"`
	CreatedAt        string `json:"created_at"`
}

type ImportIntent struct {
	Version             int    `json:"version"`
	AutoConfirm         bool   `json:"auto_confirm,omitempty"`
	StoryResolution     string `json:"story_resolution,omitempty"` // open / closed
	ContinueAfterImport bool   `json:"continue_after_import,omitempty"`
}
```

- `source.txt` là snapshot cục bộ sau chuẩn hóa, khôi phục không còn phụ thuộc đường dẫn gốc còn tồn tại;
- Manifest không lưu đường dẫn nguồn tuyệt đối, tránh lộ thư mục máy và loại bỏ vấn đề khôi phục do di chuyển tệp;
- Intent chỉ nhận giá trị trong tập đóng, lưu chính xác ủy quyền trong lệnh khởi động; khi khôi phục không suy ngược ý định cũ từ advance mode hiện tại;
- phiên bản schema không khớp thì yêu cầu tường minh dùng phiên bản khớp để tiếp tục hoặc nhập lại, không đoán cách di chuyển.

Khi tạo lần đầu, ghi đủ và kiểm manifest, intent, source trong thư mục tạm cùng cấp, rồi đổi tên thư mục để phát hành thành `meta/import/`; `meta/import/` chưa tồn tại thì không tính là workspace đang hoạt động. Nhờ vậy bộ ba ban đầu không đi vào `NextAction` ở dạng khởi tạo nửa vời, cũng không cần thêm `stage=initializing` cho quá trình tạo. Lúc khởi động phát hiện thư mục khởi tạo còn sót thì nhắc tường minh và giữ thông tin chẩn đoán, không tự coi là workspace thành công, cũng không lặng lẽ xóa.

### 6.2 Không lưu enum giai đoạn dễ trôi

Trạng thái bền không ghi trường điều khiển kiểu `stage=analyzing`, `current=37`. Hành động kế được suy từ sản phẩm:

```text
không có manifest/intent/source              → ingest
không có segmentation                        → segment
không có confirmation khớp tóm lược đầu vào segmentation → await_confirmation / auto_confirm
có phân tích chương thiếu hoặc tóm lược đầu vào không khớp → analyze_first_missing
thiếu RangeDigest hoặc synthesis khớp đầu vào → synthesize_first_missing
story_status=uncertain và không có lựa chọn khớp của người dùng → await_story_resolution
sản phẩm chính thức không khớp synthesis     → publish
toàn bộ sản phẩm chính thức nhất quán        → done
```

`Stage` trong sự kiện chỉ để hiển thị UI, không phải nguồn sự kiện khôi phục.

### 6.3 Danh tính sản phẩm thống nhất

Không làm đồ thị phụ thuộc. Mỗi sản phẩm ngữ nghĩa trong workspace dùng chung một quy tắc danh tính:

```go
type Artifact[T any] struct {
	SchemaVersion int    `json:"schema_version"`
	InputDigest   string `json:"input_digest"`
	Payload       T      `json:"payload"`
}
```

`InputDigest` phủ toàn bộ **đầu vào ngữ nghĩa** mà hành động đó thực sự tiêu thụ, mã hóa theo thứ tự cố định rồi tính:

- segmentation: nội dung nguồn đã chuẩn hóa, hình chiếu SourceUnit, hướng dẫn người dùng và phiên bản prompt/schema phân đoạn;
- confirmation: nội dung segmentation và cách xác nhận;
- phân tích chương: dải chương của lô cùng chính văn, ledger liên tục trước khi vào lô, phiên bản prompt/schema và hướng dẫn người dùng;
- RangeDigest/BookSynthesis: nội dung phân tích hoặc digest tầng dưới theo thứ tự mà nó tiêu thụ, phiên bản prompt/schema tổng hợp;
- story resolution: nội dung synthesis và lựa chọn của người dùng;
- phát hành: nội dung chuẩn tắc hóa của đối tượng miền chờ phát hành.

Sự kiện thực thi như provider/model, usage, thinking ghi vào provenance/session, không vì đổi cấu hình mô hình mà tự làm mất hiệu lực phân tích đã thành công; người dùng muốn phân tích lại thì xóa tường minh sản phẩm tương ứng. Việc tái dùng cache chỉ xét hành động hiện tại có tái dựng được cùng `InputDigest` không.

`NextAction` đi theo đường ống tuyến tính cố định, tìm sản phẩm đầu tiên bị thiếu, parse lỗi hoặc `InputDigest` không khớp. Chia lại, sửa hướng dẫn hoặc đổi sự kiện thượng nguồn thì hạ nguồn tự lệch; không viết quy tắc vô hiệu kiểu "khi cách chia đổi thì xóa tay các tệp nào".

Lúc phát hành, so từng mục giữa sản phẩm chính thức và kết quả tổng hợp; giống thì lũy đẳng bỏ qua, khác thì báo xung đột, không ghi đè theo phỏng đoán. Vì thế xóa `ResumeFrom`. Khôi phục chỉ cần chạy lại `/import`; Runner sẽ tiếp từ sự kiện thiếu đầu tiên.

## 7. Đọc tệp nguồn

### 7.1 Giải mã

Bản đầu hỗ trợ:

- UTF-8 / UTF-8 BOM;
- GB18030 (phủ văn bản tiểu thuyết GBK thông dụng).

Kết quả giải mã phải trả về encoding đã chọn, ghi vào Manifest và sự kiện tiến độ. Không được giấu "thử GB18030" thành dự phòng im lặng. Không giải mã đáng tin được hoặc xuất hiện ký tự thay thế không chấp nhận được thì thất bại ngay, lỗi kèm kết quả dò.

### 7.2 Chuẩn hóa

Chỉ làm các chuyển đổi không đổi nội dung văn chương:

- bỏ BOM;
- CRLF/CR thống nhất thành LF;
- giữ dòng trống, thụt lề, dòng tiêu đề và ký tự chính văn;
- không xóa văn bản đầu, chương rỗng, quảng cáo, thông tin bản quyền hay cái gọi là nhiễu cuối sách.

Mọi quyết định loại trừ để cho kết quả ngữ nghĩa phân đoạn và hiển thị trong bản xem trước.

### 7.3 Tọa độ ổn định

Văn bản chuẩn hóa được lập thành một bảng `SourceUnit` thống nhất:

```go
type SourceUnit struct {
	ID        string // L1257; dòng vượt ngân sách tách thành L1257.1, L1257.2
	Line      int
	Part      int
	StartByte int
	EndByte   int
	Text      string
}
```

- `ID` chỉ để hiển thị và cho mô hình tham chiếu; mọi phán đoán thứ tự, bao hàm và tăng dần đều so theo bộ số `(Line, Part)`, cấm so chuỗi ID theo từ điển (`"L900"` theo từ điển lớn hơn `"L1000"`); JSON chiếu giữ id dạng chuỗi, phía Go parse thành `(Line, Part)` rồi mới so;
- dòng bình thường ứng một unit, đường thường gặp vẫn là tọa độ số dòng trực quan;
- khi một dòng vượt ngân sách chiếu cấu trúc, Go chỉ sinh nhiều **unit ảo** ở biên ký tự UTF-8;
- mảnh ảo không ghi ngược vào `source.txt`, không chèn ngắt dòng mềm, không đổi bất kỳ ký tự nguồn nào;
- khi trong cùng một unit có ranh giới, mô hình trả về unit ID cùng một đoạn neo nguyên văn chép từng chữ; Go yêu cầu neo duy nhất trong unit đó rồi ánh xạ thành vị trí byte chính xác;
- neo không tồn tại hoặc không duy nhất thì phản hồi lỗi cụ thể cho mô hình, cấm đoán offset, cắt văn bản hay yêu cầu người dùng sửa bản gốc trước.

Vì vậy văn bản phân chương thông thường giữ mô hình số dòng, còn cả đoạn không xuống dòng, nhiều chương trên một dòng hay dòng dài bất thường cũng được xử lý bằng cùng một kiểu tọa độ.

## 8. Chia ngữ nghĩa

### 8.1 Chiếu cấu trúc

Mô hình thấy hình chiếu cấu trúc chia khối theo ngân sách ngữ cảnh:

```json
{
  "owned_units": {"start": "L1200", "end": "L1800"},
  "context_units": {"start": "L1180", "end": "L1820"},
  "units": [
    {"id": "L1200", "line": 1200, "text": "Gió thổi từ ngoài cổng thành vào.", "blank_before": true},
    {"id": "L1257", "line": 1257, "text": "Quyển hai · Bắc Cảnh", "blank_before": true, "blank_after": true}
  ],
  "user_guidance": ""
}
```

Vùng ngữ cảnh có thể chồng nhau, nhưng mỗi lần gọi chỉ được trả kết quả cho `owned_units`, nên không có chuyện các khối chồng nhau bỏ phiếu hay gộp xung đột. Kỷ luật tọa độ do Go thực thi (chỉnh 2026-07-16): ranh giới mô hình trả trong vùng ngữ cảnh không kích hoạt hỏi lại ngữ nghĩa — ranh giới đó thuộc khối kề (khối ấy sẽ báo lại trong vùng owned của nó), mã cắt thẳng và hiển thị giải thích; hỏi lại ngữ nghĩa chỉ dành cho thất bại ngữ nghĩa thật (ID ảo giác ngoài hình chiếu, kind không hợp lệ...). Hành vi cũ hỏi lại vì phản hồi vượt biên, mô hình yếu thường đốt sạch cả 3 lần thử và kéo sập cả khối.

Kích thước khối tính theo context window của mô hình architect hiện tại cùng ngân sách dự trữ, không cắt theo số dòng hay số chương cố định. Ngữ cảnh mô hình mở rộng thì số lần gọi tự giảm. Ngân sách lập kế hoạch không dùng hết 100% (chỉnh 2026-07-16): chính văn owned chỉ là một phần request, khi lập kế hoạch trừ đi độ dài thực của system prompt và hướng dẫn, rồi nhân 3/4 để tính việc bao bọc JSON của hình chiếu phình to; vùng ngữ cảnh còn có giới hạn byte riêng (chunkBytes/8, tối thiểu 4096), chặn mảnh ảo của dòng siêu dài nuốt ngân sách đầu vào. Phía đầu ra dự phòng đối xứng: JSON ranh giới của một khối bị cắt cụt vì độ dài (nhiều chương ngắn) thì chia đôi khối và thử đệ quy — nửa khối có đường cache riêng, kết quả thử lại không phải trả tiền lại; cắt cụt ở mức unit mới là thật sự thiếu dung lượng.

Quyết định ranh giới của mỗi khối được ghi đĩa thành sản phẩm (`segment-chunks/chunk-*.json`, danh tính = danh tính phân đoạn + MaxUnitBytes + dải owned của khối — bảng unit được xác định duy nhất bởi "nguồn đã chuẩn hóa + MaxUnitBytes", đổi bậc làm đổi cách chẻ dòng siêu dài thì cache tự lệch, không tái dùng ranh giới cũ bị lệch chỗ); khối nào thất bại hoặc gián đoạn thì chạy lại các khối đã xong không tốn lần gọi nào — cùng triết lý với analyze từng chương và synthesize từng khoảng; segmentation cuối ghi đĩa xong thì xóa cache cấp khối. Khi bước hợp nhất cuối (resolve) thất bại cũng xóa cache khối và ghi snapshot quyết định vào `failures/`: lúc này digest của cache luôn khớp, giữ lại sẽ khiến lần chạy lại đọc lại đúng bộ ranh giới đó với không lời gọi nào, tái hiện một cách tất định cùng thất bại. Ranh giới chương có chính văn rỗng (nguồn truyện mạng thật hay có tiêu đề giữ chỗ "chương đã khóa/trả phí") không làm thất bại toàn bộ: gộp vào đoạn trước (không mất chữ nào), ghi vào `Segmentation.Notes` để bản xem trước xác nhận trình bày, người không đồng ý có thể phân xử bằng `--guide`.

### 8.2 Đầu ra của mô hình

```go
type BoundaryDecision struct {
	UnitID    string   `json:"unit_id"`
	Anchor    string   `json:"anchor,omitempty"`
	Kind      string   `json:"kind"` // chapter / group / front_matter / back_matter
	Title     string   `json:"title,omitempty"`
	Uncertain bool     `json:"uncertain,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}
```

- `chapter` là đơn vị chính văn commit được, gồm cả phán đoán ngữ nghĩa việc lời tựa, mở màn, ngoại truyện có tính là chương không;
- `group` là bằng chứng cấu trúc tầng trên như tập, bộ, phần, không coi trực tiếp là chương;
- `front_matter` / `back_matter` đánh dấu vùng phụ rõ ràng không vào chính văn chương;
- `anchor` phải chép từng chữ từ unit tương ứng; ranh giới nằm ở đầu unit thì có thể bỏ;
- `uncertain` chỉ dùng cho gợi ý trong bản xem trước, mã không đặt ngưỡng độ tin cậy.

Không để mô hình sinh regex. Regex vẫn ép ngữ nghĩa mở về cú pháp hữu hạn, kéo theo giả định về escape, khớp cục bộ và định dạng thống nhất.

### 8.3 Kiểm tra của mã

Go chỉ kiểm:

1. mọi unit ID tồn tại và nằm trong hình chiếu của lời gọi (owned + vùng ngữ cảnh; ngoài hình chiếu là ảo giác, hỏi lại kèm phản hồi);
2. ranh giới trong vùng owned có kind thuộc tập đóng, anchor không rỗng duy nhất trong unit tương ứng và ánh xạ được tới biên byte UTF-8, cùng vị trí không xung đột ngữ nghĩa (kind/tiêu đề khác nhau thì Go không phân xử giữ cái nào, giao mô hình bằng cách hỏi lại; bản trùng hoàn toàn là dư thừa máy móc, cho qua rồi khử trùng lặng lẽ), khối đầu phải có ranh giới chặn được điểm bắt đầu văn bản (mở đầu có phải lời nói đầu không do mô hình phán, Go không trả lời thay) — tất cả kiểm ngay trong lúc gọi (chỉnh 2026-07-16): giá trị xấu vào cache khối rồi đến cuối mới phát hiện thì digest luôn khớp, khiến thất bại tái hiện tất định; ranh giới vùng ngữ cảnh đằng nào cũng bị cắt nên không hỏi lại vì nó;
2a. **Đối chiếu lại tiêu đề** (chỉnh 2026-07-16, seg-v2): title của ranh giới chapter/group sau khi chuẩn hóa (bỏ khoảng trắng) phải thực sự tồn tại trong nguyên văn unit ranh giới, nếu không thì hỏi lại ngay trong lúc gọi — đo thực tế một nguồn cào theo trang: 157 chương thì 67 chương là ranh giới và tiêu đề mô hình bịa trên phần chính văn tiếp nối giữa chương (mơ hồ kỷ luật phủ ép mỗi khối đặt ranh giới ở đầu), tất cả bị bước đối chiếu sự kiện này chặn được. Quyền cân nhắc ngữ nghĩa vẫn thuộc mô hình: nguồn thật sự không có quy ước tiêu đề thì đặt `uncertain=true` để giữ tiêu đề quy nạp (bản xem trước đánh dấu nghi ngờ); tiêu đề mô tả của front/back matter rủi ro thấp, không đối chiếu. prompt cũng siết đồng bộ: ranh giới chỉ đặt tại chỗ phân cách cấu trúc thật, khi đầu khối là chính văn kéo dài của chương trước thì trả boundaries rỗng là đầu ra đúng (trừ việc phủ đầu khối đầu tiên);
3. thứ tự và trùng lặp ranh giới do Go sửa tất định chứ không bác (chỉnh 2026-07-16): sắp xếp ổn định theo byte đã giải để khôi phục thứ tự thật — thứ tự giữa các khối được bảo đảm bởi vùng owned không chồng nhau, loạn thứ tự chỉ xảy ra trong khối, sắp xếp không mất thông tin; trùng cùng byte thì giữ cái xuất hiện trước và ghi vào `Notes`. Hành vi cũ yêu cầu tăng nghiêm ngặt nếu không thì thất bại toàn bộ, thực tế 319 ranh giới thua vì 1 chỗ đảo ngược trong khối, và cache khối khiến thất bại đó tái hiện tất định. Phán đoán thứ tự luôn theo giá trị số `(Line, Part)`, không so ID theo từ điển;
4. mỗi chương đầu ra có dải chính văn không rỗng (tiêu đề giữ chỗ chính văn rỗng gộp vào đoạn trước, xem §8.1);
5. mọi văn bản nguồn không rỗng thuộc đúng một chương, một tiêu đề group hoặc front/back matter rõ ràng (văn bản không rỗng chưa được quy thuộc ở đầu — giới thiệu/quảng cáo đầu sách bị sót ranh giới — được Go gom tất định thành front_matter và ghi `Notes` cho bản xem trước xác nhận, không bác ở cuối);
5a. chương trùng tên (tiêu đề giống nhau sau khi bỏ khoảng trắng) ghi vào `Notes` để người kiểm (chỉnh 2026-07-16) — nguồn có quy ước tiêu đề thì tên chương không nên lặp, lặp là tín hiệu tất định "một chương bị cắt nhầm"; có gộp không thì Go không phân xử, Notes không rỗng là chặn `--yes`;
6. không có dải chồng lấn, vượt biên hay chưa quy thuộc;
7. group không bị đếm nhầm vào tổng số chương.

"L1257 về ngữ nghĩa có phải tiêu đề chương không" thì Go không phán lại.

### 8.4 Người dùng xác nhận

Ở chế độ tương tác, trước khi xác nhận không gọi phân tích chương và không ghi Store chính thức. Bản xem trước tối thiểu hiển thị:

- số tập/group và số chương;
- toàn bộ tiêu đề chương, cuộn xem được;
- dải và tóm tắt của văn bản phụ đầu/cuối;
- chương rỗng, chương dài bất thường và ranh giới mô hình đánh dấu uncertain;
- dòng đầu/cuối mỗi chương để người dùng đối chiếu bản gốc.

Người dùng có thể:

- xác nhận (nhấn `y` trong panel xem trước của TUI, bên trong chạy lại với AcceptSegmentation; cho qua một lần cách chia hiện tại, không ghi vào intent, confirmation ghi `method=user_confirmed`);
- nhập giải thích bằng ngôn ngữ tự nhiên rồi nhận diện lại, ví dụ `/import --guide=Khúc chen · X cũng là chương riêng`;
- hủy và giữ workspace (Esc).

`/import <path> --yes` là ủy quyền tường minh khi không người trông: Runner sau khi kiểm độ phủ đạt thì ghi cùng loại sản phẩm confirmation, ghi `method=auto_authorized`, rồi tiếp tục phân tích. `--yes` dù có ranh giới uncertain cũng nghĩa là người dùng chọn tin cách chia này, nhưng uncertain vẫn được giữ trong sản phẩm và log. **Ngoại lệ (chỉnh 2026-07-16)**: khi cách chia có ghi chú dung lỗi (`Notes` không rỗng — đã hấp thụ chương rỗng, vớt phần đầu, khử trùng lặp) thì `--yes` không tự cho qua, vẫn dừng ở bản xem trước để xác nhận — cấu trúc đã bị viết lại một cách tất định, ủy quyền mù không xem trước không nên nuốt mất; `y` sau khi đã xem (AcceptSegmentation) không bị giới hạn này.

`--yes` chỉ bỏ qua xác nhận cách chia, không quyết định thay người dùng `story_status=uncertain`, cũng không bỏ Hold hoàn thành nhập. Người dùng không phải viết regex hay điền tay `from=N`.

## 9. Trích sự kiện từng chương theo lô liên tiếp

Sau khi xác nhận, từ phân tích còn thiếu đầu tiên, gộp các chương liên tiếp thành lô theo **hai ngân sách đầu vào và đầu ra** của mô hình hiện tại. Bản đầu chạy tuần tự giữa các lô, không song song giữa các cửa sổ: ID phục bút, biệt danh nhân vật và biến đổi trạng thái có thứ tự thời gian, ledger gọn do lô trước sinh ra là đầu vào của lô sau.

Tuần tự chỉ ràng buộc chiến lược thực thi của bản đầu, không phải giới hạn kiến trúc vĩnh viễn; sản phẩm phân tích vẫn ghi đĩa độc lập theo chương, sau này có bằng chứng quy nạp song song giữ được chất lượng ngữ nghĩa thì chỉ cần thay bộ điều phối lô.

### 9.1 Đầu ra theo lô, sản phẩm theo chương

Bỏ envelope trộn `=== TAG ===`. Mỗi lần gọi trả về một đối tượng lô có cấu trúc, mỗi phần tử mảng vẫn là sự kiện của một chương:

```go
type ImportedChapterFacts struct {
	Chapter             int                        `json:"chapter"`
	Title               string                     `json:"title"`
	Summary             string                     `json:"summary"`
	KeyEvents           []string                   `json:"key_events"`
	CoreEvent           string                     `json:"core_event"`
	Hook                string                     `json:"hook"`
	Scenes              []string                   `json:"scenes"`
	Characters          []string                   `json:"characters"`
	CharacterEvidence   []ImportedCharacterFact    `json:"character_evidence,omitempty"`
	WorldEvidence       []ImportedWorldFact        `json:"world_evidence,omitempty"`
	TimelineEvents      []domain.TimelineEvent      `json:"timeline_events,omitempty"`
	ForeshadowUpdates   []domain.ForeshadowUpdate  `json:"foreshadow_updates,omitempty"`
	RelationshipChanges []domain.RelationshipEntry `json:"relationship_changes,omitempty"`
	StateChanges        []domain.StateChange       `json:"state_changes,omitempty"`
	HookType            string                     `json:"hook_type"`
	DominantStrand      string                     `json:"dominant_strand"`
}

type AnalysisBatchResult struct {
	Chapters []ImportedChapterFacts `json:"chapters"`
}

type ChapterAnalysisPayload struct {
	BatchStart int                  `json:"batch_start"`
	BatchEnd   int                  `json:"batch_end"`
	Facts      ImportedChapterFacts `json:"facts"`
}
```

Mỗi `analyses/NNNNNN.json` là một `Artifact[ChapterAnalysisPayload]`. Các chương ghi đĩa cùng một lô có cùng `BatchStart/BatchEnd`; `InputDigest` của chúng **gắn theo từng chương**: danh tính phân đoạn (`InputDigest` của sản phẩm segmentation) + phiên bản prompt/schema + số chương + chính văn chương đó. Gắn theo chương chứ không theo cách chia lô là vì biên lô thay đổi theo năng lực vào/ra của mô hình (đổi mô hình mạnh hơn thì lô tự to ra); nếu đưa cách chia lô vào danh tính thì sau khi đổi mô hình, phân tích đã thành công sẽ lệch toàn bộ, buộc phải tính lại và tính tiền lần nữa. Gắn danh tính phân đoạn thì bảo đảm "chia lại, đổi phiên bản prompt/schema, đổi nguồn" khiến phân tích hạ nguồn tự lệch, còn đổi mô hình đơn thuần không bị vạ lây — đúng ngữ nghĩa vô hiệu mà khôi phục thật sự cần.

`ImportedCharacterFact` và `ImportedWorldFact` là các quan sát gọn để tổng hợp cả sách, không ghi thẳng thành nhân vật hay quy tắc thế giới chính thức. Chúng mang tối thiểu số chương để kết quả tổng hợp có nguồn ổn định.

### 9.2 Gộp lô theo hai ngân sách

Lập lô phải đồng thời thỏa:

```text
đầu vào dự kiến + system/prompt/ledger + dự trữ suy luận + đầu ra thấy được dự kiến ≤ context window
đầu ra thấy được dự kiến ≤ giới hạn completion khả dụng của provider/model
```

- ước lượng đầu vào phủ tiêu đề, chính văn từng chương và ledger trước lô;
- ước lượng đầu ra gồm phần chi phí cấu trúc cố định của schema analyzer cộng dự trữ sự kiện bảo thủ cho mỗi chương, chỉ quyết định lần này nạp bao nhiêu chương, không cắt bất kỳ trường nào;
- với mô hình mà reasoning token và JSON thấy được dùng chung ngân sách completion, phải trừ dự trữ suy luận trước;
- năng lực đầu ra của provider/model càng mạnh thì lô tự nhiên càng lớn; không được viết quy tắc cố định "mỗi lô 10/20 chương";
- khi riêng đầu vào một chương không lọt context, hoặc đầu ra cấu trúc tối thiểu của một chương không lọt completion, báo tường minh chương đó và dung lượng mô hình, không cắt chính văn hay giả thành công bằng bản rút gọn.

Do đó tổng số chương tăng chỉ tăng số lô, không còn khiến bất kỳ một phản hồi nào tăng vô hạn theo quy mô cả sách; đồng thời không chuyển #83 từ mức cả sách sang mức lô không bị ràng buộc đầu ra.

### 9.3 Ngữ cảnh của lô

Một lần gọi lô chỉ gồm:

- nguyên văn và tiêu đề của dải chương liên tiếp hiện tại;
- bảng biệt danh nhân vật gọn dẫn xuất từ các chương trước;
- ID phục bút đang hoạt động cùng trạng thái một câu;
- tóm tắt trạng thái gần nhất cần thiết.

Mô hình xử lý các chương trong lô theo thứ tự mảng, có thể nối tiếp biệt danh, phục bút và trạng thái ngay trong lô; hết lô, Go cập nhật ledger gọn theo thứ tự sự kiện đã xác minh. Nó không phụ thuộc Premise toàn sách chưa sinh, cũng không đọc lại toàn bộ phần trước. Sự kiện chương là đầu vào của Foundation, không quay ngược lại tạo phụ thuộc vòng.

### 9.4 Kiểm phản hồi đầy đủ

Mã kiểm cấu trúc, miền giá trị và tham chiếu theo hai tầng, không viết cứng chất lượng văn chương:

- cấp lô: mảng chapters liên tục theo số chương kỳ vọng, không trùng, không khuyết; dải lô, `InputDigest` và schema version khớp;
- cấp chương: chapter/title khớp phần đã chia từ nguồn, summary/core_event không rỗng, các trường tập đóng chính thức của domain như hook type, strand hợp lệ, kiểu trường của dòng thời gian, phục bút và biến đổi trạng thái hợp lệ.

Mã không yêu cầu "phải có 3–6 sự kiện", "phải có nhân vật xuất hiện", "phải có ba cảnh". Chương yên tĩnh, thư từ, chương tả cảnh hay chương nhân vật vô danh đều là hình thái văn chương hợp lệ.

Phản hồi đầy đủ mà có lỗi JSON hoặc lỗi kiểm ngữ nghĩa thì không commit chương mới nào trong đó; phản hồi lỗi cụ thể cho cùng mô hình, đi theo retry tầng đầu ra ở §13.3. Mô hình có thể viết lại các đối tượng phía trước khi sửa, nên lỗi kiểm thông thường không được tự ý lưu một phần mảng.

### 9.5 Tiền tố liên tiếp khi bị cắt vì độ dài

> Định vị khi triển khai: mục này là **tối ưu token trên đường lỗi**, không phải chỗ dựa cho tính đúng khi khôi phục. v1 (Giai đoạn ba) cắt cụt là "thất bại + thu nhỏ rồi gộp lại lô", bản thân đã đúng và khôi phục được; vớt tiền tố liên tiếp làm ở giai đoạn con độc lập (Giai đoạn ba·bổ sung), bật tắt và nghiệm thu riêng được.

Chỉ khi phản hồi được đánh dấu rõ `StopReasonLength` và trả về phần văn bản parse được, mới được phép lưu **tiền tố hợp lệ liên tiếp dài nhất** từ phản hồi lỗi:

1. dùng JSON decoder dạng luồng đi vào mảng `chapters` cấp cao nhất;
2. đọc lần lượt từng đối tượng JSON đã đóng hoàn chỉnh từ chương đầu của lô;
3. mỗi đối tượng qua kiểm tra cấp chương ở §9.4 một cách độc lập, và khi cùng các đối tượng trước tạo thành chuỗi liên tiếp từ chương đầu lô thì lập tức ghi nguyên tử sản phẩm phân tích chương tương ứng;
4. gặp đối tượng chưa hoàn chỉnh, không hợp lệ, nhảy số hay trùng đầu tiên thì dừng ngay, các byte sau đó tuyệt đối không diễn giải;
5. cấm bù ngoặc, viết tiếp nửa JSON, đoán trường thiếu hay vớt đối tượng không liên tiếp từ vị trí sau;
6. phản hồi thô, StopReason, dải tiền tố đã lưu và chương lỗi đầu tiên đều ghi vào failure artifact, sự kiện và log;
7. `NextAction` lập lại lô từ phân tích còn thiếu đầu tiên, không làm lại tiền tố hợp lệ đã commit.

typed-call phải ghi nhận lần này có lấy được phần văn bản dùng được không: chế độ cấu trúc không streaming như JSON Schema có thể không đưa ra tiền tố parse được khi dừng vì độ dài. Nếu provider không trả văn bản một phần, không chứng minh được rõ ràng là cắt vì độ dài, hoặc không đối tượng hợp lệ nào hoàn thành, thì không lưu gì, phát sự kiện/log `prefix_salvage=unavailable` và lùi về "thất bại + thu nhỏ rồi gộp lại lô" chứ không im lặng quay không. Lô một chương vẫn bị cắt cụt thì báo thẳng là năng lực đầu ra của mô hình không đủ, không lặp thu nhỏ hay tạo sự kiện rỗng.

Cắt cụt vì độ dài là lỗi dung lượng, không đi vào vòng tự sửa ngữ nghĩa "phản hồi lỗi kiểm cho cùng mô hình", cũng không thử lại nguyên xi cùng lô.

### 9.6 Khôi phục

Mỗi chương phân tích thành công là ghi nguyên tử ngay vào `analyses/NNNNNN.json`. Sau crash:

- phân tích có `InputDigest` khớp được tái dùng, không tính tiền lại;
- phân tích thiếu hoặc lệch đầu tiên là điểm bắt đầu lô kế;
- sau khi đầu vào ngữ nghĩa thượng nguồn thay đổi, phân tích không tái dựng được cùng `InputDigest` tự mất hiệu lực;
- tiền tố hợp lệ liên tiếp đã commit khi bị cắt độ dài dùng đúng quy tắc khôi phục như sản phẩm hoàn thành bình thường;
- không cho người dùng vượt qua một chương lỗi để tiếp tục sinh sự kiện ngữ nghĩa không liên tục phía sau.

## 10. Tổng hợp phân tầng

### 10.1 Vì sao không thể xuất cả sách một lần nữa

Tổng hợp cả sách cần hiểu xuyên chương, nhưng không cần đọc lại toàn bộ chính văn, cũng không nên xuất đối tượng chi tiết từng chương. Sự kiện từng chương đã chứa ngữ nghĩa cấp chương; tổng hợp chỉ xử lý các sự kiện gọn này.

### 10.2 Hình dạng Map/Reduce

```text
ImportedChapterFacts × N
        ↓ chia khoảng liên tiếp theo context window hiện tại
RangeDigest × M
        ↓ quy nạp tiếp khi cần
BookSynthesis
```

Sách ngắn chứa được toàn bộ sự kiện chương trong một lần thì sinh thẳng `BookSynthesis`; sách dài mới sinh `RangeDigest`. Có phân tầng hay không quyết định máy móc theo ngân sách token, không theo ngưỡng số chương.

`RangeDigest` gồm diễn tiến cốt truyện, biến đổi nhân vật, sự kiện thế giới, phục bút đã mở/đã thu và các ranh giới cấu trúc ứng viên của dải liên tiếp đó. Kích thước đầu ra bị ràng buộc bởi một khoảng; tổng hợp cuối không xuất lại N đối tượng chi tiết chương, chỉ xuất sự kiện toàn cục và dải tập/cung.

### 10.3 Kết quả tổng hợp cuối

```go
type BookSynthesis struct {
	Title         *string                `json:"title"`    // null khi chính văn không xác nhận được, suy từ tên tệp
	Synopsis      string                 `json:"synopsis"` // giới thiệu không tiết lộ nội dung cho độc giả
	Premise       string                 `json:"premise"`
	Characters    []domain.Character     `json:"characters"`
	WorldRules    []domain.WorldRule     `json:"world_rules"`
	Structure     []ImportedVolumeRange  `json:"structure"`
	Compass       domain.StoryCompass    `json:"compass"`
	PlanningTier  domain.PlanningTier    `json:"planning_tier"`
	StoryStatus   string                 `json:"story_status"` // open / closed / uncertain
	StatusReason  string                 `json:"status_reason"`
}
```

Cấu trúc chỉ trả dải, không xuất lại mọi chương:

```go
type ImportedVolumeRange struct {
	Title string             `json:"title"`
	Theme string             `json:"theme"`
	Arcs  []ImportedArcRange `json:"arcs"`
}

type ImportedArcRange struct {
	Title        string `json:"title"`
	Goal         string `json:"goal"`
	StartChapter int    `json:"start_chapter"`
	EndChapter   int    `json:"end_chapter"`
}
```

Mô hình tự quyết số tập và số cung, có thể tham khảo tiêu đề group trong tệp nguồn, nhưng không bị ràng buộc "một tập", "1–3 cung". Go dùng title/core_event/hook/scenes của `ImportedChapterFacts` để lắp `OutlineEntry` chính thức.

### 10.4 Trạng thái truyện

Nhập chỉ tái dựng sự kiện từ chính văn, không bịa mạch dài chưa khép để Engine chạy tiếp:

- `open`: chính văn còn mục tiêu hoặc căng thẳng thật sự chưa khép, sinh Compass bình thường;
- `closed`: phát hành như tác phẩm đã hoàn thành, tập cuối đánh dấu Final; muốn viết phần tiếp thì người dùng reopen tường minh và đưa hướng mới;
- `uncertain`: yêu cầu người dùng chọn xử lý như chưa xong hay đã xong trước khi phát hành; nếu Intent đã lưu lựa chọn qua `--story=open|closed` thì dùng luôn, nếu không thì chờ tương tác. Lựa chọn được lưu thành sản phẩm `story-resolution.json` lấy synthesis hiện tại làm đầu vào.

Mã không lén đoán ý định người dùng qua việc `open_threads` có rỗng hay không.

## 11. Lắp ráp và xác minh Foundation

Mô hình xuất ngữ nghĩa tổng hợp, Go chịu trách nhiệm lắp đối tượng miền chính thức. Trước khi phát hành phải thỏa:

1. Premise có tiêu đề tên sách hợp lệ; chính văn không xác nhận được tên sách thì dùng basename của tệp nguồn và ghi nguồn là filename, không để mô hình tuyên bố đó là "tên sách thật";
2. mọi dải tập và cung liên tục theo thứ tự;
3. dải đầu bắt đầu từ chương 1, dải cuối kết thúc ở chương N;
4. mỗi chương thuộc đúng một cung;
5. sau `FlattenOutline` số chương là N, tiêu đề khớp sự kiện từng chương;
6. tên nhân vật, quy tắc thế giới và Compass thỏa ràng buộc kiểu domain hiện có;
7. PlanningTier là giá trị tập đóng hợp lệ, nhưng lý do chọn đến từ mô hình chứ không từ ngưỡng số chương;
8. trạng thái closed/open khớp với hình dạng phát hành của Final và Compass;
9. `InputDigest` của sản phẩm Synthesis tái dựng được từ tập phân tích hiện tại theo thứ tự.

Vi phạm ràng buộc cấu trúc thì phản hồi lỗi cụ thể cho mô hình sinh lại, liên tục đến khi thành công hoặc context bị hủy; không ghi đĩa bán thành phẩm.

## 12. Phát hành chính thức

### 12.1 Tiền đề phát hành

Nhập mới chỉ được vào khi:

- chưa có chương nào hoàn thành;
- không có chương đang dở hay PendingCommit;
- không có workspace nhập nguồn khác;
- Foundation chính thức rỗng, hoặc khớp hoàn toàn digest với phần workspace hiện tại đã phát hành.

Ngữ nghĩa gộp tiểu thuyết đã có với văn bản ngoài mới là không rõ, bản đầu từ chối tường minh, không đoán cách ghi đè hay nối thêm.

### 12.2 Phát hành Foundation

Phát hành theo thứ tự phụ thuộc chính thức:

```text
planning tier
→ premise
→ characters
→ world rules
→ layered outline + flat outline
→ compass
→ đối chiếu progress
```

Mỗi bước:

1. tính digest nội dung chờ phát hành;
2. sản phẩm chính thức chưa có thì ghi nguyên tử và thêm checkpoint;
3. đã có và digest trùng thì lũy đẳng bỏ qua;
4. đã có mà khác thì trả lỗi xung đột, không ghi đè.

Crash giữa chừng thì đối chiếu lại từ mục đầu, không cần giao dịch xuyên tệp hay máy trạng thái Foundation Pending.

### 12.3 Phát hành chương

Theo thứ tự chương, dùng lại quy trình sẵn có:

```text
lưu draft
→ Progress.StartChapter
→ commit_chapter(sự kiện từng chương)
```

`commit_chapter` đã có saga PendingCommit, checkpoint và kiểm lũy đẳng chương hoàn thành. Phần nhập không sao chép thêm một logic commit thứ hai.

Các cửa sổ crash:

| Cửa sổ | Hành vi khôi phục |
|---|---|
| trước draft | lưu lại cùng chính văn |
| sau draft, trước StartChapter | đối chiếu digest rồi tiếp |
| sau StartChapter, trước PendingCommit | thực hiện lại commit cùng chương |
| trong PendingCommit | saga commit sẵn có khôi phục |
| sau khi chapter complete | digest/checkpoint khớp thì bỏ qua |
| nội dung chính thức xung đột digest nguồn | dừng tường minh, báo chương xung đột |

### 12.4 Biên hoàn thành nhập

Sau khi mọi chương commit ổn định, đặt một lần `AdvanceHoldAtBoundary`, lý do ghi rõ "Đã nhập xong tiểu thuyết bên ngoài, chờ nghiệm thu rồi mới viết tiếp". Nó chỉ bảo vệ lần nhập xuyên hệ thống này, không đổi chế độ `auto/review` lâu dài của người dùng.

`--yes` chỉ ủy quyền tự chấp nhận cách chia, không ngầm bỏ Hold này. Chỉ khi người dùng đồng thời truyền `--continue` độc lập thì Runner mới không tạo Hold riêng cho nhập; sau đó vẫn theo advance mode thường: `auto` thì viết tiếp được, `review` vẫn chờ `/next`.

TUI mặc định không còn tự tiếp sức không báo trước. Người dùng kiểm Foundation và trạng thái chương rồi dùng lối tiếp tục sẵn có để khôi phục sáng tác.

**Điểm đến khi đóng panel**: lần nhập khởi từ trang chào kết thúc thành công, Esc đóng panel sẽ chạy bù một lần `Resume()` (cổng khôi phục của bootstrap chỉ chạy một lần lúc khởi động), người dùng đáp thẳng xuống bàn làm việc, bị Hold hoàn thành nhập chặn ở biên chương kế để nghiệm thu — thay vì ở lại trang chào nơi lỡ nhấn Enter là "mở sách mới". Trạng thái kết thúc bằng lỗi và tình huống ở bàn làm việc thì chỉ đóng panel.

**Phòng tuyến tạo mới**: `PrepareUserRules` / `StartPrepared` từ chối tạo mới khi thư mục sách đã có chương hoàn thành (`CompletedChapters` không rỗng) — StartPrepared ngay đầu đã đặt lại checkpoints và progress, chạm nhầm sẽ âm thầm xóa cả cuốn (gồm các chương vừa nhập). Phần kế hoạch dở dang chưa có chương hoàn thành thì cho qua, giữ đường tự phục hồi thử lại cùng phiên của đồng sáng tác Ctrl+S và đường phán bù khi khôi phục.

### 12.5 Cổng phát hành xuyên khởi động lại

Khi workspace tồn tại và `NextAction != done`, `Host.New/Resume` phải coi sách là bản nhập chưa hoàn tất:

- cho xem, chẩn đoán và chạy `/import` khôi phục;
- cấm khởi động Engine thường, Continue hay phân công Writer;
- hiển thị rõ hành động khôi phục hiện tại, không coi Foundation/chương mới phát hành một phần là một cuốn sách đầy đủ có thể viết tiếp.

Cổng đọc thẳng workspace và Store chính thức để suy ra, không thêm `published bool`. Nhờ vậy dù crash ở cửa sổ phát hành nào, luồng sáng tác thường cũng không tiêu thụ trạng thái nửa phát hành khi Runner chưa khôi phục.

## 13. Lõi gọi mô hình

`imp` giữ một typed-call helper nhỏ chuyên dụng, không dựng framework workflow LLM chung.

### 13.1 Chọn mô hình

- mặc định dùng mô hình vai architect;
- bậc mô hình của hàm ngữ nghĩa là núm chỉnh mở: segment/analyze/synthesize có thể khai báo bậc riêng, mặc định rơi về architect, tầng cấu hình có thể chỉ segment (máy móc hơn) sang bậc rẻ hơn. Đây là cấu hình lời gọi, không đổi hợp đồng ngữ nghĩa nào, cũng không viết "một vai duy nhất" thành tiền đề kiến trúc — mục đích là để lợi ích chi phí khi "mô hình bậc rẻ mạnh lên" cũng vào được;
  - điểm hạ cánh: cấu hình roles hỗ trợ ba key vai `import_segment` / `import_analyze` / `import_synthesize`; chưa cấu hình thì rơi về architect. Hai ngân sách và tùy chọn thinking/cấu trúc của mỗi hàm suy ra độc lập theo năng lực thật của bậc riêng (cửa sổ nhỏ của bậc nhỏ chỉ ràng buộc chính hàm của nó), lượng dùng ghi sổ theo vai bậc thực tế;
- đấu vào failover đã cấu hình cho vai được chọn;
- dùng reasoning effort của vai được chọn, và dò năng lực để quyết định có gửi tham số thinking không;
- ghi metadata phiên và usage theo provider/model thật;
- đưa vào lính canh ngân sách sẵn có (đã làm 2026-07-16): trước khi khởi động qua `Refuse()` cùng kỷ luật với Start/Resume/Continue; chạm ngân sách giữa chừng thì `abortWithEvent` hủy context riêng của việc nhập (Host đăng ký cancel của công việc độc chiếm, không còn chỉ tạm dừng cái Engine không chạy).

### 13.2 Năng lực đầu ra có cấu trúc

Bốn loại sản phẩm nhập dùng chung `llmcontract.Execute`: khi mô hình hoặc cấu hình người dùng khai rõ có hỗ trợ thì gửi JSON Schema nguyên sinh; khi năng lực chưa rõ hoặc khai rõ không hỗ trợ thì tự sinh Prompt Contract từ cùng một Schema. Chế độ nguyên sinh kiểm toàn bộ phản hồi, chế độ tương thích mới trích đối tượng JSON cân bằng; cả hai đường đều kiểm bằng cùng Schema trước, rồi giải mã DTO và kiểm nghiệp vụ. Request báo lỗi thì không được lặng lẽ bỏ schema thử lại, phán đoán năng lực sai hoặc Provider từ chối phải phơi ra.

### 13.3 Tách lỗi request, ngữ nghĩa và dung lượng

- lỗi tầng request: chỉ thử lại timeout, rate limit, lỗi mạng mà adapter đánh dấu retryable rõ ràng, theo ngữ nghĩa backoff sẵn có và kéo dài đến khi thành công hoặc context bị hủy;
- lỗi tầng đầu ra: phản hồi lỗi parse JSON hoặc lỗi Validate cụ thể cho cùng mô hình, tự sửa liên tục đến khi thành công hoặc context bị người dùng/hệ ngân sách hủy; vi phạm hợp đồng Schema nguyên sinh, từ chối và cắt cụt không hỏi lại mù.
- retry không được im lặng: mỗi lần backoff ở tầng request ("thử lại lần N · sau X giây") và mỗi lần hỏi lại ở tầng đầu ra đều phát sự kiện tiến độ lên panel nhập — không hiển thị thì người dùng tưởng bị treo. Sự kiện backoff chỉ mang thời điểm hạn (`RetryAt`), số giây còn lại do tầng render tính theo từng tick thành đếm ngược thời gian thực (chung cơ chế với panel sự kiện của bàn sáng tác); lúc chạy panel luôn có spinner trên đầu + thời gian đã trôi, cuối log còn con trỏ dấu sao cùng kiểu với streaming.
- hiển thị lỗi không được rỗng tuếch: message của gateway thường chỉ một câu "Provider returned error"; phần hiển thị và câu chữ thất bại đều kèm sự kiện có cấu trúc của adapter (phân loại lỗi/trạng thái HTTP/provider/mô hình, `modelErrDetail` trích từ chuỗi lỗi litellm qua errors.As), đặt sự kiện lên trước để khi cắt bớt vẫn giữ được.
- giai đoạn dài không được im lặng: chia từng khối, tổng hợp từng khoảng gọi mô hình bên trong hàm (một khối có thể tới vài phút), hiển thị tiến độ từng khối/khoảng qua `callProfile.step` ("chia khối N/M, đã nhận diện K ranh giới"). Sự kiện Key chỉ dành cho backoff của request (trạng thái tạm trong cùng một lời gọi, nhảy tại chỗ); hỏi lại do kiểm tra là sự kiện ngữ nghĩa xuyên lời gọi, mỗi cái một dòng để giữ lịch sử — dùng chung Key thì khối sau đè khối trước, mất sạch manh mối điều tra.
- ghi chép log đầy đủ: mỗi sự kiện tiến độ (gồm cả dòng retry bị panel đè tại chỗ) được ghi vào **log riêng của việc nhập** `<gốc sách>/logs/import.log` (không trộn luồng với tui.log, mỗi lần nhập một tệp để xem trọn ghi chép); backoff của request và hỏi lại ngữ nghĩa còn ghi thêm chuỗi lỗi đầy đủ vào cùng log đó.
- hiển thị ngữ nghĩa của mô hình chứ không chỉ đếm máy móc: chia từng khối hiện tiêu đề mô hình nhận ra ("mô hình nhận ra: Chương mười hai Đêm gió tuyết / … (tổng N chỗ)"), phân tích từng chương hiện sự kiện cốt lõi ("Chương 12 <Đêm gió tuyết>: ……"), tổng hợp xong hiện khái quát cả sách (tóm lược premise) — người dùng phải thấy mô hình đã hiểu gì.
- lỗi dung lượng: `StopReasonLength` không thử lại nguyên xi, cũng không vào vòng tự sửa ngữ nghĩa; analysis batch khi phần văn bản parse được thì lưu tiền tố hợp lệ liên tiếp theo §9.5, nếu không thì ghi `prefix_salvage=unavailable` và thu nhỏ rồi gộp lại lô; các hàm ngữ nghĩa còn lại thất bại tường minh và giữ phản hồi thô.

Lỗi xác thực, quyền, mô hình không hỗ trợ và xung đột trạng thái thất bại ngay. Không giả thành công, không dự phòng bằng đối tượng rỗng, không bỏ qua chương lỗi.

### 13.4 Ngân sách đầu vào và đầu ra

Mỗi loại hàm ngữ nghĩa có schema, ngân sách đầu vào, dự trữ suy luận và ngân sách đầu ra thấy được riêng:

- đầu ra phân đoạn chỉ gồm ranh giới của vùng owned hiện tại;
- analysis batch chịu cả giới hạn context window lẫn completion, đầu ra là sự kiện từng chương của một dải liên tiếp hữu hạn;
- RangeDigest chỉ gồm một khoảng liên tiếp;
- BookSynthesis chỉ gồm sự kiện toàn cục và dải tập/cung, không lặp đối tượng chương.

Mỗi request trước khi gửi đều ghi đầu vào ước lượng, dự trữ suy luận, max tokens xin và đầu ra thấy được dự kiến. Ước lượng chỉ quyết định chia khối/gộp lô, không xóa chính văn hay trường sự kiện. Vì vậy không tồn tại cấu trúc "tổng số chương càng nhiều thì một phản hồi nào đó ắt càng dài", cũng không được chỉ vì đầu vào lọt mà bỏ qua rủi ro đầu ra bị cắt.

## 14. Sự kiện, log và chẩn đoán

### 14.1 Giai đoạn sự kiện

```go
const (
	StageIngesting            Stage = "ingesting"
	StageSegmenting           Stage = "segmenting"
	StageAwaitingConfirmation Stage = "awaiting_confirmation"
	StageAnalyzing            Stage = "analyzing"
	StageSynthesizing         Stage = "synthesizing"
	StageAwaitingStoryStatus  Stage = "awaiting_story_status"
	StageValidating           Stage = "validating"
	StagePublishing           Stage = "publishing"
	StageDone                 Stage = "done"
	StageError                Stage = "error"
)
```

Mỗi sự kiện gồm action, chương/khoảng hiện tại, tổng số, thời gian và lỗi tùy chọn. Sự kiện analysis batch còn có dải lô, ước lượng ngân sách, StopReason và dải tiền tố đã commit. Event chỉ là hình chiếu, không tham gia khôi phục.

### 14.2 Lỗi phải đến đủ ba nơi

1. panel nhập của TUI: tự xuống dòng, giữ trọn chuỗi lỗi;
2. `tui.log`: ghi có cấu trúc stage, chapter/range, model, attempt và error;
3. `meta/import/failures/`: lưu metadata thất bại lần cuối và phản hồi mô hình chưa cắt gọt.

Chính văn tiểu thuyết gốc không ghi vào log thường, cũng không đi vào gói xuất chẩn đoán khử nhạy cảm mặc định. Phản hồi thất bại nằm trong thư mục sách của chính người dùng, thông báo lỗi chỉ rõ đường dẫn.

### 14.3 Session và Usage

Mỗi lần gọi ngữ nghĩa ghi:

- tên task ổn định, như `import/segment/0003`, `import/analyze/0054-0061`;
- phản hồi thô của assistant;
- provider/model và usage;
- chế độ cấu trúc, mức thinking và kết quả kiểm đầu ra.

Lượng dùng gộp vào vai architect, ngân sách thấy được chi phí nhập.

## 15. Vòng đời và đồng thời

- Nhập loại trừ lẫn nhau với các thao tác ghi của Engine, đồng sáng tác theo giai đoạn, simulation;
- trong lúc nhập, một cuốn sách chỉ cho phép một Runner;
- người dùng hủy sẽ hủy lời gọi mô hình đang bay, sự kiện đã ghi nguyên tử trong workspace được giữ;
- hủy trước khi xác nhận không sửa Store chính thức;
- hủy sau khi bắt đầu phát hành không rollback theo phỏng đoán, lần sau chỉ có thể khôi phục đúng việc phát hành;
- bản đầu các analysis batch chạy tuần tự, trong lô một lần gọi mô hình trả sự kiện theo thứ tự chương; phát hành chính thức vẫn tuần tự theo chương;
- `Host.New/Resume` thực hiện cổng §12.5 khi nhập chưa xong, ngữ nghĩa loại trừ vẫn đúng qua các lần khởi động;
- việc xuất có được chạy đồng thời hay không giữ ngữ nghĩa chỉ đọc hiện có, nhưng chỉ thấy các chương đã phát hành chính thức.

## 16. Bất biến cốt lõi

1. Mỗi sản phẩm workspace được định danh bằng `SchemaVersion + InputDigest + Payload`; chỉ tái dùng được khi tái dựng được cùng `InputDigest` từ đầu vào ngữ nghĩa thật hiện tại.
2. Manifest ứng với một snapshot nguồn chuẩn hóa duy nhất; mỗi đoạn văn bản nguồn không rỗng phải có đúng một nơi quy thuộc.
3. Mô hình chỉ được tham chiếu SourceUnit, neo nguyên văn và số chương do Host cung cấp; Go chỉ nhận tọa độ ánh xạ ngược duy nhất về byte nguồn.
4. analysis batch chỉ được commit phản hồi đầy đủ, hoặc tiền tố hợp lệ liên tiếp dài nhất từ chương đầu khi `StopReasonLength`; thiếu bất kỳ chương nào cũng chặn phân tích và tổng hợp phía sau.
5. Dải tập/cung phải liên tục, không chồng và phủ trọn `1..N`; Foundation chính thức chỉ được phát hành từ Synthesis đã qua kiểm đầy đủ.
6. Chương chính thức chỉ được phát hành theo thứ tự qua `commit_chapter`; sản phẩm chính thức đã có chỉ tái dùng lũy đẳng khi digest nội dung trùng, khác thì xung đột thất bại.
7. Mọi thất bại mô hình đều không được hiểu là "không có nội dung" hay "qua chương sau", không sửa nửa JSON, không bỏ chương lỗi.
8. `done` phải được cả sản phẩm workspace, sản phẩm chính thức, Progress, PendingCommit và checkpoint cùng chứng minh; trước `done` Engine thường không được khởi động.

## 17. Cấu trúc gói và interface hẹp

Giữ `internal/host/imp`, tách theo trách nhiệm:

```text
imp/
├── types.go       Options/Event công khai và DTO ngữ nghĩa
├── source.go      đọc, giải mã, chuẩn hóa, SourceUnit/anchor
├── workspace.go   sản phẩm nguyên tử trong meta/import và InputDigest
├── call.go        lời gọi LLM có kiểu dành cho nhập
├── segment.go     chiếu cấu trúc, hàm ngữ nghĩa ranh giới, kiểm độ phủ
├── analyze.go     lô liên tiếp theo hai ngân sách, sự kiện từng chương và tiền tố bị cắt
├── synthesize.go  RangeDigest và BookSynthesis
├── publish.go     đối chiếu Foundation và phát hành bằng commit_chapter
└── runner.go      LoadState → NextAction → thực thi
```

Không thêm `ImportEngine`, `Task`, `WorkflowInstance`, Repository chung hay bảng đăng ký plugin.

Phụ thuộc Host inject vào được giữ hẹp:

```go
type Deps struct {
	Store         *store.Store
	CommitChapter ChapterCommitter
	Model         agentcore.ChatModel
	Runtime       ModelRuntime
	Prompts       Prompts
	Emit          func(Event)
}
```

`ModelRuntime` chỉ mang các sự kiện lời gọi như context window, giới hạn completion, thinking, callback session/usage, và dành sẵn chỗ chọn bậc mô hình cho mỗi hàm ngữ nghĩa (mặc định architect); không để `imp` phụ thuộc ngược cả Host, cũng không hàn chết một vai thành tiền đề kiến trúc.

## 18. Giao diện người dùng

### 18.1 Nhập mới

```text
/import <path> [--yes] [--story=open|closed] [--continue] [--guide=<hướng dẫn chia>]
```

Hành vi mặc định: tạo snapshot nguồn, chia ngữ nghĩa và mở bản xem trước để xác nhận, phát hành xong thì đặt một Hold riêng cho việc nhập. Bỏ `from=N`.

Ba tùy chọn đầu là các ủy quyền tường minh độc lập nhau, được ghi vào `intent.json`:

- `--yes`: tự chấp nhận cách chia sau khi kiểm độ phủ đạt; không quyết định trạng thái truyện uncertain, không bỏ Hold hoàn thành;
- `--story=open|closed`: chỉ cung cấp trước lựa chọn của người dùng khi synthesis trả uncertain; khi mô hình đã phán rõ open/closed thì không ghi đè sự kiện của mô hình;
- `--continue`: không tạo Hold riêng cho nhập; không vượt advance mode thường, ở `review` vẫn cần `/next`.

`--guide` khác ba cái trên: nó không phải ủy quyền khởi động mà là đầu vào ngữ nghĩa cho việc chia, ghi đĩa thành `guidance.txt` trong workspace (có thể chứa khoảng trắng, phải đặt cuối lệnh). Xem §18.3.

Vì vậy `/import book.txt --yes` vẫn dừng sau khi nhập xong; chỉ khi truyền thêm `--continue` mới ủy quyền cho luồng sáng tác tiếp sức khi cổng thường lệ cho phép.

### 18.2 Khôi phục

Khi cùng cuốn sách có workspace đang hoạt động, chạy `/import` không tham số thì suy bước kế thẳng từ sự kiện và intent đã lưu; đường dẫn tệp nguồn và tham số khởi động đều không bắt buộc để khôi phục. `/import <path>` kèm đường dẫn mới không được ghi đè workspace đang hoạt động.

Lần nhập chưa hoàn tất phải chủ động lộ ra, không đợi đến khi người dùng sáng tác bị cổng chặn mới biết. Triển khai thành ba lớp nhắc tăng dần:

1. lúc khởi động TUI kiểm một lần (`imp.ResumeSummary`, sinh mô tả theo giai đoạn từ `NextAction`), màn chào hiển thị nổi bật "Phát hiện lần nhập chưa hoàn tất (đã phân tích N/M chương), gõ /import để khôi phục từ điểm dừng";
2. người dùng bỏ qua nhắc mà thử sáng tác thì cổng xuyên khởi động (§12.5) từ chối khởi động engine và phát sự kiện cảnh báo;
3. trong lúc chạy khôi phục, panel nhập hiển thị giai đoạn và tiến độ hiện tại theo thời gian thực.

### 18.3 Chia lại

Người dùng kiểm bản xem trước rồi dùng `/import --guide=<giải thích ngôn ngữ tự nhiên>` để nhận diện lại, ví dụ `--guide=Khúc chen · X cũng là chương riêng`. Hướng dẫn ghi vào `guidance.txt` của workspace và đưa vào `InputDigest` của segmentation: hướng dẫn đổi thì cách chia cũ cùng confirmation, phân tích và synthesis cũ không tái dựng được cùng `InputDigest`, tự nhiên làm lại toàn bộ; không cung cấp trình sửa regex.

### 18.4 Hủy

Hủy trước khi xác nhận chỉ giữ workspace; trước khi phát hành có thể tường minh vứt cả workspace. Sau khi bắt đầu phát hành không có thao tác vứt "giả như chưa có gì xảy ra", chỉ cho khôi phục đến xong hoặc người dùng tự xử lý cuốn sách chính thức.

## 19. Thứ tự triển khai

### Giai đoạn một: workspace và suy trạng thái thuần

- Manifest, Intent, snapshot nguồn, `Artifact/InputDigest`, đọc ghi nguyên tử;
- `LoadState/NextAction`;
- kiểm tiền đề khôi phục cho sách rỗng và cùng nguồn;
- bỏ phụ thuộc thiết kế vào `ResumeFrom`.

Giai đoạn này không gọi mô hình, chứng minh trước rằng sự kiện khôi phục không mơ hồ.

### Giai đoạn hai: chia ngữ nghĩa và xác nhận

- SourceUnit, mảnh ảo cho dòng siêu dài, neo nguyên văn và chia khối theo ngân sách ngữ cảnh;
- typed call BoundaryDecision;
- kiểm phủ toàn văn;
- bản xem trước TUI, nhận diện lại bằng ngôn ngữ tự nhiên, `--yes` và sản phẩm confirmation.

Dùng tiêu đề phi chuẩn, tiêu đề tập, lời nói đầu và lời bạt để kiểm chứng "không sót một chữ" trước.

### Giai đoạn ba: sự kiện từng chương theo lô liên tiếp

- `ImportedChapterFacts`;
- lập lô theo hai ngân sách context/completion;
- phân tích tuần tự giữa các lô và ledger liên tục gọn;
- khôi phục theo sản phẩm `InputDigest` từng chương;
- cắt cụt là "thất bại + thu nhỏ rồi gộp lại lô", và ghi nhận phần văn bản một phần có dùng được không;
- đấu dây session, usage, failover, thinking, lỗi dung lượng và retry phản hồi cấu trúc.

### Giai đoạn ba·bổ sung: vớt tiền tố bị cắt (tối ưu hiệu năng, làm sau được)

- parse tiền tố hợp lệ liên tiếp khi `StopReasonLength` (§9.5);
- chỉ bật khi phần văn bản parse được, không đổi tính đúng của khôi phục; bật tắt và nghiệm thu riêng.

### Giai đoạn bốn: tổng hợp phân tầng và Foundation

- RangeDigest nhận biết context;
- BookSynthesis;
- cấu trúc tập/cung theo dải;
- StoryStatus;
- lắp ráp và kiểm Foundation trọn vẹn.

### Giai đoạn năm: phát hành và bàn giao

- đối chiếu digest từng sản phẩm Foundation;
- dùng lại `commit_chapter` để phát hành;
- khôi phục sau hủy/crash;
- cổng Engine xuyên khởi động;
- AdvanceHold hoàn thành nhập mặc định và `--continue` tường minh;
- TUI/log/failure artifact đầy đủ.

### Giai đoạn sáu: xóa bản triển khai cũ

- xóa việc phán định định dạng chương của `splitter.go`;
- xóa envelope gắn thẻ;
- xóa lời gọi `ReverseFoundation` cả sách;
- xóa ngưỡng số chương `pickScale`;
- xóa `ResumeFrom/from=N`;
- xóa các ràng buộc prompt "cố định một tập, 1–3 cung, ép open threads";
- triển khai xong rồi mới cập nhật mô tả quy trình cũ trong README và architecture.

## 20. Kiểm thử và nghiệm thu

### 20.1 Hàm thuần và property test

- mọi segmentation hợp lệ đều thỏa toàn văn không chồng, không khuyết;
- SourceUnit không hợp lệ, neo nguyên văn không duy nhất, ranh giới đảo và trùng ắt bị từ chối;
- thứ tự ranh giới phán theo giá trị số `(Line, Part)`; dựng tập unit mà "thứ tự từ điển cho kết luận ngược thứ tự số", khẳng định qua theo thứ tự số;
- dòng thường và mảnh ảo đều ánh xạ không mất mát về cùng byte nguồn chuẩn hóa;
- mọi ranges tập/cung hợp lệ phủ đúng `1..N`;
- cùng đầu vào ngữ nghĩa sinh ổn định cùng `InputDigest`, bất kỳ đầu vào thật nào đổi đều làm sản phẩm tương ứng lệch;
- gộp lô theo hai ngân sách không vượt ràng buộc context/completion đã cho;
- NextAction bất biến trên cùng snapshot sự kiện.

Fuzz/property test cho ánh xạ tọa độ, lắp dải, ngân sách lô và `InputDigest`, không khẳng định mô hình sẽ xuất một tiêu đề cố định nào.

### 20.2 Test hợp đồng mô hình

- tên chương phi chuẩn và cấu trúc tập–chương hỗn hợp;
- lời mở/tiết tử/ngoại truyện được mô hình phán ngữ nghĩa là chương;
- front/back matter được trình bày tường minh chứ không bị vứt;
- cả sách một dòng, một dòng nhiều chương và dòng vượt ngân sách được chia chính xác qua SourceUnit + anchor;
- chương yên tĩnh cho phép characters rỗng;
- JSON không hợp lệ, thiếu trường, dải vượt biên đi vào retry kèm phản hồi;
- analysis batch trả đối tượng từng chương liên tiếp, không được nhảy số hay trùng;
- `StopReasonLength` chỉ lưu tiền tố hợp lệ liên tiếp dài nhất, nửa đối tượng và đối tượng không liên tiếp phía sau không lưu;
- khi chế độ cấu trúc không cho văn bản một phần parse được, khẳng định đi đường "thất bại + thu nhỏ rồi gộp lại lô" và log ghi `prefix_salvage=unavailable`;
- JSON hỏng dưới `StopReasonStop` bình thường không vào đường tiền tố cắt cụt;
- một chương mà vẫn bị cắt thì thất bại tường minh, không sinh sự kiện rỗng;
- lỗi parse/nghiệp vụ của Prompt Contract được phản hồi tự sửa liên tục đến khi thành công hoặc context bị hủy; vi phạm hợp đồng Schema nguyên sinh, từ chối và cắt cụt giữ phản hồi thô và chấm dứt ngay;
- mô hình không hỗ trợ thinking/JSON Schema không nhận tham số không hợp lệ.

Test mô hình khẳng định hợp đồng và bất biến, không khẳng định phán đoán văn chương cụ thể.

### 20.3 Ma trận crash

Phủ tối thiểu:

- sau snapshot nguồn;
- sau segmentation, trước xác nhận;
- trước và sau khi đối tượng thứ N của analysis batch ghi đĩa;
- trước và sau khi chương cuối của tiền tố bị cắt ghi đĩa;
- giữa RangeDigest;
- sau Synthesis, trước Foundation;
- trước và sau mỗi sản phẩm Foundation;
- các cửa sổ draft/StartChapter/PendingCommit/progress/checkpoint;
- sau khi commit chương cuối, trước và sau AdvanceHold;
- khởi động lại sau khi Foundation/chương mới phát hành một phần rồi thử Host.Resume thường.

Mỗi cửa sổ sau khởi động lại chỉ được tiếp hành động hiện tại, không tiêu thụ lặp lời gọi mô hình đã thành công, không vượt qua sản phẩm lỗi. Khi `NextAction != done` thì Engine thường phải bị cổng chặn cho đến khi khôi phục nhập xong.

### 20.4 Hình dạng hồi quy #83

Dựng đầu vào 54 chương trở lên, kiểm:

1. không lời gọi đơn lẻ nào yêu cầu xuất đại cương chi tiết 54 chương;
2. analysis batch gộp lô theo cả context đầu vào lẫn ngân sách completion thấy được, không vì đầu vào lọt mà nhét quá nhiều chương;
3. Giai đoạn ba·bổ sung: giả lập `StopReasonLength` kiểu "13 chương đầu đủ, chương 14 bị cắt", chỉ commit 13 chương đầu, hành động kế bắt đầu từ chương 14; chưa làm vớt tiền tố thì cả lô thất bại rồi gộp lại từ chương đầu lô;
4. giả lập phản hồi bị cắt không có đối tượng hoàn chỉnh: lỗi hiển thị đầy đủ, ghi log, lưu phản hồi thô và không ghi sản phẩm phân tích;
5. giả lập JSON hỏng thông thường: đi retry phản hồi cấu trúc chứ không vớt tiền tố;
6. sửa xong chỉ chạy lại hành động thiếu đầu tiên, không làm lại chương đã xong;
7. tiêu đề phi chuẩn vào bản xem trước qua chia ngữ nghĩa, không sửa bằng cách thêm regex.

### 20.5 Tiêu chuẩn nghiệm thu cuối

1. Chế độ tương tác mặc định để người dùng thấy và xác nhận toàn bộ ranh giới chương trước khi ghi đĩa chính thức; `--yes` tự chấp nhận tường minh được và để lại sản phẩm kiểm toán tương đương.
2. Mọi văn bản nguồn không rỗng đều tìm được đúng một nơi quy thuộc trong segmentation.
3. 200–500 chương không tạo ra lời gọi mô hình đọc cả sách và xuất mọi đối tượng chương; mỗi lô phân tích chịu cả ngân sách vào lẫn ra, đầu ra toàn cục chỉ thể hiện sự kiện toàn cục và dải tập/cung.
4. Crash ở bất kỳ giai đoạn nào đều khôi phục chính xác mà không cần `from=N`.
5. Trạng thái chính thức giữ nguyên cho đến khi kiểm ngữ nghĩa xong.
6. Phát hành bị ngắt thì saga commit sẵn có khôi phục được, không commit chương trùng.
7. Nhập chưa xong thì sau khởi động lại không khởi được Engine thường; chỉ xem, chẩn đoán hoặc khôi phục nhập.
8. `--yes` không bỏ Hold hoàn thành; chỉ `--continue` độc lập mới bỏ, và không vượt cổng review.
9. Năng lực, lượng dùng, StopReason, ước lượng ngân sách và lỗi của mô hình/provider đều quan sát được.
10. Đổi sang mô hình mạnh hơn là cải thiện được chất lượng chia, phân tích, tổng hợp và tự mở rộng lô an toàn, giảm số lần gọi, không sửa luật văn chương trong Go.

## 21. Khả năng mở rộng hướng tương lai

Khả năng mở rộng của phương án đến từ các biên ổn định chứ không từ trừu tượng dựng sẵn:

- mô hình hiểu tốt hơn: ba loại hàm ngữ nghĩa Boundary/Chapter/Synthesis chính xác hơn ngay;
- cửa sổ ngữ cảnh hoặc đầu ra mở rộng: bộ hai ngân sách tự mở rộng analysis batch an toàn, giảm số khối và số tầng Reduce;
- đầu ra cấu trúc mạnh hơn: typed-call tự chọn ràng buộc provider mạnh hơn;
- mô hình bậc rẻ mạnh lên: segment (máy móc hơn) chuyển sang bậc rẻ hơn, lợi ích chi phí đi vào theo, không đổi hợp đồng ngữ nghĩa;
- định dạng đầu vào mới: chỉ cần chuyển EPUB... thành cùng văn bản chuẩn hóa và tọa độ SourceUnit;
- ngữ nghĩa toàn sách mới: thêm trường có bên tiêu thụ rõ ràng vào `ImportedChapterFacts` hoặc `BookSynthesis`, không đổi giao thức khôi phục và phát hành;
- đồng sáng tác với người dùng tốt hơn: thêm chỉnh sửa bằng ngôn ngữ tự nhiên ở biên xác nhận, không viết tri thức định dạng vào mã.

Phần không đổi là phủ toàn văn, danh tính `InputDigest`, kiểm dải và phát hành lũy đẳng. Đó là việc sổ sách mà mô hình mạnh đến đâu cũng không đáng giao cho nó; toàn bộ ngữ nghĩa biến đổi nằm trong các hàm mô hình, nên lợi ích nâng cấp mô hình đi xuyên được tới kết quả sản phẩm.

## 22. Quyết định cuối

Chọn **đường ống nhập ngữ nghĩa theo giai đoạn**, bác hai hướng:

1. tiếp tục mở rộng regex chương và ngưỡng số chương/số cung;
2. dùng một Agent vòng lặp dài tự do tiếp quản toàn bộ việc nhập.

Biên cuối cùng là:

> **Mô hình quyết định văn bản có nghĩa gì; mã bảo đảm từng chữ đi đâu, mỗi kết quả ứng với đầu vào nào, đầu vào và đầu ra của mỗi lời gọi đều lọt, thất bại thì tiếp từ đâu, và khi nào đủ tư cách trở thành sự kiện chính thức.**

Như vậy vừa giữ năng lực tự chủ của mô hình và lợi ích tương lai, vừa giữ kiến trúc gọn hiện tại của ainovel-cli: Engine + hàm ngữ nghĩa có kiểu + tầng sự kiện trên tệp.
