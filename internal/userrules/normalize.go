// Package userrules là tầng dịch vụ chuẩn hóa quy tắc người dùng: chuyển các quy tắc ngôn ngữ tự nhiên từ nhiều nguồn
// qua lời gọi LLM có cấu trúc thành các trường có cấu trúc ứng viên, rồi rules.BuildSnapshot hợp nhất có tính xác định thành ảnh chụp của sách.
//
// Trách nhiệm theo tầng:
//   - package rules: dữ liệu thuần + hợp nhất có tính xác định (Snapshot / Candidate / BuildSnapshot / SystemDefaults)
//   - package này: chuẩn hóa LLM + điều phối + lưu xuống đĩa (phụ thuộc agentcore + store + rules)
//
// Chuẩn hóa là đường tăng cường, không phải điều kiện tiên quyết của sáng tác chính: bất kỳ nguồn nào thất bại đều giáng cấp thành raw preferences, sáng tác chính phải tiếp tục.
package userrules

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/schema"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
	"github.com/voocel/ainovel-cli/internal/rules"
)

// normalizeMaxTokens giới hạn đầu ra cho mỗi lần chuẩn hóa (token suy nghĩ và đầu ra JSON dùng chung ngân sách này).
// JSON chuẩn hóa bản thân rất nhỏ (thường <1k), phần lớn ở đây dành cho ngân sách suy nghĩ của "mô hình suy luận không tắt được tư duy" —
// để hẹp quá, suy nghĩ sẽ chèn JSON dẫn đến cắt ngắn và lỗi phân tích. max_tokens là giới hạn trên không phải lượng tính phí, tăng lên không tốn thêm chi phí.
const normalizeMaxTokens = 8192

// normalizeContract đi liền với DTO biên: mọi trường đều required, fatigue_words dùng mảng đối tượng
// (chế độ strict cấm map có key động), cả hai chế độ dùng chung quy ước DTO này.
var normalizeContract = llmcontract.Contract{
	Name:        "userrules_normalize",
	Description: "Chuẩn hóa quy tắc viết bằng ngôn ngữ tự nhiên của người dùng thành các trường có cấu trúc",
	Schema: schema.Object(
		schema.Property("structured", schema.Object(
			schema.Property("genre", schema.String("Thể loại; không có thì chuỗi rỗng")).Required(),
			schema.Property("forbidden_chars", schema.Array("Ký tự không được xuất hiện", schema.String("ký tự"))).Required(),
			schema.Property("forbidden_phrases", schema.Array("Cụm từ không được xuất hiện (khớp chính xác theo nghĩa đen)", schema.String("cụm từ"))).Required(),
			schema.Property("fatigue_words", schema.Array("Từ mòn và giới hạn số lần xuất hiện mỗi chương", schema.Object(
				schema.Property("word", schema.String("Từ mòn")).Required(),
				schema.Property("max_per_chapter", schema.Int("Giới hạn số lần xuất hiện mỗi chương (số nguyên dương)")).Required(),
			))).Required(),
		)).Required(),
		schema.Property("preferences", schema.String("Sở thích phong cách/nhân vật/thẩm mỹ bằng ngôn ngữ tự nhiên; không có thì chuỗi rỗng")).Required(),
		schema.Property("uncertain", schema.Array("Các mục cố ý không đề xuất vào structured + lý do", schema.String("mục"))).Required(),
	),
}

// Normalizer chuẩn hóa quy tắc ngôn ngữ tự nhiên của một nguồn đơn lẻ thành rules.Candidate.
type Normalizer struct {
	model agentcore.ChatModel
}

