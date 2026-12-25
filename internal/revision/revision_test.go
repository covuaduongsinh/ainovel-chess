package revision

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/agentcore/llm"
	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
	"github.com/voocel/ainovel-cli/internal/store"
)

func TestAnalysisContractIsStrictReady(t *testing.T) {
	if err := llmcontract.ValidateStrictReady(analysisContract.Schema); err != nil {
		t.Fatal(err)
	}
}

func TestScanUsesAcceptedContentInsteadOfFileMetadata(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	acceptTestChapter(t, st, 1, "đoạn một\nđoạn hai", domain.ChapterFacts{Title: "Khởi Đầu", Summary: "tóm tắt", KeyEvents: []string{"sự kiện"}})

	path := filepath.Join(st.Dir(), "chapters", "01.md")
	if err := os.WriteFile(path, []byte("đoạn một\r\nđoạn hai"), 0o644); err != nil {
		t.Fatal(err)
	}
	changes, err := Scan(st)
	if err != nil || len(changes) != 0 {
		t.Fatalf("chỉ đổi ký tự xuống dòng thì không được sinh bản sửa: changes=%v err=%v", changes, err)
	}
	if err := os.WriteFile(path, []byte("đoạn một\r\nngười dùng viết lại"), 0o644); err != nil {
		t.Fatal(err)
	}
	changes, err = Scan(st)
	if err != nil || len(changes) != 1 || changes[0].Before == changes[0].After {
		t.Fatalf("không nhận ra chính văn đã đổi: changes=%+v err=%v", changes, err)
	}
}

func TestScanRejectsEmptyCompletedChapter(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	facts := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "tóm tắt", KeyEvents: []string{"sự kiện"}}
	acceptTestChapter(t, st, 1, "chính văn hệ thống", facts)
	if err := os.WriteFile(filepath.Join(st.Dir(), "chapters", "01.md"), []byte(" \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(st); err == nil {
		t.Fatal("bản thảo cuối rỗng phải bị từ chối rõ ràng")
	}
}

func TestMigrateLegacyBaselineKeepsExternalChangeDirty(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	facts := domain.ChapterFacts{
		Title: "Khởi Đầu", Summary: "Lâm Mặc rời làng", Characters: []string{"Lâm Mặc"}, KeyEvents: []string{"rời làng"},
		TimelineEvents: []domain.TimelineEvent{{Time: "sáng sớm", Event: "Lâm Mặc rời khỏi làng", Characters: []string{"Lâm Mặc"}}},
		HookType:       "mystery", DominantStrand: "quest",
	}
	saveLegacyChapter(t, st, 1, "chính văn hệ thống đã nộp", "chính văn người dùng sửa sau đó", facts)

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	record, err := st.ChapterRecords.Load(1)
	if err != nil || record == nil {
		t.Fatalf("thiếu bản ghi tiếp nhận sau di chuyển: record=%+v err=%v", record, err)
	}
	if record.Content != "chính văn hệ thống đã nộp" {
		t.Fatalf("di chuyển đã tiếp nhận nhầm chính văn vùng làm việc hiện tại: %q", record.Content)
	}
	changes, err := Scan(st)
	if err != nil || len(changes) != 1 || changes[0].Chapter != 1 {
		t.Fatalf("sửa đổi bên ngoài trước di chuyển phải vẫn chờ đồng bộ: changes=%+v err=%v", changes, err)
	}
	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatalf("di chuyển lặp lại phải bất biến: %v", err)
	}
}

func TestMigrateLegacyBaselineWithoutDraftUsesFinal(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	facts := domain.ChapterFacts{
		Title: "Khởi Đầu", Summary: "nhập sách cũ", Characters: []string{"Lâm Mặc"}, KeyEvents: []string{"vào thành cũ"},
		HookType: "mystery", DominantStrand: "quest",
	}
	saveLegacyChapter(t, st, 1, "", "chính văn nhập vào", facts)

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	record, err := st.ChapterRecords.Load(1)
	if err != nil || record == nil || record.Facts.Summary != facts.Summary || record.Content != "chính văn nhập vào" {
		t.Fatalf("kết quả di chuyển sách nhập sai: record=%+v err=%v", record, err)
	}
	if record.Origin != domain.ChapterOriginLegacy {
		t.Fatalf("origin = %q, want legacy", record.Origin)
	}
}

func TestMigrateLegacyBaselineFillsOnlyMissingRecords(t *testing.T) {
	st := newRevisionTestStore(t, 2)
	facts1 := domain.ChapterFacts{
		Title: "Khởi Đầu", Summary: "đã tiếp nhận", KeyEvents: []string{"lên đường"},
		HookType: "mystery", DominantStrand: "quest",
	}
	acceptTestChapter(t, st, 1, "chính văn chương một", facts1)
	existing, err := st.ChapterRecords.Load(1)
	if err != nil {
		t.Fatal(err)
	}
	existing.Revision = 2
	if err := st.ChapterRecords.Save(*existing); err != nil {
		t.Fatal(err)
	}

	facts2 := domain.ChapterFacts{
		Title: "Tiếp Nối", Summary: "đến thành cũ", KeyEvents: []string{"vào thành"},
		HookType: "mystery", DominantStrand: "quest",
	}
	saveLegacyChapter(t, st, 2, "bản nháp lịch sử chương hai", "bản nháp lịch sử chương hai", facts2)

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	after, err := st.ChapterRecords.Load(1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, existing) {
		t.Fatalf("existing record changed: before=%+v after=%+v", existing, after)
	}
	migrated, err := st.ChapterRecords.Load(2)
	if err != nil || migrated == nil || migrated.Content != "bản nháp lịch sử chương hai" {
		t.Fatalf("missing record was not migrated: record=%+v err=%v", migrated, err)
	}
}

