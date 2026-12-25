# Chapter Advance Gate

> Trạng thái: đã triển khai  
> Ngày: 2026-07-14  
> Giải quyết: nghiệm thu từng chương, tạm dừng an toàn sau can thiệp, giấy phép chương chính xác khi khôi phục sau crash

## 1. Vì sao cần nó

Rủi ro cốt lõi của sáng tác truyện dài tự động không phải tốn thêm một lần gọi, mà là trong lúc người dùng đang đọc duyệt thì hệ thống vẫn viết chương mới, rồi gộp tóm tắt, trạng thái nhân vật và phản hồi dàn ý dựng trên cốt truyện cũ vào nguồn sự kiện về sau. Xóa một chương viết thừa không tự động thu hồi được các trạng thái dẫn xuất đó, và người dùng vì thế mất niềm tin vào quá trình sáng tác.

Dự án vẫn định vị mặc định là "đưa mục tiêu rồi tự chủ làm đến xong", nên không biến xác nhận từng chương thành mặc định toàn cục. Hệ thống cung cấp hai chính sách rõ ràng:

- `auto`: chế độ mặc định, tự chủ tiến liên tục;
- `review`: chế độ nghiệm thu từng chương do người dùng chủ động chọn, mỗi chương mới tiến lên cần một giấy phép chính xác.

Đây không phải trả workflow về cho Coordinator LLM. Khi nào cần người dùng xác nhận là chính sách của người dùng; quy trình xác định kế tiếp vẫn do Route suy ra; còn có cần dừng một lần để nghiệm thu kết quả của một can thiệp nào đó hay không mới do Arbiter phán đoán ngữ nghĩa.

## 2. Phân định ranh giới

| Câu hỏi | Thuộc về | Lý do |
|---|---|---|
| Hiện có đang ở chế độ nghiệm thu từng chương không | RunMeta / Host | Ý định vận hành lâu bền của người dùng |
| Chương nào đã được cấp phép | RunMeta / Gate | Sự kiện máy móc kiểm chứng và khôi phục được |
| Bước kế chạy Worker nào | `flow.Route` | Suy ra bằng hàm thuần từ sự kiện sáng tác |
| Chỉ thị có bắt đầu một chương mới tiến lên không | `flow.StartsForwardChapter` | Phán đoán máy móc có kiểu |
| "Sửa xong cho tôi xem" có cần tạm dừng không | Arbiter | Phán đoán ngữ nghĩa ngôn ngữ tự nhiên |
| Khi nào tạm dừng kích hoạt | `ChapterAdvanceGate` | Thực thi xác định cho ý định một lần |
| Ngân sách có cho đi tiếp không | `BudgetSentinel` | Chính sách Host độc lập |

`AdvanceMode`, giấy phép chương và hold một lần không đi vào bảng quyết định của Route, mô hình cũng không được sửa. Máy trạng thái sáng tác của Route và chính sách nghiệm thu từng chương giữ trực giao.

## 3. Mô hình trạng thái tối thiểu

`meta/run.json` chỉ thêm ba ý định vận hành:

```go
type RunMeta struct {
	AdvanceMode          ChapterAdvanceMode `json:"advance_mode"`
	AdvancePermitChapter int                `json:"advance_permit_chapter,omitempty"`
	AdvanceHold          *AdvanceHold       `json:"advance_hold,omitempty"`
}

const (
	ChapterAdvanceAuto   ChapterAdvanceMode = "auto"
	ChapterAdvanceReview ChapterAdvanceMode = "review"
)

const (
	AdvanceHoldAtBoundary           AdvanceHoldAfter = "boundary"
	AdvanceHoldAfterRewritesDrained AdvanceHoldAfter = "rewrites_drained"
	AdvanceHoldAtChapter            AdvanceHoldAfter = "chapter"
)

type AdvanceHold struct {
	After         AdvanceHoldAfter `json:"after"`
	TargetChapter int              `json:"target_chapter,omitempty"`
	Reason        string           `json:"reason"`
}
```

Không có PolicyEngine chung, mảng điều kiện, hàng đợi giấy phép, thời hạn hết hiệu lực hay phiên bản chính sách. Việc tiến chương chỉ giữ một chế độ bền, một giấy phép chính xác và một hold một lần có kiểu.

### 3.1 Bất biến

