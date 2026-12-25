# Tiến hóa mặt điều khiển: Engine + Arbiter (bỏ vòng lặp dài của Coordinator)

> Trạng thái (2026-07-14 v6): **đã hoàn tất triển khai mã** — Engine/Arbiter đã thực hiện, Coordinator và toàn bộ phần đi kèm đã xóa (danh sách §Mười); xác minh đầu cuối gồm viết trọn một cuốn sách, phán quyết lỗi, phán quyết bế tắc, nghiệm thu làm lại (thời điểm hold+editor), boundary hold dừng ngay, giữ can thiệp khi tranh chấp lúc thoát và giấy phép đơn cho đơn chương. Mọi mục chặn từ ba vòng review bên ngoài đều đã xử lý (gồm vòng kín sự kiện feedback, bảo vệ crash cho PendingSteer, tranh chấp lifecycle).
> **Di chuyển tài liệu đã xong (2026-07-12)**: phần thân architecture.md đã viết lại toàn bộ theo kiến trúc hiện hành Engine+Arbiter (gồm chiến lược xác minh/thư mục/kỷ luật mới); phần thuật lại kiến trúc cũ trong README, context-management, evaluation-system, observability, user-rules-runtime đã dọn (chỉ giữ các đối chiếu lịch sử có đánh dấu). Đường tương thích cấu hình và phiên của Coordinator đều đã xóa; Arbiter hiện cố ý dùng thống nhất mô hình Default, không mở cấu hình vai riêng.
> **Làm rõ ngữ nghĩa thiết kế (review vòng bốn/năm)**: ① điểm tiêu thụ của writer feedback **chính là** thao tác cấu trúc kế tiếp (expand_next_arc/append_volume/update_compass tham khảo qua novel_context rồi xóa) — nó là "gợi ý cho dàn ý về sau" (nguyên văn schema commit), không phải tín hiệu điều phối tức thời; lệch nghiêm trọng giữa cung thì đi qua xét duyệt của editor và kênh can thiệp của người dùng. Sách không phân tầng không có thao tác cấu trúc, **commit không ghi feedback của nó xuống đĩa** (tránh sự kiện rác vĩnh viễn không ai tiêu thụ; giá trị trả về vẫn giữ bản phản chiếu để chẩn đoán). ② rule_violations được `novel_context(chapter=N)` tính tại chỗ từ chính văn đã tiếp nhận và quy tắc người dùng hiện tại, editor tiêu thụ theo ánh xạ §kiểm tra máy móc, không tạo thêm công cụ dẫn xuất. ③ Bảo vệ crash cho PendingSteer là **lưu bền một lượt đang bay theo kiểu best-effort**: lần lưu đầu thất bại thì dừng phán quyết một cách tường minh; trong lúc phán quyết, khi áp dụng hành động thất bại và khi thoát bình thường/Abort đều được bảo vệ; hai cửa sổ tuyên bố rõ là không bảo đảm — (a) process bị kill cứng sau khi phiếu việc đã vào hàng đợi thực thi trong bộ nhớ (e.next) và trước khi worker khởi động (cửa sổ cỡ mili giây, defer không chạy); (b) can thiệp đồng thời đang chờ interMu (chưa ghi vào slot). Người dùng có mặt sẽ nhận ra, chi phí gửi lại cỡ vài giây, không đáng dựng intent/FIFO bền vững. ④ Phán quyết khởi động thất bại không phải ngõ cụt (bài học từ sự cố thật 2026-07-12: tài khoản provider hỏng làm plan_start thất bại, mọi đường khôi phục đều không đi được): StartPrompt (sự kiện đầu vào) chuyển sang ghi đĩa **trước** khi phán quyết; khi plan_start chưa từng hoàn thành, planStartFallback của engine dựa vào nó phán bù tại chỗ — thử lại lần phán quyết đầu không vi phạm "khôi phục không làm lại phán quyết đã có"; phán bù thất bại thì tạm dừng tường minh và hiển thị, bản ghi kiểm toán của phán quyết thất bại có trường error (DecisionRecord.Error).
> Tài liệu này được giữ làm ghi chép quyết định thiết kế; kiến trúc hiện hành xem mục kiến trúc trong README và docs/engine-rfc.md. Liên quan: docs/voice-layer.md (đã triển khai).

