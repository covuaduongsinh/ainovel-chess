package bootstrap

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

const configDirName = ".ainovel"

// DefaultConfigPath trả về đường dẫn file cấu hình toàn cục ~/.ainovel/config.json.
func DefaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, configDirName, "config.json")
}

// DefaultConfigDir trả về đường dẫn thư mục ~/.ainovel; trả về chuỗi rỗng khi không lấy được home.
// Chỉ dùng để đọc/ghi file không bắt buộc phải tồn tại (như cache mô hình), không tự động tạo thư mục.
func DefaultConfigDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, configDirName)
}

// configDir trả về đường dẫn thư mục ~/.ainovel, tạo nếu chưa tồn tại.
func configDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home dir: %w", err)
	}
	dir := filepath.Join(home, configDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create config dir: %w", err)
	}
	return dir, nil
}

// projectConfigPath trả về đường dẫn tương đối của file cấu hình cấp dự án ./.ainovel/config.json.
// Dotdir cấp dự án phản chiếu toàn cục ~/.ainovel/, dùng lại cùng configDirName; giải quyết tương đối với cwd.
func projectConfigPath() string {
	return filepath.Join(configDirName, "config.json")
}

// EffectiveConfigPath trả về file cấu hình mà các thay đổi từ TUI (/config, /model) cần ghi lại:
// thư mục dự án có ./.ainovel/config.json thì ghi vào đó — cùng chiều với việc lớp dự án ghi đè toàn cục khi đọc,
// bảo đảm "sửa đúng bản đang có hiệu lực" và có hiệu lực ngay; không thì ghi ~/.ainovel/config.json toàn cục.
// Chỉ sửa cấu hình dự án đã tồn tại, không tự tạo mới (tạo lớp ghi đè dự án là việc người dùng chủ động đặt file).
func EffectiveConfigPath() string {
	rel := projectConfigPath()
	if _, err := os.Stat(rel); err == nil {
		if abs, err := filepath.Abs(rel); err == nil {
			return abs
		}
		return rel
	}
	return DefaultConfigPath()
}

// LoadConfig tải và hợp nhất cấu hình theo thứ tự ưu tiên:
//  1. ~/.ainovel/config.json (toàn cục)
//  2. ./.ainovel/config.json (ghi đè cấp dự án)
func LoadConfig() (Config, error) {
	var cfg Config

	// 1. Cấu hình toàn cục. Đây là nền tảng ưu tiên thấp nhất, file lỗi hạ cấp thành cảnh báo chứ không chặn —
	//    có thể bị ghi đè bởi cấp dự án; lỗi cứng sẽ chặn người dùng "toàn cục lỗi + cấu hình dự án hợp lệ".
	if p := DefaultConfigPath(); p != "" {
		global, found, err := loadOptionalJSON(p)
		switch {
		case err != nil:
			slog.Warn("Phân tích cấu hình toàn cục thất bại, đã bỏ qua (có thể bị ghi đè bởi cấp dự án)", "module", "config", "path", p, "err", err)
		case found:
			cfg = global
		}
	}

	// 2. Ghi đè cấp dự án. File lỗi thì báo to: người dùng chủ động đặt cấu hình trong thư mục hiện tại,
	//    nuốt im lặng sẽ khiến "đã cấu hình nhưng không có hiệu lực" không thể truy tìm (issue #37).
	project, found, err := loadOptionalJSON(projectConfigPath())
	if err != nil {
		return cfg, fmt.Errorf("phân tích cấu hình cấp dự án ./.ainovel/config.json thất bại (vui lòng kiểm tra cú pháp JSON): %w", err)
	}
	if found {
		cfg = mergeConfig(cfg, project)
	}

	return cfg, nil
}

// loadOptionalJSON đọc một file cấu hình tùy chọn:
//   - File không tồn tại → (zero, false, nil), người gọi tự quyết dùng giá trị mặc định/cấp trên
//   - File tồn tại nhưng phân tích thất bại → trả về lỗi (không nuốt im lặng nữa — nếu không cấu hình người dùng "đã cấu hình nhưng không có hiệu lực"
//     mà không thể truy tìm, đúng là nguyên nhân gốc của issue #37)
func loadOptionalJSON(path string) (Config, bool, error) {
	cfg, err := loadJSONFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, false, nil
		}
		return Config{}, false, err
	}
	return cfg, true, nil
}

// LoadConfigFile đọc một file cấu hình JSON đơn, hỗ trợ chú thích dòng //.
// Không hợp nhất gì, chỉ trả về cấu hình của file đó. Trả về lỗi khi file không tồn tại.
func LoadConfigFile(path string) (Config, error) {
	return loadJSONFile(path)
}

