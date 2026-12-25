package bootstrap

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/voocel/agentcore/llm"
	"github.com/voocel/ainovel-cli/internal/errs"
	"github.com/voocel/ainovel-cli/internal/models"
	"github.com/voocel/ainovel-cli/internal/notify"
	"github.com/voocel/ainovel-cli/internal/utils"
)

// DefaultContextWindow là kích thước cửa sổ dự phòng khi mô hình chưa được đăng ký trong registry.
const DefaultContextWindow = 200000

// CompactRatio là ngưỡng tương đối kích hoạt nén ngữ cảnh: nén khi tokens >= window * CompactRatio.
// 0.85 là giá trị kinh nghiệm, để lại 15% không gian đầu cho "prompt vòng tiếp theo + kết quả tool lớn",
// đồng thời cho phép mô hình cửa sổ lớn nén chủ động ở 85%, tránh chờ đầy mới nén dưới cửa sổ danh nghĩa 1M (vùng suy giảm chú ý).
//
// Tỷ lệ nén không phơi bày cho người dùng cấu hình; người dùng chỉ cấu hình context_window thực của từng mô hình.
const CompactRatio = 0.85

// MinCompactReserve là giới hạn dưới của ReserveTokens. Mô hình cửa sổ nhỏ (như qwen3:8b 32k cục bộ)
// theo tỷ lệ 0.15 chỉ có reserve 4800, một lần phản hồi tool commit_chapter có thể chiếm 5-8k,
// một chương văn bản 8-15k — sẽ xảy ra "vừa nén xong đã vượt lại". 8000 dự phòng đảm bảo kịch bản tệ nhất vẫn còn nửa vòng đệm.
const MinCompactReserve = 8000

// CompactReserveTokens tính ngược ReserveTokens theo CompactRatio và áp dụng sàn MinCompactReserve:
//
//	threshold = window - reserve = window * CompactRatio
//	reserve   = max(MinCompactReserve, window * (1 - CompactRatio))
//
// Dùng cho EngineConfig.ReserveTokens của agentcore.context.Engine.
func CompactReserveTokens(window int) int {
	if window <= 0 {
		return 0
	}
	reserve := window - int(float64(window)*CompactRatio)
	if reserve < MinCompactReserve {
		return MinCompactReserve
	}
	return reserve
}

// ProviderConfig định nghĩa thông tin xác thực của một nhà cung cấp LLM.
type ProviderConfig struct {
	Type    string        `json:"type,omitempty"`     // loại giao thức API (openai/anthropic/gemini), chỉ định khi dùng proxy tùy chỉnh
	API     string        `json:"api,omitempty"`      // endpoint giao thức OpenAI: chat (mặc định) / responses
	APIKey  string        `json:"api_key,omitempty"`  // khóa API
	BaseURL string        `json:"base_url,omitempty"` // API Base URL
	Models  []ModelConfig `json:"models,omitempty"`   // danh sách mô hình tùy chọn, hiển thị khi TUI chuyển đổi
	// ExtraBody chuyển tiếp các tham số bổ sung cho mỗi yêu cầu của provider (như temperature/top_p/min_p/
	// presence_penalty, hoặc khóa đặc thù của nhà sản xuất như chat_template_kwargs của nvidia để bật think).
	// Phía tương thích OpenAI sẽ hợp nhất từng chữ vào thân yêu cầu (tức quy ước extra_body); giá trị do người dùng tự chịu trách nhiệm.
	ExtraBody map[string]any `json:"extra_body,omitempty"`
	// Extra chuyển tiếp cấu hình cấp provider (litellm.ProviderConfig.Extra), dùng cho HTTP
	// headers, user_agent, anthropic_beta và các tùy chọn client/tầng truyền tải.
	Extra map[string]any `json:"extra,omitempty"`
	// StreamIdleTimeout là watchdog cho stream bị treo: quá khoảng thời gian này không nhận được chunk nào thì ngắt stream
	// (chuỗi Go duration, ví dụ "900s" / "15m"). Để trống mặc định 5m — giới hạn trên hợp lý cho dịch vụ đám mây;
	// suy luận chậm tự dựng như LocalAI/ollama có thể mất hơn 5 phút mới ra chunk đầu, chỉ cần nới theo từng provider,
	// không làm yếu việc phát hiện treo của các kênh khác (#79).
	StreamIdleTimeout string `json:"stream_idle_timeout,omitempty"`
}