// NewNormalizer tạo bộ chuẩn hóa với một ChatModel. Chuẩn hóa là công cụ khởi động một lần,
// nên truyền mô hình mạnh hơn (như mô hình mặc định của ModelSet), không cần theo mô hình yếu dùng khi viết.
//
// Chuẩn hóa không ghi đè thinking: bản thân việc tắt tường minh (off) cũng là tham số suy luận chỉ một số mô hình hỗ trợ,
// mô hình chat thường sẽ từ chối. Giữ mặc định của provider/model, để normalizeMaxTokens
// chừa sẵn ngân sách đầu ra cho mô hình không tắt được tư duy.
func NewNormalizer(model agentcore.ChatModel) *Normalizer {
	return &Normalizer{model: model}
}

// Normalize chuẩn hóa một nguồn. Thất bại thì trả error (kèm nguyên nhân thật), bên gọi quyết định giáng cấp
// (Service.normalizeOrDegrade ghi ứng viên degraded) — lỗi kỹ thuật không còn đội lốt kết quả bình thường,
// lỗi chấm dứt (xác thực/quyền hạn…) không thử lại.
func (n *Normalizer) Normalize(ctx context.Context, source, text string) (rules.Candidate, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return rules.Candidate{Source: source}, nil
	}
	if n == nil || n.model == nil {
		return rules.Candidate{}, fmt.Errorf("chưa cấu hình mô hình chuẩn hóa")
	}

	out, err := llmcontract.Execute(ctx, n.model, llmcontract.Request[normalizerOutput]{
		Contract:     normalizeContract,
		SystemPrompt: normalizerSystemPrompt,
		Payload:      text,
		Options:      []agentcore.CallOption{agentcore.WithMaxTokens(normalizeMaxTokens)},
		Validate: func(out *normalizerOutput) error {
			_, err := out.toCandidate(source)
			return err
		},
		Agent: "rules",
		Hooks: llmcontract.Hooks{
			Resolved: func(res llmcontract.Resolution) {
				slog.Debug("Chọn giao thức chuẩn hóa quy tắc", "module", "rules", "source", source,
					"contract", normalizeContract.Name, "structured_mode", res.Mode,
					"capability_source", res.Source, "provider", res.Provider, "model", res.Model,
					"schema_fingerprint", normalizeContract.Fingerprint())
			},
			Correction: func(ev llmcontract.Correction) {
				slog.Warn("Đầu ra chuẩn hóa quy tắc đang tự sửa", "module", "rules", "source", source,
					"attempt", ev.Attempt, "layer", ev.Layer, "structured_mode", ev.Mode, "err", ev.Err)
			},
		},
	})
	if err != nil {
		return rules.Candidate{}, fmt.Errorf("chuẩn hóa thất bại: %w", err)
	}
	return out.toCandidate(source)
}

// degraded tạo một ứng viên giáng cấp: khi chuẩn hóa thất bại, lấy văn bản gốc làm sở thích phong cách, không trích xuất bất kỳ quy tắc cơ học nào.
// uncertain ghi chú nguồn (tiện phản hồi lại "nguồn nào không phân tích được"), nhưng không chứa chi tiết lỗi kỹ thuật — lỗi kỹ thuật chỉ vào log.
func degraded(source, text string) rules.Candidate {
	return rules.Candidate{
		Source:      source,
		Preferences: text,
		Uncertain:   []string{source + ": chuẩn hóa thất bại, đã xử lý văn bản gốc như sở thích phong cách (không trích xuất quy tắc cơ học)"},
		Degraded:    true,
	}
}

// normalizerOutput là DTO biên theo quy ước của bộ chuẩn hóa (cả hai chế độ dùng chung): uncertain cố định
// là mảng chuỗi, fatigue_words cố định là mảng đối tượng — hình dạng do hợp đồng chốt, không còn đoán nhiều dạng.
type normalizerOutput struct {
	Structured  normalizerStructured `json:"structured"`
	Preferences string               `json:"preferences"`
	Uncertain   []string             `json:"uncertain"`
}

type normalizerStructured struct {
	Genre            string             `json:"genre"`
	ForbiddenChars   []string           `json:"forbidden_chars"`
	ForbiddenPhrases []string           `json:"forbidden_phrases"`
	FatigueWords     []fatigueWordEntry `json:"fatigue_words"`
}

