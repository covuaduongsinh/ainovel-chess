# Tài liệu quản lý ngữ cảnh

Tài liệu này giải thích hệ thống quản lý ngữ cảnh hiện tại của `ainovel-cli`, bao gồm:

- Tại sao cần quản lý ngữ cảnh
- Ngữ cảnh đến từ đâu
- Cách nén, khôi phục, chuyển giao trong runtime
- Giá trị, điều kiện kích hoạt và phạm vi áp dụng của mỗi chiến lược
- Khi có vấn đề nên xem xét ở đâu trước

Mục tiêu không phải giới thiệu khái niệm trừu tượng, mà để người bảo trì sau này mở tài liệu này lên có thể nhanh chóng hiểu triển khai hiện tại và điểm vào gỡ lỗi.

## 1. Mục tiêu thiết kế

Quản lý ngữ cảnh của dự án này không phải cho kịch bản trò chuyện thông thường, mà hướng tới kịch bản sáng tác tiểu thuyết. Nó cần giải quyết đồng thời nhiều loại vấn đề:

1. Hội thoại dài sẽ vượt quá cửa sổ ngữ cảnh của mô hình.
2. Sáng tác tiểu thuyết cần giữ lại không phải "lịch sử trò chuyện bản thân", mà là ký ức tường thuật có cấu trúc.
3. Sau khi nén, Writer không thể mất trạng thái nhân vật, phục bút, kế hoạch chương, ràng buộc phong cách, mục chờ sửa từ xét duyệt.
4. Khi khôi phục viết lách không thể giả định mô hình còn "nhớ đã nói gì trước đây", phải ưu tiên dựa vào artifact lưu trữ bền vững.

Do đó chúng tôi áp dụng phương án "bộ nhớ phân tầng":

- Bộ nhớ ngắn hạn: Phần đuôi tin nhắn gần nhất được giữ lại
- Bộ nhớ trung hạn: `ContextSummary` được tạo ra bởi nén
- Bộ nhớ dài hạn: Artifact có cấu trúc trong project store
- Bộ nhớ khôi phục: handoff / restore pack / novel_context

## 2. Kiến trúc tổng thể

### 2.1 Các tầng chính

Quản lý ngữ cảnh hiện tại được chia thành bốn tầng:

1. `agentcore/context`
   Phụ trách ngân sách ngữ cảnh chung, pipeline chiến lược, framework nén/khôi phục.

2. `internal/tools/novel_context`
   Phụ trách lắp ráp dữ liệu có cấu trúc từ project tiểu thuyết thành ngữ cảnh có thể dùng ở lượt hiện tại.

3. `internal/agents/ctxpack`
   Phụ trách nén nhanh dựa trên store chuyên dùng cho Writer.

4. `internal/agents/ctxpack/restore.go`
   Phụ trách nối thêm một gói khôi phục sau `FullSummary`, đảm bảo Writer có thể tiếp tục viết.

### 2.2 Luồng dữ liệu

Trong runtime có hai đường dẫn ngữ cảnh chính:

1. Đường dẫn làm việc bình thường
   - Agent gọi `novel_context`
   - `novel_context` đọc dữ liệu từ store như tóm tắt chương, kế hoạch, nhân vật, dòng thời gian v.v.
   - Dữ liệu này vào prompt lượt hiện tại

2. Đường dẫn ngữ cảnh quá dài
   - `ContextManager` phát hiện áp lực token
   - Nén theo thứ tự chiến lược
   - Ưu tiên thử nén nhẹ và nén dựa trên store
   - Chỉ khi không đủ mới đi qua LLM `FullSummary`
   - Sau `FullSummary` chèn restore pack

## 3. Tệp quan trọng

### 3.1 Engine ngữ cảnh chung

- `../agentcore/context/strategy.go`
- `../agentcore/context/engine.go`
- `../agentcore/context/strategy_tool.go`
- `../agentcore/context/strategy_trim.go`
- `../agentcore/context/strategy_summary.go`
- `../agentcore/context/message.go`
- `../agentcore/context/summary_run.go`

Tác dụng:

- Định nghĩa `Strategy` / `ForceCompactionStrategy`
- Phụ trách thực thi chuỗi chiến lược dựa trên ngân sách
- Phụ trách biểu diễn `ContextSummary` và chuyển đổi LLM
- Phụ trách nén tóm tắt LLM của `FullSummary`