## I. Động cơ: giả định lỗi thời bị bủa vây bởi miếng vá

Giả định nền móng của dự án — "một Prompt, một vòng lặp dài LLM thường trực dẫn dắt cả cuốn sách" — đã lỗi thời. Sau tái cấu trúc Hybrid hồi tháng 4, quyền quyết định thực tế nằm trong tay `flow.Route`, còn Coordinator trong 90% lần gọi ở vòng chính chỉ làm **chuyển tiếp nguyên xi**. Hệ sinh thái miếng vá để "duy trì một phiên LLM không được dừng":

1. Kỹ nghệ StopGuard + câu chữ động của blockMessage
2. Giao thức chỉ thị lặp của Dispatcher ("hạ lệnh lần thứ N")
3. Quy huấn hành vi trong coordinator.md (ngoại lệ khôi phục / loại truy vấn phải phân công ngay trong lượt / không được dừng máy để tỏ thái độ)
4. completePhaseGate / writerExpandedChapterGate
5. MaxTurns=100_000
6. FlowBoundaryHook
7. Ngoại lệ cho bất đồng khi hoàn thành sách

**Các phân hệ mới trong dự án (import/simulation/cocreate/userrules) đều không đi qua Coordinator, đã dùng mô thức "Host điều phối trực tiếp + LLM làm hàm"** — phương án này thống nhất quy trình chính về mô thức mà chính dự án đã kiểm chứng.

## II. Hình thái đích

```
Entry
  ↓
Host (giữ tên package; thêm EngineLoop bên trong, không đổi tên thuần máy móc)
  ├─ đọc Store → flow.Route → chạy thẳng Worker
  ├─ tình huống ngữ nghĩa rõ ràng → gọi hàm Arbiter
  └─ chiếu sự kiện / ngân sách / điểm dừng / thông báo (giữ trách nhiệm hiện có)
  ↓
Workers (architect / writer / editor, tự chủ bên trong, giữ guard checkpoint-delta)
  ↓
Tools → Store (nguồn sự kiện duy nhất)
```

Trách nhiệm: **Route lo mọi bước kế tiếp tra bảng được; Arbiter lo các phán đoán ngữ nghĩa có biên rõ; Worker lo sáng tác mở; Engine thực thi quyết định, không tham gia phán đoán văn chương; Observer/Diag chỉ quan sát.**

Một câu khái quát hình thái cuối: **một Engine tính xác định chạy tuần tự, ba Worker tự chủ, vài hàm Arbiter gọi khi cần, một tầng sự kiện trên hệ thống tệp.**

### Hai mặt phẳng đối xứng (dự định ghi vào architecture.md làm thiết luật mới)

```
Mặt xác định:   flow.LoadState   → flow.Route     → Instruction   (test đặc tả vét cạn)
Mặt ngữ nghĩa:  arbiter.Collect* → arbiter.Decide* → XxxDecision   (quyết định ghi đĩa + hồi quy eval)
              └── thu thập sự kiện (IO) ──┘└── lõi quyết định (phát lại offline được) ──┘└── Engine thực thi ──┘
```

## III. Các tình huống Arbiter (tập cuối, giữ tối thiểu)