func TestMigrateLegacyBaselineReconstructsWorldProjection(t *testing.T) {
	st := newRevisionTestStore(t, 2)
	facts1 := domain.ChapterFacts{
		Title: "Khởi Đầu", Summary: "chủ quán giao mật thư", Characters: []string{"Chủ Quán"}, KeyEvents: []string{"nhận mật thư"},
		TimelineEvents:      []domain.TimelineEvent{{Time: "sáng sớm", Event: "chủ quán giao mật thư", Characters: []string{"Chủ Quán"}}},
		ForeshadowUpdates:   []domain.ForeshadowUpdate{{ID: "mật thư", Action: "plant", Description: "mật thư chưa mở"}},
		RelationshipChanges: []domain.RelationshipEntry{{CharacterA: "Chủ Quán", CharacterB: "Lâm Mặc", Relation: "thăm dò"}},
		StateChanges:        []domain.StateChange{{Entity: "Lâm Mặc", Field: "location", NewValue: "quán trọ"}},
		CastIntros:          []domain.CastIntro{{Name: "Chủ Quán", BriefRole: "chủ quán trọ"}},
		HookType:            "mystery", DominantStrand: "quest",
	}
	facts2 := domain.ChapterFacts{
		Title: "Tiếp Nối", Summary: "đầu mối mật thư tiến triển", Characters: []string{"Chủ Quán"}, KeyEvents: []string{"đối chiếu dấu sáp"},
		ForeshadowUpdates:   []domain.ForeshadowUpdate{{ID: "mật thư", Action: "advance"}},
		RelationshipChanges: []domain.RelationshipEntry{{CharacterA: "Lâm Mặc", CharacterB: "Chủ Quán", Relation: "hợp tác"}},
		HookType:            "choice", DominantStrand: "quest",
	}
	saveLegacyChapter(t, st, 1, "chính văn chương một", "chính văn chương một", facts1)
	saveLegacyChapter(t, st, 2, "chính văn chương hai", "chính văn chương hai", facts2)

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	records, err := st.ChapterRecords.LoadCompleted([]int{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewProjector(st).Apply(records); err != nil {
		t.Fatal(err)
	}
	ledger, err := st.World.LoadForeshadowLedger()
	if err != nil || len(ledger) != 1 || ledger[0].Status != "advanced" {
		t.Fatalf("foreshadow = %+v, err = %v", ledger, err)
	}
	cast, err := st.BuildCast([]int{1, 2})
	if err != nil || len(cast) != 1 || cast[0].BriefRole != "chủ quán trọ" {
		t.Fatalf("cast = %+v, err = %v", cast, err)
	}
}

func TestMigrateLegacyBaselineAllowsStaleCastAfterRewrite(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	oldFacts := domain.ChapterFacts{
		Title: "Khởi Đầu", Summary: "vai phụ cũ xuất hiện", Characters: []string{"Vai Phụ Cũ"}, KeyEvents: []string{"gặp gỡ"},
		CastIntros: []domain.CastIntro{{Name: "Vai Phụ Cũ", BriefRole: "bạn cũ"}},
	}
	saveLegacyChapter(t, st, 1, "chính văn cũ", "chính văn cũ", oldFacts)
	legacyCast, err := loadLegacyCast(st)
	if err != nil || len(legacyCast) != 1 || legacyCast[0].Name != "Vai Phụ Cũ" {
		t.Fatalf("stale cast precondition failed: cast=%+v err=%v", legacyCast, err)
	}

	newFacts := domain.ChapterFacts{
		Title: "Khởi Đầu", Summary: "vai phụ mới xuất hiện", Characters: []string{"Vai Phụ Mới"}, KeyEvents: []string{"viết lại cuộc gặp"},
	}
	if err := st.Drafts.SaveDraft(1, "chính văn mới"); err != nil {
		t.Fatal(err)
	}
	if err := st.Drafts.SaveFinalChapter(1, "chính văn mới"); err != nil {
		t.Fatal(err)
	}
	if err := st.Summaries.SaveSummary(domain.ChapterSummary{
		Chapter: 1, Title: newFacts.Title, Summary: newFacts.Summary,
		Characters: newFacts.Characters, KeyEvents: newFacts.KeyEvents,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.MarkChapterComplete(1, len([]rune("chính văn mới")), "", ""); err != nil {
		t.Fatal(err)
	}

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	records, err := st.ChapterRecords.LoadCompleted([]int{1})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewProjector(st).Apply(records); err != nil {
		t.Fatal(err)
	}
	cast, err := st.BuildCast([]int{1})
	if err != nil || len(cast) != 1 || cast[0].Name != "Vai Phụ Mới" {
		t.Fatalf("cast = %+v, err = %v", cast, err)
	}
}

func TestMigrateLegacyBaselineAllowsCRLFDraft(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	content := "dòng một\r\ndòng hai"
	facts := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "chính văn hai dòng", KeyEvents: []string{"sự kiện"}}
	saveLegacyChapter(t, st, 1, content, content, facts)
	progress, err := st.Progress.Load()
	if err != nil || progress.TotalWordCount != len([]rune(content)) {
		t.Fatalf("legacy word count precondition failed: progress=%+v err=%v", progress, err)
	}

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	record, err := st.ChapterRecords.Load(1)
	if err != nil || record == nil || record.Content != "dòng một\ndòng hai" {
		t.Fatalf("record = %+v, err = %v", record, err)
	}
}

func TestMigrateLegacyBaselineAcceptsChapterWithoutTitle(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	// schema commit trước v0.7.4 không có title
	facts := domain.ChapterFacts{Summary: "tóm tắt bản cũ", Characters: []string{"Lâm Mặc"}, KeyEvents: []string{"vào thành"}}
	saveLegacyChapter(t, st, 1, "chính văn", "chính văn", facts)

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	records, err := st.ChapterRecords.LoadCompleted([]int{1})
	if err != nil || records[0].Facts.Title != "" {
		t.Fatalf("records = %+v, err = %v", records, err)
	}
	if err := NewProjector(st).Apply(records); err != nil {
		t.Fatalf("legacy record must replay without new-contract validation: %v", err)
	}
}

func TestMigrateLegacyBaselineIgnoresOrphanedCommitState(t *testing.T) {
	st := newRevisionTestStore(t, 2)
	facts := domain.ChapterFacts{
		Title: "Khởi Đầu", Summary: "gieo mật thư", Characters: []string{"Lâm Mặc"}, KeyEvents: []string{"nhận mật thư"},
		ForeshadowUpdates: []domain.ForeshadowUpdate{{ID: "mật thư", Action: "plant", Description: "mật thư chưa mở"}},
	}
	saveLegacyChapter(t, st, 1, "chính văn", "chính văn", facts)
	// commit chương 2 sập sau khi ghi trạng thái thế giới, chưa bao giờ đánh dấu hoàn thành
	if err := st.World.AppendTimelineEvents([]domain.TimelineEvent{{Chapter: 2, Time: "đêm", Event: "mở thư"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.World.UpdateForeshadow(2, []domain.ForeshadowUpdate{{ID: "mật thư", Action: "resolve"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.World.UpdateRelationships([]domain.RelationshipEntry{{CharacterA: "Lâm Mặc", CharacterB: "Chủ Quán", Relation: "thù địch", Chapter: 2}}); err != nil {
		t.Fatal(err)
	}

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	record, err := st.ChapterRecords.Load(1)
	if err != nil || record == nil || len(record.Facts.TimelineEvents) != 0 || len(record.Facts.RelationshipChanges) != 0 {
		t.Fatalf("orphaned chapter 2 state leaked into chapter 1: record=%+v err=%v", record, err)
	}
	actions := make([]string, 0, 2)
	for _, update := range record.Facts.ForeshadowUpdates {
		actions = append(actions, update.Action)
	}
	if !slices.Equal(actions, []string{"plant", "advance"}) {
		t.Fatalf("foreshadow actions = %v, want plant then advance", actions)
	}
}

func TestMigrateLegacyBaselineToleratesEarlyLedger(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	facts := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "tóm tắt", KeyEvents: []string{"sự kiện"}}
	saveLegacyChapter(t, st, 1, "chính văn", "chính văn", facts)
	// plant của v0.0.x không kiểm id và description, gieo trùng sẽ thêm mục cùng ID
	if err := st.World.SaveForeshadowLedger([]domain.ForeshadowEntry{
		{ID: "", Description: "vô danh", PlantedAt: 1, Status: "planted"},
		{ID: "mật thư", PlantedAt: 1, Status: "planted"},
		{ID: "mật thư", PlantedAt: 1, Status: "advanced"},
	}); err != nil {
		t.Fatal(err)
	}

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	records, err := st.ChapterRecords.LoadCompleted([]int{1})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewProjector(st).Apply(records); err != nil {
		t.Fatal(err)
	}
	ledger, err := st.World.LoadForeshadowLedger()
	if err != nil || len(ledger) != 1 || ledger[0].ID != "mật thư" || ledger[0].Status != "advanced" {
		t.Fatalf("ledger = %+v, err = %v", ledger, err)
	}
}

func TestMigrateLegacyBaselineRestoresFinalFromDraft(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	facts := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "tóm tắt", KeyEvents: []string{"sự kiện"}}
	saveLegacyChapter(t, st, 1, "chính văn nháp", "", facts)

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	final, err := st.Drafts.LoadChapterText(1)
	if err != nil || final != "chính văn nháp" {
		t.Fatalf("final = %q, err = %v", final, err)
	}
	if changes, err := Scan(st); err != nil || len(changes) != 0 {
		t.Fatalf("restored chapter must be clean: changes=%v err=%v", changes, err)
	}
}

func TestMigrateLegacyBaselineAcceptsMissingChapterText(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	facts := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "tóm tắt", KeyEvents: []string{"sự kiện"}}
	saveLegacyChapter(t, st, 1, "", "", facts)
	if err := os.Remove(filepath.Join(st.Dir(), "chapters", "01.md")); err != nil {
		t.Fatal(err)
	}

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatalf("missing chapter must not block upgrade: %v", err)
	}
	record, err := st.ChapterRecords.Load(1)
	if err != nil || record == nil || record.Content != "" {
		t.Fatalf("record = %+v, err = %v", record, err)
	}
	if changes, err := Scan(st); err != nil || len(changes) != 0 {
		t.Fatalf("empty baseline with no file must scan clean: changes=%v err=%v", changes, err)
	}
}

func TestMigrateLegacyBaselineAcceptsMissingSummary(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	if err := st.Drafts.SaveFinalChapter(1, "chính văn"); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.StartChapter(1); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.MarkChapterComplete(1, 2, "", ""); err != nil {
		t.Fatal(err)
	}

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatalf("missing summary is just missing context: %v", err)
	}
	record, err := st.ChapterRecords.Load(1)
	if err != nil || record == nil || record.Content != "chính văn" || record.Facts.Summary != "" {
		t.Fatalf("record = %+v, err = %v", record, err)
	}
}

func TestMigrateLegacyBaselineRestoresPlantDroppedFromExistingRecord(t *testing.T) {
	st := newRevisionTestStore(t, 2)
	facts1 := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "chương cũ", KeyEvents: []string{"sự kiện"}}
	facts2 := domain.ChapterFacts{Title: "Tiếp Nối", Summary: "chương mới", KeyEvents: []string{"sự kiện"}}
	saveLegacyChapter(t, st, 1, "chính văn một", "chính văn một", facts1)
	saveLegacyChapter(t, st, 2, "chính văn hai", "chính văn hai", facts2)
	record2 := testRecord(2, "chính văn hai", facts2, domain.StyleDelta{}, time.Now())
	record2.Origin = domain.ChapterOriginGenerated
	if err := st.ChapterRecords.Save(record2); err != nil {
		t.Fatal(err)
	}
	// sổ nói phục bút gieo ở chương 2, nhưng bản ghi tiếp nhận chương 2 không có lần gieo này
	if err := st.World.SaveForeshadowLedger([]domain.ForeshadowEntry{{ID: "mồ côi", Description: "phục bút vô chủ", PlantedAt: 2, Status: "planted"}}); err != nil {
		t.Fatal(err)
	}

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatal(err)
	}
	record, err := st.ChapterRecords.Load(1)
	if err != nil || record == nil || len(record.Facts.ForeshadowUpdates) != 0 {
		t.Fatalf("record 1 = %+v, err = %v", record, err)
	}
	record, err = st.ChapterRecords.Load(2)
	want := []domain.ForeshadowUpdate{{ID: "mồ côi", Action: "plant", Description: "phục bút vô chủ"}}
	if err != nil || record == nil || !reflect.DeepEqual(record.Facts.ForeshadowUpdates, want) {
		t.Fatalf("record 2 = %+v, err = %v", record, err)
	}
}

// Tái hiện #128: làm lại ở v0.7.6 ghi đè bản ghi chương 1, làm mất plant, advance của chương sau khiến v2→v3
// khi nâng cấp phát lại thì báo "đẩy phục bút không xác định", không mở được cả sách.
func TestMigrateLegacyBaselineRepairsChainBrokenByOldRework(t *testing.T) {
	st := newRevisionTestStore(t, 2)
	acceptTestChapter(t, st, 1, "chương một sau làm lại", domain.ChapterFacts{
		Title: "Khởi Đầu", Summary: "làm lại làm mất phần gieo", KeyEvents: []string{"lên đường"},
	})
	facts2 := domain.ChapterFacts{
		Title: "Tiếp Nối", Summary: "đẩy đầu mối", KeyEvents: []string{"truy tra"},
		ForeshadowUpdates: []domain.ForeshadowUpdate{{ID: "F1", Action: "advance"}},
	}
	acceptTestChapter(t, st, 2, "chính văn chương hai", facts2)
	if err := st.World.SaveForeshadowLedger([]domain.ForeshadowEntry{{
		ID: "F1", Description: "đầu mối đình chỉ giấy phép", PlantedAt: 1, Status: "advanced",
	}}); err != nil {
		t.Fatal(err)
	}
	before, err := st.ChapterRecords.Load(2)
	if err != nil {
		t.Fatal(err)
	}

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatalf("plant mất do làm lại ở bản cũ phải được bổ sung khi nâng cấp: %v", err)
	}
	record, err := st.ChapterRecords.Load(1)
	want := []domain.ForeshadowUpdate{{ID: "F1", Action: "plant", Description: "đầu mối đình chỉ giấy phép"}}
	if err != nil || record == nil || !reflect.DeepEqual(record.Facts.ForeshadowUpdates, want) {
		t.Fatalf("record 1 = %+v, err = %v", record, err)
	}
	after, err := st.ChapterRecords.Load(2)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("record 2 changed: before=%+v after=%+v err=%v", before, after, err)
	}
}