### 3.2 Đấu dây phía project

- `internal/agents/build.go`
- `internal/agents/context_manager.go`
- `internal/agents/architect_context.go`
- `internal/agents/editor_context.go`

Tác dụng:

- `build.go` gắn cho Writer / Architect / Editor mỗi vai một `ContextManagerFactory`, mỗi lần chạy dựng lại theo cửa sổ của mô hình hiện tại
- `context_manager.go` cung cấp `newContextManager` thống nhất, cùng `roleContextProfile` dùng chung cho Architect / Editor
- `architect_context.go` / `editor_context.go` chỉ chứa prompt tóm tắt và tham số hồ sơ riêng của từng vai
- Writer gắn thêm `StoreSummaryCompact` và restore pack, xem 3.3

### 3.3 Nén và khôi phục phía project

- `internal/agents/ctxpack/strategy.go`
- `internal/agents/ctxpack/builder.go`
- `internal/agents/ctxpack/restore.go`

Tác dụng:

- Trước khi tóm tắt LLM, ưu tiên dùng dữ liệu store để nén nhanh
- Thống nhất xây dựng ngữ cảnh có cấu trúc cần thiết cho nén và khôi phục Writer
- Sau `FullSummary` nối thêm một tin nhắn restore thuần bộ nhớ

### 3.4 Lắp ráp ngữ cảnh có cấu trúc

- `internal/tools/novel_context.go`
- `internal/tools/novel_context_builders.go`
- `internal/domain/runtime.go`

Tác dụng:

- Định nghĩa `ContextProfile` / `MemoryPolicy`
- Quyết định tải bao nhiêu tóm tắt chương, bao nhiêu dòng thời gian, có bật tóm tắt phân tầng không
- Lắp ráp chương, nhân vật, phục bút, dòng thời gian, kinh nghiệm xét duyệt v.v. từ store

### 3.5 Chuyển giao và khôi phục

- `internal/orchestrator/handoff_policy.go`
- `internal/orchestrator/recovery_engine.go`

Tác dụng:

- Trong giai đoạn dài/làm lại/xét duyệt, ưu tiên dựa vào handoff
- Khi khôi phục, ghép gói chuyển giao có cấu trúc vào prompt

### 3.6 Khả năng quan sát

- `internal/agents/context_manager.go` (`contextRewriteCallback`)
- `internal/entry/tui/panels.go`
- `internal/entry/tui/layout.go`

Tác dụng:

- Cả ba vai dùng chung một callback viết lại, phân biệt bằng trường `agent`, ghi vào slog
- Xuất tên chiến lược, thay đổi token, số tin nhắn được giữ lại
- Để TUI có thể xem ngữ cảnh hiện tại là `projected` hay `compacted`

## 4. ContextManager được lắp ráp như thế nào

Cả ba Worker đều đi qua `newContextManager`, được `ContextManagerFactory` của từng vai dựng lại mỗi lần chạy theo cửa sổ của mô hình hiện tại (đổi `/model` thì tự theo). Cấu hình của Writer viết thẳng trong `build.go`; Architect / Editor dùng chung `roleContextProfile`, chỉ khác prompt tóm tắt và số lần đọc được giữ lại.

Tham số quan trọng hiện tại của `contextManagerConfig`:

- `ContextWindow`
  Tổng cửa sổ ngữ cảnh của mô hình.

- `ReserveTokens`
  Phần dư giữ lại trước khi kích hoạt nén, được `bootstrap.CompactReserveTokens` tính thống nhất: 15% cửa sổ, không dưới 8000.

- `CommitProjected`
  Kết quả nén có được commit thành đường cơ sở mới hay không. Cả ba vai đều là true, để các lượt sau không liên tục viết lại tiền tố request và làm vỡ prompt cache.

- `ToolMicrocompact`
  Cấu hình siêu nén kết quả công cụ.

- `ExtraStrategies`
  Chiến lược nén thêm phía project. Hiện chỉ Writer gắn `StoreSummaryCompact`.

- `Summary`
  Cấu hình của `FullSummary`, bao gồm prompt riêng cho từng vai và hook post-summary.

Cấu hình thực tế hiện tại:

