package version

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// DefaultRepo là kho mà việc kiểm tra phiên bản và tự cập nhật trỏ tới: kho của bản Việt hoá.
// Không trỏ về upstream voocel/ainovel-cli, vì cập nhật từ đó sẽ đè bản tiếng Trung lên và mất tính năng riêng.
const DefaultRepo = "covuaduongsinh/ainovel-chess"

// DefaultCheckInterval là khoảng cách tối thiểu giữa hai lần kiểm tra qua mạng. GitHub API ẩn danh giới hạn
// 60 req/h, mà nhịp phát hành tính theo ngày, kiểm tra dày hơn chỉ gây phiền chứ không có lợi.
const DefaultCheckInterval = 24 * time.Hour

// CheckOptions là đầu vào của một lần kiểm tra phiên bản. CachePath do bên gọi truyền vào (thường là
// update-check.json trong thư mục cấu hình); gói này không phụ thuộc bootstrap, giữ version
// là gói lá theo hướng phụ thuộc.
type CheckOptions struct {
	Repo           string
	CurrentVersion string
	Client         *http.Client
	CachePath      string        // rỗng = không ghi đĩa, lần nào cũng gọi mạng
	MaxAge         time.Duration // thời hạn hiệu lực của cache; <=0 thì lấy DefaultCheckInterval
}

// CheckResult là kết luận của việc kiểm tra phiên bản. Notes mang nguyên văn release (markdown),
// bên gọi phải làm sạch theo phương tiện hiển thị trước khi trình bày; nâng cấp hay không do người dùng quyết định.
type CheckResult struct {
	Latest          string
	Current         string
	Notes           string
	UpdateAvailable bool
	FromCache       bool
}

// checkCache là cấu trúc ghi xuống đĩa tại CachePath.
type checkCache struct {
	LastCheck time.Time `json:"last_check"`
	Latest    string    `json:"latest"`
	Notes     string    `json:"notes"`
}

// CheckUpdate truy vấn release mới nhất của upstream và xác định có cần nhắc nâng cấp không. Chỉ đọc, không ghi
// tệp nhị phân nào; nâng cấp hay không, lúc nào nâng cấp hoàn toàn do người dùng quyết định qua `ainovel-cli update`.
// Lỗi cache hoặc lỗi mạng đều lộ ra qua error; khi ghi cache thất bại vẫn trả về kết quả kiểm tra đã lấy được.
func CheckUpdate(ctx context.Context, opts CheckOptions) (*CheckResult, error) {
	current := Normalize(opts.CurrentVersion)
	if current == "dev" {
		// Bản build cục bộ không có ngữ nghĩa phiên bản để so sánh, bỏ qua kiểm tra để khỏi báo nhầm mọi bản build là "có thể nâng cấp".
		return &CheckResult{Current: current}, nil
	}
	repo := strings.TrimSpace(opts.Repo)
	if repo == "" {
		repo = DefaultRepo
	}
	maxAge := opts.MaxAge
	if maxAge <= 0 {
		maxAge = DefaultCheckInterval
	}

	var cacheErr error
	if opts.CachePath != "" {
		c, err := loadCache(opts.CachePath)
		switch {
		case err == nil:
			age := time.Since(c.LastCheck)
			if age < 0 {
				cacheErr = fmt.Errorf("update check cache timestamp is in the future: %s", c.LastCheck.Format(time.RFC3339))
			} else if age <= maxAge {
				result, resultErr := c.result(current)
				if resultErr == nil {
					return result, nil
				}
				cacheErr = fmt.Errorf("validate update check cache: %w", resultErr)
			}
		case errors.Is(err, os.ErrNotExist):
			// Lần kiểm tra đầu chưa có cache là trạng thái bình thường.
		default:
			cacheErr = fmt.Errorf("load update check cache: %w", err)
		}
	}

	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	rel, err := fetchRelease(ctx, client, repo, "latest")
	if err != nil {
		return nil, errors.Join(cacheErr, err)
	}
	if rel.TagName == "" {
		return nil, errors.Join(cacheErr, fmt.Errorf("release thiếu tag_name"))
	}

	result, err := newCheckResult(rel.TagName, current, rel.Body, false)
	if err != nil {
		return nil, errors.Join(cacheErr, err)
	}
	if err := writeCache(opts.CachePath, rel); err != nil {
		cacheErr = errors.Join(cacheErr, fmt.Errorf("write update check cache: %w", err))
	}
	// Lỗi cache được trả kèm, bên gọi nên ghi log nhưng vẫn dùng được kết quả kiểm tra.
	return result, cacheErr
}

func newCheckResult(latest, current, notes string, fromCache bool) (*CheckResult, error) {
	updateAvailable, err := isNewer(latest, current)
	if err != nil {
		return nil, err
	}
	return &CheckResult{
		Latest:          latest,
		Current:         current,
		Notes:           notes,
		UpdateAvailable: updateAvailable,
		FromCache:       fromCache,
	}, nil
}

// loadCache đọc và kiểm tra cache; tệp không tồn tại, hỏng hay thiếu trường được bên gọi xử lý riêng.
func loadCache(path string) (*checkCache, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c checkCache
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("decode cache: %w", err)
	}
	if c.Latest == "" || c.LastCheck.IsZero() {
		return nil, fmt.Errorf("cache missing latest or last_check")
	}
	return &c, nil
}

// result chuyển nội dung cache thành kết luận kiểm tra (FromCache=true).
func (c *checkCache) result(current string) (*CheckResult, error) {
	return newCheckResult(c.Latest, current, c.Notes, true)
}

// writeCache ghi nguyên tử kết quả lần kiểm tra này. Thư mục chưa có thì tạo.
func writeCache(path string, rel *release) error {
	if path == "" {
		return nil
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	data, err := json.Marshal(checkCache{LastCheck: time.Now(), Latest: rel.TagName, Notes: rel.Body})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".update-check-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	committed = true
	return nil
}

// isNewer so sánh phiên bản theo đầy đủ quy tắc SemVer; phiên bản không hợp lệ trả lỗi rõ ràng để tránh bỏ sót âm thầm.
func isNewer(latest, current string) (bool, error) {
	latest = Normalize(latest)
	current = Normalize(current)
	if !semver.IsValid(latest) {
		return false, fmt.Errorf("invalid latest version %q", latest)
	}
	if !semver.IsValid(current) {
		return false, fmt.Errorf("invalid current version %q", current)
	}
	return semver.Compare(latest, current) > 0, nil
}