1. `AdvanceMode` chỉ được là `auto` hoặc `review`; giá trị lạ trả về `UnsupportedAdvanceModeError`.
2. Chế độ lạ thì không được khởi động Host, cũng không được sửa RunMeta.
3. Ở `auto`, giấy phép bắt buộc bằng `0`.
4. Ở `review`, giấy phép chỉ được là `0` hoặc một số chương nguyên dương.
5. Cấp phép lặp cho cùng đích là lũy đẳng, đích khác không được ghi đè giấy phép đang bay.
6. Giấy phép chỉ ràng buộc việc "bắt đầu một chương mới tiến lên chưa hoàn thành"; lập kế hoạch, xét duyệt, làm lại, trau chuốt và khôi phục commit không bị chặn.
7. Giấy phép gắn với số chương, không gắn với một lần chạy process hay một lần gọi Worker nào.
8. Giấy phép chỉ được coi là tiêu thụ ổn định khi chương đích đã vào `CompletedChapters`, `PendingCommit` tương ứng đã xóa và có checkpoint `commit` của chương đó.
9. Chương đích đã hoàn thành mà thiếu checkpoint commit là trạng thái hỏng: báo lỗi tường minh và tạm dừng, không đoán để sửa.
10. Giấy phép chưa hoàn thành bắt buộc bằng `Progress.NextChapter()`. `PendingRewrites` không làm đổi `NextChapter()`, nên làm lại và giấy phép tiến đang bay có thể cùng tồn tại một cách máy móc.
11. `AdvanceHold` chỉ được dùng `boundary`, `rewrites_drained` hoặc `chapter`, và phải kèm lý do không rỗng; `chapter` phải kèm số chương đích dương, các điều kiện khác cấm kèm.
12. hold và giấy phép dùng compare-and-clear; khi trạng thái đã bị hành động mới thay thế thì không được xóa nhầm.
13. Hold theo chương đích trong chế độ `review` tạo thành một ủy quyền khoảng dùng một lần; sau khi tạm dừng, chính sách nghiệm thu từng chương vốn có giữ nguyên.

## 4. Store API

RunMetaStore cung cấp các thao tác nguyên tử hẹp và có kiểu:

```go
SetAdvanceMode(mode domain.ChapterAdvanceMode) error
GrantAdvancePermit(chapter int) error
ClearAdvancePermit(chapter int) error
SetAdvanceHold(hold domain.AdvanceHold) error
ClearAdvanceHold(expected domain.AdvanceHold) error
```

- Chuyển về `auto` thì xóa giấy phép chương trong cùng một khóa ghi, nhưng không xóa hold do một can thiệp khác của người dùng sinh ra;
- Cấp phép chỉ hợp lệ ở `review`;
- Thao tác xóa chỉ tiêu thụ đúng đích mà bên gọi vừa đọc;
- Khi khởi tạo RunMeta, chế độ mặc định là `auto` và giữ nguyên chế độ, giấy phép, hold đã ghi đĩa.

Dự án hiện không có dữ liệu lịch sử cần di chuyển, nên bản triển khai không có nhánh đọc trường cũ, ghi kép hay hạ cấp.

## 5. Ngữ nghĩa hàm thuần

### 5.1 Nhận diện chương mới tiến lên

```go
func StartsForwardChapter(
	inst *Instruction,
	progress *domain.Progress,
	pending *domain.PendingCommit,
) bool
```

Chỉ trả true khi đồng thời thỏa mọi điều kiện sau:

- Worker là `writer`;
- phase là `writing`;
- không có `PendingCommit`;
- không có hàng đợi làm lại;
- không có `InProgressChapter`;
- chương đích bằng `NextChapter()`.

Phán đoán chỉ đọc các trường có kiểu, không phân tích câu chữ của Task hay Reason.

### 5.2 Hold một lần

`ResolveAdvanceHold` dựa trên hold và Progress trả về:

- `keep`: điều kiện chưa thỏa;
- `consume`: trạng thái hoàn thành sách chỉ cần dọn ý định;
- `consume-and-stop`: dọn ý định và tạm dừng.

`boundary` kích hoạt ở biên Worker hiện tại; `rewrites_drained` kích hoạt sau khi hàng đợi làm lại cạn; `chapter` kích hoạt khi chương đích đã vào danh sách hoàn thành, `PendingCommit` đã xóa và checkpoint commit tồn tại. Điều kiện lạ và sự kiện thiếu thì báo lỗi ngay.