| Tình huống | Kích hoạt | Ghi chú |
|------|------|------|
| `plan_start` | Mở sách mới | Chọn planner short/long + mở rộng yêu cầu quá ngắn |
| `intervention` | Người dùng can thiệp | Truy vấn / quy tắc lâu dài / điều chỉnh cấu trúc cốt truyện / làm lại phần đã viết / làm lại hoặc từ chối sau khi hoàn thành sách |
| `worker_failure` | Worker báo lỗi **và phân loại tính xác định không tìm ra lối đi** | Mạng/tham số/thiếu công cụ tiền đề v.v. được mã tính xác định phân loại trước, không gửi Arbiter |
| `deadlock` | Sau vòng trước vẫn sinh cùng chỉ thị định tuyến | Ngữ nghĩa đếm và chấm dứt xem §Tám câu bắt buộc số 5 |
| `completion_dispute` | **Dự bị, có bằng chứng mới thêm** | Phán định hoàn thành cuối tập đã do Route phân architect (nhánh 10) đảm nhận; chỉ bất đồng giữa chừng kiểu "cấu trúc chưa tới biên mà truyện nên kết" mới cần, tần suất thật chưa rõ, không dựng trước |

Tổng kết hoàn thành sách không phải phán quyết mà là nhiệm vụ sinh nội dung — do Engine phân thẳng cho editor hoặc một lần gọi LLM thường, không chiếm tình huống Arbiter.

## IV. Thiết kế Arbiter

### 4.1 Kiểu Decision theo từng tình huống (sửa ở v3: bỏ cấu trúc vạn năng)

```go
// Kiểu con dùng chung, chống các tình huống trôi lệch
type DispatchDecision struct {
    Instruction flow.Instruction
    Expect      DispatchExpect // xem §V
}

type PlanStartDecision struct {
    Planner string // architect_long | architect_short
    Task    string // gồm yêu cầu đã mở rộng
    Reason  string
}

type InterventionDecision struct {
    Answer   string
    Rules    string
    Hold     *AdvanceHoldOp
    Reopen   *ReopenOp
    Dispatch *DispatchDecision
    Reason   string
}

type FailureDecision struct {
    Action   string // retry | reroute | abort
    Dispatch *DispatchDecision
    Reason   string
}
```

Ghi chép tiến hóa: danh sách hành động (kiểm thứ tự thừa, mảng đa hình dễ sai) → cấu trúc phẳng vạn năng (thứ tự sai không biểu diễn được, nhưng tổ hợp sai phải dựa vào kiểm tra ma trận tình huống×hành động) → **kiểu theo từng tình huống (hành động không khớp tình huống là không biểu diễn được, kiểm tra ma trận biến mất, schema mỗi tình huống nhỏ hơn, đầu ra LLM ổn định hơn, eval chấm riêng theo tình huống được)**. Validate thu hẹp thành kiểm sự kiện theo từng kiểu (ràng buộc phase v.v.).

### 4.2 API: mỗi tình huống một cặp hàm tường minh

```go
func CollectInterventionFacts(st *store.Store) InterventionFacts        // biên IO, cùng kỷ luật với flow.LoadState
func DecideIntervention(ctx, model, facts, text) (InterventionDecision, error) // ngoài request mô hình do bộ thực thi thống nhất quản lý thì không có IO, phát lại offline được
// Các tình huống còn lại cũng một cặp cùng dạng; hình dạng Collect/Decide thống nhất, không dựng framework Question/Decision chung
```

- **Đường thất bại**: bộ thực thi cấu trúc thống nhất chọn JSON Schema nguyên sinh hoặc hợp đồng prompt theo năng lực mô hình; lỗi định dạng/Schema ở chế độ prompt và lỗi kiểm nghiệp vụ ở cả hai chế độ sẽ mang nguyên nhân chính xác giao lại mô hình sửa, vòng đời chỉ do `context` điều khiển. Vi phạm hợp đồng nguyên sinh, từ chối trả lời, bị cắt cụt, kết thúc lỗi và lỗi request không thể retry thì trả về tường minh ngay; can thiệp không sinh ghi nào, khởi động báo lỗi tường minh, failure/deadlock tạm dừng một cách bảo thủ
- **Ký ức can thiệp**: decisions.jsonl kiêm lịch sử can thiệp, `CollectInterventionFacts` đưa vào tóm tắt N phán quyết gần nhất
- **Mô hình**: Arbiter dùng thống nhất Default, không mở role riêng; chỉ mở rộng hợp đồng cấu hình khi xuất hiện nhu cầu rõ ràng về năng lực hoặc chi phí

