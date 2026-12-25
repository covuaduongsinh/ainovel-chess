# Kiến trúc runtime của ainovel-cli

> Tầng sự kiện xác định, tầng ngữ nghĩa tự chủ: một Engine xác định chạy tuần tự, ba Worker tự chủ, vài hàm Arbiter gọi khi cần, một tầng sự kiện trên hệ thống tệp.
>
> 2026-07-12 hoàn tất thay mặt điều khiển: vòng lặp LLM dài của Coordinator nghỉ hưu, Engine (vòng lặp xác định) + Arbiter (hàm phán quyết ngữ nghĩa) tiếp quản. Quyết định thiết kế và ghi chép review xem `docs/engine-arbiter.md`, RFC xem `docs/engine-rfc.md`.

---

## 1. Mục tiêu (theo thứ tự ưu tiên)

1. **Ổn định**: Nhập một câu, viết xong toàn bộ tiểu thuyết (200~500 chương) một cách ổn định. Không tự ngắt giữa chừng vì lý do kiến trúc.
2. **Chất lượng có thể lặp lại**: prompt / tài liệu tham khảo / tiêu chí xét duyệt / chiến lược ngữ cảnh có thể điều chỉnh độc lập, không kéo theo kiến trúc.
3. **Có thể khôi phục**: Sau khi crash, mất mạng, tạm dừng, có thể tiếp tục từ checkpoint gần nhất.
4. **Có thể quan sát**: Tiến độ, sản phẩm, thời gian của mỗi chương mỗi bước đều tra cứu được.

"Ổn định" là tiền đề, "chất lượng" là tầng trên. Mọi quyết định kiến trúc ưu tiên phục vụ tính ổn định.

---

## 2. Nguyên tắc cốt lõi

### 2.1 Phép chia ba: quyết định về đúng chỗ theo bản chất

- **Chuyển trạng thái liệt kê được → mã**. "Viết xong một chương thì phân cho ai" là đọc sự kiện tra bảng: hàm thuần `flow.Route` + test đặc tả vét cạn hàng vạn tổ hợp, tỷ lệ lỗi tiệm cận 0, không tốn LLM.
- **Phán đoán ngữ nghĩa có biên rõ → hàm LLM (Arbiter)**. Chọn planner, phân loại can thiệp người dùng, lối ra khi thất bại/bế tắc: sự kiện vào, quyết định có cấu trúc ra, kiểm tra máy móc làm dự phòng, mỗi lần phán quyết ghi đĩa để phát lại được.
- **Sáng tác mở → vòng lặp LLM (Worker)**. Trong phạm vi một chương, một lần xét duyệt, một lần lập kế hoạch, architect/writer/editor hoàn toàn tự chủ.

Hai mặt phẳng đối xứng là kỷ luật xuyên suốt — mọi điểm quyết định mới sau này đều theo hình dạng này, không phát minh mô thức mới:

```
Mặt xác định:   flow.LoadState   → flow.Route     → Instruction   (test đặc tả vét cạn)
Mặt ngữ nghĩa:  arbiter.Collect* → arbiter.Decide* → XxxDecision   (decisions.jsonl + hồi quy eval)
              └── thu thập sự kiện (IO) ──┘└── lõi (phát lại offline được) ──┘└── Engine thực thi ──┘
```

### 2.2 Công cụ là giao diện duy nhất của tầng sự kiện

Mọi tương tác với hệ thống tệp, Progress, Checkpoint đều qua công cụ. Từng tệp được thay thế nguyên tử bằng `temp + fsync + rename`; việc ghi tuần tự nhiều tệp không tự nhận là giao dịch cơ sở dữ liệu: commit chương dùng Saga `PendingCommit` lưu bền, ghi cấu trúc dùng phát lại lũy đẳng tất định và phơi bày thất bại tường minh. Mỗi bước phải kiểm lỗi; chỉ luồng đã lưu bền ý định khôi phục mới được hứa khôi phục đúng payload gốc qua các lần khởi động.

### 2.3 Tầng quan sát chỉ quan sát

UI, chẩn đoán, nhật ký sự kiện đều là consumer thụ động được chiếu từ luồng sự kiện / artifact chỉ đọc. Đọc sự kiện, không tạo sự kiện, không ảnh hưởng luồng điều khiển.

Dữ liệu quan sát chia nghiêm ngặt ba tầng: `agentcore.ProgressPayload` là tầng truyền tải, văn bản lỗi phải trọn vẹn và không chứa chính sách cắt của UI; `host.Event.Summary` là ngữ nghĩa hiển thị ngắn, `Detail` là chẩn đoán đầy đủ; log tệp ưu tiên ghi `Detail` đầy đủ, TUI chỉ đọc `Summary` và cắt theo chiều rộng terminal ở lúc render cuối. Logger tệp do `Host` giữ: lấy giấy thuê độc quyền thư mục tiểu thuyết trước, rồi lập phiên log, sau đó mới lắp ráp Store, mô hình và Engine; như vậy vừa không vượt được độc chiếm một cuốn, vừa phủ được log của cả lắp ráp lẫn đóng. "Log đầy đủ" nghĩa là chuỗi lỗi, tham số sai nguyên bản và metadata vòng đời không bị mất, chứ không phải chép lại chính văn đã sinh thành công vào `tui.log`; nội dung lớn vẫn do artifact của Store và `meta/sessions` mang.

**`internal/diag` là phân hệ khả quan sát duy nhất của engine** — hạ tầng hỗ trợ hạng nhất, nhưng không phải cốt lõi sản phẩm. Nó đọc chéo hầu hết artifact + session + log + checkpoint, đảm nhận hai việc: ① **chẩn đoán chất lượng sáng tác** (quy tắc → Finding, báo cáo trên màn hình `/diag`); ② **gỡ lỗi runtime + xuất khử nhạy cảm** (lột chính văn chỉ giữ khung hành vi + tổng hợp vòng lặp → `meta/diag-export.md` ghi đè).

**Kỷ luật quan sát viên (không được nới)**: diag được chẩn đoán, được đề xuất, nhưng **không bao giờ tự làm** — không tự sửa, không chạy tiếp, không đổi luồng (bài học lịch sử xem §10 mục 5).

### 2.4 Tầng sự kiện phẳng

Chỉ có ba loại sự kiện:

- **Progress** — chỉ mục tiến độ (viết đến chương mấy, danh sách chờ viết lại)
- **Checkpoint** — ghi nhận tiến triển cấp bước (plan / draft / commit / review / arc_summary)
- **Artifact** — chính văn chương, đại cương, nhân vật, tóm tắt...

Không đưa vào các trừu tượng WorkflowInstance / TaskInstance / Command. Sự kiện phụ cần lưu bền (kho phản hồi dàn ý, kiểm toán phán quyết) cũng là jsonl phẳng, mỗi thứ có đúng một bên sản xuất và một bên tiêu thụ; view dựng lại được từ bản ghi chương thì không ghi đĩa trùng.

### 2.5 Bốn thiết luật

**Thiết luật một: công cụ chỉ trả sự kiện, không trả chỉ thị xuyên điều phối**. `commit_chapter` trả các trường có cấu trúc như `arc_end` / `needs_expansion`; không kèm chuỗi chỉ thị kiểu `[Hệ thống]`. Trường `next_step` bên trong subagent là chỉ dẫn nội tuyến trình bày sự kiện ("vừa lưu plan, bước kế là draft"), không tính là vi phạm — xem §6.3.

**Thiết luật hai: định tuyến quy trình do Flow Router đảm nhận, thực thi do Engine đảm nhận**. `Route(state) → *Instruction` trong `internal/flow/router.go` là hàm thuần (được test đặc tả vét cạn hàng vạn tổ hợp ghim chặt); mỗi vòng Engine đọc sự kiện từ store, Route suy ra chỉ thị, rồi **chạy thẳng Worker theo kiểu lập trình** (`subagent.Runner.Run`, tham số/kết quả/chuỗi lỗi có kiểu), không có tầng chuyển tiếp công cụ LLM. Trả nil nghĩa là tình huống ngữ nghĩa (khép sách/chờ can thiệp) hoặc dừng tự nhiên. **Bế tắc có giới hạn tường minh** (RFC §5): sau vòng trước Route vẫn sinh cùng `Agent+Task` tức là hậu điều kiện định tuyến chưa thỏa; 3 lần thì tham vấn Arbiter, 5 lần ngắt cứng và tạm dừng. Checkpoint trung gian bên trong Worker không đặt lại bộ đếm, Engine tính xác định không cho quay không vô hạn.

