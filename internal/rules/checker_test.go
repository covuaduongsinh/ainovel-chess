package rules

import (
	"testing"
)

// findViolation tìm vi phạm đầu tiên trong kết quả theo rule + target.
func findViolation(vs []Violation, rule, target string) *Violation {
	for i := range vs {
		if vs[i].Rule == rule && vs[i].Target == target {
			return &vs[i]
		}
	}
	return nil
}

func TestCheck_EmptyStructured(t *testing.T) {
	vs := Check("nội dung bất kỳ", Structured{})
	if vs != nil {
		t.Errorf("empty structured should return nil, got %+v", vs)
	}
}

func TestCheck_ForbiddenChars(t *testing.T) {
	text := "Anh cười——rồi thở dài——rồi rời đi."
	vs := Check(text, Structured{
		ForbiddenChars: []string{"——"},
	})
	v := findViolation(vs, "forbidden_chars", "——")
	if v == nil {
		t.Fatal("expected forbidden_chars violation")
	}
	if v.Severity != SeverityError {
		t.Errorf("severity=%s, want error", v.Severity)
	}
	if v.Actual != 2 {
		t.Errorf("actual=%v, want 2", v.Actual)
	}
}

func TestCheck_ForbiddenCharsNotPresent(t *testing.T) {
	vs := Check("văn bản thường không vi phạm", Structured{
		ForbiddenChars: []string{"——"},
	})
	if len(vs) != 0 {
		t.Errorf("expected no violations, got %+v", vs)
	}
}

func TestCheck_ForbiddenPhrases(t *testing.T) {
	text := "không phải……mà là sự thật bị che giấu. Đây là thăm dò động lực cốt lõi."
	vs := Check(text, Structured{
		ForbiddenPhrases: []string{"không phải……mà là", "động lực cốt lõi"},
	})
	if len(vs) != 2 {
		t.Errorf("expected 2 violations, got %d: %+v", len(vs), vs)
	}
	for _, v := range vs {
		if v.Severity != SeverityError {
			t.Errorf("severity=%s, want error", v.Severity)
		}
	}
}

func TestCheck_FatigueWordsUnderLimit(t *testing.T) {
	text := "Anh ta không khỏi bật cười."
	vs := Check(text, Structured{
		FatigueWords: map[string]int{"không khỏi": 1},
	})
	if len(vs) != 0 {
		t.Errorf("under limit should not violate, got %+v", vs)
	}
}

func TestCheck_FatigueWordsAtLimit(t *testing.T) {
	// limit=1, actual=1 → không vi phạm
	text := "Anh ta không khỏi bật cười."
	vs := Check(text, Structured{
		FatigueWords: map[string]int{"không khỏi": 1},
	})
	if len(vs) != 0 {
		t.Errorf("at limit should not violate (limit 1 actual 1), got %+v", vs)
	}
}

func TestCheck_FatigueWordsOverLimit(t *testing.T) {
	// limit=1, actual=3 → warning
	text := "Anh ta không khỏi cười, rồi không khỏi nhăn mày, cuối cùng không khỏi rời đi."
	vs := Check(text, Structured{
		FatigueWords: map[string]int{"không khỏi": 1},
	})
	v := findViolation(vs, "fatigue_words", "không khỏi")
	if v == nil {
		t.Fatal("expected fatigue_words violation")
	}
	if v.Severity != SeverityWarning {
		t.Errorf("severity=%s, want warning", v.Severity)
	}
	if v.Limit != 1 {
		t.Errorf("limit=%v, want 1", v.Limit)
	}
	if v.Actual != 3 {
		t.Errorf("actual=%v, want 3", v.Actual)
	}
}

func TestCheck_MultipleRulesAtOnce(t *testing.T) {
	text := "không khỏi——rồi không khỏi——rồi rời đi."
	s := Structured{
		ForbiddenChars: []string{"——"},
		FatigueWords:   map[string]int{"không khỏi": 1},
	}
	vs := Check(text, s)

	// nên kích hoạt cả hai loại cùng lúc: forbidden_chars + fatigue_words
	rules := map[string]bool{}
	for _, v := range vs {
		rules[v.Rule] = true
	}
	if !rules["forbidden_chars"] || !rules["fatigue_words"] {
		t.Errorf("expected both rules triggered, got %+v", rules)
	}
}

func TestCheck_FatigueZeroLimitSkipped(t *testing.T) {
	// limit=0 là giá trị không hợp lệ, nên bỏ qua toàn bộ quy tắc (parser cũng lọc, đây là phòng thủ)
	text := "không khỏi không khỏi không khỏi"
	vs := Check(text, Structured{
		FatigueWords: map[string]int{"không khỏi": 0},
	})
	if len(vs) != 0 {
		t.Errorf("limit=0 should be skipped, got %+v", vs)
	}
}

func TestCheck_EmptyTargetsSkipped(t *testing.T) {
	// mục tiêu chuỗi rỗng không nên gây ra false positive
	vs := Check("văn bản bất kỳ", Structured{
		ForbiddenChars:   []string{""},
		ForbiddenPhrases: []string{""},
		FatigueWords:     map[string]int{"": 1},
	})
	if len(vs) != 0 {
		t.Errorf("empty targets should be skipped, got %+v", vs)
	}
}