### 4.3 Kiểm toán (nhỏ và ổn định; kiểm toán ≠ nguồn khôi phục)

```json
{"schema_version":1,"id":"...","kind":"intervention","checkpoint_seq":123,
 "input":"...","facts":{...},"decision":{...},"reason":"...","duration_ms":1200}
```

(token/chi phí không nằm trong bản ghi — mô hình phán quyết được bọc bởi usageTrackedModel, lượng dùng gộp vào UsageTracker/ngân sách, chung một sổ với các Worker.)

- facts chỉ lưu sự kiện có cấu trúc + tóm tắt + tham chiếu artifact/checkpoint, **không sao chép chính văn, không lưu gói ngữ cảnh đầy đủ**; giới hạn kích thước mỗi bản ghi, vượt thì cắt và đánh dấu
- **input được giữ trong bản ghi** (bắt buộc để phát lại offline `Decide*(facts, input)` — kiểm toán không có input thì không hồi quy được); khử nhạy cảm diễn ra ở **biên diag export**, không diễn ra lúc ghi đĩa
- Nhật ký kiểm toán không phải event sourcing, cũng không phải nguồn dữ liệu khôi phục

## V. Giao thức commit trạng thái (vòng lặp Engine tuần tự)

```
Đọc sự kiện → Route / Arbiter đưa ra quyết định → kiểm tiền đề → thực hiện hành động
       → Worker chạy → tính lại hậu điều kiện Route → vòng kế
```

- **Bất biến: trạng thái điều khiển chỉ thay đổi tuần tự ở biên Engine.** Can thiệp có thể được tham vấn song song trong lúc Worker chạy (chỉ đọc nên an toàn, người dùng thấy phản hồi Answer/Reason trong vài giây), nhưng **các hành động đổi trạng thái điều khiển (hold/reopen/dispatch) vào hàng đợi Engine, kiểm ở biên rồi mới commit**; answer (không trạng thái) và rules (mặt nội dung, ngữ nghĩa vốn là chương sau theo quy tắc mới) thực thi ngay
- Mỗi Dispatch mang theo snapshot lúc Collect, đối chiếu ở biên, không khớp → bỏ, ghi `decision_stale`, hỏi lại bằng sự kiện mới:

```go
type DispatchExpect struct {
    CheckpointSeq int64
    Phase         domain.Phase
    Flow          domain.FlowState
    QueueHead     int
}
```

- Tiền đề tường minh tốt hơn hash toàn Store (đọc được, chẩn đoán được); không làm digest toàn cục

## VI. Mô hình khôi phục (chỉ khôi phục sự kiện, không khôi phục hội thoại)

```
Khởi động → đọc Progress → đọc Checkpoint mới nhất → tra PendingSteer/AdvanceHold/giấy phép chương → Gate đối chiếu → Route → tiếp tục chạy Worker
```

Khôi phục plan_start dựa vào một sự kiện lưu bền duy nhất (trong RunMeta), **phán quyết ghi sự kiện trước, rồi mới khởi thực thi**:

```go
type PlanStartRecord struct {
    RawPrompt   string
    Planner     string
    PlannerTask string
    DecisionID  string // liên kết bản ghi kiểm toán
    Status      string // decided | dispatched | done — làm tường minh trạng thái trung gian của giao dịch khởi động
}
```

Crash ở điểm bất kỳ: có Record thì đi tiếp theo Status, không tham vấn lại; không có Record thì coi như sách mới, hỏi lại (hỏi lại chấp nhận được, kiểm toán lưu hai bản ghi).