// ModelConfig mô tả một mô hình có thể chuyển đổi dưới một provider và cửa sổ ngữ cảnh tùy chọn của nó.
// Để tương thích cấu hình cũ, có thể đọc từ chuỗi JSON ("model-name") hoặc từ đối tượng;
// khi ghi lại luôn chuẩn hóa thành dạng đối tượng.
type ModelConfig struct {
	Name          string `json:"name"`
	ContextWindow int    `json:"context_window,omitempty"`
	// JSONSchema là khai báo ba trạng thái cho đầu ra có cấu trúc gốc (response_format json_schema):
	// không cấu hình = phán đoán theo năng lực cấp mô hình của provider adapter; true = người dùng khai báo endpoint/mô hình
	// có hỗ trợ (bị từ chối thì báo nguyên lỗi, không âm thầm hạ cấp); false = buộc dùng prompt contract.
	// Năng lực của proxy tùy chỉnh và cổng tổng hợp lấy theo khai báo của người dùng, chương trình không dò.
	JSONSchema *bool `json:"json_schema,omitempty"`
}

func (m *ModelConfig) UnmarshalJSON(data []byte) error {
	var legacy string
	if err := json.Unmarshal(data, &legacy); err == nil {
		m.Name = legacy
		m.ContextWindow = 0
		m.JSONSchema = nil
		return nil
	}
	type modelConfigAlias ModelConfig
	var decoded modelConfigAlias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return fmt.Errorf("model config must be a string or object: %w", err)
	}
	*m = ModelConfig(decoded)
	return nil
}

// ModelConfig trả về cấu hình tường minh của mô hình được chỉ định.
func (pc ProviderConfig) ModelConfig(name string) (ModelConfig, bool) {
	name = strings.TrimSpace(name)
	for _, model := range pc.Models {
		if strings.TrimSpace(model.Name) == name {
			return model, true
		}
	}
	return ModelConfig{}, false
}

// ModelJSONSchema trả về khai báo ba trạng thái json_schema của mô hình; không có trong models hoặc không cấu hình thì
// trả về nil (phán đoán theo năng lực adapter).
func (c Config) ModelJSONSchema(provider, model string) *bool {
	if pc, ok := c.Providers[provider]; ok {
		if mc, ok := pc.ModelConfig(model); ok {
			return mc.JSONSchema
		}
	}
	return nil
}

// defaultStreamIdleTimeout: trong kịch bản đầu ra dài + ngữ cảnh dài, các provider có suy luận
// (mimo / deepseek-r1…) nếu phía server không stream reasoning delta trong pha suy nghĩ
// thì cả luồng SSE sẽ im lặng. Watchdog mặc định của litellm là 2 phút, với chương viết dài thường
// xuyên giết nhầm; 5 phút phủ được tuyệt đại đa số trường hợp đo thực tế (xem thống kê thời gian suy nghĩ plan→draft trong tasks/todo.md).
const defaultStreamIdleTimeout = 5 * time.Minute

// StreamIdleTimeoutValue phân tích thời gian chờ stream rảnh của provider; để trống thì dùng giá trị mặc định.
func (pc ProviderConfig) StreamIdleTimeoutValue() (time.Duration, error) {
	s := strings.TrimSpace(pc.StreamIdleTimeout)
	if s == "" {
		return defaultStreamIdleTimeout, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (use Go duration like \"900s\" / \"15m\")", s)
	}
	if d <= 0 {
		return 0, fmt.Errorf("must be positive, got %q", s)
	}
	return d, nil
}

// RequiresAPIKey trả về provider này có cần cấu hình api_key tường minh không.
// Quy ước:
// 1. ollama / bedrock cho phép không có key;
// 2. Cấu hình chỉ định Type tường minh được coi là proxy tùy chỉnh, cho phép không có key;
// 3. Các provider khác mặc định yêu cầu key, duy trì kiểm tra bảo thủ với giao diện được lưu trữ chính thức.
func (pc ProviderConfig) RequiresAPIKey(name string) bool {
	switch name {
	case "ollama", "bedrock":
		return false
	}
	return pc.Type == ""
}

// ProviderType trả về loại giao thức API hợp lệ.
// Ưu tiên dùng Type tường minh; nếu không thì yêu cầu tên provider đã có trong registry litellm.
func (pc ProviderConfig) ProviderType(name string) (string, error) {
	if pc.Type != "" {
		return pc.Type, nil
	}
	if llm.IsProviderRegistered(name) {
		return name, nil
	}
	return "", fmt.Errorf("provider %q thiếu type và không có trong danh sách provider đã biết của litellm: %w", name, errs.ErrConfig)
}

// ModelRef biểu thị một tổ hợp provider/model.
type ModelRef struct {
	Provider string `json:"provider"` // tên provider (key trong map Providers)
	Model    string `json:"model"`    // tên mô hình (truyền nguyên vẹn, không phân tích)
}

