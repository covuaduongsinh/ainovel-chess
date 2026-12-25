package assets

import (
	"embed"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/voocel/ainovel-cli/internal/tools"
)

//go:embed prompts/*.md
var promptsFS embed.FS

//go:embed references
var referencesFS embed.FS

//go:embed styles/*.md
var stylesFS embed.FS

//go:embed voice.md
var voiceFS embed.FS

// Prompts là tập hợp prompt được nhúng.
type Prompts struct {
	ArchitectShort   string
	ArchitectLong    string
	Writer           string // mẫu giao thức, chứa placeholder {{VOICE}}; bản cuối lắp qua BuildWriterPrompt
	Editor           string
	ImportSegment    string // cắt đoạn theo ngữ nghĩa: nhận diện ranh giới chương/tập/văn bản phụ
	ImportAnalyze    string // trích sự thật từng chương theo lô liên tiếp
	ImportSynthesize string // tổng hợp phân tầng và chia tập-cung (BookSynthesis toàn sách)
	ImportRange      string // tóm tắt khoảng liên tiếp ở pha Map cho sách dài (RangeDigest)
	SimulationSource string
	SimulationMerge  string
	AdaptConcept     string
	AdaptCharacter   string
	AdaptProp        string
	AdaptConsistency string
	AdaptScreenplay  string
	AdaptStoryboard  string
	ComicStyle       string
	ComicCharacter   string
	ComicScript      string
	RevisionAnalyze  string

	// Prompt phán định của Arbiter (LLM-as-function, không bọc simulation guidance).
	ArbiterPlanStart    string
	ArbiterIntervention string
	ArbiterFailure      string
}

// Bundle là tập hợp tài nguyên tĩnh cần cho việc chạy.
type Bundle struct {
	References tools.References
	Prompts    Prompts
	Styles     map[string]string
	Voice      string // tiêu chuẩn viết (tầng văn phong), đã lắp theo ghi đè ba tầng; xem docs/voice-layer.md
}

// LoadOptions khai báo nguồn ghi đè của tầng văn phong. Thư mục rỗng = bỏ qua tầng đó (eval truyền giá trị
// không để có baseline tất định thuần tích hợp, không bị ghi đè trên máy người dùng làm nhiễm).
//
// Ngữ nghĩa đường dẫn: BookStyleDir gắn với thư mục sách (outputDir) chứ không phải cwd — văn phong đi theo
// sách, đổi thư mục mà khôi phục cùng cuốn sách vẫn tải cùng một văn phong. Lưu ý khác với tầng rules
// (cấp dự án của rules gắn với cwd).
type LoadOptions struct {
	BookStyleDir string // <outputDir>/style
	HomeStyleDir string // ~/.ainovel/style
}

// DefaultLoadOptions dựng nguồn ghi đè của môi trường production từ thư mục sách.
func DefaultLoadOptions(outputDir string) LoadOptions {
	var opts LoadOptions
	if outputDir != "" {
		opts.BookStyleDir = filepath.Join(outputDir, "style")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		opts.HomeStyleDir = filepath.Join(home, ".ainovel", "style")
	}
	return opts
}

// Load trả về tập tài nguyên tương ứng với phong cách chỉ định. Tài sản văn phong (voice / anti-ai-tone /
// styles / style-references theo đề tài) được ghi đè ba tầng theo opts: tích hợp < toàn cục < cuốn sách này.
func Load(style string, opts LoadOptions) Bundle {
	return Bundle{
		References: loadReferences(style, opts),
		Prompts:    loadPrompts(),
		Styles:     loadStyles(opts),
		Voice:      resolveAppendable(mustRead(voiceFS, "voice.md"), "voice.md", opts),
	}
}

// voicePlaceholder là điểm chèn tại chỗ của đoạn văn phong trong mẫu giao thức writer.
const voicePlaceholder = "{{VOICE}}"

// BuildWriterPrompt là lối lắp ráp duy nhất của system prompt writer, production / eval / test dùng chung,
// bảo đảm hai nhánh A/B đi cùng một đường (bài học tiền lệ xem WithSimulationGuidance).
// writerPrompt là mẫu giao thức chứa placeholder (có thể đã kèm hậu tố simulation guidance, placeholder nằm
// trong phần tiền tố nên việc thay thế không bị ảnh hưởng); style rỗng thì không nối thêm.
func BuildWriterPrompt(writerPrompt, voice, style string) string {
	out := strings.Replace(writerPrompt, voicePlaceholder, strings.TrimSpace(voice), 1)
	if style != "" {
		out += "\n\n" + style
	}
	return out
}

// OverrideVoice thay toàn bộ đoạn văn phong đã lắp bằng raw (eval dùng để A/B voice).
// variant và baseline vẫn lắp qua cùng đường BuildWriterPrompt.
func (b *Bundle) OverrideVoice(raw string) {
	b.Voice = raw
}

