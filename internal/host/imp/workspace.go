package imp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// workspaceSchemaVersion là phiên bản schema tổng thể của workspace nhập.
// Không khớp thì yêu cầu rõ ràng dùng phiên bản tương thích để tiếp tục hoặc nhập lại, không đoán cách di trú (RFC §6.1).
const workspaceSchemaVersion = 1

// Digest tính tóm lược nội dung, theo quy ước sẵn có của repo "sha256:"+hex (xem store/checkpoints.go).
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Artifact là danh tính thống nhất của mỗi artifact ngữ nghĩa trong workspace: phiên bản schema + digest đầu vào + payload.
// Chỉ tái sử dụng được khi dựng lại đúng InputDigest từ đầu vào ngữ nghĩa thực tế hiện tại (RFC §6.3 / bất biến 1).
// Không làm đồ thị phụ thuộc: LoadState đi theo đường ống tuyến tính cố định, so InputDigest từng bước để quyết định tái dùng hay vô hiệu, NextAction suy ra bước kế.
type Artifact[T any] struct {
	SchemaVersion int    `json:"schema_version"`
	InputDigest   string `json:"input_digest"`
	Payload       T      `json:"payload"`
}

// Manifest tương ứng với bản chụp nguồn đã chuẩn hóa duy nhất, là danh tính workspace chứ không phải artifact dẫn xuất (RFC §6.1).
// Không lưu đường dẫn nguồn tuyệt đối, tránh lộ thư mục máy và loại bỏ vấn đề khôi phục khi tệp bị di chuyển.
type Manifest struct {
	Version          int    `json:"version"`
	SourceName       string `json:"source_name"`
	RawSHA256        string `json:"raw_sha256"`
	NormalizedSHA256 string `json:"normalized_sha256"`
	Encoding         string `json:"encoding"`
	SizeBytes        int64  `json:"size_bytes"`
	CreatedAt        string `json:"created_at"`
}

// Intent lưu ủy quyền tường minh của người dùng lúc khởi động nhập, sau khôi phục vẫn phải tuân theo, không đoán từ artifact, Runner không âm thầm sửa (RFC §6.1).
type Intent struct {
	Version             int    `json:"version"`
	AutoConfirm         bool   `json:"auto_confirm,omitempty"`
	StoryResolution     string `json:"story_resolution,omitempty"` // open / closed
	ContinueAfterImport bool   `json:"continue_after_import,omitempty"`
}

// Đường dẫn tương đối của các artifact chuẩn trong workspace.
const (
	fileManifest     = "manifest.json"
	fileIntent       = "intent.json"
	fileSource       = "source.txt"
	fileGuidance     = "guidance.txt"
	fileSegmentation = "segmentation.json"
	fileConfirmation = "confirmation.json"
	fileSynthesis    = "synthesis.json"
	fileStoryResolve = "story-resolution.json"
	dirAnalyses      = "analyses"
	dirRangeDigests  = "range-digests"
	dirSegmentChunks = "segment-chunks"
	dirFailures      = "failures"
)

// Workspace là handle đọc ghi artifact nguyên tử cho thư mục <gốc sách>/meta/import/.
type Workspace struct {
	dir string
}

// OpenWorkspace trả về handle trỏ tới meta/import/ dưới gốc sách; không đảm bảo thư mục đã tồn tại, dùng Active() để kiểm tra.
func OpenWorkspace(bookDir string) *Workspace {
	return &Workspace{dir: filepath.Join(bookDir, "meta", "import")}
}

func (w *Workspace) path(rel string) string { return filepath.Join(w.dir, rel) }

// Active kiểm tra có workspace đang hoạt động đã phát hành hay không. meta/import/ không tồn tại thì không tính là hoạt động,
// thư mục khởi tạo dở tồn tại dưới dạng meta/import.init-*, không bị nhận nhầm là đang hoạt động (RFC §6.1).
func (w *Workspace) Active() bool {
	fi, err := os.Stat(w.dir)
	return err == nil && fi.IsDir()
}

func (w *Workspace) has(rel string) bool {
	_, err := os.Stat(w.path(rel))
	return err == nil
}

// writeAtomic ghi nguyên tử rel (tương đối với workspace) theo kiểu "tệp tạm + fsync + rename".
func (w *Workspace) writeAtomic(rel string, data []byte) error {
	full := w.path(rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), filepath.Base(full)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, full); err != nil {
		return err
	}
	syncDir(filepath.Dir(full))
	return nil
}

// syncDir fsync mục thư mục theo kiểu best-effort, để rename vừa xong vẫn bền sau khi mất điện.
// Windows và một số nền tảng có thể không hỗ trợ Sync thư mục, bỏ qua lỗi đó: an toàn khi tiến trình crash không phụ thuộc vào nó, chỉ bổ sung cho tình huống mất điện (RFC §12.3).
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

func (w *Workspace) writeJSON(rel string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return w.writeAtomic(rel, append(data, '\n'))
}

