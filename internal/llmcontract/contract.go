// Package llmcontract là tầng hợp đồng và thực thi thống nhất cho các lời gọi trả về có cấu trúc trực tiếp: Contract tĩnh
// là nguồn duy nhất của cấu trúc, Execute thống nhất việc chọn năng lực, chuẩn bị prompt, thử lại request,
// giải mã Schema/DTO và tự sửa theo phản hồi.
// Giao thức được chốt trước khi gửi request; request native bị từ chối hoặc vi phạm thì lộ nguyên trạng, cấm lặng lẽ bỏ schema rồi gửi lại.
package llmcontract

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/llm"
)

// Contract là hợp đồng tĩnh cho một lần trả về có cấu trúc trực tiếp, định nghĩa ngay cạnh mỗi DTO biên.
type Contract struct {
	Name        string
	Description string
	Schema      map[string]any
}

// Mode là giao thức có cấu trúc dùng cho lần gọi này.
type Mode string

const (
	ModeNativeJSONSchema Mode = "native_json_schema"
	ModePromptContract   Mode = "prompt_contract"
)

// Source là căn cứ để phán đoán năng lực.
type Source string

const (
	SourceConfig  Source = "config"  // người dùng khai báo tường minh ở ModelConfig.json_schema
	SourceAdapter Source = "adapter" // bảng năng lực cấp mô hình của provider adapter
	SourceUnknown Source = "unknown" // không khai báo và không rõ năng lực, bảo thủ đi prompt contract
)

// Resolution là kết quả chọn giao thức chốt trước khi gửi request, để bên gọi rẽ nhánh và ghi log.
type Resolution struct {
	Mode     Mode
	Source   Source
	Strict   bool // khi native có mang strict không
	Provider string
	Model    string
}

// jsonSchemaOverrider do wrapper mô hình mang giá trị ghi đè ba trạng thái của config cài đặt
// (bootstrap.SwappableModel và các tầng bọc truyền tiếp nó).
type jsonSchemaOverrider interface {
	JSONSchemaOverride() *bool
}

type modelInfoProvider interface {
	Info() llm.ModelInfo
}

// ModelFacts là ảnh chụp cùng thời điểm cần cho một lần phân giải năng lực. Wrapper đổi nóng cài đặt interface này,
// tránh Resolve đọc riêng năng lực, ghi đè cấu hình và danh tính mô hình mà lẫn trạng thái giữa hai lần đổi.
type ModelFacts struct {
	Capabilities       llm.Capabilities
	Info               llm.ModelInfo
	JSONSchemaOverride *bool
}

type modelFactsProvider interface {
	StructuredOutputFacts() ModelFacts
}

// Resolve mỗi lần gọi đọc lại sự thật hiện tại của mô hình (đổi nóng thì lần gọi kế dùng giá trị mới):
// ba trạng thái config ưu tiên, rồi tới năng lực cấp mô hình của adapter, không rõ thì đi prompt contract.
func Resolve(model any) Resolution {
	res := Resolution{Mode: ModePromptContract, Source: SourceUnknown}

	var caps llm.Capabilities
	var info llm.ModelInfo
	var override *bool
	if fp, ok := model.(modelFactsProvider); ok {
		facts := fp.StructuredOutputFacts()
		caps, info, override = facts.Capabilities, facts.Info, facts.JSONSchemaOverride
	} else {
		if cp, ok := model.(llm.CapabilityProvider); ok {
			caps = cp.Capabilities()
		}
		if ip, ok := model.(modelInfoProvider); ok {
			info = ip.Info()
		}
		if o, ok := model.(jsonSchemaOverrider); ok {
			override = o.JSONSchemaOverride()
		}
	}
	res.Provider, res.Model = caps.Provider, caps.Model
	if res.Provider == "" {
		res.Provider = info.Provider
	}
	if res.Model == "" {
		res.Model = info.Name
	}

	if override != nil {
		res.Source = SourceConfig
		if *override {
			res.Mode = ModeNativeJSONSchema
			// Người dùng khai báo endpoint tuân thủ hợp đồng Structured Outputs thì mặc định strict;
			// chỉ khi adapter nói rõ không hỗ trợ strict mới gửi schema mà không gửi strict.
			res.Strict = caps.Structured.Strict != llm.SupportNo
		}
		return res
	}

	switch caps.Structured.JSONSchema {
	case llm.SupportYes:
		res.Mode = ModeNativeJSONSchema
		res.Source = SourceAdapter
		res.Strict = caps.Structured.Strict == llm.SupportYes
	case llm.SupportNo:
		res.Source = SourceAdapter
	}
	return res
}

