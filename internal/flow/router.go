// Package flow hiện thực định tuyến theo loại: Host căn theo sự thật quyết định gọi subagent nào làm gì kế tiếp.
//
// Nguyên tắc thiết kế:
//   - Route là hàm thuần: đầu vào State, đầu ra *Instruction. Không IO, không gọi Store, test đơn vị được.
//   - State do LoadState (không thuần) dựng từ Store, đọc gọn một lần mọi sự thật mà định tuyến cần.
//   - Trả về nil là hợp lệ: nghĩa là hiện không có lệnh Worker nào suy ra được từ sự thật xác định;
//     Engine sẽ xử lý tiếp theo trạng thái cuối, phán định khởi động bù hoặc chờ người dùng can thiệp.
//
// Router phụ trách các quyết định "kiểu tra bảng" (bước kế mỗi chương, hậu xử lý cuối cung, hàng đợi dẫn dắt),
// không phụ trách các quyết định "kiểu hiểu ngữ nghĩa" (chọn nhà hoạch định, xử lý Steer của người dùng, xuất tổng kết).
package flow

import (
	"fmt"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain"
	storepkg "github.com/voocel/ainovel-cli/internal/store"
)

// plannerForTier suy ra nhà hoạch định từ cấp hoạch định đã lưu: short thuộc nhà hoạch định truyện ngắn,
// mid/long thuộc nhà hoạch định truyện dài (nhất quán với tiêu chí chọn của Arbiter khởi động).
func plannerForTier(tier domain.PlanningTier) string {
	if tier == domain.PlanningTierShort {
		return "architect_short"
	}
	return "architect_long"
}

// Instruction chỉ thị Worker và nhiệm vụ mà Engine chạy thẳng ở bước kế.
type Instruction struct {
	Agent   string // architect_long / architect_short / writer / editor
	Task    string // mô tả nhiệm vụ giao cho subagent
	Reason  string // lý do định tuyến (dùng cho sự kiện, log và phán định thất bại)
	Chapter int    // số chương mà nhiệm vụ writer dính tới (viết tiếp/viết lại/trau chuốt); 0 nghĩa là không dính (nhiệm vụ editor/architect)
}

type AggregateKind string

const (
	AggregateArcReview     AggregateKind = "arc_review"
	AggregateArcSummary    AggregateKind = "arc_summary"
	AggregateVolumeSummary AggregateKind = "volume_summary"
	AggregateGlobalReview  AggregateKind = "global_review"
)

type AggregateRefresh struct {
	Kind         AggregateKind
	Volume       int
	Arc          int
	StartChapter int
	EndChapter   int
}

// State là đầu vào của Route: mọi sự thật phải khai báo tường minh ở đây, cấm Route tự đọc Store bên trong.
type State struct {
	Progress *domain.Progress

	// Số chương lớn nhất trong các chương đã hoàn thành; bằng 0 nghĩa là chưa bắt đầu viết.
	LastCompleted int

	// Thông tin ranh giới cung của chương trước; khi IsArcEnd=false thì các trường khác vô nghĩa.
	// Khi LastCompleted=0 hoặc không phải chế độ Layered thì phải là nil.
	ArcBoundary *storepkg.ArcBoundary

	// Ba sự thật hậu xử lý cuối cung: thẩm định / tóm tắt cung / tóm tắt tập đã hoàn thành chưa.
	HasArcReview     bool
	HasArcSummary    bool
	HasVolumeSummary bool

	// Các mục thiết định nền tảng còn thiếu (tín hiệu bổ sung của giai đoạn hoạch định).
	FoundationMissing []string

	// Cấp hoạch định đã lưu (save_foundation ghi vào RunMeta khi lưu scale).
	// Rỗng = lần hoạch định đầu chưa sinh ra thiết định nào, chưa xác định được nhà hoạch định.
	PlanningTier domain.PlanningTier

	// Sách không phân tầng: chương hoàn thành gần nhất đã có thẩm định toàn cục scope=global chưa
	// (chỉ có nghĩa ở điểm kích hoạt của ShouldReview; sách phân tầng luôn là false).
	HasGlobalReview bool

	// Ảnh hưởng của chỉnh sửa từ bên ngoài mà Architect phải xử lý trước khi viết tiếp. Phản hồi thường của Writer để dành tới
	// lần thao tác cấu trúc tự nhiên kế tiếp gom lại, không phân công thêm nhà hoạch định cho từng chương.
	ImmediateFeedbackCount int

	// Sản phẩm tổng hợp sớm nhất cần Editor sinh ra sau khi kết thúc bình thường hoặc sau chỉnh sửa/làm lại.
	AggregateRefresh *AggregateRefresh

	// Lượt kiểm tra lại có định hướng duy nhất sau khi cả đợt làm lại chính văn kết thúc, ưu tiên hơn tóm tắt và viết tiếp.
	ReviewRecheck *domain.ReviewEntry
}