// resolveAppendable lắp ba tầng theo ngữ nghĩa nối thêm: giữ bản tích hợp, phần toàn cục/cuốn sách được nối
// vào thành đoạn có đánh dấu. Không có ghi đè thì trả nguyên văn tích hợp (không đổi một byte — một trong các
// tiêu chuẩn nghiệm thu của tầng văn phong).
// "Tầng sau ưu tiên" là chỉ dẫn ưu tiên cho LLM chứ không phải bảo đảm cơ học; ràng buộc cần bảo đảm cơ học đi tầng rules.
func resolveAppendable(builtin, name string, opts LoadOptions) string {
	out := builtin
	if s := readOverride(opts.HomeStyleDir, name); s != "" {
		out += "\n\n## Ghi đè văn phong toàn cục của người dùng (các yêu cầu dưới đây ưu tiên hơn mặc định của dự án)\n\n" + s
	}
	if s := readOverride(opts.BookStyleDir, name); s != "" {
		out += "\n\n## Ghi đè văn phong của cuốn sách này (các yêu cầu dưới đây ưu tiên hơn toàn bộ phần trên)\n\n" + s
	}
	return out
}

// readOverride đọc một tệp trong thư mục ghi đè; thư mục rỗng, tệp không tồn tại hoặc trắng đều trả "".
func readOverride(dir, name string) string {
	if dir == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// styleNameRe kiểm tên tệp style tùy chỉnh của người dùng (không gồm phần mở rộng), từ chối ký tự đường dẫn.
var styleNameRe = regexp.MustCompile(`^[a-z0-9-]+$`)

func loadReferences(style string, opts LoadOptions) tools.References {
	if style == "" {
		style = "default"
	}
	refs := tools.References{
		ChapterGuide:      mustRead(referencesFS, "references/chapter-guide.md"),
		HookTechniques:    mustRead(referencesFS, "references/hook-techniques.md"),
		QualityChecklist:  mustRead(referencesFS, "references/quality-checklist.md"),
		OutlineTemplate:   mustRead(referencesFS, "references/outline-template.md"),
		CharacterTemplate: mustRead(referencesFS, "references/character-template.md"),
		ChapterTemplate:   mustRead(referencesFS, "references/chapter-template.md"),
		Consistency:       mustRead(referencesFS, "references/consistency.md"),
		ContentExpansion:  mustRead(referencesFS, "references/content-expansion.md"),
		DialogueWriting:   mustRead(referencesFS, "references/dialogue-writing.md"),
		LongformPlanning:  mustRead(referencesFS, "references/longform-planning.md"),
		Differentiation:   mustRead(referencesFS, "references/differentiation.md"),
		AntiAITone:        resolveAppendable(mustRead(referencesFS, "references/anti-ai-tone.md"), "anti-ai-tone.md", opts),
	}
	if style != "" && style != "default" {
		genreDir := "references/genres/" + style + "/"
		if data, err := referencesFS.ReadFile(genreDir + "style-references.md"); err == nil {
			refs.StyleReference = string(data)
		}
		if data, err := referencesFS.ReadFile(genreDir + "arc-templates.md"); err == nil {
			refs.ArcTemplates = string(data)
		}
		// Tham khảo phong cách theo đề tài: cùng tên thì thay cả tệp (cuốn sách > toàn cục); style tùy chỉnh không
		// có tham khảo tích hợp thì cho phép chỉ do ghi đè cung cấp, không lùi về default (tham chiếu sai còn tệ hơn không có).
		relPath := filepath.Join("genres", style, "style-references.md")
		for _, dir := range []string{opts.HomeStyleDir, opts.BookStyleDir} {
			if s := readOverride(dir, relPath); s != "" {
				refs.StyleReference = s
			}
		}
	}
	return refs
}

func loadPrompts() Prompts {
	return Prompts{
		ArchitectShort:   WithSimulationGuidance(mustRead(promptsFS, "prompts/architect-short.md"), "architect"),
		ArchitectLong:    WithSimulationGuidance(mustRead(promptsFS, "prompts/architect-long.md"), "architect"),
		Writer:           WithSimulationGuidance(mustRead(promptsFS, "prompts/writer.md"), "writer"),
		Editor:           WithSimulationGuidance(mustRead(promptsFS, "prompts/editor.md"), "editor"),
		ImportSegment:    mustRead(promptsFS, "prompts/import-segment.md"),
		ImportAnalyze:    mustRead(promptsFS, "prompts/import-analyze.md"),
		ImportSynthesize: mustRead(promptsFS, "prompts/import-synthesize.md"),
		ImportRange:      mustRead(promptsFS, "prompts/import-range.md"),
		SimulationSource: mustRead(promptsFS, "prompts/simulation-source.md"),
		SimulationMerge:  mustRead(promptsFS, "prompts/simulation-merge.md"),
		AdaptConcept:     mustRead(promptsFS, "prompts/adapt-concept.md"),
		AdaptCharacter:   mustRead(promptsFS, "prompts/adapt-character.md"),
		AdaptProp:        mustRead(promptsFS, "prompts/adapt-prop.md"),
		AdaptConsistency: mustRead(promptsFS, "prompts/adapt-consistency.md"),
		AdaptScreenplay:  mustRead(promptsFS, "prompts/adapt-screenplay.md"),
		AdaptStoryboard:  mustRead(promptsFS, "prompts/adapt-storyboard.md"),
		ComicStyle:       mustRead(promptsFS, "prompts/comic-style.md"),
		ComicCharacter:   mustRead(promptsFS, "prompts/comic-character.md"),
		ComicScript:      mustRead(promptsFS, "prompts/comic-script.md"),
		RevisionAnalyze:  mustRead(promptsFS, "prompts/revision-analyze.md"),

		ArbiterPlanStart:    mustRead(promptsFS, "prompts/arbiter-plan-start.md"),
		ArbiterIntervention: mustRead(promptsFS, "prompts/arbiter-intervention.md"),
		ArbiterFailure:      mustRead(promptsFS, "prompts/arbiter-failure.md"),
	}
}

// WithSimulationGuidance bổ sung chỉ dẫn chân dung phỏng tác vào prompt cốt lõi. Xuất ra để các
// cảnh ngoài như eval dùng lại khi override variant, bảo đảm prompt sau khi override tương đương
// baseline mà Load sinh ra (cùng đường bao gói).
func WithSimulationGuidance(prompt, role string) string {
	return prompt + "\n\n" + strings.ReplaceAll(simulationGuidance, "{{role}}", role)
}

// OverridePrompt dùng raw để override prompt vai trò tương ứng với tệp prompt chỉ định trong bundle,
// và đi qua đúng bao gói WithSimulationGuidance giống hệt Load — khi eval làm A/B chỉ cần gọi nó,
// không phải sao chép logic bao gói, nếu không baseline có hậu tố chân dung phỏng tác còn variant thì
// không, A/B sẽ không tương đương. file là tên tệp prompt.
// Lưu ý: khi override writer.md, raw phải tự mang placeholder {{VOICE}} (ngữ nghĩa mẫu giao thức); nếu chỉ
// muốn A/B văn phong thì dùng OverrideVoice.
func (b *Bundle) OverridePrompt(file, raw string) error {
	role, ok := promptRole[file]
	if !ok {
		return fmt.Errorf("tệp prompt không hỗ trợ override: %s (chỉ prompt cốt lõi mới override được)", file)
	}
	wrapped := WithSimulationGuidance(raw, role)
	switch file {
	case "architect-short.md":
		b.Prompts.ArchitectShort = wrapped
	case "architect-long.md":
		b.Prompts.ArchitectLong = wrapped
	case "writer.md":
		b.Prompts.Writer = wrapped
	case "editor.md":
		b.Prompts.Editor = wrapped
	}
	return nil
}

// promptRole ánh xạ tên tệp prompt cốt lõi sang placeholder vai trò của simulation guidance.
var promptRole = map[string]string{
	"architect-short.md": "architect",
	"architect-long.md":  "architect",
	"writer.md":          "writer",
	"editor.md":          "editor",
}

const simulationGuidance = `## Chân dung phỏng tác

Khi planning_memory hoặc working_memory của novel_context có simulation_profile, bắt buộc coi nó là ràng buộc hướng phỏng tác của tác phẩm hiện tại. {{role}} nên đọc trong đó các phần style, lexicon, plot_design, hook_design, pacing_density, reader_engagement và role_guidance.

Nguyên tắc sử dụng: tham khảo cấu trúc, nhịp, móc câu, cách phóng thích thông tin và thủ pháp cuốn hút độc giả; đừng sao chép câu văn, nhân vật, địa danh, thiết định riêng hay tình tiết cố định của nguyên văn. Nếu simulation_profile xung đột với yêu cầu rõ ràng của người dùng, ưu tiên tuân theo yêu cầu của người dùng.`

// loadStyles liệt kê preset phong cách tích hợp, rồi chồng styles/*.md trong thư mục ghi đè theo thứ tự
// toàn cục → cuốn sách (cùng tên thì thay cả tệp, tên tệp mới là thêm phong cách; phong cách là một giọng tổng thể, không gộp).
func loadStyles(opts LoadOptions) map[string]string {
	styles := make(map[string]string)
	entries, err := stylesFS.ReadDir("styles")
	if err != nil {
		return styles
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".md")
		data, err := stylesFS.ReadFile("styles/" + e.Name())
		if err != nil {
			continue
		}
		styles[name] = string(data)
	}
	for _, dir := range []string{opts.HomeStyleDir, opts.BookStyleDir} {
		overlayStyles(styles, dir)
	}
	return styles
}

// overlayStyles chồng <dir>/styles/*.md vào tập styles; tên tệp không hợp lệ thì bỏ qua và cảnh báo.
func overlayStyles(styles map[string]string, dir string) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(filepath.Join(dir, "styles"))
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".md")
		if !styleNameRe.MatchString(name) {
			slog.Warn("bỏ qua tên tệp phong cách không hợp lệ", "module", "assets", "dir", dir, "file", e.Name())
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, "styles", e.Name()))
		if err != nil {
			continue
		}
		styles[name] = string(data)
	}
}

func mustRead(fs embed.FS, path string) string {
	data, err := fs.ReadFile(path)
	if err != nil {
		panic(fmt.Sprintf("embed read %s: %v", path, err))
	}
	return string(data)
}
