package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecisionStore_AppendAndRecent(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("init: %v", err)
	}

	first, err := s.Decisions.Append(DecisionRecord{
		Kind: "intervention", Decider: "arbiter",
		Input: "viết lại chương 3", Facts: json.RawMessage(`{"phase":"writing"}`),
	})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if first.ID == "" || first.At == "" || first.SchemaVersion != decisionSchemaVersion {
		t.Fatalf("Append phải điền ID/At/SchemaVersion: %+v", first)
	}

	if _, err := s.Decisions.Append(DecisionRecord{Kind: "intervention", Decider: "arbiter", Input: "viết tiếp"}); err != nil {
		t.Fatalf("append 2: %v", err)
	}
	// Phán định thất bại: error là sự thật kiểm toán, phải ghi đĩa nguyên trạng và đọc lại được.
	if _, err := s.Decisions.Append(DecisionRecord{Kind: "plan_start", Decider: "arbiter", Input: "phàm nhân tu tiên", Error: "USER_INACTIVE"}); err != nil {
		t.Fatalf("append 3: %v", err)
	}

	recent, err := s.Decisions.Recent(10)
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if len(recent) != 3 {
		t.Fatalf("phải có 3 bản ghi, got %d", len(recent))
	}
	if recent[2].Error != "USER_INACTIVE" || len(recent[2].Decision) != 0 {
		t.Fatalf("phán định thất bại phải mang error và không có decision: %+v", recent[2])
	}
	if recent[0].Input != "viết lại chương 3" || recent[1].Input != "viết tiếp" {
		t.Fatalf("thứ tự bản ghi phải cũ→mới: %+v", recent)
	}

	// cắt theo n: chỉ lấy 1 bản gần nhất
	last, err := s.Decisions.Recent(1)
	if err != nil || len(last) != 1 || last[0].Input != "phàm nhân tu tiên" {
		t.Fatalf("Recent(1) phải lấy bản mới nhất, got %+v err=%v", last, err)
	}
}

func TestDecisionStore_InputTruncation(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("init: %v", err)
	}
	huge := strings.Repeat("ả", maxDecisionInputBytes) // 3 byte/chữ, vượt xa giới hạn
	rec, err := s.Decisions.Append(DecisionRecord{Kind: "intervention", Decider: "arbiter", Input: huge})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if !rec.InputTruncated || len(rec.Input) > maxDecisionInputBytes {
		t.Fatalf("input vượt giới hạn phải bị cắt và đánh dấu: truncated=%v len=%d", rec.InputTruncated, len(rec.Input))
	}
	// bản ghi sau khi cắt vẫn đọc lại được
	recent, err := s.Decisions.Recent(1)
	if err != nil || len(recent) != 1 {
		t.Fatalf("đọc lại thất bại: %v", err)
	}
}

// Dòng đã commit bị hỏng ở giữa tệp (sau nó còn dòng commit trọn vẹn) phải lỗi cứng — không được phán định trên lịch sử khuyết.
func TestDecisionStore_RecentRejectsCommittedCorruptLine(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, err := s.Decisions.Append(DecisionRecord{Kind: "intervention", Decider: "arbiter", Input: "được rồi"}); err != nil {
		t.Fatalf("append: %v", err)
	}
	// Dòng hỏng đã kết thúc bằng '\n' (commit trọn mà hỏng), sau đó nối thêm một bản ghi trọn vẹn.
	if err := s.Decisions.io.AppendLine(decisionsFile, []byte("{\"schema_version\":1,\"kind\":\"interv\n")); err != nil {
		t.Fatalf("append corrupt: %v", err)
	}
	if _, err := s.Decisions.Append(DecisionRecord{Kind: "intervention", Decider: "arbiter", Input: "về sau"}); err != nil {
		t.Fatalf("append trailing: %v", err)
	}
	if _, err := s.Decisions.Recent(10); err == nil {
		t.Fatal("dòng hỏng đã commit ở giữa tệp phải báo lỗi tường minh")
	}
}

