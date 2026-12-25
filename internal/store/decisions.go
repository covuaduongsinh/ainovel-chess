package store

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"time"
)

// DecisionStore kiểm toán các phán định ngữ nghĩa bằng LLM lúc chạy (meta/decisions.jsonl, chỉ nối thêm).
//
// Định vị (docs/engine-arbiter.md §4.3): nguồn dữ liệu cho kiểm toán và phát lại offline — ghi "lúc đó thấy sự thật gì,
// đã phán định gì", cho eval hồi quy và đối chứng A/B Arbiter về sau. Nó **không phải** event sourcing,
// cũng **không phải** nguồn khôi phục (khôi phục chỉ dựa vào lớp sự thật như Progress/Checkpoint/RunMeta).
type DecisionStore struct{ io *IO }

func NewDecisionStore(io *IO) *DecisionStore { return &DecisionStore{io: io} }

const (
	decisionSchemaVersion = 1
	decisionsFile         = "meta/decisions.jsonl"
	// maxDecisionInputBytes giới hạn input mỗi bản ghi; vượt thì cắt và đánh dấu, tránh dán dài làm phình tệp kiểm toán.
	maxDecisionInputBytes = 8 << 10
)

// DecisionRecord là bản ghi kiểm toán của một phán định ngữ nghĩa. facts chỉ lưu sự thật có cấu trúc và tham chiếu, không chép chính văn.
// input giữ trong bản ghi (phát lại offline cần); khử nhạy cảm ở ranh giới xuất của diag, không phải lúc ghi đĩa.
type DecisionRecord struct {
	SchemaVersion  int             `json:"schema_version"`
	ID             string          `json:"id"`
	At             string          `json:"at"`
	Kind           string          `json:"kind"`    // intervention | plan_start | volume_end | ...
	Decider        string          `json:"decider"` // arbiter | architect (thẩm định cuối tập)
	CheckpointSeq  int64           `json:"checkpoint_seq,omitempty"`
	Input          string          `json:"input,omitempty"`
	InputTruncated bool            `json:"input_truncated,omitempty"`
	Facts          json.RawMessage `json:"facts,omitempty"`
	Decision       json.RawMessage `json:"decision,omitempty"`
	Reason         string          `json:"reason,omitempty"`
	Error          string          `json:"error,omitempty"` // lỗi khi phán định thất bại — thất bại cũng là sự thật kiểm toán, không có nó chỉ còn cách đoán
	Model          string          `json:"model,omitempty"`
	DurationMs     int64           `json:"duration_ms,omitempty"`
}

// Append ghi một bản ghi phán định; SchemaVersion/At/ID do phương thức này điền, input vượt giới hạn thì cắt.
// Trả bản ghi đã điền (ID để caller liên kết, như PlanStartRecord.DecisionID).
func (s *DecisionStore) Append(rec DecisionRecord) (DecisionRecord, error) {
	rec.SchemaVersion = decisionSchemaVersion
	if rec.At == "" {
		rec.At = time.Now().Format(time.RFC3339)
	}
	if rec.ID == "" {
		rec.ID = newDecisionID()
	}
	if len(rec.Input) > maxDecisionInputBytes {
		rec.Input = rec.Input[:maxDecisionInputBytes]
		rec.InputTruncated = true
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return rec, fmt.Errorf("marshal decision: %w", err)
	}
	s.io.mu.Lock()
	defer s.io.mu.Unlock()
	// Lần nối trước có thể sập trước khi ghi ký tự xuống dòng. Xoá phần đuôi chứng minh được là chưa commit theo giao thức, tránh
	// nối JSON mới ngay sau dòng dở; bản ghi xuống dòng trọn vẹn tuyệt đối không tự sửa.
	if _, err := s.committedDataUnlocked(); err != nil {
		return rec, fmt.Errorf("repair decision tail: %w", err)
	}
	if err := s.io.AppendLineUnlocked(decisionsFile, append(data, '\n')); err != nil {
		return rec, err
	}
	return rec, nil
}

// Recent trả n bản ghi gần nhất (cũ→mới); thiếu tệp trả rỗng.
//
// Dòng đã commit bị hỏng phải trả lỗi tường minh — Arbiter không được tiếp tục phán định trên gói sự thật thiếu một phần lịch sử.
// Dòng dở ở đuôi do sập (byte cuối không phải '\n') được committedDataUnlocked cắt bỏ và cảnh báo tường minh; đây không phải
// sửa theo đoán, vì giao thức tệp này quy định chỉ bản ghi kết thúc bằng xuống dòng mới tính là commit.
func (s *DecisionStore) Recent(n int) ([]DecisionRecord, error) {
	s.io.mu.Lock()
	defer s.io.mu.Unlock()
	data, err := s.committedDataUnlocked()
	if err != nil {
		return nil, err
	}
	all, err := parseDecisionRecords(data)
	if err != nil {
		return nil, err
	}
	if n > 0 && len(all) > n {
		all = all[len(all)-n:]
	}
	return all, nil
}

// committedDataUnlocked trả các bản ghi xuống dòng trọn vẹn và cắt khỏi đĩa các byte sót sau ký tự xuống dòng. Caller
// phải giữ khoá ghi io.mu. Việc cắt là bất biến, thất bại thì giữ tệp gốc và ném lỗi rõ ràng.
func (s *DecisionStore) committedDataUnlocked() ([]byte, error) {
	data, err := s.io.ReadFileUnlocked(decisionsFile)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || data[len(data)-1] == '\n' {
		return data, nil
	}
	keep := bytes.LastIndexByte(data, '\n') + 1
	if err := os.Truncate(s.io.path(decisionsFile), int64(keep)); err != nil {
		return nil, err
	}
	slog.Warn("đã sửa phần đuôi chưa commit của nhật ký phán định",
		"module", "store", "file", decisionsFile, "discarded_bytes", len(data)-keep)
	return data[:keep], nil
}

func parseDecisionRecords(data []byte) ([]DecisionRecord, error) {
	var all []DecisionRecord
	lines := bytes.Split(data, []byte{'\n'})
	for i, raw := range lines {
		if i == len(lines)-1 && len(raw) == 0 {
			break
		}
		var rec DecisionRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return nil, fmt.Errorf("parse %s line %d: %w", decisionsFile, i+1, err)
		}
		all = append(all, rec)
	}
	return all, nil
}

func newDecisionID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("dec-%d", time.Now().UnixNano())
	}
	return "dec-" + hex.EncodeToString(b[:])
}
