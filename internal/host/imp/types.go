// Package imp triển khai đường ống nhập ngữ nghĩa nhiều giai đoạn cho tiểu thuyết bên ngoài (docs/import-pipeline.md).
//
// Mô hình chịu trách nhiệm hiểu ngữ nghĩa mở, code chịu trách nhiệm tọa độ, độ phủ, kiểu, hash, thứ tự và tính lũy đẳng;
// mọi sản phẩm ngữ nghĩa được xác minh xong trong workspace độc lập (meta/import/) rồi mới phát hành vào trạng thái sách chính thức.
// Hành động kế tiếp chỉ suy ra từ artifact (NextAction), không lưu enum giai đoạn dễ trôi lệch, khôi phục không phụ thuộc from=N.
package imp

import "time"

// Options điều khiển một lần nhập. Khi khôi phục các trường có thể rỗng, suy ra trực tiếp từ workspace đang hoạt động và Intent đã lưu.
type Options struct {
	SourcePath      string // bắt buộc khi nhập mới; có thể rỗng khi khôi phục
	AutoConfirm     bool   // --yes: tự động chấp nhận phân tách sau khi qua kiểm tra độ phủ
	StoryResolution string // --story=open|closed: chỉ chọn sẵn khi synthesis trả về uncertain
	ContinueAfter   bool   // --continue: không tạo Hold hoàn tất nhập
	Guidance        string // --guide: chỉ dẫn phân tách bằng ngôn ngữ tự nhiên, lưu vào workspace sẽ tự làm phân tách cũ mất khớp và nhận diện lại
	// AcceptSegmentation: xác nhận thủ công tường minh sau khi xem trước trên TUI (y). Cho qua một lần phân tách hiện tại, không ghi intent;
	// khác với --yes: --yes là ủy quyền mù khi chưa xem trước, không cho qua phân tách có ghi chú dung lỗi (Notes), còn y là phán quyết sau khi đã xem.
	AcceptSegmentation bool
}

// intent trích từ Options phần ủy quyền của người dùng cần lưu bền.
func (o Options) intent() Intent {
	return Intent{
		Version:             workspaceSchemaVersion,
		AutoConfirm:         o.AutoConfirm,
		StoryResolution:     o.StoryResolution,
		ContinueAfterImport: o.ContinueAfter,
	}
}

// Stage biểu thị giai đoạn hiện tại của luồng nhập, chỉ dùng để hiển thị UI, không phải nguồn sự thật khi khôi phục (RFC §14.1).
type Stage string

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

// Event là sự kiện tiến độ được phát ra bên ngoài từ luồng nhập. Event là hình chiếu, không tham gia khôi phục.
type Event struct {
	Time      time.Time
	Stage     Stage
	Current   int       // tiến độ chương/khoảng
	Total     int       // tổng số
	Message   string    // mô tả dễ đọc cho người dùng
	Level     string    // ""=tiến độ thường; "warn"=trạng thái cảnh báo như lùi thử lại/hỏi lại do kiểm tra không đạt
	Key       string    // khác rỗng thì UI cập nhật tại chỗ các sự kiện liên tiếp cùng Key (vd 7 lần lùi thử lại đổi trên một dòng), khớp cơ chế ID của bảng sự kiện
	RetryAt   time.Time // khác zero = hạn chót của lần thử lại kế tiếp; UI đếm ngược từng giây theo đó, tới hạn thì xóa (request đã đang chạy)
	Err       error     // được đính kèm khi StageError
	Continued bool      // Host đặt khi StageDone: đã tự động tiếp sức khởi động Engine chưa (--continue × auto)
}