func TestMigrateLegacyBaselineWarnsInsteadOfFailingOnDrift(t *testing.T) {
	st := newRevisionTestStore(t, 2)
	facts1 := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "chương cũ", KeyEvents: []string{"sự kiện"}}
	facts2 := domain.ChapterFacts{Title: "Tiếp Nối", Summary: "tóm tắt trên đĩa", KeyEvents: []string{"sự kiện"}}
	saveLegacyChapter(t, st, 1, "chính văn một", "chính văn một", facts1)
	saveLegacyChapter(t, st, 2, "chính văn hai", "chính văn hai", facts2)
	drifted := facts2
	drifted.Summary = "tóm tắt trong bản ghi"
	if err := st.ChapterRecords.Save(testRecord(2, "chính văn hai", drifted, domain.StyleDelta{}, time.Now())); err != nil {
		t.Fatal(err)
	}

	if err := MigrateLegacyBaseline(st); err != nil {
		t.Fatalf("projection drift must not block upgrade: %v", err)
	}
	if record, err := st.ChapterRecords.Load(1); err != nil || record == nil {
		t.Fatalf("record 1 = %+v, err = %v", record, err)
	}
}

func TestChangedExcerptOmitsUnchangedPrefixAndSuffix(t *testing.T) {
	got := changedExcerpt("mở đầu giống\nnội dung cũ\nkết giống", "mở đầu giống\nnội dung mới\nkết giống")
	if got.Before != "nội dung cũ" || got.After != "nội dung mới" || got.BeforeStart != 2 || got.AfterStart != 2 {
		t.Fatalf("changed excerpt = %+v", got)
	}
}