**Thiết luật ba: phán quyết ngữ nghĩa đi qua Arbiter, mỗi lần phán quyết ghi đĩa**. Chọn planner lúc khởi động, phân loại can thiệp người dùng, lối ra khi thất bại/bế tắc được phán bằng hàm Decide theo tình huống trong `internal/arbiter`: sự kiện vào, quyết định có cấu trúc ra, kiểm tra máy móc làm dự phòng, kiểm toán decisions.jsonl (phát lại offline để hồi quy được). Ba Worker giữ `CheckpointDeltaGuard` riêng (lan can sự kiện: sản phẩm chưa ghi đĩa thì không được kết thúc).

**Thiết luật bốn: viết cứng cái biên, không viết cứng phán đoán ngữ nghĩa không liệt kê được**. Mã chỉ cố định các bất biến chứng minh được (quyền hạn, giai đoạn, thứ tự, lũy đẳng, toàn vẹn cấu trúc) và cung cấp cho mô hình đầy đủ sự kiện cùng không gian thao tác rộng; các vấn đề mở như đánh đổi sáng tác, phán đoán chất lượng, kế hoạch thích ứng với chính văn thế nào phải để Worker / Arbiter. Cấm dùng từ khóa, ngưỡng điểm, enum độ lệch hay bảng quy tắc thay cho sự hiểu của mô hình, cũng cấm thu hẹp không gian quyết định hợp lệ vì sợ mô hình sai. Trước khi thêm quy tắc mã phải chứng minh không gian quyết định là đóng và kết quả kiểm chứng máy móc được; nếu không thì nên cải thiện ngữ cảnh và khả năng biểu đạt của công cụ, để lợi ích nâng cấp mô hình đến được mà không phải sửa vỏ.

---

## 3. Toàn cảnh kiến trúc

```
[Entry: TUI / Web / headless]
        │ prompt / steer
[Vỏ Host]
   ├── observer            chuyển tiếp tiến độ Worker + sự kiện phân công của Engine → chiếu UI/log
   ├── engine              vòng lặp xác định: LoadState → Route → kiểm tiền đề → chạy Worker → biên lính canh
   ├── đường can thiệp      Steer/Continue → phán quyết Arbiter → thực thi hành động (ngay / commit ở biên)
   └── usage / ngân sách / điểm dừng / quản lý mô hình
        │ gọi subagent.Runner.Run theo kiểu lập trình (tiến độ chuyển tiếp qua ToolProgress trong ctx)
[architect_short/long · writer · editor] (mỗi vai có run + context + mô hình riêng)
        │ gọi công cụ
[Tools]  novel_context · read_chapter · plan_chapter · draft_chapter · edit_chapter
         check_consistency · commit_chapter · save_review · save_arc_summary
         save_volume_summary · save_foundation
        │ nguyên tử từng tệp + phát lại lũy đẳng (commit dùng Saga lưu bền)
[Store: hệ thống tệp (tmp + rename)]
   Progress · Checkpoints · Outline · Drafts · Summaries · Characters · World
   · Signals · Decisions (kiểm toán phán quyết) · kho phản hồi · ghi chép vi phạm
```

| Tầng | Làm gì | Không làm gì |
|---|---|---|
| Entry | Trình bày, nhận đầu vào | Quyết định nghiệp vụ |
| Host/Engine | Vòng đời, thực thi Route, chạy Worker, biên lính canh, điều phối can thiệp | Phán đoán văn chương; ghi sự kiện sáng tác (hành động đổi trạng thái điều khiển đi qua lõi công cụ) |
| Arbiter | Phán quyết ngữ nghĩa (quyết định có cấu trúc) | Tự sáng tác; thực hiện hành động |
| Workers | Suy nghĩ, viết, duyệt | Đọc ghi Store trực tiếp (bắt buộc qua công cụ) |
| Tools | IO nguyên tử từng tệp + lỗi tường minh + lũy đẳng; commit dùng Saga | Chỉ thị điều phối xuyên subagent |
| Store | Ghi xuống hệ thống tệp | Logic nghiệp vụ |

Phụ thuộc một chiều: `entry → host → agents/arbiter → tools → store → domain`; `flow` là gói chính sách thuần ở tầng cao (trên store, dưới host). Độc lập theo chiều ngang: `errs/` tầng nào cũng tham chiếu được, `diag/` đăng ký luồng sự kiện host + chỉ đọc `store/`.

---

## 4. Mô hình dữ liệu

### 4.1 BookMetadata và Progress

`BookMetadata` là nguồn sự kiện duy nhất cho tên sách và giới thiệu dành cho độc giả, lưu bền tại `meta/book.json`; `book.md` chỉ là bản chiếu cho người đọc. Premise không lưu lại tên sách, Progress cũng không mang thông tin tác phẩm.

```go
type BookMetadata struct {
    Title    string
    Synopsis string
}
```

Progress (`internal/domain/runtime.go`) chỉ ghi trạng thái vận hành:

```go
type Progress struct {
    Phase             Phase           // init / premise / outline / writing / complete
    CurrentChapter    int
    TotalChapters     int
    CompletedChapters []int
    TotalWordCount    int
    ChapterWordCounts map[int]int
    InProgressChapter int             // chương đang viết
    Flow              FlowState       // writing / reviewing / rewriting / polishing / steering
    PendingRewrites   []int
    StrandHistory     []string        // chuỗi dominant_strand
    HookHistory       []string        // chuỗi hook_type
    CurrentVolume, CurrentArc int     // phân tầng truyện dài
    Layered           bool
}
```

Logic điều khiển chỉ đọc các trường sự kiện trên, không phụ thuộc "thời điểm cập nhật" nào — thông tin thời gian do `OccurredAt` của checkpoint mang.

RunMeta (`meta/run.json`) mang **ý định vận hành của người dùng** (không phải sự kiện sáng tác): PlanningTier, PlanStart (phán quyết khởi động được cố định, căn cứ duy nhất để khôi phục khi crash ở giai đoạn lập kế hoạch), PendingSteer (bảo vệ crash cho can thiệp, slot một lượt đang bay), AdvanceMode / AdvancePermitChapter (chính sách nghiệm thu từng chương và giấy phép chương chính xác), AdvanceHold (tạm dừng một lần do can thiệp ký). `RunMeta.Init` giữ nguyên mọi trường ý định qua các lần khởi động.

### 4.2 Checkpoint (`internal/domain/checkpoint.go`)

```go
type Scope      struct { Kind ScopeKind; Chapter, Volume, Arc int }
type Checkpoint struct {
    Seq        int64       // tự tăng đơn điệu
    Scope      Scope       // chapter / arc / volume / global
    Step       string      // plan / draft / commit / review / arc_summary / ...
    Artifact   string
    Digest     string
    OccurredAt time.Time
}
```

Lưu trữ: `meta/checkpoints.jsonl`, chỉ nối thêm. Ghi lặp cùng `Scope+Step+Digest` được coi là lũy đẳng, không sinh dòng mới.

### 4.3 Artifact và sự kiện phụ

Artifact nằm ở `store/outline.go` `drafts.go` `summaries.go` `characters.go` `world.go`.

