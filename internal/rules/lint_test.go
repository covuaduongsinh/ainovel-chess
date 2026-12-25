package rules

import "testing"

func TestLint_CleanText(t *testing.T) {
	// Văn tiếng Việt (chữ Latin có dấu) là nội dung bình thường, không được gắn cờ.
	if vs := Lint("# Chương 1: Gió nổi\nAnh bước về phía trước, không ngoảnh lại.\nĐêm xuống dần."); len(vs) != 0 {
		t.Errorf("clean text should pass: %+v", vs)
	}
}

func TestLint_MarkdownResidue(t *testing.T) {
	text := "# 第一章\n这是**重点**内容。\n## 小标题\n正文。"
	vs := Lint(text)
	bold := findViolation(vs, "markdown_residue", "**")
	if bold == nil || bold.Actual != 2 {
		t.Errorf("expected ** residue x2: %+v", vs)
	}
	heading := findViolation(vs, "markdown_residue", "#")
	if heading == nil || heading.Actual != 1 {
		t.Errorf("expected 1 heading beyond first line: %+v", vs)
	}
}

func TestLint_ForeignScriptFragments(t *testing.T) {
	text := "# Chương 1\nHắn nhận ra một 规律, cái 规律 ấy giống hệt привет."
	v := findViolation(Lint(text), "foreign_script_fragments", "规律、привет")
	if v == nil {
		t.Fatalf("expected foreign script violation: %+v", Lint(text))
	}
	if v.Actual != 3 {
		t.Errorf("total count: got %v want 3", v.Actual)
	}
	if v.Severity != SeverityWarning {
		t.Errorf("severity: %v", v.Severity)
	}
}