// Route căn theo sự thật trả về lệnh xác định ở bước kế; trả về nil thì Engine xử lý theo ngữ cảnh gọi.
//
// Độ ưu tiên quyết định (loại trừ nhau, từ trên xuống khớp cái đầu tiên):
//  1. Phase=Complete        → nil (Host xuất tổng kết xác định)
//  2. Kỳ hoạch định thiếu thiết định và xác định được nhà hoạch định → cùng nhà hoạch định bổ sung; không thì nil (Engine phán định khởi động bù)
//  3. PendingRewrites khác rỗng → writer theo hàng đợi viết lại/trau chuốt
//  4. Flow=Reviewing        → nil (dormant: hiện không có nơi ghi, trong kỳ thẩm định Flow thực ra là writing)
//  5. Flow=Steering         → nil (đang xử lý người dùng can thiệp)
//  6. Chỉnh sửa từ bên ngoài làm sản phẩm tổng hợp mất hiệu lực → editor dựng lại
//  7. Chỉnh sửa từ bên ngoài ảnh hưởng hoạch định về sau → architect xử lý
//  8. Sách phân tầng tới cuối cung → thẩm định, tóm tắt, mở cung hoặc mở tập mới
//  9. Thẩm định toàn cục của sách không phân tầng đến hạn → editor(global review)
//
// 10. Đề cương không phân tầng đã hết → architect (quyết định hoàn kết hoặc nối tiếp đề cương)
// 11. Còn lại                → writer (viết next_chapter)
func Route(s State) *Instruction {
	p := s.Progress
	if p == nil {
		return nil
	}

	// 1. Trạng thái cuối: Host sinh tổng kết xác định theo sự thật trong store
	if p.Phase == domain.PhaseComplete {
		return nil
	}

	// 2. Bổ sung ở kỳ hoạch định: quyết định kiểu tra bảng — thiếu gì có trong store, nhà hoạch định suy từ scale đã lưu
	//    (short → architect_short, còn lại → architect_long). tier rỗng nghĩa là lần hoạch định đầu
	//    chưa lưu thiết định nào (chọn người là phán đoán ngữ nghĩa), do planStartFallback của Engine phán định bù.
	if p.Phase != domain.PhaseWriting {
		if len(s.FoundationMissing) > 0 && s.PlanningTier != "" {
			task := fmt.Sprintf("Bổ sung các mục thiết định nền tảng và thông tin tác phẩm còn thiếu: %s; book dùng save_book, các thiết định nền tảng còn lại dùng save_foundation để lưu xuống", strings.Join(s.FoundationMissing, ", "))
			if len(s.FoundationMissing) == 1 && s.FoundationMissing[0] == "foundation_audit" {
				task = "Thiết định nền tảng đã đủ: gọi lại novel_context để đọc toàn bộ sản phẩm đã lưu và foundation_status.fingerprint, thẩm tra tính nhất quán ngữ nghĩa giữa các tệp rồi gọi audit_foundation; có vấn đề thì sửa trước rồi thẩm tra lại"
			}
			return &Instruction{
				Agent:  plannerForTier(s.PlanningTier),
				Task:   task,
				Reason: "Thiết định nền tảng còn thiếu mục, theo mục thiếu phân tiếp cùng nhà hoạch định",
			}
		}
		return nil
	}

	// 3. Hàng đợi viết lại/trau chuốt ưu tiên (sự thật đã lưu xuống ở tầng công cụ, Router chỉ phân theo đơn)
	if len(p.PendingRewrites) > 0 {
		ch := p.PendingRewrites[0]
		verb := "Viết lại"
		if p.Flow == domain.FlowPolishing {
			verb = "Trau chuốt"
		}
		return &Instruction{
			Agent:   "writer",
			Task:    fmt.Sprintf("%s chương %d", verb, ch),
			Reason:  fmt.Sprintf("Hàng đợi PendingRewrites còn %d chương", len(p.PendingRewrites)),
			Chapter: ch,
		}
	}

	// 4. Đang thẩm định → trả về nil. Hiện là nhánh dormant: save_review chỉ đặt Flow thành
	//    writing/rewriting/polishing, không có đường chạy thật nào đặt reviewing (trong kỳ thẩm định Flow thực ra là writing,
	//    "thẩm định trước rồi mới viết tiếp" do độ ưu tiên steering của agentcore bảo đảm, không dựa vào nhánh này). Giữ lại để đối xứng với
	//    Steering, và để định tuyến nhường chỗ nếu sau này kỳ thẩm định của editor đặt tường minh reviewing.
	if p.Flow == domain.FlowReviewing {
		return nil
	}

	// 5. Đang xử lý người dùng can thiệp: Arbiter đang phán định, Engine không giành quyền
	if p.Flow == domain.FlowSteering {
		return nil
	}
	if review := s.ReviewRecheck; review != nil {
		return &Instruction{
			Agent: "editor",
			Task: fmt.Sprintf(
				"Kiểm tra lại đợt làm lại từ thẩm định gốc scope=%s, chapter=%d: gọi novel_context(chapter=%d), chỉ đọc lại các chương đã sửa được chỉ định trong working_memory.review_recheck và đối chiếu vấn đề gốc, dùng save_review_check lưu một lần kết luận kiểm tra lại; giữ lại các mục chưa giải quyết, không thêm việc làm lại mới và không thẩm định toàn bộ lại từ đầu",
				review.Scope, review.Chapter, review.Chapter,
			),
			Reason: "Đợt làm lại chính văn đã xong hết hàng đợi, lượt kiểm tra lại có định hướng chưa hoàn thành",
		}
	}
	if refresh := s.AggregateRefresh; refresh != nil {
		switch refresh.Kind {
		case AggregateArcReview:
			return &Instruction{
				Agent: "editor",
				Task: fmt.Sprintf(
					"Thẩm định cung %[2]d của tập %[1]d (chương %[3]d-%[4]d): gọi novel_context(chapter=%[5]d), save_review dùng scope=arc, chapter=%[6]d",
					refresh.Volume, refresh.Arc, refresh.StartChapter, refresh.EndChapter, refresh.EndChapter, refresh.EndChapter,
				),
				Reason: "Thiếu thẩm định cấp cung",
			}
		case AggregateArcSummary:
			return &Instruction{
				Agent:  "editor",
				Task:   fmt.Sprintf("Sinh tóm tắt cung %d của tập %d, ảnh chụp nhân vật và quy tắc viết (save_arc_summary)", refresh.Arc, refresh.Volume),
				Reason: "Thiếu tóm tắt cấp cung",
			}
		case AggregateVolumeSummary:
			return &Instruction{
				Agent:  "editor",
				Task:   fmt.Sprintf("Sinh tóm tắt tập cho tập %d (save_volume_summary)", refresh.Volume),
				Reason: "Thiếu tóm tắt tập",
			}
		case AggregateGlobalReview:
			return &Instruction{
				Agent:  "editor",
				Task:   fmt.Sprintf("Thẩm định %d chương đầu: gọi novel_context(chapter=%d), save_review dùng scope=global, chapter=%d", refresh.EndChapter, refresh.EndChapter, refresh.EndChapter),
				Reason: "Thiếu thẩm định toàn cục",
			}
		}
	}

	if s.ImmediateFeedbackCount > 0 {
		return &Instruction{
			Agent:  plannerForTier(s.PlanningTier),
			Task:   "Chỉ xử lý writer_feedback từ chỉnh sửa bên ngoài trong novel_context: đối chiếu cốt truyện đã xảy ra với kế hoạch về sau, cần điều chỉnh thì gọi revise_outline hoặc công cụ cấu trúc tương ứng, không cần điều chỉnh thì gọi resolve_outline_feedback; không được xử lý foundation_status hay hoạch định khác, lưu xong kết thúc bằng một câu",
			Reason: fmt.Sprintf("Có %d ảnh hưởng từ chỉnh sửa bên ngoài chưa lan tới hoạch định về sau", s.ImmediateFeedbackCount),
		}
	}

	// 8. Hậu xử lý cuối cung của chế độ phân tầng
	if p.Layered && s.ArcBoundary != nil && s.ArcBoundary.IsArcEnd {
		b := s.ArcBoundary
		switch {
		case !s.HasArcReview:
			return &Instruction{
				Agent: "editor",
				Task: fmt.Sprintf(
					"Thẩm định cấp cung cho cung %[2]d của tập %[1]d (chương %[3]d-%[4]d): gọi novel_context(chapter=%[5]d), save_review dùng scope=arc, chapter=%[6]d; issues[].chapters chỉ được nằm trong khoảng này",
					b.Volume, b.Arc, b.StartChapter, b.EndChapter, b.EndChapter, b.EndChapter,
				),
				Reason: "Thẩm định cuối cung chưa hoàn thành",
			}
		case !s.HasArcSummary:
			return &Instruction{
				Agent:  "editor",
				Task:   fmt.Sprintf("Sinh tóm tắt cung %d của tập %d, ảnh chụp nhân vật và quy tắc viết (save_arc_summary)", b.Arc, b.Volume),
				Reason: "Tóm tắt cung chưa hoàn thành",
			}
		case b.IsVolumeEnd && !s.HasVolumeSummary:
			return &Instruction{
				Agent:  "editor",
				Task:   fmt.Sprintf("Sinh tóm tắt tập cho tập %d (save_volume_summary)", b.Volume),
				Reason: "Tóm tắt tập chưa hoàn thành",
			}
		case b.NeedsExpansion && b.NextArc > 0:
			return &Instruction{
				Agent:  "architect_long",
				Task:   fmt.Sprintf("Mở cung %d của tập %d (expand_next_arc)", b.NextArc, b.NextVolume),
				Reason: "Cung kế tiếp dạng bộ khung chờ mở",
			}
		case b.NeedsNewVolume:
			return &Instruction{
				Agent:  "architect_long",
				Task:   "Tạo tập kế tiếp: đánh giá theo danh sách tiêu chí hoàn kết rồi gọi save_foundation — truyện còn tiếp → type=append_volume; truyện gần tới đích → type=append_volume và JSON của tập có \"final\": true ở cấp cao nhất (tập khép lại, cả tập thu mạch, viết xong tự hoàn kết); mọi điều kiện hoàn kết đã thỏa ngay lúc này → type=complete_book. Cả ba lựa chọn đều phải kèm tham số reason nêu rõ lý do phán đoán",
				Reason: "Cuối tập cần quyết định thêm tập mới, tập khép lại hay kết thúc toàn sách",
			}
		}
	}

	// 11. Thẩm định toàn cục của sách không phân tầng: mỗi ReviewInterval chương một lần (sự thật: global review của chương đó chưa lưu).
	//     Trước là tín hiệu review_required trong giá trị trả về của commit_chapter, nay suy từ sự thật —
	//     giá trị trả về chỉ là ảnh phản chiếu của sự thật, Route nhìn thẳng cùng sự thật đó từ store.
	if !p.Layered && s.LastCompleted > 0 {
		if due, reason := domain.ShouldReview(len(p.CompletedChapters)); due && !s.HasGlobalReview {
			return &Instruction{
				Agent:  "editor",
				Task:   fmt.Sprintf("Thẩm định toàn cục %d chương đầu (save_review scope=global, chapter=%d)", s.LastCompleted, s.LastCompleted),
				Reason: reason,
			}
		}
	}

	// 12. Khi đề cương không phân tầng đã hết thì không được phân công tiếp chương vượt ranh. Để Architect dựa vào sự thật truyện hiện tại
	// quyết định hoàn kết, hoặc dùng revise_outline nối tiếp kế hoạch từ chương next.
	next := p.NextChapter()
	if next <= 0 {
		return nil
	}
	if !p.Layered && p.TotalChapters > 0 && next > p.TotalChapters {
		return &Instruction{
			Agent: plannerForTier(s.PlanningTier),
			Task: fmt.Sprintf(
				"Đề cương không phân tầng đã viết hết (đã hoàn thành %d chương, tổng %d chương): nếu truyện đã khép lại thì gọi save_foundation(type=complete_book); nếu còn cần tiếp tục thì dùng revise_outline nối tiếp kế hoạch từ chương %d",
				len(p.CompletedChapters), p.TotalChapters, next,
			),
			Reason: "Đề cương không phân tầng đã hết, cần quyết định hoàn kết hay nối tiếp",
		}
	}

	// 13. Viết tiếp bình thường
	return &Instruction{
		Agent:   "writer",
		Task:    fmt.Sprintf("Viết chương %d", next),
		Reason:  "Viết tiếp chương kế",
		Chapter: next,
	}
}