- **Signals**: `PendingCommit` (khôi phục commit bị gián đoạn). Đọc lúc khởi động/khôi phục, không đọc lúc chạy.
- **Decisions** (`meta/decisions.jsonl`): bản ghi kiểm toán mỗi lần phán quyết của Arbiter (facts+input+decision), phát lại offline được; **không phải nguồn dữ liệu khôi phục** (khôi phục chỉ dựa Progress/Checkpoint/RunMeta).
- **Sự kiện thế giới tăng dần**: dòng thời gian và biến đổi trạng thái nhân vật được nối thêm vào `timeline.jsonl` và `meta/state_changes.jsonl`; trong process duy trì chỉ mục khử trùng, commit bình thường chỉ ghi phần tăng của chương. Mảng JSON bản cũ được di chuyển ở lần nối kế theo giao thức lũy đẳng "ghi nguyên tử nhật ký mới trước, xóa tệp cũ sau"; `timeline.md` là hình chiếu cho người đọc, dựng lại được.
- **Kho phản hồi dàn ý** (`meta/outline_feedback.jsonl`): phản hồi thông thường của writer được tiêu thụ ở thao tác cấu trúc kế tiếp; nếu bản sửa chính văn từ bên ngoài ảnh hưởng cốt truyện thì ưu tiên giao architect trước khi viết tiếp, xử lý xong thì xóa.
- **View vi phạm máy móc**: `novel_context(chapter=N)` tính tại chỗ từ chính văn đã tiếp nhận của chương và `user_rules` hiện tại, cho editor tiêu thụ; không duy trì công cụ riêng có thể lệch với chính văn hoặc quy tắc.

### 4.4 Đại cương phân tầng và hội tụ khi hoàn thành (tập kết)

Lập kế hoạch cuộn (neo la bàn + khung tập + mở rộng cung theo nhu cầu) giải quyết "mở và lăn", nhưng biến "khi nào kết" từ một con số thành phán quyết mở ở cuối mỗi tập — sự hội tụ khi hoàn thành phải được thiết kế tường minh, nếu không sẽ xuất hiện hai loại bế tắc: sổ sách viết hết mà truyện không khép được (vòng chết viết tiếp vượt biên, đã sửa bằng dự phòng cấu trúc) và truyện kể xong mà sổ không cho dừng (estimated_scale đánh giá cao + ngưỡng hoàn thành bác cứng → bơm nước hoặc ngắt).

**Tập kết là khái niệm hạng nhất của sự hội tụ**, hoàn thành = một lần phán hướng + một đoạn trượt tất định:

- **Tuyên bố (LLM phán ngữ nghĩa)**: cuối tập architect chọn một trong ba — append_volume (tiếp tục) / append_volume kèm `"final": true` (tập kết) / complete_book (điều kiện đã thỏa ngay lúc này). estimated_scale trong phán định hoàn thành là **bằng chứng chứ không phải quyền phủ quyết**.
- **Thực thi (mã tra sự kiện)**: sự kiện tập kết = `domain.FinaleVolume`. Cấu trúc tập cuối viết xong (`layeredStructurallyComplete`) **và đủ bộ ba kết tập (xét duyệt cung / tóm tắt cung / tóm tắt tập)** thì tự MarkComplete — việc hoàn thành không chen trước cổng chất lượng của editor. Sách chưa tuyên bố vẫn đi `layeredBookComplete` cấp chất lượng (phục bút + mạch dài về 0).
- **Giải trừ (suy từ dữ liệu, không có công cụ hoàn tác)**: tuyên bố rồi lại nối thêm tập mới không đánh dấu → trạng thái khép tự giải trừ. Trạng thái luôn suy được từ layered_outline.
- **Phân công phán định hoàn thành**: cuối tập, nhánh Route số 10 phân architect_long đi qua danh sách phán định hoàn thành — quyền phán hoàn thành thuộc architect (một Worker), không ở mặt điều khiển.

---

## 5. Quy ước công cụ

Công cụ là điểm tương tác duy nhất giữa tầng sự kiện và Agent.

### 5.1 Công cụ đọc

`novel_context(scope)` / `read_chapter(n)` — gọi lúc nào cũng được, không phụ thuộc trạng thái tiền đề, trả đủ dữ liệu để LLM quyết định độc lập. `novel_context(chapter=N)` còn inject vi phạm máy móc của chương đó (nếu có); đường architect inject tóm tắt cung của tập đã xong/tập hiện tại, snapshot nhân vật, kho phản hồi dàn ý và trạng thái foundation. Tổng quan lập kế hoạch truyện dài chỉ mang chương của cung hiện tại, các tập/cung còn lại giữ khung cấu trúc; khi đọc chính xác bằng `novel_context(volume=V, arc=A)`, cung đã mở trả chi tiết chương, cung chưa mở trả mục tiêu khung. Khi mở cung, nội dung đã xảy ra là sự thật, khung chỉ là kế hoạch; Architect dùng `expand_next_arc` để sửa đồng bộ title/goal của cung khung kế và mở rộng chương, vị trí đích do hệ thống xác định.

### 5.2 Công cụ ghi (nguyên tử từng tệp + ngữ nghĩa khôi phục phân cấp)

Ghi từng tệp là nguyên tử; các bước nhiều tệp không hứa nguyên tử kiểu cơ sở dữ liệu. Commit thường và commit làm lại của `commit_chapter` dùng chung `PendingCommit`, tiến theo "ý định đầy đủ → artifact/trạng thái → Progress → checkpoint → xóa ý định"; khôi phục chỉ dùng payload chuẩn tắc và snapshot chính văn đã ghi lần đầu, cấm dùng tham số mô hình sinh lại sau khởi động hay draft đã bị ghi đè. Các thao tác cấu trúc như `expand_next_arc` / `append_volume` không có ý định lưu bền, chỉ hứa phát lại lũy đẳng cùng tham số, sửa view dẫn xuất và trả lỗi tường minh.

