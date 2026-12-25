package host

import "time"

// runObservedStep bổ sung vòng đời quan sát được cho một cuộc gọi LLM trọn vẹn phía host.
// Chỉ dùng lại cơ chế cập nhật tại chỗ bắt đầu/kết thúc theo ID sự kiện sẵn có, không thêm trạng thái mới,
// cũng không trộn JSON có cấu trúc vào bảng xuất thời gian thực của Worker.
func runObservedStep[T any](o *observer, category, agent, label string, call func() (T, error)) (T, error) {
	if o == nil {
		return call()
	}
	started := time.Now()
	id := nextEventID()
	o.emitAndLog(Event{
		ID:       id,
		Time:     started,
		Category: category,
		Agent:    agent,
		Summary:  label,
		Level:    "info",
	})

	result, err := call()
	finished := time.Now()
	ev := Event{
		ID:         id,
		Time:       started,
		FinishedAt: finished,
		Failed:     err != nil,
		Category:   category,
		Agent:      agent,
		Summary:    label,
		Level:      "success",
		Duration:   finished.Sub(started),
	}
	if err != nil {
		ev.Level = "error"
		ev.Detail = err.Error()
		ev.Kind = errorKind(err, err.Error())
	}
	o.emitEv(ev)
	o.persistEvent(ev)
	return result, err
}

// runObservedDecision là khuôn cố định cho phán định của Arbiter: Arbiter vẫn là hàm LLM không streaming.
func runObservedDecision[T any](o *observer, label string, call func() (T, error)) (T, error) {
	return runObservedStep(o, "DECISION", "arbiter", label, call)
}