func TestProjectorRebuildsWorldStateFromChapterRecords(t *testing.T) {
	st := newRevisionTestStore(t, 2)
	if err := st.World.SaveTimeline([]domain.TimelineEvent{{Chapter: 1, Time: "xưa", Event: "phải bị xoá"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	records := []domain.ChapterRecord{
		testRecord(1, "chính văn một", domain.ChapterFacts{
			Title: "Khởi Đầu", Summary: "tóm tắt mới", Characters: []string{"Lâm Mặc", "Chủ Tiệm"}, KeyEvents: []string{"rời thành"},
			TimelineEvents:      []domain.TimelineEvent{{Time: "ngay đêm đó", Event: "Lâm Mặc rời thành", Characters: []string{"Lâm Mặc"}}},
			ForeshadowUpdates:   []domain.ForeshadowUpdate{{ID: "thư từ", Action: "plant", Description: "thư chưa mở"}},
			RelationshipChanges: []domain.RelationshipEntry{{CharacterA: "Lâm Mặc", CharacterB: "Chủ Tiệm", Relation: "tin tưởng nhau"}},
			StateChanges:        []domain.StateChange{{Entity: "Lâm Mặc", Field: "location", NewValue: "ngoài thành"}},
			CastIntros:          []domain.CastIntro{{Name: "Chủ Tiệm", BriefRole: "chủ tiệm trọ"}}, HookType: "mystery", DominantStrand: "quest",
		}, domain.StyleDelta{Prose: []string{"bớt miêu tả tâm lý kiểu giải thích"}}, now),
		testRecord(2, "chính văn hai", domain.ChapterFacts{
			Title: "Tiếp Nối", Summary: "diễn biến sau", Characters: []string{"Lâm Mặc", "Chủ Tiệm"}, KeyEvents: []string{"mở thư"},
			ForeshadowUpdates:   []domain.ForeshadowUpdate{{ID: "thư từ", Action: "resolve"}},
			RelationshipChanges: []domain.RelationshipEntry{{CharacterA: "Chủ Tiệm", CharacterB: "Lâm Mặc", Relation: "đoạn tuyệt"}},
		}, domain.StyleDelta{}, now.Add(time.Minute)),
	}
	if err := NewProjector(st).Apply(records); err != nil {
		t.Fatal(err)
	}
	timeline, _ := st.World.LoadTimeline()
	if len(timeline) != 1 || timeline[0].Event != "Lâm Mặc rời thành" || timeline[0].Chapter != 1 {
		t.Fatalf("dòng thời gian không dựng lại theo bản ghi: %+v", timeline)
	}
	ledger, _ := st.World.LoadForeshadowLedger()
	if len(ledger) != 1 || ledger[0].Status != "resolved" || ledger[0].ResolvedAt != 2 {
		t.Fatalf("phép chiếu phục bút sai: %+v", ledger)
	}
	relationships, _ := st.World.LoadRelationships()
	if len(relationships) != 1 || relationships[0].Relation != "đoạn tuyệt" || relationships[0].Chapter != 2 {
		t.Fatalf("phép chiếu quan hệ sai: %+v", relationships)
	}
	style, _ := st.World.LoadAuthorRevisionStyle()
	if style == nil || len(style.Prose) != 1 || style.Prose[0] != "bớt miêu tả tâm lý kiểu giải thích" {
		t.Fatalf("văn phong sửa đổi của người dùng chưa được chiếu: %+v", style)
	}
}

func TestServiceAcceptsRevisionAndRefreshesFacts(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	acceptTestChapter(t, st, 1, "Lâm Mặc ở lại trong thành.", domain.ChapterFacts{
		Title: "Khởi Đầu", Summary: "Lâm Mặc ở lại trong thành", Characters: []string{"Lâm Mặc"}, KeyEvents: []string{"ở lại thành"},
	})
	if err := os.WriteFile(filepath.Join(st.Dir(), "chapters", "01.md"), []byte("Lâm Mặc rời thành phố ngay trong đêm."), 0o644); err != nil {
		t.Fatal(err)
	}
	model := &revisionModel{response: `{
  "change_summary":"Lâm Mặc đổi từ ở lại thành rời thành ngay trong đêm",
  "story_changed":true,
  "facts":{
    "title":"Khởi Đầu","summary":"Lâm Mặc rời thành trong đêm","characters":["Lâm Mặc"],"key_events":["Lâm Mặc rời thành"],
    "timeline_events":[{"time":"ngay đêm đó","event":"Lâm Mặc rời thành phố","characters":["Lâm Mặc"]}],
    "foreshadow_updates":[],"relationship_changes":[],
    "state_changes":[{"entity":"Lâm Mặc","field":"location","old_value":"trong thành","new_value":"ngoài thành","reason":"chủ động rời đi"}],
    "cast_intros":[],"hook_type":null,"dominant_strand":null
  },
  "style_delta":{"prose":["diễn đạt hành động trực diện, không thêm giải thích"],"dialogue":[],"taboos":[]},
  "outline_impact":{"deviation":"nhân vật chính đã rời thành sớm","suggestion":"diễn biến sau tiếp nối từ ngoài thành"},
  "downstream_issues":[]
}`}
	index := &recordingStyleIndex{}
	result, err := NewService(st, model, "phân tích bản sửa của người dùng", index).Sync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Applied) != 1 || result.Applied[0] != 1 {
		t.Fatalf("kết quả đồng bộ sai: %+v", result)
	}
	record, err := st.ChapterRecords.Load(1)
	if err != nil || record == nil || record.Origin != domain.ChapterOriginUser || record.Revision != 2 {
		t.Fatalf("bản ghi tiếp nhận sai: record=%+v err=%v", record, err)
	}
	summary, _ := st.Summaries.LoadSummary(1)
	if summary == nil || summary.Summary != "Lâm Mặc rời thành trong đêm" {
		t.Fatalf("tóm tắt chưa làm mới: %+v", summary)
	}
	changes, err := Scan(st)
	if err != nil || len(changes) != 0 {
		t.Fatalf("sau tiếp nhận vùng làm việc vẫn dirty: changes=%v err=%v", changes, err)
	}
	if index.chapter != 1 || index.text != "Lâm Mặc rời thành phố ngay trong đêm." {
		t.Fatalf("chỉ mục thống kê văn phong chưa làm mới: %+v", index)
	}
	if cp := st.Checkpoints.LatestByStep(domain.ChapterScope(1), "revision_sync"); cp == nil {
		t.Fatal("thiếu checkpoint revision_sync")
	}
}

func TestServiceResumesProjectionWithoutCallingModel(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	oldFacts := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "tóm tắt cũ", KeyEvents: []string{"sự kiện cũ"}}
	acceptTestChapter(t, st, 1, "chính văn cũ", oldFacts)
	newFacts := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "tóm tắt mới", KeyEvents: []string{"sự kiện mới"}}
	record := testRecord(1, "chính văn người dùng", newFacts, domain.StyleDelta{}, time.Now())
	record.Revision = 2
	if err := st.Drafts.SaveFinalChapter(1, record.Content); err != nil {
		t.Fatal(err)
	}
	if err := st.ChapterRecords.Save(record); err != nil {
		t.Fatal(err)
	}
	pending := domain.PendingRevision{
		Stage:     domain.RevisionStageRecordsApplied,
		Items:     []domain.PendingRevisionItem{{Chapter: 1, Record: record, Analysis: domain.RevisionAnalysis{Facts: newFacts}}},
		StartedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := st.Revisions.SavePending(pending); err != nil {
		t.Fatal(err)
	}
	if _, err := NewService(st, nil, "", nil).Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	summary, _ := st.Summaries.LoadSummary(1)
	if summary == nil || summary.Summary != "tóm tắt mới" {
		t.Fatalf("sau khôi phục tóm tắt chưa được chiếu: %+v", summary)
	}
	if pending, _ := st.Revisions.LoadPending(); pending != nil {
		t.Fatalf("bản ghi khôi phục chưa dọn: %+v", pending)
	}
}

func TestServiceResumesPreparedAfterRecordWasAlreadyWritten(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	oldFacts := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "tóm tắt cũ", KeyEvents: []string{"sự kiện cũ"}}
	acceptTestChapter(t, st, 1, "chính văn cũ", oldFacts)
	base, err := st.ChapterRecords.Load(1)
	if err != nil {
		t.Fatal(err)
	}
	newFacts := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "tóm tắt mới", KeyEvents: []string{"sự kiện mới"}}
	record := testRecord(1, "chính văn người dùng", newFacts, domain.StyleDelta{}, time.Now())
	record.Revision = base.Revision + 1
	if err := st.Drafts.SaveFinalChapter(1, record.Content); err != nil {
		t.Fatal(err)
	}
	if err := st.ChapterRecords.Save(record); err != nil {
		t.Fatal(err)
	}
	pending := domain.PendingRevision{
		Stage: domain.RevisionStagePrepared,
		Items: []domain.PendingRevisionItem{{
			Chapter: 1, BaseSHA256: base.ContentSHA256, CurrentSHA256: record.ContentSHA256,
			Record: record, Analysis: domain.RevisionAnalysis{Facts: newFacts},
		}},
		StartedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := st.Revisions.SavePending(pending); err != nil {
		t.Fatal(err)
	}
	if _, err := NewService(st, nil, "", nil).Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	summary, _ := st.Summaries.LoadSummary(1)
	if summary == nil || summary.Summary != "tóm tắt mới" {
		t.Fatalf("khôi phục prepared chưa dựng lại phép chiếu: %+v", summary)
	}
	if pending, _ := st.Revisions.LoadPending(); pending != nil {
		t.Fatalf("bản ghi khôi phục prepared chưa dọn: %+v", pending)
	}
}

