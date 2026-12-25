package domain

import "testing"

func TestMergeStyleDeltaPreservesEarlierEvidence(t *testing.T) {
	merged := MergeStyleDelta(
		StyleDelta{
			Prose:    []string{"bớt giải thích"},
			Dialogue: []CharacterVoice{{Name: "Lâm Mặc", Rules: []string{"ít dùng câu cảm thán"}}},
		},
		StyleDelta{
			Prose:    []string{"bớt giải thích", "hành động trực diện hơn"},
			Dialogue: []CharacterVoice{{Name: "Lâm Mặc", Rules: []string{"câu ngắn"}}},
		},
	)
	if len(merged.Prose) != 2 || len(merged.Dialogue) != 1 || len(merged.Dialogue[0].Rules) != 2 {
		t.Fatalf("style delta merge = %+v", merged)
	}
}
