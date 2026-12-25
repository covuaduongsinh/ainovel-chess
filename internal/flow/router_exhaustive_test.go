package flow

// Test duyệt cạn không gian trạng thái của Route.
//
// expectedInstruction là bản soi gương độc lập của bảng quyết định (đặc tả chạy được, ứng với thứ tự ưu tiên 11 nhánh của
// thiết luật hai trong architecture.md), cố ý không dùng lại mã nào của phần hiện thực: sau khi tái cấu trúc mà hành vi lệch thì ở đây đỏ
// ngay; muốn đổi hành vi bắt buộc phải đổi cả đặc tả và để lại diff. Các ca đơn nhánh trong router_test.go lo phần
// tài liệu ý định dễ đọc, tệp này lo thứ tự ưu tiên và tính bảo toàn trên toàn bộ không gian tổ hợp.

import (
	"reflect"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	storepkg "github.com/voocel/ainovel-cli/internal/store"
)

// expectKind là kết quả phán định ở tầng đặc tả: định tuyến tới ai, làm loại việc gì.
type expectKind int

const (
	expectNil expectKind = iota
	expectRewrite
	expectArcReview
	expectArcSummary
	expectVolumeSummary
	expectExpandArc
	expectNewVolume
	expectNextChapter
	expectFoundationFill
	expectGlobalReview
	expectOutlineFeedback
	expectReviewCheck
)

// expectedInstruction tính phán định mà một State đáng được nhận theo đặc tả kiến trúc.
// Độ ưu tiên (từ trên xuống, trúng cái đầu tiên):
//  1. Thiếu Progress / Phase ở trạng thái cuối → nil
//  2. Kỳ hoạch định (chưa viết): thiếu thiết định và xác định được nhà hoạch định (save_foundation đã lưu scale)
//     → theo mục thiếu phân tiếp cùng nhà hoạch định; không thì → nil (gồm chọn nhà hoạch định lần đầu)
//  3. Hàng đợi viết lại/trau chuốt khác rỗng → writer theo đầu hàng đợi (ưu tiên tuyệt đối, đè mọi việc cuối cung)
//  4. Flow=Reviewing / Steering → nil
//  5. Thiếu sản phẩm tổng hợp → Editor dựng bù
//  6. Chỉnh sửa bên ngoài ảnh hưởng hoạch định về sau → Architect tiêu thụ
//  7. Cuối cung ở chế độ phân tầng → thẩm định → tóm tắt cung → (cuối tập) tóm tắt tập → mở cung kế → thêm tập mới
//  8. Còn lại → writer viết tiếp chương kế
func expectedInstruction(s State) expectKind {
	p := s.Progress
	if p == nil || p.Phase == domain.PhaseComplete {
		return expectNil
	}
	if p.Phase != domain.PhaseWriting {
		if len(s.FoundationMissing) > 0 && s.PlanningTier != "" {
			return expectFoundationFill
		}
		return expectNil
	}
	if len(p.PendingRewrites) > 0 {
		return expectRewrite
	}
	if p.Flow == domain.FlowReviewing || p.Flow == domain.FlowSteering {
		return expectNil
	}
	if s.ReviewRecheck != nil {
		return expectReviewCheck
	}
	if s.AggregateRefresh != nil {
		return expectArcSummary
	}
	if s.ImmediateFeedbackCount > 0 {
		return expectOutlineFeedback
	}
	if p.Layered && s.ArcBoundary != nil && s.ArcBoundary.IsArcEnd {
		b := s.ArcBoundary
		switch {
		case !s.HasArcReview:
			return expectArcReview
		case !s.HasArcSummary:
			return expectArcSummary
		case b.IsVolumeEnd && !s.HasVolumeSummary:
			return expectVolumeSummary
		case b.NeedsExpansion && b.NextArc > 0:
			return expectExpandArc
		case b.NeedsNewVolume:
			return expectNewVolume
		}
	}
	// Không phân tầng: mỗi ReviewInterval chương thẩm định toàn cục một lần (chưa làm thì thẩm định trước rồi mới viết tiếp).
	if !p.Layered && s.LastCompleted > 0 {
		if due, _ := domain.ShouldReview(len(p.CompletedChapters)); due && !s.HasGlobalReview {
			return expectGlobalReview
		}
	}
	return expectNextChapter
}