// loadJSONFile đọc file cấu hình JSON, hỗ trợ chú thích dòng //.
// Trả về lỗi khi file không tồn tại (do người gọi quyết định có bỏ qua không).
func loadJSONFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	cleaned := stripJSONComments(data)
	var cfg Config
	if err := json.Unmarshal(cleaned, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	// Vai coordinator của bản cũ (kể cả preset Claude Code từng ghi ra) không còn tồn tại:
	// bỏ qua để người dùng không phải sửa JSON bằng tay mới mở được sách.
	if _, ok := cfg.Roles["coordinator"]; ok {
		delete(cfg.Roles, "coordinator")
		slog.Warn("Bỏ qua roles.coordinator: vai này không còn được dùng", "module", "config", "path", path)
	}
	return cfg, nil
}

// mergeConfig hợp nhất overlay lên base. Các trường giá trị khác không ghi đè, map hợp nhất theo key.
func mergeConfig(base, overlay Config) Config {
	if overlay.Provider != "" {
		base.Provider = overlay.Provider
	}
	if overlay.ModelName != "" {
		base.ModelName = overlay.ModelName
	}
	if overlay.ReasoningEffort != "" {
		base.ReasoningEffort = overlay.ReasoningEffort
	}
	if overlay.Style != "" {
		base.Style = overlay.Style
	}
	if overlay.ContextWindow > 0 {
		base.ContextWindow = overlay.ContextWindow
	}

	// Providers: key của overlay ghi đè key cùng tên trong base
	if len(overlay.Providers) > 0 {
		if base.Providers == nil {
			base.Providers = make(map[string]ProviderConfig)
		}
		for k, v := range overlay.Providers {
			existing := base.Providers[k]
			if v.Type != "" {
				existing.Type = v.Type
			}
			if v.API != "" {
				existing.API = v.API
			}
			if v.APIKey != "" {
				existing.APIKey = v.APIKey
			}
			if v.BaseURL != "" {
				existing.BaseURL = v.BaseURL
			}
			if len(v.Models) > 0 {
				existing.Models = append([]ModelConfig(nil), v.Models...)
			}
			if len(v.ExtraBody) > 0 {
				existing.ExtraBody = cloneMap(v.ExtraBody)
			}
			if len(v.Extra) > 0 {
				existing.Extra = cloneMap(v.Extra)
			}
			base.Providers[k] = existing
		}
	}

	// Roles: key của overlay ghi đè key cùng tên trong base
	if len(overlay.Roles) > 0 {
		if base.Roles == nil {
			base.Roles = make(map[string]RoleConfig)
		}
		for k, v := range overlay.Roles {
			existing := base.Roles[k]
			if v.Provider != "" {
				existing.Provider = v.Provider
			}
			if v.Model != "" {
				existing.Model = v.Model
			}
			if len(v.Fallbacks) > 0 {
				existing.Fallbacks = append([]ModelRef(nil), v.Fallbacks...)
			}
			if v.ReasoningEffort != "" {
				existing.ReasoningEffort = v.ReasoningEffort
			}
			base.Roles[k] = existing
		}
	}

	// Budget / Notify: ghi đè toàn bộ (ngân sách/cảnh báo cấp dự án là khai báo chính sách độc lập, không ghép từng trường với toàn cục)
	if overlay.Budget != (BudgetConfig{}) {
		base.Budget = overlay.Budget
	}
	if overlay.Notify.Enabled != nil || overlay.Notify.Command != "" || len(overlay.Notify.Events) > 0 {
		base.Notify = overlay.Notify
	}
	// Kiểm tra cập nhật là lựa chọn quyền riêng tư: một lớp cấu hình bất kỳ đã tắt tường minh thì lớp cao hơn không được ngầm bật lại.
	if overlay.DisableUpdateCheck {
		base.DisableUpdateCheck = true
	}

	// Vbee: ghép TỪNG TRƯỜNG (khác Budget/Notify thay cả khối). Lý do: đây là kho thông
	// tin xác thực chứ không phải khai báo chính sách — cấu hình cấp dự án thường chỉ
	// muốn đổi voice_code mà vẫn kế thừa app_id/access_token toàn cục, giống cách
	// Providers được ghép ở trên.
	// Comic: ghép từng trường, cùng lý do với Vbee (kho thông tin xác thực).
	if overlay.Comic.APIKey != "" {
		base.Comic.APIKey = overlay.Comic.APIKey
	}
	if overlay.Comic.BaseURL != "" {
		base.Comic.BaseURL = overlay.Comic.BaseURL
	}
	if overlay.Comic.Model != "" {
		base.Comic.Model = overlay.Comic.Model
	}
	if overlay.Comic.Dialect != "" {
		base.Comic.Dialect = overlay.Comic.Dialect
	}
	if overlay.Comic.ImageSize != "" {
		base.Comic.ImageSize = overlay.Comic.ImageSize
	}
	if overlay.Comic.KeyInQuery {
		base.Comic.KeyInQuery = true
	}

	if overlay.Vbee.AppID != "" {
		base.Vbee.AppID = overlay.Vbee.AppID
	}
	if overlay.Vbee.AccessToken != "" {
		base.Vbee.AccessToken = overlay.Vbee.AccessToken
	}
	if overlay.Vbee.VoiceCode != "" {
		base.Vbee.VoiceCode = overlay.Vbee.VoiceCode
	}
	if overlay.Vbee.BaseURL != "" {
		base.Vbee.BaseURL = overlay.Vbee.BaseURL
	}
	if overlay.Vbee.VoicesURL != "" {
		base.Vbee.VoicesURL = overlay.Vbee.VoicesURL
	}
	if overlay.Vbee.WebhookURL != "" {
		base.Vbee.WebhookURL = overlay.Vbee.WebhookURL
	}
	if overlay.Vbee.Speed != 0 {
		base.Vbee.Speed = overlay.Vbee.Speed
	}
	if overlay.Vbee.Bitrate != 0 {
		base.Vbee.Bitrate = overlay.Vbee.Bitrate
	}
	if overlay.Vbee.SampleRate != 0 {
		base.Vbee.SampleRate = overlay.Vbee.SampleRate
	}
	if overlay.Vbee.OutputFormat != "" {
		base.Vbee.OutputFormat = overlay.Vbee.OutputFormat
	}

	return base
}

func cloneMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	c := make(map[string]any, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}

// CloneConfig sao chép sâu các map/slice trong cấu hình sẽ bị sửa lúc chạy, tránh cấu hình ứng viên làm bẩn cấu hình hiện tại.
func CloneConfig(cfg Config) Config {
	clone := cfg
	clone.Providers = make(map[string]ProviderConfig, len(cfg.Providers))
	for name, pc := range cfg.Providers {
		pc.Models = append([]ModelConfig(nil), pc.Models...)
		pc.Extra = cloneMap(pc.Extra)
		pc.ExtraBody = cloneMap(pc.ExtraBody)
		clone.Providers[name] = pc
	}
	clone.Roles = make(map[string]RoleConfig, len(cfg.Roles))
	for role, rc := range cfg.Roles {
		rc.Fallbacks = append([]ModelRef(nil), rc.Fallbacks...)
		clone.Roles[role] = rc
	}
	clone.Notify.Events = append([]string(nil), cfg.Notify.Events...)
	return clone
}

// SaveProviderConfig cập nhật kiểu vá thông tin xác thực và thư viện mô hình của một provider trong lớp cấu hình đích.
// Chỉ đụng đoạn providers, tuyệt đối không chạm lựa chọn provider/model cấp cao nhất — "đang dùng cái nào" thuộc về /model.
// Đích chưa tồn tại thì tạo cấu hình tối thiểu; đích hỏng thì từ chối ghi đè.
func SaveProviderConfig(path string, provider string, pc ProviderConfig) error {
	target, found, err := loadOptionalJSON(path)
	if err != nil {
		return err
	}
	if !found {
		target = Config{}
	}
	if target.Providers == nil {
		target.Providers = make(map[string]ProviderConfig)
	}
	target.Providers[provider] = pc
	return SaveConfig(path, target)
}

// stripJSONComments xóa chú thích dòng // trong JSON, theo dõi trạng thái dấu nháy để tránh xóa nhầm nội dung chuỗi.
func stripJSONComments(data []byte) []byte {
	out := make([]byte, 0, len(data))
	inString := false
	escaped := false

	for i := 0; i < len(data); i++ {
		b := data[i]

		if escaped {
			out = append(out, b)
			escaped = false
			continue
		}

		if inString {
			out = append(out, b)
			if b == '\\' {
				escaped = true
			} else if b == '"' {
				inString = false
			}
			continue
		}

		// Không ở trong chuỗi
		if b == '"' {
			inString = true
			out = append(out, b)
			continue
		}

		// Phát hiện chú thích //
		if b == '/' && i+1 < len(data) && data[i+1] == '/' {
			// Nhảy đến cuối dòng
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out = append(out, '\n')
			}
			continue
		}

		out = append(out, b)
	}

	return out
}

// WriteStartupError ghi nối lỗi nghiêm trọng lúc khởi động vào ~/.ainovel/last-error.log và trả về
// đường dẫn file đó (best-effort, trả về chuỗi rỗng khi thất bại). Khi khởi động bằng double-click, cửa sổ console
// đóng ngay khi tiến trình thoát, lỗi hiện ra thoáng qua, ghi đĩa là con đường duy nhất để người dùng truy vết sau.
func WriteStartupError(msg string) string {
	dir := DefaultConfigDir()
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	path := filepath.Join(dir, "last-error.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return ""
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "[%s] %s\n", time.Now().Format(time.RFC3339), msg); err != nil {
		return ""
	}
	return path
}

// SaveConfig ghi cấu hình vào đường dẫn chỉ định (định dạng JSON, thụt lề đẹp).
func SaveConfig(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.tmp")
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