## 6. ChapterAdvanceGate

Gate là thành phần chính sách tiến sáng tác duy nhất ngoài ngân sách, chỉ có hai trách nhiệm:

1. Phân tích và tiêu thụ hold một lần ở biên vòng lặp;
2. Kiểm giấy phép từng chương trước khi phân công writer, và đối chiếu ở biên xem giấy phép đã được tiêu thụ ổn định chưa.

Thứ tự của Engine:

```text
Commit can thiệp đang chờ
→ Gate kiểm biên
→ Route / lấy phiếu việc từ Arbiter
→ precheck
→ Gate kiểm giấy phép phân công
→ Worker
→ Budget kiểm biên
→ Gate kiểm biên
→ vòng kế
```

Khi `auto && hold == nil`, kiểm biên đọc RunMeta rồi trả về ngay, không đọc Progress, PendingCommit hay checkpoint.

### 6.1 hold + dispatch

Arbiter có thể phán "viết lại chương 3, sửa xong cho tôi xem" thành:

```json
{
  "hold": {
    "after": "rewrites_drained",
    "reason": "Chờ người dùng nghiệm thu sau khi viết lại xong"
  },
  "dispatch": {
    "agent": "editor",
    "task": "Rà lại chương 3 và lập hàng đợi làm lại theo kết quả"
  }
}
```

Nhóm hành động này phải thực hiện phiếu việc ghép cặp trước để Editor dựng sự kiện làm lại, sau đó Gate mới phán xem hàng đợi đã cạn chưa. Engine gắn "phiếu việc lần này hoãn Gate" với đúng chỉ thị trong bộ nhớ đó, lấy chỉ thị ra thì xóa luôn; phiếu việc thường của Arbiter không vượt được Gate.

### 6.2 Giấy phép và làm lại

`reopen` cho sách đã hoàn thành chỉ xảy ra ở `complete`, còn `/next` chỉ xảy ra ở `writing`, hai thứ loại trừ nhau một cách máy móc. `PendingRewrites` đã có trong giai đoạn viết không làm đổi chương hoàn thành lớn nhất, nên giấy phép vẫn khớp với cùng `NextChapter()`; Worker làm lại chạy được nhưng không tiêu thụ giấy phép tiến.

## 7. Khôi phục sau crash

Commit chương là một saga nhiều bước, giấy phép không thể biểu diễn bằng boolean "lần chạy sau được viết một chương". Khi khôi phục, Gate đối chiếu dựa trên ba loại sự kiện:

| Cửa sổ sự kiện | Hành vi của Gate |
|---|---|
| Chương đích chưa hoàn thành, không có PendingCommit | Giữ giấy phép, cho bắt đầu/khôi phục chương đó |
| PendingCommit thuộc chương đích | Giữ giấy phép, để việc khôi phục commit hoàn tất |
| Chương đích hoàn thành, PendingCommit đã xóa, checkpoint commit tồn tại | Tiêu thụ giấy phép |
| Chương đích hoàn thành nhưng thiếu checkpoint | Báo lỗi và tạm dừng |
| Giấy phép trỏ tới chương chưa hoàn thành không phải NextChapter | Báo lỗi và tạm dừng |

Vì vậy process crash ở bất kỳ cửa sổ nào (bản nháp, ghi trạng thái, đánh dấu tiến độ hay ghi tín hiệu) đều không dùng nhầm cùng một giấy phép cho chương kế.

## 8. Arbiter

Schema can thiệp dùng `AdvanceHoldOp`:

```go
type AdvanceHoldOp struct {
	Cancel        bool                    `json:"cancel,omitempty"`
	After         domain.AdvanceHoldAfter `json:"after,omitempty"`
	TargetChapter int                     `json:"target_chapter,omitempty"`
	Reason        string                  `json:"reason,omitempty"`
}
```

Quy tắc:

- "Dừng lại chút đã" nói rõ thì dùng `boundary`;
- Ở `auto`, "sửa chương đã viết, sửa xong để tôi nghiệm thu" dùng `rewrites_drained`;
- "Viết đến chương N" dùng `chapter`, phân biệt nghiêm ngặt với việc chỉnh độ dài "cả sách tổng cộng N chương";
- `review` vốn đã dừng từng chương, không tạo thêm hold đồng nghĩa;
- Hold theo chương đích ở `review` là ủy quyền hàng loạt dùng một lần do người dùng ký tường minh;
- "Tiếp tục" có thể hủy hold hiện có, nhưng không được cấp giấy phép chương;
- Đổi chế độ chỉ dùng được `/review on|off`, cho qua chỉ dùng được `/next`.