// classify xếp Instruction do phần hiện thực trả về vào loại của đặc tả; tổ hợp không nhận ra thì thất bại ngay.
func classify(t *testing.T, inst *Instruction) expectKind {
	t.Helper()
	if inst == nil {
		return expectNil
	}
	switch inst.Agent {
	case "writer":
		switch {
		case contains(inst.Task, "Viết lại") || contains(inst.Task, "Trau chuốt"):
			return expectRewrite
		case contains(inst.Task, "Viết chương"):
			return expectNextChapter
		}
	case "editor":
		switch {
		case contains(inst.Task, "save_review_check"):
			return expectReviewCheck
		case contains(inst.Task, "Thẩm định cấp cung"):
			return expectArcReview
		case contains(inst.Task, "Thẩm định toàn cục"):
			return expectGlobalReview
		case contains(inst.Task, "save_arc_summary"):
			return expectArcSummary
		case contains(inst.Task, "save_volume_summary"):
			return expectVolumeSummary
		}
	case "architect_long":
		switch {
		case contains(inst.Task, "Bổ sung các mục thiết định nền tảng"):
			return expectFoundationFill
		case contains(inst.Task, "writer_feedback"):
			return expectOutlineFeedback
		case contains(inst.Task, "expand_next_arc"):
			return expectExpandArc
		case contains(inst.Task, "append_volume"):
			return expectNewVolume
		}
	case "architect_short":
		if contains(inst.Task, "Bổ sung các mục thiết định nền tảng") {
			return expectFoundationFill
		}
		if contains(inst.Task, "writer_feedback") {
			return expectOutlineFeedback
		}
	}
	t.Fatalf("Lệnh không xếp loại được: agent=%q task=%q", inst.Agent, inst.Task)
	return expectNil
}

// boundaryCase là một điểm duyệt của chiều ranh giới cung: hình thái ranh giới + ba sự thật tóm tắt.
type boundaryCase struct {
	name             string
	boundary         *storepkg.ArcBoundary
	hasArcReview     bool
	hasArcSummary    bool
	hasVolumeSummary bool
}

func enumerateBoundaryCases() []boundaryCase {
	cases := []boundaryCase{
		{name: "no-boundary"},
		{name: "mid-arc", boundary: &storepkg.ArcBoundary{Volume: 1, Arc: 1}},
	}
	type volCase struct {
		name       string
		volumeEnd  bool
		volSummary bool
	}
	type followCase struct {
		name      string
		expansion bool
		nextArc   int
		newVolume bool
	}
	volCases := []volCase{
		{name: "vol-mid", volumeEnd: false},
		{name: "vol-end-nosum", volumeEnd: true, volSummary: false},
		{name: "vol-end-sum", volumeEnd: true, volSummary: true},
	}
	followCases := []followCase{
		{name: "settled"},
		{name: "expand", expansion: true, nextArc: 4},
		{name: "expand-no-nextarc", expansion: true, nextArc: 0}, // thiếu vị trí mở → không mở được
		{name: "new-volume", newVolume: true},
	}
	for _, review := range []bool{false, true} {
		for _, summary := range []bool{false, true} {
			for _, vc := range volCases {
				for _, fc := range followCases {
					cases = append(cases, boundaryCase{
						name: fmtBool("rev", review) + fmtBool("+sum", summary) + "+" + vc.name + "+" + fc.name,
						boundary: &storepkg.ArcBoundary{
							IsArcEnd:       true,
							IsVolumeEnd:    vc.volumeEnd,
							Volume:         2,
							Arc:            3,
							NextVolume:     2,
							NextArc:        fc.nextArc,
							NeedsExpansion: fc.expansion,
							NeedsNewVolume: fc.newVolume,
						},
						hasArcReview:     review,
						hasArcSummary:    summary,
						hasVolumeSummary: vc.volSummary,
					})
				}
			}
		}
	}
	return cases
}

func fmtBool(label string, v bool) string {
	if v {
		return label
	}
	return label + "!"
}

