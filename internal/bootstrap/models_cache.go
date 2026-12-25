package bootstrap

import (
	"context"
	"maps"
	"slices"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/llm"
)

// openAICacheModel giữ lại bộ đệm tiền tố tự động của OpenAI và prompt_cache_key nhưng không chủ động gửi
// điểm ngắt tường minh: litellm v1.8.11 luôn mã hóa cache_control thành prompt_cache_breakpoint,
// một số mô hình/endpoint tương thích từ chối trường này, điểm ngắt tool_result của Responses còn bị từ chối ngay tại chỗ.
// Chính sách gắn với client thực tế, đổi nóng và fallback đều theo cùng quy tắc, không viết lại lịch sử dùng chung.
type openAICacheModel struct {
	*llm.LiteLLMAdapter
}

func (m *openAICacheModel) Generate(ctx context.Context, messages []agentcore.Message, tools []agentcore.ToolSpec, opts ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	return m.LiteLLMAdapter.Generate(ctx, withoutCacheControl(messages), tools, opts...)
}

func (m *openAICacheModel) GenerateStream(ctx context.Context, messages []agentcore.Message, tools []agentcore.ToolSpec, opts ...agentcore.CallOption) (<-chan agentcore.StreamEvent, error) {
	return m.LiteLLMAdapter.GenerateStream(ctx, withoutCacheControl(messages), tools, opts...)
}

func withoutCacheControl(messages []agentcore.Message) []agentcore.Message {
	cloned := slices.Clone(messages)
	for i := range cloned {
		if _, ok := cloned[i].Metadata["cache_control"]; !ok {
			continue
		}
		cloned[i].Metadata = maps.Clone(cloned[i].Metadata)
		delete(cloned[i].Metadata, "cache_control")
	}
	return cloned
}