## VII. Lộ trình di chuyển (v3 sắp lại: Engine đi trước, Arbiter đấu dây sau)

Căn cứ đổi thứ tự: phương án cũ "Arbiter đi trước" cần một đường ống quá độ (phán quyết qua steering giả làm chỉ thị Host đưa cho Coordinator); **Engine hạ cánh trước thì toàn bộ đường ống đó không cần xây**, Arbiter đấu thẳng vào bộ thực thi của Engine. Bước nào cũng đang xóa bớt, không dựng cầu tạm; lo ngại "quyền chọn hai bộ não" được thứ tự này hóa giải về cấu trúc.

| # | Bước | Trạng thái |
|---|------|------|
| 0 | Mục vô điều kiện: đưa bổ sung kế hoạch vào Router (đặc tả vét cạn đi trước); kiểm toán decisions.jsonl. Cải tiến khi làm: danh tính planner suy ra từ `RunMeta.PlanningTier` sẵn có, không cần cơ chế ghi mới | ✅ 2026-07-12 |
| 1 | Bàn giao tầng văn phong (docs/voice-layer.md) | ✅ 2026-07-12 |
| 2 | Chốt RFC bước 2 (docs/engine-rfc.md, bảy câu bắt buộc) | ✅ 2026-07-12 |
| 3 | WorkerRunner: gọi thẳng subagent.Runner theo kiểu lập trình, sự kiện chuyển tiếp qua ToolProgress trong ctx | ✅ 2026-07-22 |
| 4-5 | Engine tiếp quản toàn bộ phân công + đấu dây bốn tình huống Arbiter (plan_start/intervention/failure/deadlock), nối thẳng bộ thực thi Engine (khi làm mới thấy Engine đi trước khiến đường ống steering quá độ không cần xây, 4/5 gộp lại triển khai) | ✅ 2026-07-12 |
| 6 | Xóa Coordinator và toàn bộ phần đi kèm (thực hiện hết danh sách §Mười); kiểm thử tích hợp đầu cuối (công cụ thật viết trọn sách / phán quyết lỗi / phán quyết bế tắc) | ✅ 2026-07-12 |

## VIII. Câu hỏi bắt buộc của RFC bước 2 (chưa chốt thì không vào bước 3)

1. **Bề mặt trích xuất Worker**: API WorkerRunner; quyền sở hữu và vòng đời của toàn bộ linh kiện lắp ráp trong build.go — mô hình theo vai/failover, prompt cache key, ThinkingLevel, UsageRecorder, SessionLogger, ContextManagerFactory của Writer, RestorePack, StopGuardFactory, StopAfterTools, chiếu sự kiện lồng của Observer
2. **Vòng đời Engine**: khởi động/tạm dừng/hủy/khôi phục; bảo đảm một Worker tuần tự; đổi /model và thinking lúc chạy
3. **Hoàn thiện giao thức commit trạng thái**: đối chiếu Expect của §V cho mọi tình huống; danh sách tiền đề của Engine sau khi gỡ Gate
4. **Phân loại lỗi**: phân loại tính xác định (retry/reroute/terminal) đi trước, chỉ ca không lối thoát mới gửi `worker_failure`; phân tầng với retry ở agentcore
5. **Giao thức bế tắc**: cùng `Agent+Task` tái hiện liên tiếp nghĩa là hậu điều kiện định tuyến chưa thỏa; checkpoint trung gian trong Worker không đặt lại bộ đếm; Arbiter quyết định retry không đặt lại; 3 lần thì tham vấn, 5 lần ngắt cứng.
6. **Ngữ nghĩa khi crash**: làm sao xác định Worker trước đã tạo ra sự kiện hợp lệ
7. **Nghiệm thu nguyên mẫu**: đối chiếu từng vị trí với hiện trạng năm mục Observer/Usage/Context/đổi mô hình/khôi phục

## IX. Sổ giá trị

