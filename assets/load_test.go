package assets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildWriterPrompt_ByteIdenticalToPreSplit là tiêu chuẩn nghiệm thu ① của tầng văn phong:
// không đặt tệp ghi đè nào thì sản phẩm lắp ráp khớp từng byte với đường ống writer.md trước khi tách.
// golden là ảnh chụp gốc của writer.md trước khi tách (testdata/writer-golden.md).
func TestBuildWriterPrompt_ByteIdenticalToPreSplit(t *testing.T) {
	golden, err := os.ReadFile("testdata/writer-golden.md")
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	protocol := mustRead(promptsFS, "prompts/writer.md")
	voice := mustRead(voiceFS, "voice.md")

	// Cấp tệp: điền lại placeholder == nguyên văn trước khi tách
	if got := strings.Replace(protocol, voicePlaceholder, strings.TrimSpace(voice), 1); got != string(golden) {
		t.Fatalf("điền lại placeholder không khớp bản trước khi tách:\n--- độ dài golden=%d got=%d", len(golden), len(got))
	}

	// Cấp đường ống: lắp ráp mới == đường ống cũ (writer.md → simGuidance → style)
	const style = "## Phong cách nào đó\n\n- kiểm thử"
	old := WithSimulationGuidance(string(golden), "writer") + "\n\n" + style
	got := BuildWriterPrompt(WithSimulationGuidance(protocol, "writer"), voice, style)
	if got != old {
		t.Fatal("đường ống lắp ráp không tương đương bản trước khi tách")
	}

	// Không nối phong cách cũng phải tương đương
	if BuildWriterPrompt(WithSimulationGuidance(protocol, "writer"), voice, "") != WithSimulationGuidance(string(golden), "writer") {
		t.Fatal("khi không có style, đường ống lắp ráp không tương đương bản trước khi tách")
	}
}

// TestLoad_NoOverrides không ghi đè thì Voice/AntiAITone khớp từng byte với bản tích hợp.
func TestLoad_NoOverrides(t *testing.T) {
	b := Load("default", LoadOptions{})
	if b.Voice != mustRead(voiceFS, "voice.md") {
		t.Fatal("không ghi đè thì Voice phải khớp từng byte với bản tích hợp")
	}
	if b.References.AntiAITone != mustRead(referencesFS, "references/anti-ai-tone.md") {
		t.Fatal("không ghi đè thì AntiAITone phải khớp từng byte với bản tích hợp")
	}
	if _, ok := b.Styles["default"]; !ok {
		t.Fatal("tập phong cách tích hợp phải có default")
	}
}

func TestInterventionPromptsKeepScopeContract(t *testing.T) {
	prompts := loadPrompts()
	for _, phrase := range []string{"ngữ cảnh không đồng nghĩa với ủy quyền sửa đổi", "phạm vi đủ tối thiểu", "phạm vi phân tích không đồng nghĩa với phạm vi sửa đổi"} {
		if !strings.Contains(prompts.ArbiterIntervention, phrase) {
			t.Fatalf("prompt can thiệp của Arbiter thiếu khế ước phạm vi %q", phrase)
		}
	}
	for _, phrase := range []string{"Can thiệp gốc của người dùng", "phạm vi phân tích không đồng nghĩa với phạm vi sửa đổi", "tập chương đủ tối thiểu"} {
		if !strings.Contains(prompts.Editor, phrase) {
			t.Fatalf("prompt Editor thiếu khế ước phạm vi %q", phrase)
		}
	}
}