| Tham số | Writer | Architect | Editor |
|------|--------|-----------|--------|
| Phạm vi siêu nén | Mọi kết quả công cụ | Chỉ `novel_context` | Chỉ `novel_context` |
| Siêu nén giữ lại gần nhất | 5 mục | 3 mục | 2 mục |
| Ngưỡng dưới của siêu nén | 200 token | 200 token | 200 token |
| ExtraStrategies | StoreSummaryCompact (giữ phần đuôi 20.000 token) | không | không |
| Summary prompt | Bản tường thuật tiểu thuyết (ctxpack) | Bản điểm kiểm lập kế hoạch | Bản điểm kiểm xét duyệt |
| PostSummaryHook | writerRestorePack | không | không |

Ngưỡng kích hoạt nén = `ContextWindow - ReserveTokens`. Ví dụ cửa sổ 200K thì kích hoạt ở 170K, cửa sổ 128K thì ở khoảng 109K.

Điểm cắt được căn theo nhóm công cụ trọn vẹn (`agentcore/context.FindCutPoint`): khi token đếm ngược rơi vào kết quả công cụ thì lùi về lời gọi assistant phát ra nó, giữ cả nhóm ở phần đuôi. Một lần chạy của Worker chỉ có một tin nhắn nhiệm vụ, còn lại toàn là nhóm công cụ; logic cũ "tìm ranh giới user về phía trước" trong hình thái này sẽ đi đến tận cuối rồi bỏ cuộc, nghĩa là không bao giờ nén.

Thứ tự pipeline chiến lược hiện tại:

Writer:

1. `ToolResultMicrocompact`
2. `StoreSummaryCompact`
3. `FullSummary`

Architect / Editor:

1. `ToolResultMicrocompact`
2. `FullSummary`

Thứ tự này có ý nghĩa rõ ràng:

- Dùng cách rẻ nhất để dọn nhiễu công cụ trước
- Với Writer, nếu dữ liệu store đủ thì trực tiếp nén có cấu trúc không tốn LLM
- Cuối cùng mới quay lại tóm tắt LLM

Architect / Editor chỉ dọn các kết quả đọc `novel_context` cũ: những dữ liệu này đều nằm trong store, cần thì đọc lại được. Còn kết quả của các công cụ ghi như `save_*` và chính văn chương từ `read_chapter` là sự kiện và bằng chứng của nhiệm vụ hiện tại, không siêu nén, chỉ đi vào tóm tắt ở bước `FullSummary` cuối.

Bản thân công cụ `novel_context` không cắt phân vùng theo ngân sách byte cố định: nó chỉ chọn lọc ngữ nghĩa theo nhiệm vụ (tập trung vào cung, cửa sổ gần nhất, phục bút đang hoạt động), dung lượng do từng Worker quản lý theo cửa sổ thực của mô hình. Một giới hạn ở tầng công cụ mà vượt là báo lỗi thì người dùng không làm được gì, còn cửa sổ là thứ người dùng khai báo được trong cấu hình.

## 5. Tác dụng của mỗi chiến lược

### 5.1 ToolResultMicrocompact

Vị trí triển khai:

- `../agentcore/context/strategy_tool.go`

Tác dụng:

- Dọn dẹp `tool_result` lịch sử
- Thay thế kết quả công cụ cũ bằng văn bản chiếm chỗ ngắn gọn

Giá trị:

- Nội dung trả về của công cụ thường có khối lượng lớn, mật độ thông tin thấp
- Nhiều kết quả công cụ cũ chỉ là "nhiễu quá trình", không phải ký ức tiểu thuyết

Đặc điểm cấu hình hiện tại:

- Writer áp dụng cho mọi kết quả công cụ, giữ lại 5 mục gần nhất
- Architect / Editor chỉ áp dụng cho `novel_context`, lần lượt giữ 3 và 2 mục gần nhất; đọc lặp với cùng tham số chỉ bảo vệ lần mới nhất
- Kết quả nhỏ dưới 200 token không dọn, chúng thường là ghi chép duy nhất của một lần chuyển trạng thái

Phạm vi áp dụng:

- Writer sau nhiều lượt công cụ read / check / draft
- Architect truyện dài đọc tập trung `novel_context` nhiều lần theo tập/cung
- Editor khi duyệt một dải chương thì đọc `novel_context` từng chương

### 5.2 LightTrim

Vị trí triển khai:

- `../agentcore/context/strategy_trim.go`