// Dòng dở ở đuôi do sập (append chưa commit, byte cuối không phải '\n') được dung thứ như không tồn tại: bỏ dòng dở, trả về
// các bản ghi trọn vẹn phía trước, không lỗi cứng — nếu không một lần sập là đầu độc vĩnh viễn nhật ký kiểm toán chỉ-nối-thêm.
func TestDecisionStore_RecentToleratesUncommittedTail(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, err := s.Decisions.Append(DecisionRecord{Kind: "intervention", Decider: "arbiter", Input: "được rồi"}); err != nil {
		t.Fatalf("append: %v", err)
	}
	// Mô phỏng dòng dở ở đuôi do sập: không có ký tự xuống dòng.
	if err := s.Decisions.io.AppendLine(decisionsFile, []byte(`{"schema_version":1,"kind":"interv`)); err != nil {
		t.Fatalf("append partial: %v", err)
	}
	recent, err := s.Decisions.Recent(10)
	if err != nil {
		t.Fatalf("dòng dở ở đuôi phải được dung thứ, không được báo lỗi: %v", err)
	}
	if len(recent) != 1 || recent[0].Input != "được rồi" {
		t.Fatalf("phải bỏ dòng dở và giữ bản ghi đã commit, nhận: %+v", recent)
	}
	// Khôi phục phải thực sự cắt đuôi trên đĩa, không chỉ bỏ qua trong lần đọc này; nếu không lần nối sau sẽ ghép hai đoạn
	// JSON thành hỏng vĩnh viễn. Đọc lại sau khi nối phải giữ vòng kín trọn vẹn.
	if _, err := s.Decisions.Append(DecisionRecord{Kind: "intervention", Decider: "arbiter", Input: "sau khôi phục"}); err != nil {
		t.Fatalf("append after recovery: %v", err)
	}
	recent, err = s.Decisions.Recent(10)
	if err != nil {
		t.Fatalf("recent after append: %v", err)
	}
	if len(recent) != 2 || recent[0].Input != "được rồi" || recent[1].Input != "sau khôi phục" {
		t.Fatalf("sau khôi phục đuôi phải nối tiếp được, nhận: %+v", recent)
	}
	raw, err := os.ReadFile(filepath.Join(dir, decisionsFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Fatalf("tệp kiểm toán sau khôi phục phải kết thúc bằng xuống dòng commit: %q", raw)
	}
}

// Dù đuôi đúng là JSON trọn vẹn, thiếu ký tự xuống dòng theo giao thức thì vẫn là bản ghi chưa commit; khôi phục phải bỏ
// nó và bảo đảm lần nối sau không bị dính `}{`.
func TestDecisionStore_RecoveryDropsValidJSONWithoutCommitNewline(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	if err := s.Init(); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, err := s.Decisions.Append(DecisionRecord{Kind: "intervention", Decider: "arbiter", Input: "đã commit"}); err != nil {
		t.Fatal(err)
	}
	partial, err := json.Marshal(DecisionRecord{SchemaVersion: decisionSchemaVersion, Kind: "intervention", Input: "chưa commit"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Decisions.io.AppendLine(decisionsFile, partial); err != nil {
		t.Fatal(err)
	}

	// Mô phỏng khởi động lại: lần đọc hoặc nối kế tiếp chính là ranh giới khôi phục kiểm toán.
	reopened := NewStore(dir)
	if err := reopened.Init(); err != nil {
		t.Fatalf("restart init: %v", err)
	}
	if _, err := reopened.Decisions.Append(DecisionRecord{Kind: "intervention", Decider: "arbiter", Input: "sau khởi động lại"}); err != nil {
		t.Fatal(err)
	}
	recent, err := reopened.Decisions.Recent(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 2 || recent[0].Input != "đã commit" || recent[1].Input != "sau khởi động lại" {
		t.Fatalf("JSON chưa commit không xuống dòng không được tiếp nhận, nhận: %+v", recent)
	}
}