func TestServiceResumesPartiallyWrittenPreparedBatch(t *testing.T) {
	st := newRevisionTestStore(t, 2)
	oldFacts := func(chapter int) domain.ChapterFacts {
		return domain.ChapterFacts{Title: "tiêu đề cũ", Summary: "tóm tắt cũ", KeyEvents: []string{"sự kiện cũ"}}
	}
	acceptTestChapter(t, st, 1, "chính văn cũ một", oldFacts(1))
	acceptTestChapter(t, st, 2, "chính văn cũ hai", oldFacts(2))
	items := make([]domain.PendingRevisionItem, 0, 2)
	for chapter := 1; chapter <= 2; chapter++ {
		base, err := st.ChapterRecords.Load(chapter)
		if err != nil {
			t.Fatal(err)
		}
		facts := domain.ChapterFacts{Title: "tiêu đề mới", Summary: fmt.Sprintf("tóm tắt mới %d", chapter), KeyEvents: []string{"sự kiện mới"}}
		content := fmt.Sprintf("chính văn người dùng %d", chapter)
		record := testRecord(chapter, content, facts, domain.StyleDelta{}, time.Now())
		record.Revision = base.Revision + 1
		if err := st.Drafts.SaveFinalChapter(chapter, content); err != nil {
			t.Fatal(err)
		}
		items = append(items, domain.PendingRevisionItem{
			Chapter: chapter, BaseSHA256: base.ContentSHA256, CurrentSHA256: record.ContentSHA256,
			Record: record, Analysis: domain.RevisionAnalysis{Facts: facts},
		})
	}
	if err := st.ChapterRecords.Save(items[0].Record); err != nil {
		t.Fatal(err)
	}
	pending := domain.PendingRevision{Stage: domain.RevisionStagePrepared, Items: items, StartedAt: time.Now(), UpdatedAt: time.Now()}
	if err := st.Revisions.SavePending(pending); err != nil {
		t.Fatal(err)
	}
	if _, err := NewService(st, nil, "", nil).Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	for chapter := 1; chapter <= 2; chapter++ {
		record, _ := st.ChapterRecords.Load(chapter)
		summary, _ := st.Summaries.LoadSummary(chapter)
		if record == nil || record.Revision != 2 || summary == nil || summary.Summary != fmt.Sprintf("tóm tắt mới %d", chapter) {
			t.Fatalf("chapter %d not recovered: record=%+v summary=%+v", chapter, record, summary)
		}
	}
}