Tác dụng:

- Cắt bỏ khối văn bản rất dài
- Giữ lại phần đầu và đuôi, thay phần giữa bằng ký tự chiếm chỗ

Giá trị:

- Giữ nguyên cấu trúc tin nhắn
- Chi phí thấp
- Rất phù hợp xử lý nội dung chương cực dài hoặc đầu ra đoạn lớn

Phạm vi áp dụng:

- Một tin nhắn đơn quá dài, nhưng chưa cần làm summary toàn bộ lịch sử

Trạng thái hiện tại: agentcore có cung cấp, nhưng dự án này chưa đấu vào pipeline của Worker nào. Nó bỏ qua vài tin nhắn gần nhất, và cắt cứng đầu đuôi của khối văn bản; dùng trên kết quả JSON như `novel_context` sẽ phá cấu trúc, siêu nén xóa nguyên mục rồi đọc lại phù hợp hơn.

### 5.3 StoreSummaryCompact

Vị trí triển khai:

- `internal/agents/ctxpack/strategy.go`
- `internal/agents/ctxpack/builder.go`

Tác dụng:

- Khi ngữ cảnh Writer quá dài
- Ưu tiên dùng ký ức có cấu trúc từ store lưu trữ bền vững để thay thế tin nhắn cũ
- Không gọi LLM

Đây không phải tóm tắt hội thoại, mà là "thay thế ký ức có cấu trúc".

“Nhiệm vụ hiện tại” là một mục cố định trong mọi định dạng tóm tắt của Writer: cả tóm tắt từ store lẫn tóm tắt LLM (`WriterSummaryPrompt`) đều mang theo, lần nén đầu lấy từ tin nhắn user đầu tiên, sau đó phân tích lại từ bản tóm tắt trước theo tiêu đề kế tiếp, hai loại tóm tắt xuất hiện xen kẽ cũng không mất. Store chỉ có sự kiện tiểu thuyết, không có nhiệm vụ lần này; không làm vậy sẽ xảy ra chuyện “biết trạng thái truyện mà quên lần này phải làm gì”.

Dữ liệu cốt lõi hiện tại được giữ lại bao gồm:

- Tiến độ hiện tại
- Tóm tắt chương gần nhất
- Kế hoạch chương hiện tại
- Dàn ý chương hiện tại
- Tóm tắt cung hiện tại
- Tóm tắt tập hiện tại
- Snapshot nhân vật
- Phục bút đang hoạt động
- Vấn đề xét duyệt chờ sửa
- Dòng thời gian gần nhất
- Quy tắc phong cách

Điều kiện tiền đề kích hoạt:

- Chương hiện tại lớn hơn 1
- Đã có đủ tóm tắt lịch sử trong store
- Và chương hiện tại có ít nhất dữ liệu trạng thái làm việc
  - `chapter_plan` hoặc `current_outline`

Giá trị:

- Giảm số lần nén LLM
- Tránh thông tin quan trọng của tiểu thuyết bị trôi dạt khi tóm tắt
- Để bộ nhớ dài hạn ưu tiên dựa vào sự kiện ghi xuống đĩa, không phải lịch sử trò chuyện

Tại sao chỉ dùng cho Writer:

- Đây là chiến lược nghiệp vụ tiểu thuyết, không phải chiến lược framework chung
- Nó được xây quanh trạng thái làm việc khi viết chương (kế hoạch chương, dàn ý hiện tại, vấn đề chờ sửa); Architect / Editor là kiểu một nhiệm vụ, đọc nhiều lần, kết quả `novel_context` cũ xóa đi rồi đọc lại là được, không cần dùng store thay lịch sử
- Xác thực trước trên Writer nơi cần ký ức sáng tác liên tục nhất là hợp lý nhất

### 5.4 FullSummary

Vị trí triển khai:

- `../agentcore/context/strategy_summary.go`
- `../agentcore/context/summary_run.go`

Tác dụng:

- Khi các tầng trên vẫn không đủ, dùng mô hình tạo `ContextSummary`
- Giữ lại phần đuôi tin nhắn gần nhất
- Biến ngữ cảnh cũ hơn thành checkpoint có cấu trúc

Điểm khác biệt của Writer so với trợ lý code mặc định:

- Writer dùng prompt tóm tắt tùy chỉnh
- Nội dung tóm tắt yêu cầu rõ ràng giữ lại:
  - Nhiệm vụ hiện tại (nguyên văn)
  - Tiến độ hiện tại
  - Trạng thái tức thì của nhân vật
  - Phục bút và manh mối đang hoạt động
  - Phản hồi xét duyệt và vấn đề chờ sửa
  - Phong cách và nhịp điệu
  - Quyết định quan trọng
  - Bước tiếp theo
  - Ngữ cảnh quan trọng

Architect / Editor mỗi vai có một bộ prompt kiểu điểm kiểm (`architect_context.go` / `editor_context.go`):

- Tóm tắt của Architect giữ lại: nhiệm vụ hiện tại, ràng buộc cứng, sự kiện đã xác nhận, quyết định lập kế hoạch, việc chờ xử lý, bước tiếp theo; và yêu cầu phân biệt kết quả đã ghi đĩa với đề xuất chưa lưu
- Tóm tắt của Editor giữ lại: nhiệm vụ hiện tại, ràng buộc ủy quyền và nghiệm thu, bằng chứng đã đọc (theo số chương), phát hiện hiện tại, tiến độ công cụ, bước tiếp theo; và cấm tuyên bố đã đọc chương chưa đọc

Cả hai không gắn restore pack: sau khi nén mô hình có thể gọi lại `novel_context` / `read_chapter` để lấy sự kiện và nguyên văn. Cái giá là trong nhiệm vụ dài như tóm tắt cả tập, trích dẫn nguyên văn các chương đầu của Editor đi qua một lần tóm tắt, độ chính xác thấp hơn trích trực tiếp.

Giá trị:

- Là chiến lược dự phòng cuối cùng
- Dù dữ liệu store không đủ, vẫn có thể duy trì tính liên tục qua LLM

### 5.5 Ngắt mạch (Circuit Breaker)

Vị trí triển khai:

- `../agentcore/context/engine.go`

Tác dụng:

- Khi nén liên tiếp thất bại đạt ngưỡng (mặc định 3 lần), bỏ qua nén lượt hiện tại
- Khi bỏ qua vẫn phát ra `RewriteEvent` (`Reason = "circuit_breaker"`)
- TUI hiển thị scope là "ngắt mạch bỏ qua"
- Áp dụng chế độ bán mở: bỏ qua một lượt rồi lượt sau sẽ thử lại, thành công thì reset, thất bại lại thì bỏ qua lại

Tại sao cần:

- Tóm tắt LLM có thể liên tục thất bại vì mạng, mô hình từ chối v.v.
- Không có ngắt mạch thì mỗi lượt Project sẽ thử và thất bại, lãng phí API call
- Trong phiên viết tác phẩm dài sự lãng phí này sẽ tích lũy

Gỡ lỗi:

- Nếu TUI liên tục hiển thị "ngắt mạch bỏ qua", có nghĩa đường dẫn tóm tắt LLM có vấn đề
- Kiểm tra sự kiện viết lại ngữ cảnh có `reason=circuit_breaker` trong slog
- Ngắt mạch không ảnh hưởng `StoreSummaryCompact` (nó không gọi LLM)

### 5.6 Ước tính token (nhận biết CJK)

Vị trí triển khai:

- `../agentcore/context/usage.go`

Tác dụng:

- Tất cả kiểm soát ngân sách, thời điểm kích hoạt nén đều phụ thuộc ước tính token
- `estimateTextTokens` tự động phát hiện văn bản có chủ yếu là ký tự CJK không
- Văn bản chủ yếu CJK: `runes × 1.5`
- Văn bản chủ yếu ASCII: `bytes / 4`

Tại sao không thể dùng `bytes/4` tiêu chuẩn:

- Tiếng Trung UTF-8 một chữ = 3 bytes
- `bytes/4` sẽ ước tính một chữ tiếng Trung là 0.75 token, thực tế khoảng 1.5 token
- Ước tính thấp gấp đôi sẽ khiến kích hoạt nén bị trễ nghiêm trọng

Phạm vi ảnh hưởng:

- `EstimateTokens` (một tin nhắn đơn)
- `EstimateTotal` (danh sách tin nhắn)
- `EstimateContextTokens` (ước tính hỗn hợp: LLM báo cáo Usage + ước tính tin nhắn đuôi)
- Cắt ngân sách trong `ctxpack/builder.go`