// Plan phân giải giao thức và sinh tùy chọn gọi ở chế độ native; chế độ prompt contract trả opts nil.
func Plan(model any, c Contract) ([]agentcore.CallOption, Resolution) {
	res := Resolve(model)
	if res.Mode != ModeNativeJSONSchema {
		return nil, res
	}
	return []agentcore.CallOption{
		agentcore.WithJSONSchema(c.Name, c.Description, c.Schema, res.Strict),
	}, res
}

// PreparePrompt giữ đúng một bản prompt ngữ nghĩa nghiệp vụ: chế độ native trả nguyên văn; chế độ prompt
// contract tự sinh hậu tố định dạng từ cùng một Schema. Bên gọi không duy trì bộ mẫu thứ hai, đổi trường
// cũng không làm prompt và response_format lệch nhau.
func PreparePrompt(base string, c Contract, res Resolution) (string, error) {
	if res.Mode != ModePromptContract {
		return base, nil
	}
	schemaJSON, err := json.Marshal(c.Schema)
	if err != nil {
		return "", fmt.Errorf("llmcontract: marshal %s prompt schema: %w", c.Name, err)
	}
	contract := "## Hợp đồng đầu ra\n\n" +
		"Chỉ xuất một đối tượng JSON khớp với JSON Schema dưới đây, không xuất giải thích, hàng rào Markdown hay chính thẻ này.\n\n" +
		"<output-json-schema>\n" + string(schemaJSON) + "\n</output-json-schema>"
	if strings.TrimSpace(base) == "" {
		return contract, nil
	}
	return strings.TrimSpace(base) + "\n\n" + contract, nil
}

// Nullable mở rộng type của một schema thành hợp có thể null (["<t>","null"]), dùng cho cách diễn đạt
// "mọi trường required, ngữ nghĩa tùy chọn dùng null" ở chế độ strict. Trả bản sao, không sửa map truyền vào.
func Nullable(s map[string]any) map[string]any {
	out := maps.Clone(s)
	if t, ok := out["type"].(string); ok {
		out["type"] = []string{t, "null"}
	}
	switch values := out["enum"].(type) {
	case []string:
		enum := make([]any, 0, len(values)+1)
		for _, value := range values {
			enum = append(enum, value)
		}
		out["enum"] = append(enum, nil)
	case []any:
		enum := slices.Clone(values)
		for _, value := range enum {
			if value == nil {
				return out
			}
		}
		out["enum"] = append(enum, nil)
	}
	return out
}

// ValidateStrictReady kiểm đệ quy schema thỏa tiền đề cấu trúc của tập con strict của OpenAI:
// mọi thuộc tính của mọi object đều phải nằm trong required (ngữ nghĩa tùy chọn diễn đạt bằng hợp với null). litellm
// kiểm tra y hệt lúc request và tự thêm additionalProperties:false; kiểm thử hợp đồng dùng hàm này
// để khẳng định trước (RFC §11.1), không để vấn đề cấu trúc tới lúc chạy.
func ValidateStrictReady(s map[string]any) error {
	return validateStrictReady(s, "$")
}

func validateStrictReady(s map[string]any, path string) error {
	if typeIncludes(s["type"], "object") {
		props, _ := s["properties"].(map[string]any)
		required, _ := s["required"].([]string)
		for name, sub := range props {
			if !slices.Contains(required, name) {
				return fmt.Errorf("%s.%s chưa nằm trong required (strict yêu cầu mọi thuộc tính đều required)", path, name)
			}
			if subMap, ok := sub.(map[string]any); ok {
				if err := validateStrictReady(subMap, path+"."+name); err != nil {
					return err
				}
			}
		}
	}
	if items, ok := s["items"].(map[string]any); ok {
		return validateStrictReady(items, path+"[]")
	}
	return nil
}

func typeIncludes(t any, want string) bool {
	switch v := t.(type) {
	case string:
		return v == want
	case []string:
		return slices.Contains(v, want)
	}
	return false
}

// Fingerprint trả 12 ký tự hex đầu của sha256 trên JSON chuẩn tắc của schema, dùng để đối chiếu log;
// encoding/json sắp xếp key của map, cùng hợp đồng thì ổn định tự nhiên.
func (c Contract) Fingerprint() string {
	data, err := json.Marshal(c.Schema)
	if err != nil {
		return "unmarshalable"
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:12]
}