// RoleConfig định nghĩa ghi đè mô hình cho một vai cụ thể.
type RoleConfig struct {
	Provider  string     `json:"provider"`            // tên provider chính (key trong map Providers)
	Model     string     `json:"model"`               // tên mô hình chính (truyền nguyên vẹn, không phân tích)
	Fallbacks []ModelRef `json:"fallbacks,omitempty"` // danh sách provider/model dự phòng tường minh
	// ReasoningEffort mức độ suy luận của vai này (off/low/medium/high/xhigh/max), rỗng=kế thừa mặc định cấp cao nhất.
	// Được xác thực bởi agents.ParseThinkingLevel rồi áp dụng, giá trị vượt cấp coi như rỗng.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

// knownRoles các tên vai có thể cấu hình. Arbiter hiện chưa mở cấu hình cấp vai,
// dùng chung mô hình mặc định cấp cao nhất (host.arbiterModel dùng models.Default).
// import_* là núm chọn bậc mô hình cho các hàm ngữ nghĩa khi nhập truyện (docs/import-pipeline.md §13.1):
// không cấu hình thì rơi về architect, cấu hình thì có thể trỏ hàm thiên cơ học sang bậc rẻ hơn.
var knownRoles = map[string]bool{
	"architect":         true,
	"writer":            true,
	"editor":            true,
	"import_segment":    true,
	"import_analyze":    true,
	"import_synthesize": true,
}

// Config cấu hình ứng dụng tiểu thuyết.
type Config struct {
	// Trường runtime (không serialize sang JSON)
	OutputDir string `json:"-"` // thư mục gốc đầu ra

	// Cấu hình LLM mặc định
	Provider  string `json:"provider"` // provider mặc định (key trong map Providers)
	ModelName string `json:"model"`    // tên mô hình mặc định
	// ReasoningEffort mức độ suy luận mặc định cấp cao nhất (off/low/medium/high/xhigh/max), rỗng=không ghi đè (dùng mặc định mô hình/provider).
	// Khi vai chưa cấu hình reasoning_effort riêng thì dùng giá trị này.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`

	// Kho thông tin xác thực provider
	Providers map[string]ProviderConfig `json:"providers,omitempty"`

	// Ghi đè mô hình cấp vai
	Roles map[string]RoleConfig `json:"roles,omitempty"`

	// Tham số sáng tác
	Style string `json:"style,omitempty"`

	// ContextWindow là cửa sổ ngữ cảnh toàn cục kiểu cũ, giữ làm phương án dự phòng tương thích đứng sau
	// context_window riêng của từng mô hình. Chỉ ảnh hưởng ngưỡng nén, không thay đổi độ dài yêu cầu thực tế tới LLM API.
	ContextWindow int `json:"context_window,omitempty"`

	// Budget chính sách ngân sách chi phí cho mỗi cuốn sách; chỉ kích hoạt khi book_usd > 0.
	Budget BudgetConfig `json:"budget,omitzero"`

	// Notify cấu hình cảnh báo không người giám sát; mặc định kích hoạt (kênh system dự phòng).
	Notify NotifyConfig `json:"notify,omitzero"`

	// Vbee thông tin xác thực dịch vụ TTS dùng cho tính năng sách nói; rỗng = chưa bật.
	Vbee VbeeConfig `json:"vbee,omitzero"`

	// Comic là cấu hình sinh ảnh cho tính năng truyện tranh; rỗng = chưa bật sinh ảnh
	// (khung sẽ dùng ảnh giữ chỗ). Xem docs/comic.md.
	Comic ComicConfig `json:"comic,omitzero"`

	// DisableUpdateCheck tắt nhắc kiểm tra phiên bản mới lúc khởi động (mặc định bật). Việc kiểm tra chỉ đọc
	// API công khai của GitHub Releases, kết quả cache trong thư mục cấu hình cục bộ, không gửi đi dữ liệu nào.
	DisableUpdateCheck bool `json:"disable_update_check,omitempty"`
}

// Mặc định cho sinh ảnh truyện tranh. Cố ý chép giá trị thay vì import internal/imggen:
// bootstrap là gói nền, không được phụ thuộc vào gói client của nhà cung cấp.
const (
	DefaultComicImageBaseURL = "https://generativelanguage.googleapis.com"
	DefaultComicImageModel   = "gemini-3.1-flash-lite-image"
	DefaultComicImageDialect = "generatecontent"
)

// ComicConfig là cấu hình sinh ảnh khung cho tính năng truyện tranh.
//
// ⚠ Sinh ảnh là bước TỐN TIỀN duy nhất của tính năng này: một cuốn 32 chương ≈ 1.900 khung.
// Muốn IN được thì phải đặt image_size = "2K" (A4 ở 300 DPI là 2480×3508 px), và điều đó
// gần như gấp đôi chi phí so với 1K. Hãy chạy thử một chương trước.
type ComicConfig struct {
	// APIKey là khoá Gemini. Để rỗng thì hệ thống tự dùng providers["gemini"].api_key
	// nếu có — không phải nhập lại khoá đã khai báo cho LLM.
	APIKey string `json:"api_key,omitempty"`

	BaseURL string `json:"base_url,omitempty"`
	Model   string `json:"model,omitempty"`

	// Dialect chọn bề mặt API: "generatecontent" (mặc định) | "interactions".
	// Google đang có hai đường song song và đã gắn nhãn đường cũ là "Legacy" mà chưa công
	// bố ngày khai tử. Nếu đường mặc định lỗi, đổi sang "interactions" rồi bấm
	// "Kiểm tra kết nối" trên hộp thoại Truyện tranh.
	Dialect string `json:"dialect,omitempty"`

	// KeyInQuery gửi khoá qua ?key= thay vì header x-goog-api-key. Chỉ dùng cho proxy
	// nào không chuyển tiếp header.
	KeyInQuery bool `json:"key_in_query,omitempty"`

	// ImageSize mặc định: "1K" (đọc màn hình) | "2K" (in được).
	ImageSize string `json:"image_size,omitempty"`
}

// ImageEnabled cho biết đã đủ điều kiện sinh ảnh chưa.
func (c ComicConfig) ImageEnabled() bool { return strings.TrimSpace(c.APIKey) != "" }

// Validate kiểm tra các trường tuỳ chọn. Mục để trống hoàn toàn là HỢP LỆ — nó chỉ có
// nghĩa "chưa bật sinh ảnh", và giai đoạn 1 chạy hoàn toàn bình thường ở trạng thái đó.
func (c ComicConfig) Validate() error {
	switch strings.ToLower(strings.TrimSpace(c.Dialect)) {
	case "", "generatecontent", "interactions":
	default:
		return fmt.Errorf("comic.dialect chỉ nhận generatecontent|interactions, nhận %q", c.Dialect)
	}
	switch strings.ToUpper(strings.TrimSpace(c.ImageSize)) {
	case "", "512", "1K", "2K", "4K":
	default:
		return fmt.Errorf("comic.image_size chỉ nhận 512|1K|2K|4K, nhận %q", c.ImageSize)
	}
	if u := strings.TrimSpace(c.BaseURL); u != "" && !strings.HasPrefix(u, "http") {
		return fmt.Errorf("comic.base_url phải là URL http(s), nhận %q", c.BaseURL)
	}
	return nil
}

// BudgetConfig là khai báo chính sách ví tiền cho mỗi cuốn sách của người dùng. Dừng khi vượt ngưỡng tương đương người dùng
// thủ công Abort tại thời điểm đó — Host chỉ thực thi thay, không đánh giá hành vi mô hình (ranh giới hợp hiến kiến trúc §10).
type BudgetConfig struct {
	BookUSD   float64 `json:"book_usd,omitempty"`   // phải điền mới kích hoạt; 0/thiếu = không giới hạn
	WarnRatio float64 `json:"warn_ratio,omitempty"` // mức cảnh báo, mặc định 0.8
	HardStop  bool    `json:"hard_stop,omitempty"`  // true=dừng ngay khi vượt; mặc định chờ tác vụ sub-agent hiện tại kết thúc
}

// Enabled trả về chính sách ngân sách có được kích hoạt không.
func (b BudgetConfig) Enabled() bool { return b.BookUSD > 0 }

// NotifyConfig cấu hình kênh cảnh báo không người giám sát.
type NotifyConfig struct {
	Enabled *bool    `json:"enabled,omitempty"` // mặc định true (kênh system dùng được mà không cần cấu hình)
	Command string   `json:"command,omitempty"` // tùy chọn, khi cấu hình sẽ thay thế kênh system (push điện thoại đi qua đây)
	Events  []string `json:"events,omitempty"`  // tùy chọn, lọc theo notify.Kinds; mặc định mở tất cả
}

// IsEnabled trả về cảnh báo có được kích hoạt không (mặc định true).
func (n NotifyConfig) IsEnabled() bool { return n.Enabled == nil || *n.Enabled }

// Mặc định cho dịch vụ TTS Vbee. Cố ý chép giá trị thay vì import internal/vbee:
// bootstrap là gói nền, không nên phụ thuộc vào gói client của một nhà cung cấp.
const (
	DefaultVbeeBaseURL    = "https://api.vbee.vn"
	DefaultVbeeVoicesURL  = "https://vbee.vn" // CHÚ Ý: khác host với endpoint TTS
	DefaultVbeeWebhookURL = "https://example.com/vbee-callback"
)

// VbeeConfig là thông tin xác thực + tham số mặc định cho dịch vụ TTS Vbee
// (tính năng sách nói). Lấy App-Id và Access Token trong Vbee Studio → mục API
// (https://studio.vbee.vn/apps). Cấu hình được cả trong ~/.ainovel/config.json lẫn
// hộp thoại "Sách nói" trên giao diện Web.
//
// ⚠ Vbee tính phí theo SỐ KÝ TỰ gửi đi — một cuốn 32 chương ≈ 600.000 ký tự.
type VbeeConfig struct {
	AppID       string `json:"app_id,omitempty"`
	AccessToken string `json:"access_token,omitempty"`

	// VoiceCode là giọng đọc mặc định, vd "hn_female_ngochuyen_full_48k-fhg".
	VoiceCode string `json:"voice_code,omitempty"`

	// BaseURL là endpoint TTS; rỗng = DefaultVbeeBaseURL.
	BaseURL string `json:"base_url,omitempty"`
	// VoicesURL là endpoint danh sách giọng — CHÚ Ý: Vbee đặt API này ở host KHÁC
	// với endpoint TTS. Rỗng = DefaultVbeeVoicesURL.
	VoicesURL string `json:"voices_url,omitempty"`
	// WebhookURL: tài liệu Vbee ghi trường này là bắt buộc với mode "async". Ứng dụng
	// chạy localhost nên KHÔNG có URL công khai — ta gửi một URL giữ chỗ rồi chủ động
	// poll GET /v1/tts/requests/{id}. Rỗng = DefaultVbeeWebhookURL. Nếu tài khoản của
	// bạn từ chối URL giữ chỗ, hãy điền một URL nhận-và-bỏ (vd https://webhook.site/<uuid>).
	WebhookURL string `json:"webhook_url,omitempty"`

	Speed        float64 `json:"speed,omitempty"`         // 0.25–1.9; rỗng = 1.0
	Bitrate      int     `json:"bitrate,omitempty"`       // 8|16|32|64|128; rỗng = 128
	SampleRate   int     `json:"sample_rate,omitempty"`   // rỗng = 24000
	OutputFormat string  `json:"output_format,omitempty"` // mp3 (mặc định) | wav
}

// Configured cho biết đã đủ thông tin xác thực để gọi Vbee chưa.
func (v VbeeConfig) Configured() bool {
	return strings.TrimSpace(v.AppID) != "" && strings.TrimSpace(v.AccessToken) != ""
}

var knownVbeeBitrates = map[int]bool{8: true, 16: true, 32: true, 64: true, 128: true}
var knownVbeeSampleRates = map[int]bool{
	8000: true, 16000: true, 22050: true, 24000: true, 32000: true, 44100: true, 48000: true,
}

// Validate kiểm tra khoảng giá trị. Chỉ áp dụng cho các trường ĐÃ điền — mục vbee bỏ
// trống hoàn toàn là hợp lệ (người dùng không dùng tính năng sách nói).
func (v VbeeConfig) Validate() error {
	for _, f := range []struct{ label, value string }{
		{"vbee.app_id", v.AppID},
		{"vbee.access_token", v.AccessToken},
		{"vbee.voice_code", v.VoiceCode},
		{"vbee.base_url", v.BaseURL},
		{"vbee.voices_url", v.VoicesURL},
		{"vbee.webhook_url", v.WebhookURL},
		{"vbee.output_format", v.OutputFormat},
	} {
		if err := validateConfigText(f.label, f.value); err != nil {
			return err
		}
	}
	if v.Speed != 0 && (v.Speed < 0.25 || v.Speed > 1.9) {
		return fmt.Errorf("vbee.speed phải nằm trong khoảng 0.25–1.9: %w", errs.ErrConfig)
	}
	if v.Bitrate != 0 && !knownVbeeBitrates[v.Bitrate] {
		return fmt.Errorf("vbee.bitrate chỉ nhận 8/16/32/64/128: %w", errs.ErrConfig)
	}
	if v.SampleRate != 0 && !knownVbeeSampleRates[v.SampleRate] {
		return fmt.Errorf("vbee.sample_rate chỉ nhận 8000/16000/22050/24000/32000/44100/48000: %w", errs.ErrConfig)
	}
	switch v.OutputFormat {
	case "", "mp3", "wav":
	default:
		return fmt.Errorf("vbee.output_format chỉ nhận mp3 hoặc wav: %w", errs.ErrConfig)
	}
	return nil
}

// ValidateBase kiểm tra cấu hình cơ bản.
func (c *Config) ValidateBase() error {
	if err := validateConfigText("provider", c.Provider); err != nil {
		return err
	}
	if err := validateConfigText("model", c.ModelName); err != nil {
		return err
	}

	if c.Provider == "" {
		return fmt.Errorf("provider is required: %w", errs.ErrConfig)
	}
	if c.ModelName == "" {
		return fmt.Errorf("model is required: %w", errs.ErrConfig)
	}

	// Provider mặc định phải có thông tin xác thực
	pc, ok := c.Providers[c.Provider]
	if !ok {
		return fmt.Errorf("provider %q chưa cấu hình thông tin xác thực trong providers; nếu ghi đè provider trong ./.ainovel/config.json, cần khai báo đồng thời providers.%s (có api_key/base_url), không thể chỉ đổi provider cấp cao nhất: %w", c.Provider, c.Provider, errs.ErrConfig)
	}
	if pc.RequiresAPIKey(c.Provider) && pc.APIKey == "" {
		return fmt.Errorf("provider %q has no api_key configured: %w", c.Provider, errs.ErrConfig)
	}
	if err := validateProviderConfigText(c.Provider, pc); err != nil {
		return err
	}
	if err := c.validateProviderAPI("default", c.Provider, pc); err != nil {
		return err
	}
	for name, provider := range c.Providers {
		if err := validateConfigText("provider name", name); err != nil {
			return err
		}
		if err := validateProviderConfigText(name, provider); err != nil {
			return err
		}
		if err := c.validateProviderAPI(fmt.Sprintf("provider %q", name), name, provider); err != nil {
			return err
		}
	}

	// Kiểm tra ghi đè vai
	for role, rc := range c.Roles {
		if err := validateConfigText("role name", role); err != nil {
			return err
		}
		if err := validateConfigText(fmt.Sprintf("role %q provider", role), rc.Provider); err != nil {
			return err
		}
		if err := validateConfigText(fmt.Sprintf("role %q model", role), rc.Model); err != nil {
			return err
		}
		if !knownRoles[role] {
			return fmt.Errorf("unknown role %q in roles config (valid: architect/writer/editor/import_segment/import_analyze/import_synthesize): %w", role, errs.ErrConfig)
		}
		if rc.Provider == "" || rc.Model == "" {
			return fmt.Errorf("role %q must have both provider and model: %w", role, errs.ErrConfig)
		}
		if err := c.validateModelRef(
			fmt.Sprintf("role %q", role),
			ModelRef{Provider: rc.Provider, Model: rc.Model},
		); err != nil {
			return err
		}
		for i, fallback := range rc.Fallbacks {
			if err := validateConfigText(fmt.Sprintf("role %q fallback[%d] provider", role, i), fallback.Provider); err != nil {
				return err
			}
			if err := validateConfigText(fmt.Sprintf("role %q fallback[%d] model", role, i), fallback.Model); err != nil {
				return err
			}
			if err := c.validateModelRef(
				fmt.Sprintf("role %q fallback[%d]", role, i),
				fallback,
			); err != nil {
				return err
			}
		}
	}

	// Kiểm tra chính sách ngân sách
	if c.Budget.BookUSD < 0 {
		return fmt.Errorf("budget.book_usd must be >= 0: %w", errs.ErrConfig)
	}
	if c.Budget.Enabled() && (c.Budget.WarnRatio <= 0 || c.Budget.WarnRatio >= 1) {
		return fmt.Errorf("budget.warn_ratio must be in (0, 1): %w", errs.ErrConfig)
	}

	// Kiểm tra cấu hình cảnh báo
	if err := validateConfigText("notify.command", c.Notify.Command); err != nil {
		return err
	}
	for _, ev := range c.Notify.Events {
		if !notify.IsKnownKind(ev) {
			return fmt.Errorf("unknown notify event %q (valid: %s): %w", ev, strings.Join(notify.Kinds(), "/"), errs.ErrConfig)
		}
	}

	// Kiểm tra cấu hình Vbee (sách nói)
	if err := c.Vbee.Validate(); err != nil {
		return err
	}

	return nil
}

func validateProviderConfigText(name string, pc ProviderConfig) error {
	fields := []struct {
		label string
		value string
	}{
		{label: fmt.Sprintf("provider %q type", name), value: pc.Type},
		{label: fmt.Sprintf("provider %q api", name), value: pc.API},
		{label: fmt.Sprintf("provider %q api_key", name), value: pc.APIKey},
		{label: fmt.Sprintf("provider %q base_url", name), value: pc.BaseURL},
	}
	for _, field := range fields {
		if err := validateConfigText(field.label, field.value); err != nil {
			return err
		}
	}
	seenModels := make(map[string]bool, len(pc.Models))
	for i, model := range pc.Models {
		modelName := strings.TrimSpace(model.Name)
		if err := validateConfigText(fmt.Sprintf("provider %q models[%d].name", name, i), model.Name); err != nil {
			return err
		}
		if modelName == "" {
			return fmt.Errorf("provider %q models[%d].name is required: %w", name, i, errs.ErrConfig)
		}
		if seenModels[modelName] {
			return fmt.Errorf("provider %q has duplicate model %q: %w", name, modelName, errs.ErrConfig)
		}
		seenModels[modelName] = true
		if model.ContextWindow < 0 {
			return fmt.Errorf("provider %q model %q context_window must be >= 0: %w", name, modelName, errs.ErrConfig)
		}
	}
	switch pc.API {
	case "", "chat", "responses":
	default:
		return fmt.Errorf("provider %q api must be chat or responses: %w", name, errs.ErrConfig)
	}
	if _, err := pc.StreamIdleTimeoutValue(); err != nil {
		return fmt.Errorf("provider %q stream_idle_timeout: %w: %w", name, err, errs.ErrConfig)
	}
	return nil
}

func validateConfigText(name, value string) error {
	if utils.ContainsControl(value) {
		return fmt.Errorf("%s contains control character: %w", name, errs.ErrConfig)
	}
	return nil
}

// DefaultProviderConfig trả về cấu hình thông tin xác thực của provider mặc định.
func (c *Config) DefaultProviderConfig() ProviderConfig {
	if c.Providers == nil {
		return ProviderConfig{}
	}
	return c.Providers[c.Provider]
}

// FillDefaults điền các giá trị mặc định.
func (c *Config) FillDefaults() {
	if c.OutputDir == "" {
		c.OutputDir = filepath.Join("output", "novel")
	}
	if c.Providers == nil {
		c.Providers = make(map[string]ProviderConfig)
	}
	if c.Roles == nil {
		c.Roles = make(map[string]RoleConfig)
	}
	if c.Style == "" {
		c.Style = "default"
	}
	if c.Budget.Enabled() && c.Budget.WarnRatio == 0 {
		c.Budget.WarnRatio = 0.8
	}
	// Chỉ điền mặc định Vbee khi người dùng ĐÃ nhập thông tin xác thực. Nếu điền vô
	// điều kiện thì mọi lần ghi lại config (SwitchModel/SetRoleThinking) sẽ vẽ ra một
	// khối "vbee" rỗng vô nghĩa trong tệp của người không dùng tính năng sách nói.
	// Khoá ảnh để rỗng thì mượn khoá của provider "gemini" — người dùng đã khai một lần
	// cho LLM thì không nên bắt khai lại cho ảnh.
	borrowedKey := false
	if strings.TrimSpace(c.Comic.APIKey) == "" {
		if p, ok := c.Providers["gemini"]; ok && strings.TrimSpace(p.APIKey) != "" {
			c.Comic.APIKey = strings.TrimSpace(p.APIKey)
			borrowedKey = true
		}
	}
	if c.Comic.ImageEnabled() {
		// CHỈ điền endpoint/phương ngữ của Google khi khoá là do MƯỢN từ provider gemini.
		// Nếu người dùng tự khai khoá thì rất có thể họ trỏ sang nơi khác (proxy, gateway),
		// và ép BaseURL về Google sẽ âm thầm gửi khoá của họ sai địa chỉ.
		if borrowedKey {
			if c.Comic.BaseURL == "" {
				c.Comic.BaseURL = DefaultComicImageBaseURL
			}
			if c.Comic.Dialect == "" {
				c.Comic.Dialect = DefaultComicImageDialect
			}
		}
		if c.Comic.Model == "" {
			c.Comic.Model = DefaultComicImageModel
		}
	}

	if c.Vbee.Configured() {
		if c.Vbee.BaseURL == "" {
			c.Vbee.BaseURL = DefaultVbeeBaseURL
		}
		if c.Vbee.VoicesURL == "" {
			c.Vbee.VoicesURL = DefaultVbeeVoicesURL
		}
		if c.Vbee.WebhookURL == "" {
			c.Vbee.WebhookURL = DefaultVbeeWebhookURL
		}
		if c.Vbee.Speed == 0 {
			c.Vbee.Speed = 1.0
		}
		if c.Vbee.Bitrate == 0 {
			c.Vbee.Bitrate = 128
		}
		if c.Vbee.SampleRate == 0 {
			c.Vbee.SampleRate = 24000
		}
		if c.Vbee.OutputFormat == "" {
			c.Vbee.OutputFormat = "mp3"
		}
	}
}

// ContextWindowSource đánh dấu nguồn gốc giá trị cửa sổ, dùng cho nhật ký/chẩn đoán.
type ContextWindowSource string

const (
	CtxWindowModelConfig ContextWindowSource = "model_config" // mục mô hình của provider chỉ định tường minh
	CtxWindowConfig      ContextWindowSource = "config"       // context_window cấp cao nhất kiểu cũ chỉ định tường minh
	CtxWindowRegistry    ContextWindowSource = "registry"     // trúng baseline OpenRouter
	CtxWindowDefault     ContextWindowSource = "default"      // dự phòng (proxy tùy chỉnh/mô hình chưa biết)
)

// ResolveContextWindow giải quyết cửa sổ hợp lệ dùng để nén ngữ cảnh, theo thứ tự ưu tiên:
//  1. providers.<provider>.models[].context_window
//  2. ContextWindow cấp cao nhất kiểu cũ (tương thích cấu hình sẵn có)
//  3. models.DefaultRegistry truy vấn theo tên mô hình (baseline OpenRouter + làm mới 24h)
//  4. Dự phòng DefaultContextWindow (proxy tùy chỉnh / mô hình chưa biết)
//
// Lưu ý: giá trị trả về chỉ dùng để tính ngưỡng nén, không thu hẹp độ dài yêu cầu thực tế tới LLM API.
func (c Config) ResolveContextWindow(provider, modelName string) (int, ContextWindowSource) {
	if pc, ok := c.Providers[strings.TrimSpace(provider)]; ok {
		if model, found := pc.ModelConfig(modelName); found && model.ContextWindow > 0 {
			return model.ContextWindow, CtxWindowModelConfig
		}
	}
	if c.ContextWindow > 0 {
		return c.ContextWindow, CtxWindowConfig
	}
	if rw := models.DefaultRegistry().ResolveContextWindow(modelName); rw > 0 {
		return rw, CtxWindowRegistry
	}
	return DefaultContextWindow, CtxWindowDefault
}

// ResolveReasoningEffort trả về chuỗi mức độ suy luận có hiệu lực của một vai (off/low/medium/high/xhigh/max hoặc rỗng).
// Thứ tự ưu tiên: Roles[role].ReasoningEffort cấp vai → ReasoningEffort mặc định cấp cao nhất → "" (không ghi đè, dùng mặc định mô hình/provider).
// Khi role rỗng hoặc "default" thì lấy trực tiếp mặc định cấp cao nhất. Tính hợp lệ của giá trị do agents.ParseThinkingLevel kiểm soát.
func (c Config) ResolveReasoningEffort(role string) string {
	if role != "" && role != "default" {
		if rc, ok := c.Roles[role]; ok && rc.ReasoningEffort != "" {
			return rc.ReasoningEffort
		}
	}
	return c.ReasoningEffort
}

// LogContextWindowChoice in quyết định cửa sổ của một vai. Khi source=default thì phát Warn
// thông báo mô hình chưa trúng registry (OpenRouter cũng chưa thu thập), việc nén ngữ cảnh tiếp theo
// sẽ kích hoạt theo cửa sổ dự phòng — nếu cửa sổ thực của mô hình lớn hơn, có thể dùng context_window tường minh trong file cấu hình để tránh bị nén sớm, mất lịch sử.
func LogContextWindowChoice(role, model string, window int, source ContextWindowSource) {
	attrs := []any{"module", "context", "role", role, "model", model, "window", window, "source", source}
	switch source {
	case CtxWindowModelConfig:
		slog.Info("Cửa sổ ngữ cảnh (từ cấu hình mô hình của provider)", attrs...)
	case CtxWindowDefault:
		slog.Warn("Mô hình chưa được nhận dạng, dùng cửa sổ dự phòng (có thể chỉ định tường minh ở providers.<name>.models[].context_window)", attrs...)
	case CtxWindowConfig:
		slog.Info("Cửa sổ ngữ cảnh (từ context_window trong file cấu hình)", attrs...)
	default:
		slog.Info("Cửa sổ ngữ cảnh", attrs...)
	}
}

// CandidateModels trả về danh sách mô hình có thể chuyển đổi của một provider.
// Ưu tiên dùng models mà provider khai báo tường minh; đồng thời bổ sung các mô hình của provider đó đã xuất hiện trong cấu hình hiện tại.
func (c Config) CandidateModels(provider string) []string {
	if provider == "" {
		return nil
	}

	seen := make(map[string]bool)
	models := make([]string, 0, 4)
	add := func(model string) {
		model = strings.TrimSpace(model)
		if model == "" || seen[model] {
			return
		}
		seen[model] = true
		models = append(models, model)
	}

	if pc, ok := c.Providers[provider]; ok {
		for _, model := range pc.Models {
			add(model.Name)
		}
	}
	if c.Provider == provider {
		add(c.ModelName)
	}
	for _, rc := range c.Roles {
		if rc.Provider == provider {
			add(rc.Model)
		}
		for _, fallback := range rc.Fallbacks {
			if fallback.Provider == provider {
				add(fallback.Model)
			}
		}
	}
	return models
}

func (c Config) validateModelRef(owner string, ref ModelRef) error {
	if ref.Provider == "" || ref.Model == "" {
		return fmt.Errorf("%s must have both provider and model: %w", owner, errs.ErrConfig)
	}

	pc, ok := c.Providers[ref.Provider]
	if !ok {
		return fmt.Errorf("%s references provider %q which is not configured: %w", owner, ref.Provider, errs.ErrConfig)
	}
	if pc.RequiresAPIKey(ref.Provider) && pc.APIKey == "" {
		return fmt.Errorf("%s references provider %q which has no api_key: %w", owner, ref.Provider, errs.ErrConfig)
	}
	if err := c.validateProviderAPI(owner, ref.Provider, pc); err != nil {
		return err
	}
	return nil
}

func (c Config) validateProviderAPI(owner, providerName string, pc ProviderConfig) error {
	if pc.API == "" {
		return nil
	}
	providerType, err := pc.ProviderType(providerName)
	if err != nil {
		return fmt.Errorf("%s cấu hình api của provider %q không thể giải quyết loại giao thức: %w", owner, providerName, err)
	}
	if strings.ToLower(strings.TrimSpace(providerType)) != "openai" {
		return fmt.Errorf("%s api của provider %q chỉ hỗ trợ provider giao thức OpenAI: %w", owner, providerName, errs.ErrConfig)
	}
	return nil
}