| Công cụ | Artifact | Step |
|---|---|---|
| `save_book` | meta/book.json + book.md | book |
| `plan_chapter` | drafts/chXX.plan.json | plan |
| `draft_chapter` | drafts/chXX.draft.md | draft |
| `edit_chapter` | drafts/chXX.draft.md | edit |
| `check_consistency` | không có (chỉ đọc, trả inline) | consistency_check |
| `commit_chapter` | chapters/chXX.md + Progress (+ kho phản hồi/ghi chép vi phạm best-effort) | commit |
| `save_review` | reviews/chXX.json (global là chXX-global.json) | review |
| `save_review_check` | recheck.result trong bản xét duyệt gốc | review_check |
| `save_arc_summary` | summaries/arc-vNNaNN.json | arc_summary |
| `save_volume_summary` | summaries/vol-vNN.json | volume_summary |
| `save_foundation` | foundation/*.json (append_volume/update_compass thành công là tiêu thụ kho phản hồi) | premise / outline / layered_outline / characters / world_rules / append_volume / update_compass / complete_book |
| `expand_next_arc` | layered_outline.json (thành công là tiêu thụ kho phản hồi) | Hệ thống định vị cung khung kế; mô hình chỉ nộp title / goal / chapters |

`commit_chapter` đảm nhận phát hiện hoàn thành cung/tập/cả sách, trả sự kiện có cấu trúc; `save_review` không phán theo ngưỡng văn chương, chỉ kiểm sự kiện xét duyệt và ánh xạ nguyên tử verdict của Editor thành Flow và hàng đợi làm lại.
`accept` không được đồng thời chứa `critical/error`; tổ hợp mâu thuẫn sẽ yêu cầu Editor sửa kết luận hoặc mức nghiêm trọng, không tự sửa `requires_change` hay mở rộng phạm vi làm lại.

`save_review` tự thu `basis` từ các bản ghi chương đã tiếp nhận, lưu theo chương `chapter / revision / content_sha256`:
xét duyệt một chương phủ chương đó, xét duyệt cung phủ cung đó, xét duyệt toàn cục phủ các chương đã xong tính đến điểm cuối xét duyệt.
`save_review_check` lưu riêng phiên bản rà lại của chương đã sửa tại `recheck.result.basis`; thử lại việc lưu thì dùng snapshot gốc.
Phiên bản chỉ để truy vết kiểm toán, không inject vào ngữ cảnh mô hình, cũng không tham gia `HasArcReview`, định tuyến hay phán đoán tự xét lại.
Xét duyệt cũ và rà soát cũ thiếu `basis` nghĩa là phiên bản không rõ, không truy bổ; khi lưu mới mà bản ghi tiếp nhận thiếu hoặc hỏng thì báo lỗi.

Chính văn đổi do làm lại nội bộ sẽ vô hiệu hóa tóm tắt, snapshot nhân vật và quy tắc phong cách của **cung đó** cùng tóm tắt tập chứa nó trước khi ghi đè bản chốt;
cung/tập khác giữ nguyên, đổi chỉ tiêu đề và định dạng dòng không kích hoạt dựng lại. Việc vô hiệu đi theo giao thức khôi phục `PendingCommit`,
sau khi hàng đợi làm lại và lượt rà một lần hoàn tất, các định tuyến tổng hợp sẵn có dựng lại artifact thiếu, không xóa xét duyệt gốc hay khởi động lại cả vòng chấm.
Xét duyệt gốc ghi phiên bản sau sửa qua `revised_chapters`, chỗ sửa không được `recheck.result.basis` cùng phiên bản phủ thì trong chẩn đoán
đánh dấu rõ là chưa rà lại; hoàn thành sách nghĩa là việc viết và tổng hợp kết thúc, không có nghĩa các chỗ sửa này đã được nghiệm thu lại.
Cả tự hoàn thành lẫn `complete_book` tường minh đều chờ dựng lại tổng hợp xong; mở lại sách vẫn kết theo cấu trúc trọn vẹn, tránh mạch dài cũ chặn.
Quy tắc phong cách cung được lưu thêm ở `meta/style_rules/vNNaNN.json`, dựng lại cung cũ chỉ cập nhật quy tắc cung đó, không đè quy tắc hiện hành của cung sau,
thử lại việc lưu vẫn đối chiếu artifact của cung đó và giữ bảo vệ chống ghi đè khi nội dung khác.

Xét duyệt mới chỉ nối thêm yêu cầu làm lại: giữ thứ tự và lý do sẵn có của `PendingRewrites`, khử trùng rồi nối chương mới, không được ngầm hủy nhiệm vụ chưa xong.
Xét duyệt đạt cũng không xóa hàng đợi cũ; chỉ khi thật sự hoàn thành chương tương ứng hoặc hủy tường minh mới ra khỏi hàng.

Việc làm lại chính văn do xét duyệt được đăng ký vào `recheck.chapters` của bản xét duyệt gốc trước khi ghi đè bản chốt; chỉ sửa tiêu đề thì không đăng ký.
Khi cả lô `PendingRewrites` cạn, Router phân một lượt rà định hướng trước khi tóm tắt và viết tiếp: chỉ đọc lại chương đã sửa,
đối chiếu các vấn đề xét duyệt gốc yêu cầu sửa, lưu kết luận qua `save_review_check`, không chấm lại toàn bộ.
Có `recheck.result` là không tự rà lại nữa; mục chưa giải quyết giữ số thứ tự vấn đề gốc và bằng chứng chính văn hiện tại, chẩn đoán hiện cảnh báo,
không thêm vòng làm lại kế. Trạng thái rà được lưu bền trong bản xét duyệt gốc, khởi động lại dùng tiếp; khi còn chờ rà không được đánh dấu hoàn thành cả sách sớm.
Việc kiểm sự kiện không đảo ngược xuyên chương và tiến triển xuyên cung gộp vào xét duyệt của Editor sẵn có; vấn đề tóm lược và kết quả rà của xét duyệt gần nhất được truyền theo
ngữ cảnh Architect hiện có, hấp thụ khi mở cung/nối tập tự nhiên, không phân thêm nhiệm vụ kiểm tra.

`edit_chapter` là lớp bọc mỏng của `agentcore.EditTool`, chỉ cho sửa chương đã hoàn thành và nằm trong `PendingRewrites`; bản nháp đầu của chương mới phải ghi đè cả chương qua `draft_chapter(mode="write")`.

### 5.3 Phân tầng lỗi

| Loại lỗi | Tầng xử lý | Hành động |
|---|---|---|
| Timeout mạng / EOF streaming | Tools | Thử lại 3 lần |
| provider 429/503 | litellm | failover sang provider dự phòng |
| Xác thực / mô hình không tồn tại | Tools | terminal đẩy lên |
| Thiếu artifact tiền đề | Tools | conflict đẩy lên, LLM gọi `novel_context` rồi thử lại |
| Tham số công cụ sai | Tools | validation đẩy lên, LLM sửa tham số |
| retryable (stream-idle...) | tầng subagent | MaxRetries=7 thử lại tại chỗ, không ra khỏi Worker |
| Worker thất bại (guard leo thang/hard_stop...) | Engine | Lỗi xác định tạm dừng ngay; còn lại thử lại cùng chỉ thị một lần → Arbiter phán retry/reroute/abort |
| Bế tắc (cùng chỉ thị định tuyến tái hiện liên tiếp) | Engine | 3 lần tham vấn Arbiter, 5 lần ngắt cứng và tạm dừng |
| Phản hồi streaming rỗng / suy nghĩ dài | litellm (`StreamIdleTimeout=5min`) | watchdog kích hoạt thử lại |

### 5.4 Lũy đẳng

Trước khi thực hiện, mỗi công cụ ghi kiểm checkpoint: nếu `Step+Digest` của checkpoint mới nhất trong scope hiện tại giống lần này thì trả ngay sản phẩm đã có. Thử lại và phân công lặp sau khi khôi phục crash đều an toàn — đây cũng là nền tảng để mô hình khôi phục của Engine (đọc store chạy tiếp) đứng vững.

---

## 6. Lắp ráp Worker

> Một Prompt siêu lớn + một Agent chạy hết một cuốn sách về lý thuyết là làm được, nhưng ba điều cản trở ổn định: **bùng nổ ngữ cảnh** (200 chương nén mạnh mấy cũng thoái hóa), **nhiễu trách nhiệm** (lập kế hoạch cần chặt chẽ / viết cần tưởng tượng / xét duyệt cần phê phán, trộn chung một prompt thì loãng nhau), **mất lợi ích dị cấu mô hình** (chọn mô hình riêng cho lập kế hoạch/viết/duyệt là dư địa tối ưu chi phí/chất lượng đáng kể). Nên cần cấu trúc nhiều Worker.

### 6.1 Lắp ráp và chạy

`agents.BuildWorkers` (`internal/agents/build.go`) lắp ba loại Worker thành một `subagent.Runner`: Engine gọi thẳng `Run(agent, task)`, mỗi lần là một `agentcore.AgentLoop` trọn vẹn (context riêng, mô hình riêng, retry riêng). Toàn bộ phần lắp có hiệu lực một lần: mô hình theo vai + failover, prompt cache key (#seq tăng mỗi spawn), ThinkingLevel, UsageRecorder/SessionLogger (OnMessage), ContextManagerFactory của Writer (dựng lại cửa sổ khi đổi /model), RestorePack, StopGuardFactory, StopAfterTools.

Tiến độ Worker được chiếu từ hai loại sự kiện: sự kiện thô của `AgentLoop` định biên vòng đời phản hồi mô hình, `ToolProgress` chuyển tiếp việc chạy công cụ, chính văn streaming, thinking, retry và context. Việc mô hình sinh tham số công cụ tính cho MODEL, chỉ khi thật sự vào `ToolExecStart` mới tính cho TOOL.

```
Engine ── Runner.Run(agent, task) ──▶ architect_short/long · writer · editor
                                          │ gọi công cụ
                                        Store (phương tiện cộng tác, Worker không giao tiếp trực tiếp)
```

`bootstrap.ModelSet` hỗ trợ mô hình theo vai: architect/writer/editor cấu hình độc lập + provider failover. Writer chạy Sonnet thay vì Opus trên truyện dài 200 chương có thể tiết kiệm một bậc độ lớn chi phí. Arbiter dùng thống nhất mô hình Default (tính phí qua usageTrackedModel), hiện chưa mở cấu hình vai riêng.

### 6.2 Ba chế độ cộng tác

Worker không giao tiếp trực tiếp, mọi thông tin chảy qua artifact có cấu trúc trong Store:

**Mô thức A · bàn giao tuần tự (xương sống)**: Route phân Architect lập kế hoạch → Writer chương 1..N → Editor xét duyệt cuối cung → Writer viết lại. "Kế tiếp phân cho ai" ở mỗi bước do Route suy từ sự kiện.

**Mô thức B · vòng phản hồi**: Writer báo độ lệch dàn ý khi commit → kho phản hồi ghi đĩa (chỉ sách phân tầng) → thao tác cấu trúc kế của Architect tham khảo qua novel_context → thao tác thành công là tiêu thụ và xóa. Writer không gọi thẳng Architect, phản hồi đi qua tầng sự kiện.

**Mô thức C · mở khung (lập kế hoạch cuộn)**: sau commit, sự kiện cho thấy cung kế còn là khung → Route (hoặc precheck của Engine) phân architect_long mở rộng → Writer viết tiếp. Năng lực "lập kế hoạch cuộn" của truyện dài chính là vòng kín này.

### 6.3 Ràng buộc quy trình Worker bằng mã (không dựa nạng prompt)

> Quy trình writer thời đầu dựa vào ràng buộc "tiến hành đúng theo thứ tự sau" trong `writer.md`. LLM thường vi phạm — bỏ qua plan draft luôn, viết chính văn vào khung chat mà không ghi đĩa. **Ràng buộc quy trình bằng prompt không ổn định**, mô hình nâng cấp còn có thể khiến nó "không tuân thủ một cách sáng tạo".

Bốn tầng ràng buộc mã (đồng thời có hiệu lực):

| Tầng | Điểm đặt | Tác dụng |
|---|---|---|
| `StopAfterTools` / `StopAfterToolResult` | SubAgentConfig trong `agents/build.go` | Công cụ then chốt thành công là thoát Worker run (thoát ở trạng thái cuối vẫn hỏi StopGuard, xem test hợp đồng). Writer trúng `commit_chapter` là dừng; `save_review`/`save_review_check`/`save_arc_summary`/`save_volume_summary` của Editor và việc kết cung/tập của Architect đi qua `StopAfterToolResult` |
| `CheckpointDeltaGuard` | `agents/guard/subagent_guards.go` | Lấy checkpoint baseline làm ranh, trước khi kết thúc lượt phải thấy checkpoint mới của step tương ứng, nếu không thì từ chối `end_turn`; chặn liên tiếp 3 lần thì leo thang terminate (dự phòng vòng chết của mô hình yếu). Guard của Editor nhận biết nhiệm vụ: được phân làm tóm tắt mà chỉ rà lại thì không tính là xong |
| `next_step` nội tuyến trong công cụ | trường trong giá trị trả về của công cụ | Mỗi sự kiện kèm "gợi ý bước kế", LLM thấy sự kiện là biết bước kế |
| Kiểm quyền sở hữu/tiền đề trong công cụ | `edit_chapter` `commit_chapter`... | Chặn vật lý ở tầng dữ liệu: sửa định điểm bản nháp đầu, sửa chương đã xong không nằm trong hàng đợi, commit rỗng đều bị từ chối, `ConcurrencySafe=false` ngăn tranh chấp đồng thời |

writer.md chỉ đảm nhận: giao thức thực thi, mô hình nhận thức tiếp tục sau gián đoạn, đọc khế ước chương; tiêu chuẩn viết nằm ở tầng văn phong (điền placeholder `{{VOICE}}`, người dùng ghi đè được, xem `docs/voice-layer.md`). **Đây chính là tiền đề để dám mở tầng văn phong cho người dùng: bất biến nằm ở tầng công cụ, prompt sửa thoải mái cũng không hỏng máy trạng thái.**

### 6.4 Phụ thuộc agentcore

`../agentcore` là thư viện Agent chung của chính dự án (liên kết bằng go.work). Các primitive Engine dùng: `subagent.Runner.Run` (gọi thẳng theo kiểu lập trình, kết quả và chuỗi lỗi có kiểu — phân loại như `errors.Is(err, subagent.ErrUnknownAgent)` không phụ thuộc câu chữ lỗi), `ToolProgress` trong ctx (chuyển tiếp sự kiện), `subagent.Config`, `StopGuard`/`StopAfterTools`. `subagent.Tool` chỉ dành cho host cần phơi Runner cho mô hình qua `Runner.AsTool()`, AINovel không đi qua tầng này.

**Biên sửa đổi**: được vào agentcore — chiến lược ContextManager mới, adapter provider mới, loại sự kiện mới; không vào agentcore — mô hình nghiệp vụ và công cụ nghiệp vụ. Tiêu chí: giả sử sau này agentcore được coding agent / agent chăm sóc khách hàng dùng, năng lực mới còn có ý nghĩa ở đó thì mới được vào. **Cấm viết bản vá dự phòng ở tầng ứng dụng** — thiếu năng lực thì sửa thẳng thượng nguồn.

**Test hợp đồng** (`internal/agents/agentcore_contract_test.go`, 6 cái, đều chạy qua `Runner.Run`): ghim các hành vi framework mà dự án phụ thuộc thành khẳng định thực thi được (thoát trạng thái cuối có hỏi StopGuard, Error/Aborted không chạm guard, chuỗi lỗi Escalate khớp được bằng `errors.Is`, `ErrUnknownAgent` có kiểu của `Run`, tiến độ lỗi công cụ đầy đủ và là văn bản thuần). **Trước khi bump agentcore phải xanh toàn bộ** — comment sẽ lỗi thời, test thì không (kỷ luật này đã một lần bắt được giả định mất hiệu lực và tiết kiệm một workaround).

### 6.5 Prompt cache

Đòn bẩy chi phí thứ hai khi chạy dài (thứ nhất là chọn mô hình). Bản giảng giải đầy đủ xem `docs/prompt-cache-design.md`. Phân công ba tầng: **litellm chỉ dịch giao thức**, **agentcore quyết định đặt cache và danh tính**, **ainovel đấu nối bằng một dòng cấu hình**.

Tiền đề của lợi ích cache là **byte tiền tố request ổn định**, được ba kỷ luật bảo đảm (đều ở agentcore):

1. **tools tất định về byte** — Description/Schema dựng lại mỗi lần, mọi việc lặp map đều sắp xếp trước
2. **lịch sử append-only** — tin nhắn chỉ nối thêm không viết lại; nén ngữ cảnh là giao dịch tường minh "trả một lần miss toàn bộ để đổi lấy cửa sổ", hình chiếu bắt buộc `CommitOnProject`
3. **nội dung động đẩy xuống đuôi** — phong bì/chỉ thị đều nối ở đuôi, không bao giờ ghi ngược tin nhắn sớm

Cấu hình theo "mỗi sách một gốc, mỗi vai một tên, mỗi phiên một key": hệ OpenAI dùng `PromptCacheKey = nvl-<hash sách>-<vai>#<số spawn>` làm route affinity (mặc định chỉ gửi cho endpoint chính thức, trạm trung chuyển bật tường minh được); hệ Claude dùng breakpoint trượt `CacheLastMessage: "ephemeral"` + breakpoint sàn system. Worker luôn khai ý định cache, client OpenAI gỡ breakpoint tường minh ở biên request, mặc định dùng cache tự động, tránh việc một số mô hình từ chối `prompt_cache_breakpoint` hoặc kết quả công cụ của Responses bị kiểm cục bộ thất bại. Chiến lược đổi theo client thực tế, phủ cả `/model`, cập nhật cấu hình và fallback (xem `docs/prompt-cache-design.md` §7.3). **Vạch đỏ chốt khóa**: mọi đại lượng vào khóa cache được đóng băng ngay lần tính đầu trong phiên, thà cũ còn hơn vỡ cache. Việc phát hiện đứt gãy (`host/usage.go noteCacheBreak`) chỉ quan sát không sửa, số đếm vào `usage.json cache_breaks` và bảng cache trong TUI.

---

## 7. Engine và Arbiter

### 7.1 Vòng lặp Engine (`internal/host/engine.go`)

```
for {
    áp dụng hành động đổi trạng thái điều khiển của can thiệp (rút hết; hold+dispatch dựng sự kiện làm lại trước)
    advanceGate.HandleBoundary() // tiêu thụ hold + đối chiếu giấy phép review
    inst := phiếu việc can thiệp ?? Route(LoadState) ?? planStartFallback
    inst == nil → return          // hoàn thành sách / dừng ngữ nghĩa, chờ Continue
    precheck(inst)                // hóa thân tính xác định của ToolGate cũ: thời hoàn thành thì bỏ phân công;
                                  // chương đích của writer chưa mở → chuyển sang architect mở rộng
    advanceGate.Allow(inst)       // chỉ chặn chương mới tiến lên chưa được cấp phép
    trackDeadlock(inst)           // cùng Agent+Task tái hiện liên tiếp: 3 lần hỏi Arbiter, 5 lần ngắt
    runWorker(inst)               // subagent.Runner.Run + chuyển tiếp tiến độ + sự kiện DISPATCH
    phân loại lỗi: lỗi xác định → tạm dừng; lỗi đầu thử lại một lần; lỗi nữa → Arbiter (retry/reroute/abort)
    biên chính sách: budget → advanceGate
}
```

Một goroutine chạy tuần tự; cancel `ctx` = tạm dừng (checkpoint bảo đảm không mất). **Trạng thái điều khiển chỉ đổi ở biên vòng lặp**: hold/reopen/dispatch của can thiệp xếp hàng đến biên mới commit (tổ hợp hold+dispatch thực hiện phiếu việc dựng hàng đợi trước, rồi mới cho Gate tiêu thụ hold); answer/rules thực thi ngay. Chế độ `review` chỉ ràng buộc chương mới tiến lên, không chặn làm lại, xét duyệt, bảo trì cấu trúc và khôi phục commit. Phiếu việc của Arbiter được đối chiếu Expect trước khi thực hiện (các trường ngữ nghĩa Phase/Flow/QueueHead; CheckpointSeq chỉ kiểm toán, không đối chiếu — lúc can thiệp worker thường đang chạy, seq ắt đổi), không khớp thì bỏ và gửi can thiệp gốc **đồng bộ** quay lại đường phán quyết đầy đủ để hỏi lại.

### 7.2 Arbiter (`internal/arbiter/`)

Bốn tình huống, mỗi tình huống một cặp `Collect*Facts` (biên IO) / `Decide*` (ngoài request mô hình do bộ thực thi thống nhất quản lý thì không IO, phát lại offline được) + kiểu Decision riêng (hành động không khớp tình huống thì không biểu diễn được về kiểu):

| Tình huống | Kích hoạt | Kiểu quyết định |
|---|---|---|
| `plan_start` | Mở sách mới | Chọn planner short/long + mở rộng yêu cầu quá ngắn |
| `intervention` | Người dùng can thiệp | tổ hợp answer/rules/hold/reopen/dispatch (thứ tự thực hiện do Engine cố định) |
| `worker_failure` | Worker báo lỗi và phân loại tính xác định không có lối ra | retry / reroute / abort |
| `deadlock` | Cùng chỉ thị lặp mà không tiến triển | retry / reroute / abort |

Đường thất bại: bộ thực thi cấu trúc thống nhất chọn JSON Schema nguyên sinh hoặc hợp đồng prompt theo năng lực; lỗi định dạng/Schema ở chế độ prompt và lỗi kiểm nghiệp vụ ở cả hai chế độ phản hồi nguyên nhân chính xác cho mô hình sửa tiếp đến khi thành công hoặc `context` kết thúc, không đặt giới hạn số lần. Vi phạm hợp đồng nguyên sinh, từ chối, cắt cụt, kết thúc lỗi và lỗi request không thể retry trả về tường minh ngay; can thiệp không sinh ghi nào, khởi động báo lỗi tường minh, failure/deadlock tạm dừng bảo thủ. **Đầu ra của Arbiter cũng không đáng tin như mọi đầu ra LLM** — sau khi kiểm JSON Schema, `Validate` tiếp tục kiểm máy móc theo sự kiện (ràng buộc phase, reopen chỉ khi đã hoàn thành, chương vượt biên). Lượng dùng đi vào hệ ngân sách và usage qua `usageTrackedModel`.

### 7.3 Vỏ Host (`internal/host/host.go`)

Vòng đời (`StartPrepared`/`Resume`/`Continue`/`Steer`/`Abort`/`Close`), điều phối can thiệp (FIFO tuần tự + bảo vệ crash PendingSteer), chiếu sự kiện, quản lý mô hình. Kênh quan sát `Events`/`Stream`/`Done`, UI gộp `Snapshot()`, các lối mở rộng (nhập/xuất/đồng sáng tác/phỏng tác/đổi mô hình).

`runEnded` (callback engine.onDone) định trạng thái cuối theo sự kiện của store: Phase=Complete → completed + tổng kết hoàn thành tất định (không gọi LLM); còn lại → idle/paused. **Cấm mọi logic "tự chạy tiếp" xuất hiện ở đây** (bài học lịch sử §10 mục 5).

---

## 8. Khởi động, khôi phục và can thiệp

### 8.1 Tạo mới

```
User: "yêu cầu một câu"
  → StartPrepared(raw)
    → Progress.Init / Checkpoints.Reset
    → StartPrompt cố định vào RunMeta (sự kiện đầu vào ghi đĩa trước phán quyết)
    → Arbiter phán plan_start (chọn planner + mở rộng yêu cầu) → thất bại báo lỗi tường minh (kiểm toán kèm error)
    → PlanStartRecord cố định vào RunMeta (phán quyết ghi sự kiện trước, rồi mới khởi thực thi)
    → engine.start (chỉ thị phân công đầu tiên)
```

Phán quyết thất bại không phải ngõ cụt: StartPrompt đã có, mọi lần khôi phục/tiếp tục sau đó đều được engine phán bù (xem §8.2).

### 8.2 Khôi phục (khởi động lại sau crash)

```
Process khởi động → resumeLabel (chỉ nhãn UI) → cảnh báo nhất quán → AdvanceGate đối chiếu
  → có PendingSteer → đi đồng bộ đường phán quyết can thiệp (can thiệp có hiệu lực trước khi chạy tiếp) rồi kéo engine lên
  → nếu không thì engine.start(nil): chỉ khôi phục sự kiện, Route tính lại từ store để chạy tiếp
```

Không có phiên hội thoại nào cần khôi phục. Crash ở giai đoạn lập kế hoạch (phán quyết đã ghi đĩa, foundation đầu tiên chưa ghi) được `planStartFallback` phân tiếp theo PlanStartRecord, không làm lại phán quyết đã có. Nếu phán quyết khởi động **chưa từng hoàn thành** (mô hình lỗi lúc khởi động), `planStartFallback` phán bù tại chỗ theo StartPrompt — đây là thử lại lần phán đầu, không vi phạm "khôi phục không phán lại"; phán bù thất bại thì tạm dừng và thông báo tường minh, không được dừng im lặng. Phân công lặp an toàn nhờ lũy đẳng của công cụ (§5.4).

### 8.3 Người dùng can thiệp

`Steer`/`Continue` đi thống nhất đường phán quyết Arbiter (`doIntervention`):

```
Lưu bền PendingSteer (bảo vệ crash) → Collect facts → Decide (cỡ giây)
  → ghi decisions.jsonl → hiển thị answer / ghi đĩa rules ngay
  → hold/reopen/dispatch xếp hàng commit ở biên (engine đang dừng thì thực hiện ngay và kéo engine theo ý định)
  → mọi hành động thành công → xóa nguyên tử PendingSteer (ClearHandledSteer)
```

Bảo vệ crash là **lưu bền một lượt đang bay theo kiểu best-effort**: lần đầu `SetPendingSteer` thất bại sẽ báo lỗi tường minh và dừng phán quyết, tuyệt đối không chạy tiếp khi không có bản ghi khôi phục; thời gian phán quyết, hành động thất bại (giữ lại để phát lại), thoát bình thường/Abort (defer lưu lại phiếu việc còn sót) đều được bảo vệ. Vẫn còn hai cửa sổ tuyên bố rõ là không bảo đảm — bị kill cứng sau khi phiếu việc vào hàng đợi thực thi trong bộ nhớ (cỡ mili giây), đầu vào đồng thời đang chờ interMu. Người dùng có mặt sẽ nhận ra, chi phí gửi lại cỡ giây.

**Tầng lưu bền cho can thiệp dài hạn**: quy tắc phong cách/chất lượng viết được hành động `rules` của phán quyết chuẩn hóa qua `userrules.Service` vào snapshot quy tắc của sách, `novel_context` inject `working_memory.user_rules` — có hiệu lực xuyên nén, xuyên khởi động (xem [snapshot quy tắc người dùng](user-rules-runtime.md)). Các lối ra còn lại vốn ghi vào store (độ dài/cốt truyện → phân architect, sửa chương cũ → editor xếp PendingRewrites, làm lại sau hoàn thành → reopen).

### 8.4 Điều khiển việc tiến chương

`ChapterAdvanceGate` thống nhất thực hiện hai loại ý định người dùng ở hai thang thời gian khác nhau:

| Ý định | Nguồn | Ngữ nghĩa |
|---|---|---|
| `AdvanceMode=review` + permit chính xác | `/review on`, `/next` | Chính sách bền: mỗi chương mới tiến lên phải được cho qua riêng |
| `AdvanceHold` | Arbiter intervention | Ý định một lần: tạm dừng ở biên hiện tại, khi làm lại cạn, hoặc khi chương đích commit ổn định |

Giấy phép gắn với số chương. Chỉ khi chương đích vào CompletedChapters, PendingCommit đã xóa và checkpoint commit tồn tại mới tiêu thụ, nên crash ở bất kỳ cửa sổ nào của saga commit cũng không dùng cùng một giấy phép cho chương kế. Bất biến chi tiết xem [Chapter Advance Gate](chapter-advance-gate.md).

---

## 9. Cấu trúc thư mục

```
internal/
  domain/         dữ liệu thuần: Phase / FlowState / Progress / Checkpoint / Scope / Story / Plan /
                  Review / StateChange / quy tắc chuyển Phase-Flow
  store/          lưu bền trên hệ thống tệp (tmp+rename + điều phối lũy đẳng; commit có sự kiện theo giai đoạn Saga): progress / checkpoints / outline /
                  drafts / summaries / characters / world / signals / run_meta / runtime /
                  session / decisions (kiểm toán phán quyết)
  tools/          11 công cụ Agent, công cụ ghi nguyên tử từng tệp + lỗi tường minh + lũy đẳng; commit dùng thêm Saga lưu bền
  flow/           chính sách định tuyến (hàm thuần + biên IO): router.go (bảng quyết định Route) + state.go (LoadState)
                  + pause.go (phán điểm dừng)
  arbiter/        tầng phán quyết ngữ nghĩa (LLM-as-function): plan_start / intervention / failure (deadlock)
                  cặp hàm Collect/Decide theo tình huống + kiểu Decision theo tình huống + kiểm máy móc
  agents/         build.go lắp ba Worker (subagent.Runner, Engine gọi thẳng theo kiểu lập trình); ctxpack/ chiến lược nén ngữ cảnh Writer
    guard/        subagent_guards.go (CheckpointDeltaGuard ×3, lan can sự kiện của Worker)
  host/           host.go (vòng đời/điều phối can thiệp) + engine.go (vòng thực thi xác định) + observer*.go
                  + events.go + usage*.go + budget.go + advance_gate.go + resume.go + cocreate.go
    imp/          nhập tiểu thuyết ngoài kiểu biên dịch ngữ nghĩa: ingest → segment → analyze → synthesize → publish (suy trạng thái thuần + LLM làm hàm)
    exp/          xuất chương đã hoàn thành: TXT / EPUB 3; chỉ đọc
    adapt/        chuyển thể sách thành sản phẩm làm video (/video, xem docs/video.md)
    tts/          sách nói: mỗi chương một MP3 qua Vbee (xem docs/audiobook.md)
    comic/        truyện tranh: dựng trang, xuất PDF/CBZ/EPUB (xem docs/comic.md)
  entry/          tui (Bubble Tea) / web / headless / startup
  comicdraw/ imggen/ vbee/  dựng đồ họa trang truyện / sinh ảnh / client Vbee TTS
  bootstrap/      config + ModelSet + provider failover + trình cài đặt
  eval/           đánh giá offline (A/B prompt/voice, hồi quy)
  diag/ errs/ models/ notify/ rules/ userrules/ stylestat/ ...

assets/
  prompts/        arbiter-plan-start / arbiter-intervention / arbiter-failure / architect-short|long
                  / writer (mẫu giao thức, placeholder {{VOICE}}) / editor / import-* / simulation-*
  voice.md        tiêu chuẩn viết (mặc định tích hợp của tầng văn phong; ghi đè ba tầng xem docs/voice-layer.md)
  references/     kỹ thuật viết + anti-ai-tone + mẫu thể loại...
  styles/         mặc định/kỳ ảo/ngôn tình/trinh thám (người dùng ghi đè/thêm được)

../agentcore     framework Agent chung (thư mục anh em go.work, thêm được năng lực chung, không thêm nghiệp vụ)
../litellm       cổng LLM
```

### 9.1 Cột mốc tiến hóa

| Thời gian | Tái cấu trúc | Kết quả ròng |
|---|---|---|
| 2026-04-10 | `internal/orchestrator/` (6342 dòng) → `host/` + `agents/` | lõi runtime -74% |
| 2026-04-20 | Hybrid Coordinator: dựng `host/flow/`, định tuyến gom về hàm thuần | tỷ lệ lỗi định tuyến tiệm cận 0 |
| 2026-05-02 | sửa agentcore suy nghĩ chậm/streaming; xóa bản vá chạy tiếp `idleResumeCount` | mimo / streaming suy nghĩ chậm chạy thông |
| 2026-06-05 | vòng kín lập kế hoạch cuộn + `/import` suy ngược để viết tiếp | 200+ chương chạy thông lần đầu |
| 2026-07-12 | **thay mặt điều khiển Engine + Arbiter**: vòng lặp dài của Coordinator và bảy miếng vá nghỉ hưu; tầng văn phong ghi đè ba tầng; năm vòng review đối kháng gia cố | mỗi biên bỏ một lần chuyển tiếp LLM; mặt điều khiển test offline 100%; phán quyết ngữ nghĩa phát lại được |
| 2026-07-15 | **đường ống biên dịch ngữ nghĩa `/import`**: bỏ quy tắc cắt viết cứng, chuyển sang biên dịch theo giai đoạn ingest→segment→analyze→synthesize→publish; suy trạng thái thuần (`NextAction(Facts)`) + artifact gắn dấu vân tay đầu vào, khôi phục lũy đẳng toàn trình | cách cắt tự mạnh lên theo năng lực mô hình; không enum giai đoạn trôi; ngắt giữa chừng tiếp được, mặt điều khiển test offline được |

Thực nghiệm: hy3-preview free 12 chương / 73 phút, mimo-v2.5-pro 10 chương / 84.000 chữ, đều chạy xong một lần; truyện dài gpt-5.4 "Phàm Cốt" 235 chương / 1,27 triệu chữ chạy thông vòng kín lập kế hoạch cuộn (số liệu thời Coordinator, lần chạy đầu thời Engine chờ bổ sung).

---

## 10. Những điều rõ ràng không làm

Vi phạm là dấu hiệu kiến trúc lệch.

1. **Không đưa vào khái niệm Task / Job / WorkItem**. "Nhiệm vụ hiện tại" hiển thị trên UI là hình chiếu của luồng sự kiện, không phải sự kiện.
2. **Không phát minh bộ điều phối thứ hai ngoài Route**. Mọi "kế tiếp phân cho ai" phải qua bảng quyết định Route (đặc tả vét cạn ghim chặt) hoặc phán quyết Arbiter (ghi đĩa kiểm toán), không cho phân công bằng if-else rải rác.
3. **Không làm cơ chế "chạy tiếp khi rảnh"**. Vòng lặp Engine kết thúc = Host vào trạng thái cuối; chạy lại chỉ bằng `Continue` của người dùng hoặc khởi động lại `Resume`.
4. **Không thêm quy huấn hành vi vào prompt**. Cần lan can hành vi nghĩa là phân tầng sai — bất biến đưa vào tiền đề công cụ, phán đoán vào Arbiter, quy trình vào Route.
5. **Không thêm bản vá tự chạy tiếp ở Host cho việc dừng bất thường**. `idleResumeCount` trước đây, trong lần chạy dài duy nhất thật sự kích hoạt, 100% không cứu được, lại còn che nguyên nhân thật ở tầng agentcore (xem `feedback_no_host_resilience.md`).
6. **Không suy việc hoàn thành từ "tool exec end"**. Bằng chứng hoàn thành duy nhất là checkpoint được ghi.
7. **Không làm mô hình bốn tầng WorkflowInstance / Command + Apply**. Tầng sự kiện chỉ có Progress + Checkpoint + Artifact.
8. **Không hỗ trợ Worker song song**. Một vòng Engine hoạt động, một cuốn tiến tuần tự. Nhiều tiểu thuyết thì dùng nhiều process.
9. **Không gọi LLM ở tầng công cụ** (trừ bản thân công cụ Agent). Chỉ IO + kiểm tra + lũy đẳng.
10. **Không cho UI đọc Store trực tiếp**. Chỉ được đăng ký sự kiện hoặc đọc `Snapshot()` của Host.
11. **Không viết máy trạng thái Flow ở phía Host**. Nhãn Flow chỉ do công cụ cập nhật, Route chỉ đọc không ghi.
12. **Không viết cứng dự phòng cho "ảo giác LLM"**. Hãy tối ưu prompt, cải tiến giá trị trả về của công cụ, để novel_context trình bày sự kiện rõ hơn.
13. **Không để diag / tầng quan sát chen vào luồng điều khiển**. Chẩn đoán chỉ đọc; tự sửa / chạy tiếp / đổi luồng đều không làm.
14. **Chính sách ngân sách và tiến chương không vào tầng Route/công cụ**. `BudgetSentinel` / `ChapterAdvanceGate` là thành phần chính sách ở biên Engine (thực hiện chỉ thị người dùng đã ký trước, không đánh giá hành vi văn chương); `notify` chỉ quan sát.
15. **Sửa mặt điều khiển phải sửa đặc tả vét cạn trước rồi mới sửa mã**; **bump agentcore phải qua test hợp đồng**.
16. **Không làm DSL workflow chung, event sourcing, State Digest toàn cục**. Route là một bảng cho một miền, tổng quát hóa là thiết kế quá mức.

---

## 11. Chiến lược xác minh

### 11.1 Danh mục tài sản test

| Tầng | Tài sản | Phủ |
|---|---|---|
| Đặc tả mặt điều khiển | `flow/router_exhaustive_test.go` | vét cạn 120.000 tổ hợp của bảng Route + tính chất hàm thuần/tất định/bảo toàn |
| Hợp đồng framework | `agents/agentcore_contract_test.go` | 5 giả định hành vi agentcore, chạy qua `Runner.Run` (bắt buộc trước khi nâng cấp) |
| Engine đầu cuối | `host/engine_test.go` | mô hình giả + công cụ thật: viết trọn sách / phán quyết lỗi / phán quyết bế tắc / thời điểm nghiệm thu làm lại / boundary hold dừng ngay / giữ can thiệp khi tranh chấp lúc thoát / một giấy phép một chương |
| Phán quyết | `arbiter/arbiter_test.go` | parse / retry kèm phản hồi / ma trận kiểm theo tình huống / thu thập sự kiện |
| Hợp đồng đường ống sự kiện | test store/tools | kho phản hồi xuyên khởi động, ghi chép vi phạm latest-wins/xóa khi viết lại/inject novel_context, PlanStart giữ qua Init |
| Tầng văn phong | `assets/load_test.go` | tách giống từng byte / ngữ nghĩa ghi đè ba tầng / eval cùng đường lắp ráp |
| Chất lượng ngữ nghĩa | `internal/eval` + decisions.jsonl | A/B prompt/voice, phát lại phán quyết offline (đang xây bộ hồi quy) |

### 11.2 Kịch bản ổn định

- **A chạy dài**: 80~200 chương chạy xong một lần, Phase=complete. Cho phép provider failover, retry; cấm mọi việc tự chạy tiếp.
- **B khôi phục crash**: kill process sau bất kỳ step nào → Resume → Route chạy tiếp từ sự kiện, không viết lại sản phẩm đã ghi đĩa, checkpoints không trùng step. Crash lúc lập kế hoạch đi theo PlanStartRecord.
- **C provider chập chờn**: 503 ngắt quãng → litellm failover, Worker không cảm nhận.
- **D người dùng can thiệp**: Steer khi đang chạy → phản hồi phán quyết cỡ giây, hành động commit ở biên; Steer khi dừng → phán xong kéo lên theo ý định; crash → phát lại PendingSteer.

### 11.3 Tính tuân thủ (viết thành linter / test được)

- `flow.Route` phải là hàm thuần: cấm đọc Store / mọi IO
- Trong thân hàm `runEnded` không được có lời gọi nào khởi động engine
- Tình huống phán quyết mới phải thêm đồng bộ cặp Collect/Decide + kiểu Decision + ghi đĩa
- Mã liên quan recovery chỉ được ở `host/resume.go` và `engine.planStartFallback`

### 11.4 Lặp cải tiến chất lượng

Sửa văn phong → sửa `<thư mục sách>/style/` (cấp người dùng) hoặc assets/voice.md (tích hợp), xác minh A/B bằng bộ đánh giá văn phong; thêm chiều xét duyệt → sửa editor.md (save_review nhận có cấu trúc); thêm tài liệu tham khảo → đấu dây tường minh ở ba chỗ (`tools.References` + `loadReferences` + ánh xạ inject của novel_context).

**Thống kê phong cách cấp toàn sách (`internal/stylestat`)**: Host tạo cho mỗi cuốn một `StyleStatsIndex` duy nhất và inject tường minh vào `novel_context` và `commit_chapter`. Lần khởi động đầu khôi phục chỉ mục từ toàn bộ chương đã xong, sau đó cập nhật tăng dần cho chương mới/viết lại (mẫu câu/cụm từ tần suất cao/câu lặp chéo chương/hình thái cuối chương), cùng trạng thái sách thì dùng lại snapshot và inject `episodic_memory.style_stats`: editor phán theo số liệu, writer theo đó tự tránh. Eval offline vẫn gọi thẳng hàm thuần `Compute`. **Thống kê thuộc mã, phán xét thuộc LLM**.

---

## 12. Tổng kết

> **Tầng sự kiện xác định, tầng ngữ nghĩa tự chủ.** Mô hình tự do ở nơi không thể kiểm chứng (viết gì, viết thế nào, phán thế nào), bị ràng buộc ở nơi kiểm chứng được (thứ tự, lũy đẳng, giai đoạn).

Không task queue, không policy engine, không phiên thường trực. Chỉ có:

- một vòng lặp Engine xác định tuần tự (~500 dòng, sáu đường đầu cuối được ghim)
- một bảng quyết định Route (hàm thuần, đặc tả vét cạn 120.000 tổ hợp)
- bốn hàm phán quyết Arbiter (sự kiện vào, quyết định có cấu trúc ra, ghi đĩa phát lại được)
- ba loại Worker chức năng (context và mô hình riêng, lan can sự kiện không làm phiền)
- 11 công cụ nguyên tử từng tệp, nhiều tệp thì thất bại tường minh/khôi phục lũy đẳng; trong đó commit dùng Saga lưu bền + một tệp checkpoint jsonl

Lợi ích nâng cấp mô hình chảy về đâu thấy ngay: sáng tác tốt hơn (mọi đầu ra của Writer/Architect/Editor), phán quyết chính xác hơn (bốn tình huống Arbiter), tóm tắt tốt hơn (ctxpack) — tất cả đổi mô hình là có, vỏ không sửa dòng nào. Mặt điều khiển không hưởng lợi từ mô hình, vì **tra bảng không cần trí tuệ**; thứ nó cần là được chứng minh đúng, và nó đã được chứng minh.

Độ cứng của quy trình là có chủ ý, có ghi giá, có để cửa: muốn thả thứ tự công cụ của writer → nới một đoạn prompt giao thức (bất biến được tầng công cụ đỡ); muốn phân công theo cung → Route thêm một dòng nhánh; muốn mở rộng năng lực phán quyết → thêm một cặp Collect/Decide. Mỗi lần nới đều có trọng tài (đặc tả vét cạn, đánh giá văn phong, phát lại decisions) — **quyết định cho mô hình bao nhiêu dây bằng bằng chứng, không bằng niềm tin**.

Kỷ luật duy nhất: **ai muốn thêm một điểm quyết định thì đi qua phép chia ba trước — liệt kê được thì vào Route, biên rõ thì vào Arbiter, mở thì vào Worker**. Quyết định không thuộc cả ba thì hãy nghĩ lại xem nó có thật sự tồn tại không.