type fatigueWordEntry struct {
	Word          string `json:"word"`
	MaxPerChapter int    `json:"max_per_chapter"`
}

// toCandidate kiểm tra DTO biên và chuyển thành ứng viên miền: mỗi mục fatigue phải có từ khác rỗng, giới hạn là số nguyên dương
// (lỗi kiểm tra có thể phản hồi cho mô hình sửa), phía miền vẫn là map[string]int.
func (o normalizerOutput) toCandidate(source string) (rules.Candidate, error) {
	var fatigue map[string]int
	for _, e := range o.Structured.FatigueWords {
		word := strings.TrimSpace(e.Word)
		if word == "" {
			return rules.Candidate{}, fmt.Errorf("fatigue_words chứa mục có từ rỗng")
		}
		if e.MaxPerChapter < 1 {
			return rules.Candidate{}, fmt.Errorf("fatigue_words[%q].max_per_chapter phải là số nguyên dương, nhận %d", word, e.MaxPerChapter)
		}
		if fatigue == nil {
			fatigue = make(map[string]int, len(o.Structured.FatigueWords))
		}
		fatigue[word] = e.MaxPerChapter
	}
	return rules.Candidate{
		Source: source,
		Structured: rules.Structured{
			Genre:            strings.TrimSpace(o.Structured.Genre),
			ForbiddenChars:   nonEmpty(o.Structured.ForbiddenChars),
			ForbiddenPhrases: nonEmpty(o.Structured.ForbiddenPhrases),
			FatigueWords:     fatigue,
		},
		Preferences: strings.TrimSpace(o.Preferences),
		Uncertain:   nonEmpty(o.Uncertain),
	}, nil
}

func nonEmpty(in []string) []string {
	var out []string
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// normalizerSystemPrompt chỉ mô tả ngữ nghĩa chuẩn hóa, cấu trúc đầu ra do normalizeContract duy trì ở một chỗ.
// Đã xác nhận đề xuất bảo thủ đúng (10/10) với 10 ví dụ thực tế (bao gồm bẫy phát minh ngưỡng).
const normalizerSystemPrompt = `Bạn là «bộ chuẩn hóa quy tắc» của hệ thống viết tiểu thuyết AI. Bạn đọc các quy tắc viết lâu dài từ một nguồn của người dùng (ngôn ngữ tự nhiên), đưa những quy tắc rõ ràng và kiểm tra cơ học được vào structured, phần còn lại xếp vào preferences hoặc uncertain.

【Đề xuất bảo thủ — quan trọng nhất】
- Chỉ ghi vào structured khi người dùng nói rõ ràng, không mơ hồ.
- forbidden_chars/forbidden_phrases là mức error: chỉ đề xuất khi có lệnh cấm rõ ràng như "không được có X / cấm X / đừng viết X".
- fatigue_words: chỉ đề xuất khi đồng thời có "từ cụ thể" và "ngưỡng số lần cụ thể"; "ít dùng X / đừng hay dùng X" mà không có số thì đặt vào preferences, tuyệt đối không tự đặt ra ngưỡng.
- Mong muốn về số chữ/độ dài ("mỗi chương 3000 chữ", "ngắn thôi") đều đặt vào preferences: độ dài chương là vấn đề nhịp tự sự, để lúc sáng tác tự cân đối, không kiểm tra cơ học.
- Những gì không thể kiểm tra cơ học, không có ngưỡng rõ ràng, phụ thuộc ngữ cảnh — đều đặt vào preferences.
- Nguyên tắc: thà bỏ sót vào structured còn hơn đề xuất sai (vì sẽ báo sai mỗi chương).

preferences giữ lại sở thích phong cách, nhân vật và thẩm mỹ bằng một đoạn ngôn ngữ tự nhiên đọc được.
uncertain nêu các mục bạn cố ý không đề xuất vào structured và lý do.`