func TestRoute_ExhaustiveAgainstSpec(t *testing.T) {
	phases := []domain.Phase{domain.PhaseInit, domain.PhasePremise, domain.PhaseOutline, domain.PhaseWriting, domain.PhaseComplete}
	flows := []domain.FlowState{domain.FlowWriting, domain.FlowReviewing, domain.FlowRewriting, domain.FlowPolishing, domain.FlowSteering}
	queues := [][]int{nil, {7, 9}}
	// {1..5} trúng điểm kích hoạt thẩm định toàn cục của ReviewInterval(=5)
	completedSets := [][]int{nil, {1, 2, 3}, {1, 2, 3, 4, 5}}
	missingSets := [][]string{nil, {"characters", "world_rules"}}
	tiers := []domain.PlanningTier{"", domain.PlanningTierShort, domain.PlanningTierLong}
	globalReviews := []bool{false, true}
	feedbackCounts := []int{0, 1}
	aggregates := []*AggregateRefresh{nil, {Kind: AggregateArcSummary, Volume: 1, Arc: 1, EndChapter: 5}}

	total := 0
	for _, phase := range phases {
		for _, fl := range flows {
			for _, queue := range queues {
				for _, layered := range []bool{false, true} {
					for _, completed := range completedSets {
						for _, missing := range missingSets {
							for _, tier := range tiers {
								for _, hasGlobal := range globalReviews {
									for _, feedbackCount := range feedbackCounts {
										for _, aggregate := range aggregates {
											for _, bc := range enumerateBoundaryCases() {
												total++
												p := &domain.Progress{
													Phase:             phase,
													Flow:              fl,
													Layered:           layered,
													CompletedChapters: append([]int(nil), completed...),
													PendingRewrites:   append([]int(nil), queue...),
												}
												last := 0
												if n := len(completed); n > 0 {
													last = completed[n-1]
												}
												s := State{
													Progress:               p,
													LastCompleted:          last,
													ArcBoundary:            bc.boundary,
													HasArcReview:           bc.hasArcReview,
													HasArcSummary:          bc.hasArcSummary,
													HasVolumeSummary:       bc.hasVolumeSummary,
													FoundationMissing:      append([]string(nil), missing...),
													PlanningTier:           tier,
													HasGlobalReview:        hasGlobal,
													ImmediateFeedbackCount: feedbackCount,
													AggregateRefresh:       aggregate,
												}

												before := snapshotState(s)
												inst := Route(s)
												want := expectedInstruction(s)
												got := classify(t, inst)
												if got != want {
													t.Fatalf("phase=%s flow=%s queue=%v layered=%v completed=%v missing=%v tier=%q global=%v boundary=%s:\nđặc tả kỳ vọng %d, phần hiện thực trả về %d (inst=%+v)",
														phase, fl, queue, layered, completed, missing, tier, hasGlobal, bc.name, want, got, inst)
												}
												assertConservation(t, s, inst)
												if !reflect.DeepEqual(before, snapshotState(s)) {
													t.Fatalf("Route phải là hàm thuần, không được sửa State đầu vào (boundary=%s)", bc.name)
												}
												if again := Route(s); !reflect.DeepEqual(inst, again) {
													t.Fatalf("Route phải xác định: hai lần gọi cho kết quả khác nhau (boundary=%s)", bc.name)
												}
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if total < 5000 {
		t.Fatalf("Không gian duyệt co lại bất thường (%d tổ hợp), hãy kiểm tra các chiều duyệt", total)
	}
}

// assertConservation là các tính chất bảo toàn không phụ thuộc nhánh cụ thể.
func assertConservation(t *testing.T, s State, inst *Instruction) {
	t.Helper()
	if inst == nil {
		return
	}
	p := s.Progress
	if p == nil || p.Phase == domain.PhaseComplete {
		t.Fatalf("Ở trạng thái cuối hoặc không có tiến độ thì không được sinh lệnh: %+v", inst)
	}
	if p.Phase != domain.PhaseWriting {
		// Lệnh hợp lệ duy nhất ở kỳ hoạch định: phân công bổ sung, và nhà hoạch định khớp với tier đã lưu
		wantPlanner := "architect_long"
		if s.PlanningTier == domain.PlanningTierShort {
			wantPlanner = "architect_short"
		}
		if inst.Agent != wantPlanner || !contains(inst.Task, "Bổ sung các mục thiết định nền tảng") || inst.Chapter != 0 {
			t.Fatalf("Lệnh ở kỳ hoạch định phải là phân công bổ sung và nhà hoạch định khớp tier=%q: %+v", s.PlanningTier, inst)
		}
		return
	}
	switch inst.Agent {
	case "writer":
		if inst.Chapter <= 0 {
			t.Fatalf("Lệnh writer phải kèm số chương: %+v", inst)
		}
		if len(p.PendingRewrites) > 0 {
			if inst.Chapter != p.PendingRewrites[0] {
				t.Fatalf("Khi hàng đợi viết lại khác rỗng phải phân đầu hàng đợi %d, got %d", p.PendingRewrites[0], inst.Chapter)
			}
			wantVerb := "Viết lại"
			if p.Flow == domain.FlowPolishing {
				wantVerb = "Trau chuốt"
			}
			if !contains(inst.Task, wantVerb) {
				t.Fatalf("Động từ của nhiệm vụ hàng đợi phải là %q: %q", wantVerb, inst.Task)
			}
		} else if inst.Chapter != p.NextChapter() {
			t.Fatalf("Số chương của lệnh viết tiếp phải là NextChapter=%d, got %d", p.NextChapter(), inst.Chapter)
		}
	case "editor", "architect_long", "architect_short":
		if inst.Chapter != 0 {
			t.Fatalf("Lệnh %s không được kèm số chương: %+v", inst.Agent, inst)
		}
	default:
		t.Fatalf("Đích định tuyến lạ %q", inst.Agent)
	}
	if inst.Task == "" || inst.Reason == "" {
		t.Fatalf("Task và Reason của lệnh đều không được rỗng: %+v", inst)
	}
}

// snapshotState sao chép sâu State để khẳng định hàm thuần.
func snapshotState(s State) State {
	cp := s
	if s.Progress != nil {
		p := *s.Progress
		p.CompletedChapters = append([]int(nil), s.Progress.CompletedChapters...)
		p.PendingRewrites = append([]int(nil), s.Progress.PendingRewrites...)
		cp.Progress = &p
	}
	if s.ArcBoundary != nil {
		b := *s.ArcBoundary
		cp.ArcBoundary = &b
	}
	if s.AggregateRefresh != nil {
		refresh := *s.AggregateRefresh
		cp.AggregateRefresh = &refresh
	}
	cp.FoundationMissing = append([]string(nil), s.FoundationMissing...)
	return cp
}