Lưu ý: args của ToolCall là JSON (chủ yếu ASCII), vẫn dùng `bytes/4`, không bị ảnh hưởng điều chỉnh CJK.

## 6. Tại sao Writer có hai bộ "ký ức sau nén"

Hiện tại Writer có hai chuỗi trông giống nhau nhưng trách nhiệm khác nhau:

### 6.1 StoreSummaryCompact

Trách nhiệm:

- Trực tiếp thay thế tin nhắn cũ trong quá trình nén

Đặc điểm:

- Xảy ra trước `FullSummary`
- Không tốn LLM
- Dùng store thay thế lịch sử cũ hơn

### 6.2 writerRestorePack

Vị trí triển khai:

- `internal/agents/ctxpack/restore.go`

Trách nhiệm:

- Sau `FullSummary` nối thêm một tin nhắn restore

Đặc điểm:

- Xảy ra sau nén LLM
- Chèn qua `PostSummaryHook`
- Dùng để bổ sung thông tin có cấu trúc mà Writer bắt buộc phải thấy khi khôi phục tiếp tục sáng tác

Tại sao cả hai đều cần:

- `StoreSummaryCompact` không phải lúc nào cũng trúng
  - Ví dụ chương đầu tiên hoặc khi dữ liệu store không đủ
- `FullSummary` dù làm tốt đến đâu cũng có thể bỏ sót thông tin chính xác trong store
- Nên restore pack là lớp bảo hiểm cuối cùng

Hiện nay cả hai đã dùng chung `ctxpack/builder.go`, tránh sai lệch khẩu kính.

## 7. Tác dụng của novel_context

Vị trí triển khai:

- `internal/tools/novel_context.go`
- `internal/tools/novel_context_builders.go`

`novel_context` không phải chiến lược nén, nó là "bộ lắp ráp ngữ cảnh có cấu trúc" trong runtime.

Nó chia dữ liệu trong store thành mấy loại:

- `working_memory`
  - Kế hoạch chương hiện tại
  - Dàn ý chương hiện tại
  - Tóm tắt chương gần nhất
  - Dòng thời gian
  - checkpoint
  - previous tail

- `episodic_memory`
  - Trạng thái nhân vật
  - Trạng thái quan hệ
  - Thay đổi trạng thái gần nhất
  - Phục bút

- `reference_pack`
  - Dữ liệu thiết lập và tham khảo ổn định hơn

- `selected_memory`
  - Ký ức quan trọng ít được chọn ra theo nhiệm vụ hiện tại

Giá trị:

- Nó quyết định ngữ cảnh tiểu thuyết có cấu trúc thực sự "đưa cho mô hình" mỗi lượt
- `StoreSummaryCompact` không gọi nó trực tiếp, nhưng dùng chung nguồn dữ liệu và tư duy lắp ráp tương tự

Ngữ cảnh chương của sách phân tầng lấy vị trí đại cương của `chapter=N` làm chuẩn, không được lấy `Progress.CurrentVolume/CurrentArc` của toàn sách
thay cho vị trí chương đích; khi làm lại sau khi hoàn thành thì hai thứ thường khác nhau. Snapshot nhân vật chỉ dùng bản gần nhất của cung đã kết thúc trước chương đích,
không có snapshot lịch sử thì quay về thiết lập nhân vật ban đầu. Tóm tắt tập chỉ gồm các tập trước tập đích, tóm tắt cung chỉ gồm các cung trước cung đích.

Quy tắc văn phong chỉ được kế thừa khi cung nguồn sớm hơn cung đích. Dự án cũ chỉ lưu một bản quy tắc mới nhất; nếu nguồn của nó là cung đích,
cung tương lai hoặc không rõ nguồn thì không coi đó là quy tắc hiện hành, mà trích neo phong cách và tham chiếu đối thoại từ chính văn đã commit trước chương đích;
chương đầu không có phần trước thì lược các tham chiếu này. Tóm tắt nén và gói khôi phục cũng tuân theo ranh giới của chương đích; thống kê văn phong cấp toàn sách vẫn dùng để chỉnh tổng thể.

## 8. ContextProfile và MemoryPolicy

Vị trí triển khai:

- `internal/domain/runtime.go`

### 8.1 ContextProfile

Tác dụng:

- Quyết định kích thước cửa sổ tải theo tổng số chương

Quy tắc hiện tại:

- `<= 15` chương
  - `10` tóm tắt chương gần nhất
  - `10` dòng thời gian chương gần nhất

- `<= 50` chương
  - `5` tóm tắt chương gần nhất
  - `8` dòng thời gian chương gần nhất

- `> 50` chương
  - `3` tóm tắt chương gần nhất
  - `5` dòng thời gian chương gần nhất
  - Bật tóm tắt phân tầng

Giá trị:

- Kiểm soát quy mô ngữ cảnh
- Tránh nhồi toàn bộ lịch sử vào prompt khi tác phẩm dài

### 8.2 MemoryPolicy

Tác dụng:

- Viết rõ ràng chiến lược sử dụng ngữ cảnh hiện tại
- Cung cấp cho đầu ra `novel_context`
- Cung cấp cho logic handoff / reminder / chẩn đoán

Trường quan trọng:

- `SummaryWindow`
- `TimelineWindow`
- `LayeredSummaries`
- `SummaryStrategy`
- `HandoffPreferred`
- `ReadOnlyThreshold`

Giá trị:

- Biến "hệ thống hiện tại nên sử dụng ký ức như thế nào" từ logic ngầm thành chiến lược runtime tường minh

## 9. Tác dụng của handoff

Vị trí triển khai:

- `internal/orchestrator/handoff_policy.go`

Khi tác phẩm bước vào giai đoạn dài hơn, phức tạp hơn, phụ thuộc nhiều hơn vào artifact có cấu trúc, hệ thống sẽ thiên về handoff.

Gói handoff sẽ ghi lại:

- Giai đoạn và flow hiện tại
- Vị trí chương tiếp theo
- Commit gần nhất
- Xét duyệt gần nhất
- Tóm tắt gần nhất
- Memory policy hiện tại
- Hướng dẫn khôi phục

Giá trị:

- Khôi phục gián đoạn không phụ thuộc lịch sử trò chuyện
- Trong kịch bản làm lại, xét duyệt, tác phẩm dài ưu tiên dựa vào artifact có cấu trúc

## 10. Khả năng quan sát và gỡ lỗi

### 10.1 Sự kiện viết lại ngữ cảnh

Vị trí triển khai:

- `internal/agents/context_manager.go`

Mỗi lần viết lại ngữ cảnh đều được `contextRewriteCallback` ghi vào slog, trường `agent` là `writer` / `architect` / `editor`, các trường còn lại:

- `reason`
- `strategy`
- `committed`
- `tokens_before`
- `tokens_after`
- `messages_before`
- `messages_after`
- `compacted_count`
- `kept_count`
- `split_turn`
- `incremental`
- `summary_runes`
- `duration_ms`

Điều này đồng thời vào:

- `slog`
- Hàng đợi runtime boundary
- Sự kiện `COMPACT` của TUI

### 10.2 Có thể thấy gì trong TUI

TUI sẽ hiển thị:

- Token ngữ cảnh hiện tại (với màu gradient theo mức độ sức khỏe)
- Context window
- Scope ngữ cảnh hiện tại (bao gồm "ngắt mạch bỏ qua")
- Tên chiến lược cuối cùng hiện tại
- Số lượng summary

Ý nghĩa màu sắc của tỷ lệ phần trăm ngữ cảnh (triển khai trong `internal/entry/tui/layout.go`):

| Màu sắc | Điều kiện | Ý nghĩa |
|------|------|------|
| Xanh lá | < 70% | Dồi dào, xa ngưỡng nén |
| Vàng | 70-85% | Gần ngưỡng nén |
| Đỏ | > 85% | Sắp hoặc đang nén |

Nhãn tiếng Việt của Scope:

| Scope | Hiển thị | Ý nghĩa |
|-------|------|------|
| baseline | Cơ sở | Trạng thái bình thường |
| projected | Chiếu | Xem trước nén tạm thời |
| compacted | Đã commit | Nén đã có hiệu lực |
| recovered | Khôi phục | Khôi phục sau tràn |
| skipped | Ngắt mạch bỏ qua | Nén bị ngắt mạch bỏ qua |

Giá trị:

- Có thể nhanh chóng đánh giá mức độ sức khỏe ngữ cảnh hiện tại
- Khi vàng/đỏ có thể dự kiến nén sắp xảy ra
- Thấy "ngắt mạch bỏ qua" có nghĩa đường dẫn tóm tắt LLM có vấn đề

### 10.3 Có vấn đề nên xem đâu trước

#### Tình huống 1: Writer mất kế hoạch chương sau khi nén

Xem trước:

- `novel_context` có ổn định chèn `chapter_plan` không
- `ctxpack/builder.go` có lấy được `chapterPlan` không
- `writerRestorePack` có được làm mới không

Tệp trọng tâm:

- `internal/tools/novel_context_builders.go`
- `internal/agents/ctxpack/builder.go`
- `internal/orchestrator/session.go`

#### Tình huống 2: Mất trạng thái nhân vật/phục bút sau khi nén

Xem trước:

- `LoadLatestSnapshots`
- `LoadActiveForeshadow`
- `ctxpack/builder.go`
- Writer summary prompt có bị ghi đè không

#### Tình huống 3: Nén thường xuyên nhưng luôn không trúng store_summary

Xem trước:

- Chương hiện tại có phải `<= 1` không
- Đã có recent summaries / arc / volume summary chưa
- Có tồn tại `chapter_plan` hay `current_outline` không
- `writer.Context.Strategy` cuối cùng ghi là `full_summary` không

#### Tình huống 4: Ngữ cảnh không đủ sau khi khôi phục

Xem trước:

- handoff có được tạo không
- restore pack có được làm mới không
- recovery prompt có chèn handoff không

#### Tình huống 5: Kết quả công cụ quá nhiều khiến ngữ cảnh phình to

Xem trước:

- `ToolResultMicrocompact` có trúng không
- sự kiện viết lại ngữ cảnh `agent=writer|architect|editor` trong slog, `strategy` là `tool_result_microcompact` hay `full_summary`

#### Tình huống 6: Chỉ một lần `novel_context` đã làm tràn cửa sổ

Xem trước:

- nguồn cửa sổ ngữ cảnh của vai đó trong log khởi động. Mô hình chưa đăng ký dưới proxy tùy chỉnh sẽ lùi về 200K; mô hình có cửa sổ thực nhỏ hơn phải ghi giá trị thật tại `providers.<name>.models[].context_window` thì nén mới kích hoạt theo cửa sổ thật

## 11. Đánh đổi trong triển khai hiện tại

### Đã kiên trì rõ ràng

1. Không nhồi logic nghiệp vụ tiểu thuyết vào `agentcore`
2. Ưu tiên dựa vào store có cấu trúc, không phải lịch sử trò chuyện
3. Writer dùng prompt tóm tắt tiểu thuyết chuyên dụng
4. Nén và khôi phục dùng chung builder nhất có thể, tránh sai lệch khẩu kính

### Giới hạn hiện đang cố ý giữ lại

1. `StoreSummaryCompact` chỉ dùng cho Writer
2. Chương đầu tiên không trúng store-based compact
3. Khi dữ liệu store không đủ vẫn rơi xuống `FullSummary`
4. `writerRestorePack` là bù đắp nối thêm, không thay thế `FullSummary`
5. Architect / Editor chỉ có siêu nén cộng `FullSummary`, không có store-based compact và restore pack

Những giới hạn này không phải khuyết điểm, mà là ranh giới được đặt ra ở giai đoạn hiện tại để kiểm soát độ phức tạp.

## 12. Tóm tắt một câu

Quản lý ngữ cảnh của dự án này không đơn giản là "nén hội thoại dài thành ngắn", mà là:

`Ưu tiên dùng ký ức tiểu thuyết có cấu trúc để duy trì tính liên tục, khi cần thiết mới để LLM tóm tắt hội thoại; và trong ba khâu nén, khôi phục, chuyển giao đều cố gắng dựa vào cùng một bộ artifact lưu trữ bền vững.`

Nếu bạn sau này muốn sửa hệ thống này, hãy ưu tiên giữ vững ba điều sau:

1. Đừng để ký ức quan trọng của Writer lại chỉ phụ thuộc vào lịch sử trò chuyện.
2. Đừng để strategy và restore của `ctxpack` lệch khẩu kính.
3. Khi gặp vấn đề liên tục, hãy kiểm tra artifact có cấu trúc có vào ngữ cảnh không trước, rồi mới quyết định có sửa prompt không.