func TestServiceRejectsAndClearsStalePreparedAnalysis(t *testing.T) {
	st := newRevisionTestStore(t, 1)
	facts := domain.ChapterFacts{Title: "Khởi Đầu", Summary: "tóm tắt", KeyEvents: []string{"sự kiện"}}
	acceptTestChapter(t, st, 1, "chính văn hệ thống", facts)
	path := filepath.Join(st.Dir(), "chapters", "01.md")
	if err := os.WriteFile(path, []byte("sửa lần một"), 0o644); err != nil {
		t.Fatal(err)
	}
	base, _ := st.ChapterRecords.Load(1)
	record := testRecord(1, "sửa lần một", facts, domain.StyleDelta{}, time.Now())
	record.Revision = 2
	pending := domain.PendingRevision{
		Stage: domain.RevisionStagePrepared,
		Items: []domain.PendingRevisionItem{{
			Chapter: 1, BaseSHA256: base.ContentSHA256,
			CurrentSHA256: domain.ChapterContentSHA256("sửa lần một"), Record: record,
		}},
		StartedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := st.Revisions.SavePending(pending); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("sửa lần hai"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewService(st, nil, "", nil).Sync(context.Background()); err == nil {
		t.Fatal("sửa lại chính văn sau phân tích phải bị từ chối áp dụng")
	}
	if pending, _ := st.Revisions.LoadPending(); pending != nil {
		t.Fatalf("bản ghi prepared quá hạn phải được dọn: %+v", pending)
	}
}

type revisionModel struct{ response string }

func (m *revisionModel) Capabilities() llm.Capabilities {
	return llm.Capabilities{Structured: llm.StructuredCapabilities{JSONSchema: llm.SupportYes, Strict: llm.SupportYes}}
}

func (m *revisionModel) Generate(context.Context, []agentcore.Message, []agentcore.ToolSpec, ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	return &agentcore.LLMResponse{Message: agentcore.Message{
		Role: agentcore.RoleAssistant, Content: []agentcore.ContentBlock{agentcore.TextBlock(m.response)}, StopReason: agentcore.StopReasonStop,
	}}, nil
}

func (m *revisionModel) GenerateStream(context.Context, []agentcore.Message, []agentcore.ToolSpec, ...agentcore.CallOption) (<-chan agentcore.StreamEvent, error) {
	return nil, nil
}

func (m *revisionModel) SupportsTools() bool { return true }

type recordingStyleIndex struct {
	chapter int
	text    string
}

func (i *recordingStyleIndex) ChapterCommitted(chapter int, text string) {
	i.chapter, i.text = chapter, text
}

func newRevisionTestStore(t *testing.T, total int) *store.Store {
	t.Helper()
	st := store.NewStore(t.TempDir())
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.Init(total); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.UpdatePhase(domain.PhaseWriting); err != nil {
		t.Fatal(err)
	}
	return st
}

func acceptTestChapter(t *testing.T, st *store.Store, chapter int, content string, facts domain.ChapterFacts) {
	t.Helper()
	if err := st.Drafts.SaveFinalChapter(chapter, content); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ChapterRecords.Accept(chapter, domain.ChapterOriginGenerated, content, facts, domain.StyleDelta{}); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.StartChapter(chapter); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.MarkChapterComplete(chapter, len([]rune(content)), facts.HookType, facts.DominantStrand); err != nil {
		t.Fatal(err)
	}
	if err := st.Summaries.SaveSummary(domain.ChapterSummary{
		Chapter: chapter, Title: facts.Title, Summary: facts.Summary, Characters: facts.Characters, KeyEvents: facts.KeyEvents,
	}); err != nil {
		t.Fatal(err)
	}
}

func testRecord(chapter int, content string, facts domain.ChapterFacts, style domain.StyleDelta, acceptedAt time.Time) domain.ChapterRecord {
	return domain.ChapterRecord{
		Version: domain.ChapterRecordVersion, Chapter: chapter, Revision: 1, Origin: domain.ChapterOriginUser,
		Content: content, ContentSHA256: domain.ChapterContentSHA256(content), Facts: facts, StyleDelta: style, AcceptedAt: acceptedAt,
	}
}

func saveLegacyChapter(t *testing.T, st *store.Store, chapter int, draft, final string, facts domain.ChapterFacts) {
	t.Helper()
	if draft != "" {
		if err := st.Drafts.SaveDraft(chapter, draft); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Drafts.SaveFinalChapter(chapter, final); err != nil {
		t.Fatal(err)
	}
	if err := st.Summaries.SaveSummary(domain.ChapterSummary{
		Chapter: chapter, Title: facts.Title, Summary: facts.Summary,
		Characters: facts.Characters, KeyEvents: facts.KeyEvents,
	}); err != nil {
		t.Fatal(err)
	}
	timeline := make([]domain.TimelineEvent, len(facts.TimelineEvents))
	for i, event := range facts.TimelineEvents {
		event.Chapter = chapter
		timeline[i] = event
	}
	if err := st.World.AppendTimelineEvents(timeline); err != nil {
		t.Fatal(err)
	}
	if err := st.World.UpdateForeshadow(chapter, facts.ForeshadowUpdates); err != nil {
		t.Fatal(err)
	}
	relationships := make([]domain.RelationshipEntry, len(facts.RelationshipChanges))
	for i, relation := range facts.RelationshipChanges {
		relation.Chapter = chapter
		relationships[i] = relation
	}
	if err := st.World.UpdateRelationships(relationships); err != nil {
		t.Fatal(err)
	}
	changes := make([]domain.StateChange, len(facts.StateChanges))
	for i, change := range facts.StateChanges {
		change.Chapter = chapter
		changes[i] = change
	}
	if err := st.World.AppendStateChanges(changes); err != nil {
		t.Fatal(err)
	}
	characters, err := st.Characters.Load()
	if err != nil {
		t.Fatal(err)
	}
	core := make(map[string]bool)
	for _, character := range characters {
		core[character.Name] = true
		for _, alias := range character.Aliases {
			core[alias] = true
		}
	}
	entries, err := loadLegacyCast(st)
	if err != nil {
		t.Fatal(err)
	}
	intros := make(map[string]string, len(facts.CastIntros))
	for _, intro := range facts.CastIntros {
		intros[intro.Name] = intro.BriefRole
	}
	for _, name := range facts.Characters {
		if core[name] {
			continue
		}
		index := slices.IndexFunc(entries, func(entry legacyCastEntry) bool {
			return entry.Name == name || slices.Contains(entry.Aliases, name)
		})
		if index < 0 {
			entries = append(entries, legacyCastEntry{Name: name, FirstSeenChapter: chapter})
			index = len(entries) - 1
		}
		entry := &entries[index]
		if entry.BriefRole == "" {
			entry.BriefRole = intros[name]
		}
	}
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Dir(), "meta", "cast_ledger.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.Progress.StartChapter(chapter); err != nil {
		t.Fatal(err)
	}
	content := draft
	if content == "" {
		content = final
	}
	if err := st.Progress.MarkChapterComplete(chapter, len([]rune(content)), facts.HookType, facts.DominantStrand); err != nil {
		t.Fatal(err)
	}
}