Engine gọi thẳng RunMetaStore để áp dụng hành động có cấu trúc, không ngụy trang nó thành Tool của LLM.

## 9. Giao diện người dùng

### 9.1 `/review on|off`

- `/review on`: lưu bền ngay chính sách nghiệm thu từng chương; nếu Worker đang chạy thì xong việc hiện tại sẽ dừng trước chương mới tiến lên kế tiếp;
- `/review off`: quay về tự động tiến và xóa nguyên tử giấy phép; không ngầm khởi động Engine đã tạm dừng, sự kiện sẽ nhắc rõ người dùng nhập chỉ thị tiếp tục.

### 9.2 `/next`

Chỉ dùng được khi đồng thời thỏa:

- Engine không chạy;
- không đang đồng sáng tác theo giai đoạn;
- chế độ là `review`;
- không có hold chờ xử lý;
- ngân sách cho phép;
- phase là `writing`.

Lệnh cấp giấy phép chính xác cho `NextChapter()` và khởi động Engine. Thông báo nói rõ: sau khi chương đó commit, việc xét duyệt cần thiết và bảo trì cấu trúc cung/tập vẫn hoàn tất, rồi lại chờ cho qua.

### 9.3 Hiển thị trạng thái

`UISnapshot` là nguồn sự kiện duy nhất của TUI, gồm:

- `AdvanceMode`;
- `AdvancePermitChapter`;
- `HasAdvanceHold`;
- `AdvanceHoldReason`.

Thanh bên hiển thị trạng thái tự động/nghiệm thu từng chương và chương đã cho qua; khi đang chờ, ô nhập gợi ý "Đang chờ duyệt từng chương: nhập ý kiến sửa, hoặc /next để cho viết chương tiếp". Kind của thông báo là `advance_gate`.

## 10. Xác minh

Test phủ:

- Chuyển trạng thái nguyên tử của chế độ, giấy phép, hold trong RunMeta và compare-and-clear;
- Chế độ lạ thất bại tường minh và không sửa RunMeta;
- Nhận diện bằng hàm thuần giữa chương mới tiến lên và làm lại/khôi phục;
- Ngữ nghĩa hold boundary, làm lại chưa cạn, làm lại đã cạn và hoàn thành sách;
- Không có giấy phép thì chặn, giấy phép chính xác thì cho qua, giấy phép sai chương thì báo lỗi;
- Giữ giấy phép trong thời gian PendingCommit, tiêu thụ sau commit ổn định;
- Tạm dừng khi dấu hoàn thành và checkpoint mâu thuẫn;
- Giấy phép và PendingRewrites đan xen không báo nhầm;
- Engine đầu cuối chứng minh một giấy phép đúng bằng một chương mới được hoàn thành ổn định;
- Khi Gate đã đánh dấu tạm dừng mà goroutine Engine cũ còn đang thoát, `/next` từ chối vào lại một cách rõ ràng, thử lại sau sẽ khôi phục lũy đẳng theo giấy phép của cùng chương;
- Hồi quy cho hold-only, hold+dispatch và tranh chấp lúc thoát.

## 11. Rõ ràng không làm

- Không để mô hình quyết định chế độ chạy hay cấp giấy phép;
- Không sửa Route để thích ứng chính sách xác nhận của người dùng;
- Không biến làm lại, lập kế hoạch, xét duyệt và bảo trì cấu trúc thành xác nhận từng bước;
- Không thêm PolicyEngine chung, danh sách StopCondition hay DSL chính sách;
- Không cung cấp cấp phép trước nhiều chương hay hàng đợi giấy phép;
- Không giữ mô hình tạm dừng cũ, trường tương thích, DTO di chuyển hay đường ghi kép;
- Không hạ cấp im lặng cho chế độ tương lai chưa biết.

Sau này nếu xuất hiện nhu cầu biên tự trị mới và được kiểm chứng lặp lại, thì mở rộng chế độ dựa trên bằng chứng; chi phí hối hận thấp hiện tại chính là khả năng tương thích tương lai.