func (w *Workspace) readJSON(rel string, v any) error {
	data, err := os.ReadFile(w.path(rel))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// LoadManifest đọc danh tính bản chụp nguồn của workspace.
func (w *Workspace) LoadManifest() (*Manifest, error) {
	var m Manifest
	if err := w.readJSON(fileManifest, &m); err != nil {
		return nil, err
	}
	if m.Version != workspaceSchemaVersion {
		return nil, fmt.Errorf("phiên bản schema manifest %d != %d, hãy tiếp tục bằng phiên bản tương thích hoặc nhập lại", m.Version, workspaceSchemaVersion)
	}
	return &m, nil
}

// LoadIntent đọc ủy quyền khởi động của người dùng.
func (w *Workspace) LoadIntent() (*Intent, error) {
	var in Intent
	if err := w.readJSON(fileIntent, &in); err != nil {
		return nil, err
	}
	return &in, nil
}

// LoadSource đọc văn bản bản chụp nguồn đã chuẩn hóa.
func (w *Workspace) LoadSource() ([]byte, error) {
	return os.ReadFile(w.path(fileSource))
}

// LoadGuidance đọc chỉ dẫn phân tách của người dùng (RFC §18.3); thiếu nghĩa là không có chỉ dẫn.
// Chỉ dẫn cùng với source.txt là đầu vào ngữ nghĩa của việc phân tách chứ không phải artifact dẫn xuất, được cập nhật bằng --guide tường minh,
// nội dung thay đổi làm InputDigest của segmentation và các bước sau tự mất khớp.
func (w *Workspace) LoadGuidance() (string, error) {
	data, err := os.ReadFile(w.path(fileGuidance))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// readBytes đọc byte thô của artifact, dùng để ràng buộc InputDigest cho bước sau.
func (w *Workspace) readBytes(rel string) ([]byte, error) {
	return os.ReadFile(w.path(rel))
}

// writeArtifact ghi artifact ngữ nghĩa kèm danh tính thống nhất.
func writeArtifact[T any](w *Workspace, rel, inputDigest string, payload T) error {
	return w.writeJSON(rel, Artifact[T]{
		SchemaVersion: workspaceSchemaVersion,
		InputDigest:   inputDigest,
		Payload:       payload,
	})
}

// readArtifact đọc artifact ngữ nghĩa và kiểm tra phiên bản schema; InputDigest có khớp hay không do phía gọi phán định theo đầu vào hiện tại.
func readArtifact[T any](w *Workspace, rel string) (*Artifact[T], error) {
	var a Artifact[T]
	if err := w.readJSON(rel, &a); err != nil {
		return nil, err
	}
	if a.SchemaVersion != workspaceSchemaVersion {
		return nil, fmt.Errorf("phiên bản schema của %s là %d != %d, hãy tiếp tục bằng phiên bản tương thích hoặc nhập lại", rel, a.SchemaVersion, workspaceSchemaVersion)
	}
	return &a, nil
}

// clearDir xóa một thư mục cache trung gian trong workspace. Lỗi phải giao cho phía gọi xử lý: nuốt lỗi sẽ khiến thông báo
// "đã xóa" nói dối: lần chạy lại vẫn dùng cache hỏng (antivirus/handle đang giữ trên Windows là tình huống có thật, Debug-First).
func (w *Workspace) clearDir(rel string) error {
	return os.RemoveAll(w.path(rel))
}

// FailureMeta là metadata chẩn đoán của lần thất bại gần nhất (RFC §14.2).
type FailureMeta struct {
	Stage         string `json:"stage"`
	Detail        string `json:"detail"`
	StopReason    string `json:"stop_reason,omitempty"`
	PrefixSalvage string `json:"prefix_salvage,omitempty"` // available:N / unavailable
}

// writeFailure lưu best-effort metadata của lần thất bại gần nhất và phản hồi thô không cắt xén của mô hình vào failures/ (RFC §14.2).
// Phản hồi thô có thể chứa chính văn, chỉ nằm trong thư mục sách của người dùng, không vào log thường hay bản xuất chẩn đoán đã khử nhạy cảm.
func (w *Workspace) writeFailure(meta FailureMeta, rawResponse string) {
	_ = w.writeJSON(filepath.Join(dirFailures, "last.json"), meta)
	_ = w.writeAtomic(filepath.Join(dirFailures, "last-response.txt"), []byte(rawResponse))
}

// createWorkspace ghi đủ manifest/intent/source vào thư mục tạm, kiểm tra xong thì rename thư mục để phát hành nguyên tử thành meta/import/.
// Nhờ vậy bộ ba ban đầu không bao giờ vào NextAction ở dạng khởi tạo dở, cũng không cần stage=initializing (RFC §6.1).
func createWorkspace(bookDir string, m Manifest, in Intent, normalized []byte) (*Workspace, error) {
	base := filepath.Join(bookDir, "meta")
	final := filepath.Join(base, "import")
	if fi, err := os.Stat(final); err == nil && fi.IsDir() {
		return nil, fmt.Errorf("workspace nhập đã tồn tại: %s (/import không tham số sẽ khôi phục từ đó)", final)
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(base, "import.init-*")
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			os.RemoveAll(tmp)
		}
	}()

	tw := &Workspace{dir: tmp}
	if err := tw.writeAtomic(fileSource, normalized); err != nil {
		return nil, err
	}
	if err := tw.writeJSON(fileManifest, m); err != nil {
		return nil, err
	}
	if err := tw.writeJSON(fileIntent, in); err != nil {
		return nil, err
	}
	// Trước khi phát hành, kiểm tra bộ ba đọc được và bản chụp nguồn khớp manifest, loại bỏ workspace ghi dở.
	got, err := tw.LoadManifest()
	if err != nil {
		return nil, fmt.Errorf("kiểm tra manifest ban đầu: %w", err)
	}
	src, err := tw.LoadSource()
	if err != nil {
		return nil, fmt.Errorf("kiểm tra bản chụp nguồn ban đầu: %w", err)
	}
	if d := Digest(src); d != got.NormalizedSHA256 {
		return nil, fmt.Errorf("digest bản chụp nguồn ban đầu không khớp: %s != %s", d, got.NormalizedSHA256)
	}
	if _, err := tw.LoadIntent(); err != nil {
		return nil, fmt.Errorf("kiểm tra intent ban đầu: %w", err)
	}

	if err := os.Rename(tmp, final); err != nil {
		return nil, err
	}
	syncDir(base)
	committed = true
	return &Workspace{dir: final}, nil
}