func TestStructuredArbiterPromptsContainOnlySemantics(t *testing.T) {
	prompts := loadPrompts()
	for name, prompt := range map[string]string{
		"plan_start": prompts.ArbiterPlanStart,
		"failure":    prompts.ArbiterFailure,
	} {
		for _, duplicate := range []string{"```json", "không Markdown", "xuất một object JSON"} {
			if strings.Contains(prompt, duplicate) {
				t.Fatalf("prompt %s vẫn duy trì trùng lặp định dạng đầu ra %q", name, duplicate)
			}
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

// TestLoad_ThreeTierAppendAndReplace phủ thứ tự ưu tiên ba tầng và ngữ nghĩa từng tài sản (tiêu chuẩn nghiệm thu ②).
func TestLoad_ThreeTierAppendAndReplace(t *testing.T) {
	home := t.TempDir()
	book := t.TempDir()
	opts := LoadOptions{HomeStyleDir: home, BookStyleDir: book}

	// voice / anti-ai-tone: ngữ nghĩa nối thêm, toàn cục trước, cuốn sách sau, có đánh dấu ranh giới
	writeFile(t, filepath.Join(home, "voice.md"), "toàn cục: ít dùng thành ngữ")
	writeFile(t, filepath.Join(book, "voice.md"), "cuốn này: viết nhiều hội thoại")
	writeFile(t, filepath.Join(book, "anti-ai-tone.md"), "tiêu chí cuốn này: cấm điệp cấu trúc")

	// styles: cùng tên thay cả tệp + tên mới là thêm; tên không hợp lệ thì bỏ qua
	writeFile(t, filepath.Join(home, "styles", "fantasy.md"), "huyền huyễn viết lại toàn cục")
	writeFile(t, filepath.Join(book, "styles", "xianxia.md"), "tiên hiệp tùy chỉnh")
	writeFile(t, filepath.Join(book, "styles", "Bad Name!.md"), "không hợp lệ")

	// Tham khảo đề tài: cùng tên thay cả tệp, cuốn sách > toàn cục
	writeFile(t, filepath.Join(home, "genres", "fantasy", "style-references.md"), "tham khảo toàn cục")
	writeFile(t, filepath.Join(book, "genres", "fantasy", "style-references.md"), "tham khảo cuốn này")

	b := Load("fantasy", opts)

	builtinVoice := mustRead(voiceFS, "voice.md")
	if !strings.HasPrefix(b.Voice, builtinVoice) {
		t.Fatal("ngữ nghĩa nối thêm phải giữ nguyên văn tích hợp làm tiền tố")
	}
	giIdx := strings.Index(b.Voice, "## Ghi đè văn phong toàn cục của người dùng")
	bkIdx := strings.Index(b.Voice, "## Ghi đè văn phong của cuốn sách này")
	if giIdx < 0 || bkIdx < 0 || giIdx > bkIdx {
		t.Fatalf("sai thứ tự các đoạn nối thêm:global=%d book=%d", giIdx, bkIdx)
	}
	if !strings.Contains(b.Voice, "toàn cục: ít dùng thành ngữ") || !strings.Contains(b.Voice, "cuốn này: viết nhiều hội thoại") {
		t.Fatal("thiếu nội dung ghi đè")
	}
	if !strings.Contains(b.References.AntiAITone, "tiêu chí cuốn này: cấm điệp cấu trúc") {
		t.Fatal("anti-ai-tone thiếu phần nối thêm của cuốn sách")
	}

	if b.Styles["fantasy"] != "huyền huyễn viết lại toàn cục" {
		t.Fatal("styles cùng tên phải thay cả tệp")
	}
	if b.Styles["xianxia"] != "tiên hiệp tùy chỉnh" {
		t.Fatal("phong cách tùy chỉnh mới phải đặt vào là dùng được")
	}
	if _, ok := b.Styles["Bad Name!"]; ok {
		t.Fatal("tên phong cách không hợp lệ phải bị bỏ qua")
	}

	if b.References.StyleReference != "tham khảo cuốn này" {
		t.Fatalf("tham khảo đề tài phải ưu tiên ghi đè của cuốn sách,got %q", b.References.StyleReference)
	}
}

// TestLoad_BookOverridesHomeOnStyles styles của cuốn sách ghi đè bản toàn cục cùng tên.
func TestLoad_BookOverridesHomeOnStyles(t *testing.T) {
	home := t.TempDir()
	book := t.TempDir()
	writeFile(t, filepath.Join(home, "styles", "romance.md"), "bản toàn cục")
	writeFile(t, filepath.Join(book, "styles", "romance.md"), "bản cuốn này")
	b := Load("default", LoadOptions{HomeStyleDir: home, BookStyleDir: book})
	if b.Styles["romance"] != "bản cuốn này" {
		t.Fatalf("cuốn sách phải ghi đè toàn cục,got %q", b.Styles["romance"])
	}
}

// TestOverrideVoice_SharesAssemblyPath A/B voice của eval cùng đường lắp ráp với production (tiêu chuẩn nghiệm thu ④).
func TestOverrideVoice_SharesAssemblyPath(t *testing.T) {
	b := Load("default", LoadOptions{})
	b.OverrideVoice("## Văn phong thử nghiệm\n\n- một câu")
	got := BuildWriterPrompt(b.Prompts.Writer, b.Voice, "")
	if !strings.Contains(got, "## Văn phong thử nghiệm") {
		t.Fatal("OverrideVoice chưa có hiệu lực")
	}
	if strings.Contains(got, voicePlaceholder) {
		t.Fatal("placeholder phải được tiêu thụ")
	}
	// Phần giao thức không bị ghi đè voice ảnh hưởng
	if !strings.Contains(got, "## Giao thức thực thi") {
		t.Fatal("mẫu giao thức không được bị ghi đè voice làm hỏng")
	}
}