| Chiều | Hiện trạng | Đích |
|------|------|------|
| Chi phí LLM mỗi chương | mỗi biên một lần gọi chuyển tiếp | bỏ được; cả lớp vấn đề chuyển tiếp thất bại biến mất |
| Khả năng test phán quyết | gần bằng không (trộn trong phiên dài) | phát lại offline theo từng tình huống + hồi quy eval |
| Phản hồi can thiệp | chờ biên chương (cỡ phút) | tham vấn tức thì, trạng thái điều khiển commit ở biên |
| Độ phức tạp | hệ sinh thái bảy miếng vá | giảm ròng hơn 1500 dòng, ba lớp vấn đề nghỉ hưu |
| Khôi phục crash | phát lại hội thoại + giao thức khôi phục | đọc store chạy tiếp |
| Rủi ro giai đoạn quá độ | — | tập trung ở bước 3/4 (trích Worker), kiểm soát bằng RFC + cổng nguyên mẫu; bước 0/1 đứng được vô điều kiện |

## X. Danh sách xóa ở hình thái cuối

Coordinator cùng logic khôi phục phiên, StopGuard của Coordinator, giao thức steering của Dispatcher và giao thức văn bản `[Host ra lệnh]`, FlowBoundaryHook, completePhaseGate / writerExpandedChapterGate (phần kiểm tra chuyển thành tiền đề của Engine), MaxTurns=100_000, toàn bộ quy huấn hành vi trong coordinator.md.

## XI. Ghi chép ý kiến khác và review

1. *"Độ đúng của phán quyết sẽ không tăng"* — đúng; khác biệt thật là tập trung/tuyển chọn/kiểm tiền đề so với ký ức hội thoại, giá trị ròng nhỉnh hơn một chút và lần đầu đo được
2. *"Đang chạy ổn, động vào mặt điều khiển là mạo hiểm"* — thừa nhận; nền móng được dựng cho việc này, chia bước dừng được lùi được
3. *"Kiến trúc không phải nút cổ chai, chất lượng nội dung mới là"* — đúng một phần, tầng văn phong đi trước
4. **Review một (2026-07-12)**: thiếu giao thức commit trạng thái → §V; Step 2 mỏng → câu bắt buộc §VIII + cổng nguyên mẫu; thời điểm khởi động → §VI; tuyên bố quá mức "trạng thái sai không biểu diễn được" → ghi chép tiến hóa 4.1; sai sự thật về whitelist vai arbiter → 4.2; vệ sinh kiểm toán → 4.3
5. **Review hai (2026-07-12)**: kiểu Decision theo tình huống (nhận, 4.1); sắp lại thứ tự di chuyển Engine đi trước (nhận, §VII); commit thống nhất ở biên (nhận, §V); PlanStartRecord (nhận, §VI); không đổi tên host (nhận); gợi ý số chữ ở lại tệp giao thức (nhận, xem voice-layer). **Giữ ý kiến**: kiểm toán phải giữ input, nếu không thì không phát lại được (4.3); completion_dispute hạ thành tình huống dự bị (§III)

## XII. Kỷ luật và những việc không làm

**Kỷ luật**: ① điểm quyết định mới đi qua phép chia ba ở §II trước, cấm mặc định "thêm quy tắc vào prompt"; ② mọi điểm quyết định bằng LLM phải có danh sách sự kiện/đầu ra cấu trúc/đường hạ cấp/kiểm toán ghi đĩa; ③ chỉ viết lan can sự kiện, không viết lan can hành vi; ④ bất biến khai báo tốt hơn kịch bản thủ tục; ⑤ thay đổi mặt điều khiển thì sửa đặc tả vét cạn trước rồi mới sửa mã.

**Không làm**: viết lại theo event sourcing; trừu tượng hóa Store cho đa tenant giả định; DSL workflow chung; State Digest toàn cục; đổi tên package host; dựng trước completion_dispute.
