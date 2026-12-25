# Step 2 RFC: Engine chạy thẳng Worker (lời giải cho bảy câu hỏi bắt buộc)

> Trạng thái: đã chốt (2026-07-12). Dựa trên việc trinh sát mã của host/observer/subagent/usage/cocreate.
> Kết luận: cả bảy câu đều có đáp án rủi ro thấp, chuyển sang triển khai. Liên quan: docs/engine-arbiter.md.

## 1. Bề mặt thực thi Worker: gọi subagent.Runner theo kiểu lập trình

> Hậu ký (2026-07-22): agentcore đã tách việc thực thi có kiểu khỏi giao thức công cụ cho mô hình.
> `Runner.Run` là entry của host; `Runner.AsTool()` chỉ dành cho host cần để LLM tự chủ phân công subagent. AINovel chỉ phụ thuộc Runner.

`Runner.Run(agent, task)` mỗi lần khởi động một `agentcore.AgentLoop` trọn vẹn. Engine gọi trực tiếp nó, **toàn bộ phần lắp ráp**
trong build.go có hiệu lực nguyên trạng: mô hình theo vai + failover, prompt cache key (#seq tăng mỗi lần), ThinkingLevel,
UsageRecorder/SessionLogger (OnMessage), ContextManagerFactory của Writer, RestorePack, StopGuardFactory,
StopAfterTools. Kết quả có kiểu và chuỗi lỗi trả về thẳng, không qua mã hóa/giải mã JSON hay đánh hơi kết quả công cụ.

**Chiếu sự kiện**: bộ chuyển tiếp tiến độ của subagent đọc **callback ToolProgress trong ctx** (`agentcore.ReportToolProgress(ctx,...)`).
Engine gọi `Runner.Run` với `agentcore.WithToolProgress(ctx, relay)`, bộ chuyển tiếp hoạt động như cũ; relay tổng hợp ProgressPayload thành
`EventToolExecUpdate` đưa vào `observer.handleToolUpdate` sẵn có — **tái sử dụng khoảng 95%** phần xử lý phía worker của observer (dòng TOOL / chính văn
streaming / thinking / retry / context). Dòng DISPATCH chuyển sang do Engine trực tiếp mở/kết thúc (observer thêm hai entry).
Luồng tường thuật ở cột trái của Coordinator biến mất, được thay bằng sự kiện tường thuật của Engine.

**/model và cường độ suy luận**: đổi mô hình qua ModelSet swap (configs giữ failover wrapper, cơ chế cũ); cường độ suy luận qua
`runner.SetThinkingLevel` (giữ applyThinking, bỏ nhánh coordinator).

## 2. Vòng đời Engine

Một vòng lặp tuần tự trên một goroutine; cancel `ctx` = tạm dừng/hủy (lan vào vòng worker, checkpoint bảo đảm không mất mát);
Resume/Continue = khởi một vòng lặp mới. Việc chỉ có một Worker tuần tự được chính cấu trúc vòng lặp bảo đảm. Lính canh ngân sách/điểm dừng được Engine
gọi trực tiếp ở biên mỗi vòng (thay cho đăng ký sự kiện và FlowBoundaryHook).

## 3. Giao thức commit trạng thái → chạy tuần tự khiến nó gần như biến mất

Mỗi vòng Engine chỉ `LoadState+Route` ngay trước khi spawn, chỉ thị luôn dựa trên sự kiện mới nhất — chỉ thị từ Route không có TOCTOU, không cần đối chiếu Expect.
Snapshot Expect chỉ dùng cho **dispatch do Arbiter quyết định** (giữa lúc tham vấn và lúc thực thi có một lượt worker chạy): trước khi thực thi ở biên thì so
{Phase, QueueHead}, không khớp → bỏ + hỏi lại với sự kiện mới. Kiểm tra tiền đề (nhiệm vụ của Gate cũ) trở thành mã thường trong Engine:
phase=complete thì không phân công; chương đích của writer chưa mở rộng → chuyển sang architect_long expand (tính xác định, không cần lời dạy).
Các hành động đổi trạng thái điều khiển của can thiệp (hold/reopen/dispatch) vào hàng đợi Engine để commit ở biên; answer/rules thực thi ngay.

## 4. Phân loại lỗi (tính xác định đi trước)

- retryable (mạng/rate limit/stream-idle): MaxRetries=7 bên trong subagent đã tiêu hóa tại chỗ, không ra khỏi vòng lặp
- worker trả về error (escalate/hard_stop/lỗi cứng công cụ): Engine thử lại cùng chỉ thị 1 lần → vẫn lỗi → tham vấn Arbiter
  `worker_failure` (retry/reroute/abort) → abort hoặc chính Arbiter lỗi → tạm dừng + notify
- Lỗi xác định như sai tham số/agent không tồn tại: tạm dừng + notify ngay (bug mã, thử lại vô nghĩa)

## 5. Giao thức bế tắc

Mỗi vòng ghi khóa chỉ thị `Agent+Task`. Nếu sau khi thực thi vòng trước Route vẫn sinh cùng khóa, nghĩa là hậu điều kiện của nhiệm vụ chưa thỏa, `repeat++`; chỉ thị đổi thì đặt lại 0. Các checkpoint trung gian `plan/draft/edit` bên trong Worker không tính là tiến triển ở cấp Engine.
repeat==3 → tham vấn Arbiter `deadlock`; Arbiter đề nghị retry **không đặt lại bộ đếm**; repeat==5 → ngắt cứng: tạm dừng + notify.
(Thời Coordinator "không đặt ngưỡng" là dựa vào tính tự chủ của nó; Engine tính xác định bắt buộc phải có giới hạn.)

## 6. Ngữ nghĩa khi crash → miễn phí

Không cần phán đoán "Worker trước đã tạo ra sự kiện hợp lệ chưa": checkpoint+digest ở tầng công cụ là lũy đẳng, Route tính lại từ store,
phân công lặp là an toàn. Việc retry luồng mô hình của agentcore không vượt qua biên thực thi công cụ. Khôi phục = vào thẳng vòng lặp. PendingSteer được đưa qua Arbiter
như một can thiệp trước khi vòng lặp khởi động.

## 7. Nghiệm thu nguyên mẫu

Kiểm thử tích hợp đầu cuối (ChatModel giả): toàn chuỗi lập kế hoạch → bổ sung → viết chương → xét duyệt/tóm tắt cuối cung → mở rộng → hoàn thành sách; phân loại can thiệp ghi vào store;
tạm dừng/khôi phục; ngắt bế tắc; ghi nhận usage; hình dạng sự kiện của observer (dòng DISPATCH/TOOL, delta streaming). Cộng thêm đặc tả Route 60k,
hợp đồng agentcore, kiểm thử luồng editor sẵn có làm lưới hồi quy.

## Tổng kết hoàn thành sách (quyết định thiết kế)

Tổng kết khi hoàn thành sách chuyển sang **sinh theo tính xác định**: store đã có đủ sự kiện (tóm tắt chương/nhân vật/sổ phục bút/số chữ), Engine dựng thẳng báo cáo,
không tốn thêm một lần gọi LLM để sinh văn bản mang tính nghi thức. Phần tổng kết bằng LLM của coordinator cũ bị bỏ (engine-arbiter.md §Ba: tổng kết không phải phán quyết).
