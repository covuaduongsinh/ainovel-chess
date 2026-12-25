package sim

import (
	"github.com/voocel/agentcore/schema"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
)

func textList(description string) map[string]any {
	return schema.Array(description, schema.String(description))
}

var sourceReportContract = llmcontract.Contract{
	Name:        "simulation_source_report",
	Description: "Tinh luyện từ một ngữ liệu phương pháp viết tái dùng được mà không sao chép nguyên văn",
	Schema: schema.Object(
		schema.Property("title", llmcontract.Nullable(schema.String("Tiêu đề tùy chọn; không xác định được thì null"))).Required(),
		schema.Property("summary", schema.String("Khái quát giá trị bút pháp của văn bản mẫu")).Required(),
		schema.Property("style_observations", textList("Quan sát về góc nhìn kể, kiểu câu và chất miêu tả")).Required(),
		schema.Property("common_words", textList("Loại từ tần suất cao, hình ảnh và từ chuyển cảnh")).Required(),
		schema.Property("plot_patterns", textList("Mô thức đẩy tình tiết, bước ngoặt và leo thang xung đột")).Required(),
		schema.Property("hook_patterns", textList("Mô thức móc câu mở đầu, cuối chương và chênh lệch thông tin")).Required(),
		schema.Property("pacing_notes", textList("Mật độ cảnh và nhịp phóng thích thông tin")).Required(),
		schema.Property("reader_appeal", textList("Cách cuốn hút độc giả đọc tiếp")).Required(),
		schema.Property("reusable_techniques", textList("Thủ pháp cấu trúc có thể học hỏi")).Required(),
		schema.Property("warnings", textList("Rủi ro sao chép và rập khuôn phải tránh")).Required(),
	),
}

var synthesisContract = llmcontract.Contract{
	Name:        "simulation_synthesis",
	Description: "Tổng hợp chân dung sẵn có và các báo cáo ngữ liệu thành chân dung phương pháp phỏng tác thực thi được",
	Schema: schema.Object(
		schema.Property("style", schema.Object(
			schema.Property("narrative_voice", textList("Ngôi kể, khoảng cách và kiểm soát thông tin")).Required(),
			schema.Property("sentence_rhythm", textList("Nhịp kiểu câu")).Required(),
			schema.Property("prose_texture", textList("Chất miêu tả")).Required(),
			schema.Property("perspective", textList("Quy tắc góc nhìn")).Required(),
			schema.Property("mood", textList("Gam cảm xúc")).Required(),
			schema.Property("do_not_copy", textList("Nội dung cấm sao chép")).Required(),
		)).Required(),
		schema.Property("lexicon", schema.Object(
			schema.Property("common_words", textList("Loại từ thường dùng")).Required(),
			schema.Property("emotion_words", textList("Loại từ cảm xúc")).Required(),
			schema.Property("scene_words", textList("Loại từ chỉ cảnh")).Required(),
			schema.Property("transition_words", textList("Loại từ chuyển cảnh")).Required(),
			schema.Property("signature_phrases", textList("Đặc trưng giọng điệu đã khái quát, không chứa nguyên câu")).Required(),
		)).Required(),
		schema.Property("plot_design", schema.Object(
			schema.Property("opening_patterns", textList("Cách mở màn")).Required(),
			schema.Property("escalation_patterns", textList("Cách leo thang xung đột")).Required(),
			schema.Property("turning_point_patterns", textList("Thiết kế bước ngoặt")).Required(),
			schema.Property("payoff_patterns", textList("Cách thu hồi và đáp ứng")).Required(),
		)).Required(),
		schema.Property("hook_design", schema.Object(
			schema.Property("hook_types", textList("Loại móc câu")).Required(),
			schema.Property("placement", textList("Vị trí móc câu")).Required(),
			schema.Property("cliffhanger_patterns", textList("Cách ngắt ở chỗ hồi hộp")).Required(),
			schema.Property("payoff_rules", textList("Quy tắc đáp ứng móc câu")).Required(),
		)).Required(),
		schema.Property("pacing_density", schema.Object(
			schema.Property("scene_density", textList("Mật độ thông tin một cảnh")).Required(),
			schema.Property("information_release", textList("Nhịp phóng thích thông tin")).Required(),
			schema.Property("dialogue_action_ratio", textList("Tỉ lệ đối thoại, hành động và nội tâm")).Required(),
			schema.Property("compression_rules", textList("Quy tắc triển khai và nén nội dung")).Required(),
		)).Required(),
		schema.Property("reader_engagement", schema.Object(
			schema.Property("methods", textList("Phương pháp cuốn hút độc giả")).Required(),
			schema.Property("emotional_drivers", textList("Động lực cảm xúc")).Required(),
			schema.Property("progression_rewards", textList("Phần thưởng tiến triển theo giai đoạn")).Required(),
			schema.Property("anti_patterns", textList("Phản mẫu làm suy yếu sức hút")).Required(),
		)).Required(),
		schema.Property("role_guidance", schema.Object(
			schema.Property("architect", textList("Quy tắc Architect dùng chân dung")).Required(),
			schema.Property("writer", textList("Quy tắc Writer tham khảo nhưng không sao chép")).Required(),
			schema.Property("editor", textList("Quy tắc Editor kiểm tra hướng đi và rủi ro xâm phạm")).Required(),
		)).Required(),
	),
}
