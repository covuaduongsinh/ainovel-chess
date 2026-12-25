package imp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// BoundaryDecision là phán đoán ranh giới của mô hình cho một khoảng owned (RFC §8.2).
type BoundaryDecision struct {
	UnitID    string `json:"unit_id"`
	Anchor    string `json:"anchor,omitempty"`
	Kind      string `json:"kind"` // chapter / group / front_matter / back_matter
	Title     string `json:"title,omitempty"`
	Uncertain bool   `json:"uncertain,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

const (
	kindChapter     = "chapter"
	kindGroup       = "group"
	kindFrontMatter = "front_matter"
	kindBackMatter  = "back_matter"
)

// boundaryBatch là kết quả có cấu trúc của một lần gọi phân đoạn.
type boundaryBatch struct {
	Boundaries []BoundaryDecision `json:"boundaries"`
}

// ChapterSpan là một chương có thể commit sau khi xác nhận phân tách: tiêu đề + phạm vi byte trong văn bản chuẩn hóa (gồm dòng tiêu đề).
type ChapterSpan struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Start  int    `json:"start_byte"`
	End    int    `json:"end_byte"`
}

// MatterSpan là tiêu đề tập/phần hoặc vùng phụ rõ ràng.
type MatterSpan struct {
	Kind  string `json:"kind"`
	Title string `json:"title,omitempty"`
	Start int    `json:"start_byte"`
	End   int    `json:"end_byte"`
}

// Segmentation là kết quả phân tách đã qua kiểm tra phủ toàn văn (thượng nguồn của confirmation và phân tích từng chương).
type Segmentation struct {
	Chapters  []ChapterSpan `json:"chapters"`
	Matter    []MatterSpan  `json:"matter,omitempty"`    // group / front / back
	Uncertain []int         `json:"uncertain,omitempty"` // số chương đánh dấu uncertain, để nhắc ở bản xem trước
	Notes     []string      `json:"notes,omitempty"`     // ghi chú của giai đoạn phân tách cần kiểm tra thủ công (vd tiêu đề giữ chỗ không chính văn bị gộp vào đoạn trước)
}

// Content trả về chính văn đã chuẩn hóa của chương thứ i (gồm dòng tiêu đề).
func (s *Segmentation) Content(normalized []byte, i int) string {
	c := s.Chapters[i]
	return string(normalized[c.Start:c.End])
}

// resolveSegmentation ánh xạ các quyết định ranh giới có thứ tự thành Segmentation đã qua kiểm tra phủ toàn văn (RFC §8.3).
// Hàm thuần: tách đầu ra mô hình khỏi kiểm tra của code, Go không phán xét lại "dòng nào là tiêu đề chương", nhưng bất biến phủ phải đúng.
func resolveSegmentation(normalized []byte, units []SourceUnit, decisions []BoundaryDecision) (*Segmentation, error) {
	if len(decisions) == 0 {
		return nil, fmt.Errorf("không nhận diện được ranh giới nào")
	}
	// Hợp đồng tiền đề: units phải được xếp theo thứ tự số (Line,Part) (cấm thứ tự từ điển của ID).
	for i := 1; i < len(units); i++ {
		if !unitLess(units[i-1], units[i]) {
			return nil, fmt.Errorf("SourceUnit không xếp theo thứ tự số (Line,Part): %s đứng trước %s", units[i-1].ID, units[i].ID)
		}
	}
	unitByID := make(map[string]SourceUnit, len(units))
	for _, u := range units {
		unitByID[u.ID] = u
	}

	type point struct {
		byte int
		d    BoundaryDecision
	}
	points := make([]point, 0, len(decisions))
	for i, d := range decisions {
		switch d.Kind {
		case kindChapter, kindGroup, kindFrontMatter, kindBackMatter:
		default:
			return nil, fmt.Errorf("ranh giới[%d] kind không hợp lệ: %q", i, d.Kind)
		}
		b, err := resolveBoundaryByte(unitByID, d.UnitID, d.Anchor)
		if err != nil {
			return nil, err
		}
		points = append(points, point{byte: b, d: d})
	}
	// Mô hình thỉnh thoảng trả sai thứ tự và trùng lặp là vấn đề kỷ luật tọa độ, Go sửa tất định thay vì bác bỏ ở bước cuối: sau khi mọi khối thành công mà
	// vứt cả giai đoạn phân tách vì hai ranh giới đảo chỗ thì cái giá không chấp nhận được (thực tế 319 ranh giới đổ vì 1 chỗ đảo trong khối,
	// và cache khối khiến thất bại tái hiện tất định). Thứ tự giữa các khối được đảm bảo vì khoảng owned không chồng nhau, sai thứ tự chỉ xảy ra
	// trong khối: sắp xếp ổn định theo byte là khôi phục thứ tự thật, không mất thông tin; trùng cùng byte thì giữ cái xuất hiện trước và ghi Notes
	// để kiểm tra thủ công ở bản xem trước xác nhận.
	sort.SliceStable(points, func(i, j int) bool { return points[i].byte < points[j].byte })
	var notes []string
	uniq := points[:0]
	for _, p := range points {
		if n := len(uniq); n > 0 && uniq[n-1].byte == p.byte {
			// Trùng hoàn toàn là dư thừa cơ học, khử âm thầm; xung đột ngữ nghĩa cùng vị trí (kind/tiêu đề khác) đã được hỏi lại
			// lúc gọi, đến được đây chỉ có thể từ cache cũ trước khi sửa: giữ cái xuất hiện trước và ghi Notes để kiểm tra thủ công.
			if prev := uniq[n-1].d; prev.Kind != p.d.Kind || boundaryLabel(prev) != boundaryLabel(p.d) {
				notes = append(notes, fmt.Sprintf("ranh giới %q và %q trùng nhau (byte %d), đã giữ cái trước",
					boundaryLabel(prev), boundaryLabel(p.d), p.byte))
			}
			continue
		}
		uniq = append(uniq, p)
	}
	points = uniq
	// Văn bản không rỗng trước ranh giới đầu tiên (giới thiệu đầu sách/quảng cáo v.v., mô hình bỏ sót ranh giới mở đầu) không bác bỏ ở bước cuối: Go tất định
	// bù một front_matter bao [0, first), ghi Notes để kiểm tra thủ công ở bản xem trước: phần bỏ sót đã vào cache khối,
	// bác bỏ ở bước cuối sẽ khiến chạy lại tái hiện đúng thất bại đó mà không gọi mô hình (cùng triết lý với hấp thụ chương rỗng, RFC §8.3.5).
	// Phán đoán ngữ nghĩa đã được trả lại cho mô hình lúc gọi (chunkValidator.coverStart hỏi lại), phương án bù này chỉ chữa cache cũ.
	if head := points[0].byte; head != 0 && strings.TrimSpace(string(normalized[:head])) != "" {
		notes = append(notes, fmt.Sprintf("%d byte văn bản mở đầu không được mô hình gán (%s…), đã thu thành front_matter, hãy kiểm tra có sót chương không",
			head, snippet(string(normalized[:min(head, 48)]), 24)))
		points = append([]point{{byte: 0, d: BoundaryDecision{UnitID: units[0].ID, Kind: kindFrontMatter}}}, points...)
	}

	seg := &Segmentation{Notes: notes}
	chapterNo := 0
	// absorb gộp một đoạn vào span vừa tạo gần nhất (chương hoặc vùng phụ đều được), không có chỗ gộp thì trả false.
	absorb := func(end int) bool {
		ci, mi := len(seg.Chapters)-1, len(seg.Matter)-1
		switch {
		case ci >= 0 && (mi < 0 || seg.Chapters[ci].Start > seg.Matter[mi].Start):
			seg.Chapters[ci].End = end
		case mi >= 0:
			seg.Matter[mi].End = end
		default:
			return false
		}
		return true
	}
	for i, p := range points {
		start := p.byte
		if i == 0 {
			start = 0 // đoạn đầu hấp thụ khoảng trắng ở đầu
		}
		end := len(normalized)
		if i+1 < len(points) {
			end = points[i+1].byte
		}
		title := strings.TrimSpace(p.d.Title)
		if title == "" {
			title = firstLine(normalized, p.byte, end)
		}
		switch p.d.Kind {
		case kindChapter:
			if strings.TrimSpace(bodyAfterTitle(normalized, p.byte, end)) == "" {
				// Nguồn tiểu thuyết mạng thật hay có chương giữ chỗ "đã khóa/trả phí": có tiêu đề, thiếu chính văn. Không cho thất bại cả lần:
				// bác bỏ ở bước cuối sẽ phí toàn bộ lần gọi mô hình của giai đoạn phân tách; dòng tiêu đề gộp vào đoạn trước (không mất chữ nào),
				// ghi vào Notes để bản xem trước xác nhận hiển thị, người dùng không đồng ý thì phán quyết bằng --guide (điểm dừng của RFC §8.4 tồn tại đúng cho việc này).
				seg.Notes = append(seg.Notes,
					fmt.Sprintf("tiêu đề chương %q không có chính văn (byte %d..%d), đã gộp vào đoạn trước (thường gặp ở chương giữ chỗ bị khóa/trả phí)", title, start, end))
				if !absorb(end) {
					seg.Matter = append(seg.Matter, MatterSpan{Kind: kindFrontMatter, Title: title, Start: start, End: end})
				}
				continue
			}
			chapterNo++
			seg.Chapters = append(seg.Chapters, ChapterSpan{Number: chapterNo, Title: title, Start: start, End: end})
			if p.d.Uncertain {
				seg.Uncertain = append(seg.Uncertain, chapterNo)
			}
		default:
			seg.Matter = append(seg.Matter, MatterSpan{Kind: p.d.Kind, Title: title, Start: start, End: end})
		}
	}
	if chapterNo == 0 {
		return nil, fmt.Errorf("phân tách không tạo ra chương nào (group không tính là chương)")
	}
	// Chương trùng tên là tín hiệu tất định của "một chương bị cắt nhầm" (nguồn có quy ước tiêu đề thì tên chương không nên lặp), chỉ ghi Notes
	// để kiểm tra thủ công ở bản xem trước (Notes khác rỗng là chặn --yes): có gộp hay không không do Go phán.
	titleAt := make(map[string]int, len(seg.Chapters))
	for _, c := range seg.Chapters {
		key := squashSpace(c.Title)
		if first, ok := titleAt[key]; ok && key != "" {
			seg.Notes = append(seg.Notes, fmt.Sprintf("chương %d và chương %d trùng tiêu đề (%q), nghi một chương bị cắt nhầm, hãy kiểm tra",
				c.Number, first, snippet(c.Title, 24)))
		} else {
			titleAt[key] = c.Number
		}
	}
	return seg, nil
}

// squashSpace bỏ toàn bộ khoảng trắng, dùng cho hồi chiếu tiêu đề và so tên trùng: khác biệt khoảng trắng/trang trí không phải khác biệt ngữ nghĩa.
func squashSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// firstLine trả về dòng đầu trong [start,end) sau khi bỏ khoảng trắng.
func firstLine(normalized []byte, start, end int) string {
	s := string(normalized[start:end])
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// bodyAfterTitle trả về chính văn trong [start,end) sau khi bỏ dòng đầu (tiêu đề).
// Tiêu đề chương nhiều dòng chiếm riêng dòng đầu, chính văn ở sau; đoạn một dòng không có xuống dòng (tình huống cắt theo anchor) thì cả đoạn là chính văn,
// khi đó trả cả đoạn thay vì chuỗi rỗng: nếu không, tiểu thuyết một dòng/nhiều chương trên một dòng hợp lệ sẽ bị từ chối nhầm vì "chính văn rỗng" (RFC §8.3).
func bodyAfterTitle(normalized []byte, start, end int) string {
	s := string(normalized[start:end])
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// planChunks chia units theo ngân sách byte thành các khoảng chỉ số owned [start,end) không chồng nhau và phủ đủ.
// Kích thước khối tính từ ngân sách ngữ cảnh, không theo số dòng hay số chương cố định (RFC §8.1).
func planChunks(units []SourceUnit, budgetBytes int) [][2]int {
	if len(units) == 0 {
		return nil
	}
	if budgetBytes <= 0 {
		return [][2]int{{0, len(units)}}
	}
	var chunks [][2]int
	start := 0
	acc := 0
	for i, u := range units {
		size := u.EndByte - u.StartByte
		if acc > 0 && acc+size > budgetBytes {
			chunks = append(chunks, [2]int{start, i})
			start = i
			acc = 0
		}
		acc += size
	}
	chunks = append(chunks, [2]int{start, len(units)})
	return chunks
}

// buildProjection lắp payload chiếu cấu trúc của một khoảng owned (kèm ít ngữ cảnh), mô hình chỉ trả ranh giới cho phần owned.
// Đồng thời trả tập toàn bộ unit_id trong phần chiếu (owned + vùng ngữ cảnh), để kiểm tra đầu ra phân biệt bịa đặt và vượt biên.
func buildProjection(units []SourceUnit, owned [2]int, contextMargin, ctxBudget int, guidance string) (string, map[string]bool) {
	// Vùng ngữ cảnh co theo hai giới hạn số đơn vị và byte (ctxBudget<=0 thì chỉ theo số đơn vị): đơn vị margin thường là
	// dòng thường, nhưng phân mảnh ảo của dòng siêu dài có thể tới MaxUnitBytes, vài cái là nuốt hết ngân sách đầu vào: ngữ cảnh
	// chỉ là thông tin tham khảo, không đáng cái giá đó.
	lo, budget := owned[0], ctxBudget
	for lo > 0 && owned[0]-lo < contextMargin {
		if n := len(units[lo-1].Text); ctxBudget > 0 {
			if n > budget {
				break
			}
			budget -= n
		}
		lo--
	}
	hi, budget := owned[1], ctxBudget
	for hi < len(units) && hi-owned[1] < contextMargin {
		if n := len(units[hi].Text); ctxBudget > 0 {
			if n > budget {
				break
			}
			budget -= n
		}
		hi++
	}
	type projUnit struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	proj := struct {
		OwnedStart   string     `json:"owned_start"`
		OwnedEnd     string     `json:"owned_end"`
		Units        []projUnit `json:"units"`
		UserGuidance string     `json:"user_guidance,omitempty"`
	}{
		OwnedStart:   units[owned[0]].ID,
		OwnedEnd:     units[owned[1]-1].ID,
		UserGuidance: guidance,
	}
	ids := make(map[string]bool, hi-lo)
	for i := lo; i < hi; i++ {
		proj.Units = append(proj.Units, projUnit{ID: units[i].ID, Text: units[i].Text})
		ids[units[i].ID] = true
	}
	data, _ := json.MarshalIndent(proj, "", "  ")
	return string(data), ids
}

// segmentInputDigest bao các đầu vào ngữ nghĩa mà hành động phân đoạn thực sự tiêu thụ: nguồn chuẩn hóa, chỉ dẫn người dùng, phiên bản prompt (RFC §6.3).
func segmentInputDigest(normalizedDigest, guidance, promptVersion string) string {
	return Digest([]byte(strings.Join([]string{"segment", promptVersion, normalizedDigest, guidance}, "\x00")))
}

// segmentChunkPath / segmentChunkDigest: đường dẫn và danh tính artifact của cache ranh giới cấp khối.
// Danh tính ràng buộc danh tính phân tách (nguồn+chỉ dẫn+phiên bản prompt) và phạm vi đơn vị owned của khối: thượng nguồn đổi gì cũng làm cache tự mất khớp.
func segmentChunkPath(owned [2]int) string {
	return fmt.Sprintf("%s/chunk-%06d-%06d.json", dirSegmentChunks, owned[0], owned[1])
}

func segmentChunkDigest(identity, loID, hiID string) string {
	return Digest([]byte(strings.Join([]string{"segment-chunk", identity, loID, hiID}, "\x00")))
}

// Segment phân tách ngữ nghĩa toàn bộ văn bản chuẩn hóa: gọi mô hình theo từng khoảng owned để nhận diện ranh giới, rồi kiểm tra phủ toàn văn.
// contextMargin là số đơn vị ngữ cảnh, chunkBytes là ngân sách byte của khoảng owned, maxTokens là ngân sách đầu ra mỗi lần gọi.
// w khác rỗng thì lưu cache ranh giới theo từng khối (identity = segmentInputDigest): một khối có thể vài phút, khối nào thất bại
// cũng không nên trả lại cho các khối đã xong: cùng triết lý với analyze từng chương, synthesize từng khoảng; trước đây phân tách là
// giai đoạn tốn kém duy nhất không lưu bền trong giai đoạn, lỗi một chỗ là làm lại từ đầu.
func Segment(ctx context.Context, m callModel, systemPrompt string, normalized []byte, units []SourceUnit, guidance string, chunkBytes, contextMargin, maxTokens int, prof callProfile, w *Workspace, identity string) (*Segmentation, error) {
	chunks := planChunks(units, planningBudget(chunkBytes, systemPrompt, guidance))
	unitByID := make(map[string]SourceUnit, len(units))
	for _, u := range units {
		unitByID[u.ID] = u
	}
	var decisions []BoundaryDecision
	// chunk xử lý một khoảng owned: trúng cache thì không gọi; đầu ra bị cắt do độ dài mà khoảng còn chia được thì chia đôi
	// thử lại đệ quy (nhiều chương ngắn thì JSON ranh giới vượt đầu ra nhìn thấy, cùng triết lý thu nhỏ lô của analyze): nửa khối có
	// đường dẫn cache riêng, thành quả thử lại không bị tính lại; đến cấp đơn vị vẫn bị cắt mới là thiếu dung lượng thật.
	var chunk func(owned [2]int, cur, total int) ([]BoundaryDecision, error)
	chunk = func(owned [2]int, cur, total int) ([]BoundaryDecision, error) {
		lo, hi := units[owned[0]], units[owned[1]-1]
		rel, want := segmentChunkPath(owned), segmentChunkDigest(identity, lo.ID, hi.ID)
		if w != nil {
			if art, err := readArtifact[boundaryBatch](w, rel); err == nil && art.InputDigest == want {
				return art.Payload.Boundaries, nil
			}
		}
		// Một lần gọi mô hình cho một khối có thể vài phút, hiển thị tiến triển từng khối + số ranh giới cộng dồn để bảng không im lặng như bị treo.
		prof.step(cur, total, "Phân tách khối %d/%d (%s..%s), đã nhận diện %d ranh giới...",
			cur, total, lo.ID, hi.ID, len(decisions))
		// Giới hạn byte vùng ngữ cảnh lấy chunkBytes/8 nhưng không dưới 4096: thứ cần chặn là phân mảnh ảo của dòng siêu dài
		// (một mảnh có thể tới MaxUnitBytes) nuốt ngân sách đầu vào, còn chi phí margin của dòng thường vốn vô hại.
		payload, projIDs := buildProjection(units, owned, contextMargin, max(chunkBytes/8, 4096), guidance)
		ownedIDs := make(map[string]bool, owned[1]-owned[0])
		for i := owned[0]; i < owned[1]; i++ {
			ownedIDs[units[i].ID] = true
		}
		v := chunkValidator{projIDs: projIDs, ownedIDs: ownedIDs, unitByID: unitByID,
			normalized: normalized, coverStart: owned[0] == 0}
		batch, err := callStructured[boundaryBatch](ctx, m, segmentContract, systemPrompt, payload, maxTokens, prof, func(b *boundaryBatch) error {
			return v.validate(b.Boundaries)
		})
		if err != nil {
			var tr *errTruncated
			if errors.As(err, &tr) && owned[1]-owned[0] > 1 {
				mid := (owned[0] + owned[1]) / 2
				prof.step(0, 0, "Đầu ra ranh giới của khối %s..%s bị cắt (chương quá dày), chia đôi khối rồi thử lại", lo.ID, hi.ID)
				prof.logger().Warn("imp đầu ra phân tách bị cắt, chia đôi khối", "chunk", lo.ID+".."+hi.ID)
				left, lerr := chunk([2]int{owned[0], mid}, cur, total)
				if lerr != nil {
					return nil, lerr
				}
				right, rerr := chunk([2]int{mid, owned[1]}, cur, total)
				if rerr != nil {
					return nil, rerr
				}
				return append(left, right...), nil
			}
			return nil, fmt.Errorf("khoảng phân tách %s..%s: %w", lo.ID, hi.ID, err)
		}
		// Ranh giới ở vùng ngữ cảnh thuộc quyền khối kề (nó sẽ báo lại trong khoảng owned của nó), Go cắt luôn:
		// kỷ luật tọa độ do code thực thi, thử lại ngữ nghĩa chỉ dành cho thất bại ngữ nghĩa thật: hành vi cũ hỏi lại khi vượt biên,
		// mô hình yếu thường đốt hết 3 lần thử làm đổ cả khối (RFC §8.1 "mô hình lo ngữ nghĩa, Go lo tọa độ").
		kept := make([]BoundaryDecision, 0, len(batch.Boundaries))
		for _, bd := range batch.Boundaries {
			if ownedIDs[bd.UnitID] {
				kept = append(kept, bd)
			}
		}
		if n := len(batch.Boundaries) - len(kept); n > 0 {
			// Đây là kỷ luật tọa độ thường lệ chứ không phải bất thường, hiển thị như tiến độ thường: màu cảnh báo sẽ khiến người dùng tưởng có lỗi.
			prof.step(0, 0, "Đã cắt %d ranh giới báo thừa ở vùng ngữ cảnh (khối kề sẽ tự báo, không phải lỗi)", n)
		}
		// Hiển thị lại phán đoán ngữ nghĩa của mô hình (các tiêu đề nhận diện được), để người dùng thấy mô hình đọc hiểu gì chứ không chỉ con số máy móc.
		if len(kept) > 0 {
			prof.step(0, 0, "Mô hình nhận diện: %s", previewBoundaries(kept))
		}
		if w != nil {
			if err := writeArtifact(w, rel, want, boundaryBatch{Boundaries: kept}); err != nil {
				return nil, fmt.Errorf("lưu khối phân tách %s..%s: %w", lo.ID, hi.ID, err)
			}
		}
		return kept, nil
	}
	for ci, owned := range chunks {
		kept, err := chunk(owned, ci+1, len(chunks))
		if err != nil {
			return nil, err
		}
		decisions = append(decisions, kept...)
	}
	seg, err := resolveSegmentation(normalized, units, decisions)
	if err != nil {
		// Khi hợp nhất bước cuối thất bại thì cache khối hết giá trị: digest luôn khớp khiến chạy lại đọc lại đúng loạt ranh giới đó mà không gọi mô hình,
		// tái hiện tất định cùng thất bại. Xóa cache để đổi lấy cơ hội cho mô hình phân tách lại lần sau; bản chụp quyết định đi qua errSemantic
		// ghi vào failures/ để điều tra. Xóa thất bại phải báo đúng sự thật: nói dối là đã xóa sẽ khiến người dùng chạy lại
		// rồi lại đọc cache hỏng (Debug-First).
		hint := "cache khối đã được xóa, chạy lại sẽ phân tách lại"
		if w != nil {
			if cerr := w.clearDir(dirSegmentChunks); cerr != nil {
				hint = fmt.Sprintf("xóa cache khối thất bại: %v, hãy xóa tay meta/import/segment-chunks/ trước khi chạy lại", cerr)
			}
		}
		raw, _ := json.MarshalIndent(decisions, "", "  ")
		return nil, &errSemantic{Raw: string(raw), Err: fmt.Errorf("hợp nhất phân tách toàn sách thất bại (%s): %w", hint, err)}
	}
	return seg, nil
}

// planningBudget trừ chi phí cấu trúc của request khỏi ngân sách đầu vào: system prompt và chỉ dẫn trừ theo độ dài thực, phần còn lại
// tính 3/4 để bù phần phình do bọc JSON của phần chiếu (id/dấu nháy/escape ≈ 1/3 chính văn): chính văn owned chỉ là một phần của request,
// lập kế hoạch theo trọn ngân sách sẽ vượt ngân sách đầu vào thật khi prompt dài hoặc vùng ngữ cảnh lớn. Sàn chunkBytes/4 ngăn prompt siêu dài
// ép ngân sách thành số âm; chunkBytes<=0 nghĩa là không có ngân sách (một khối), trả nguyên.
func planningBudget(chunkBytes int, systemPrompt, guidance string) int {
	if chunkBytes <= 0 {
		return chunkBytes
	}
	b := (chunkBytes - len(systemPrompt) - len(guidance)) * 3 / 4
	return max(b, chunkBytes/4)
}

// boundaryLabel cho quyết định ranh giới một định danh đọc được: ưu tiên tiêu đề, không có thì lùi về kind@unit_id.
func boundaryLabel(d BoundaryDecision) string {
	if t := strings.TrimSpace(d.Title); t != "" {
		return t
	}
	return d.Kind + "@" + d.UnitID
}

// previewBoundaries nén một loạt quyết định ranh giới thành một dòng xem trước tiêu đề (tối đa 3 + số đếm), để bảng hiển thị.
func previewBoundaries(bs []BoundaryDecision) string {
	titles := make([]string, 0, 3)
	for _, b := range bs {
		titles = append(titles, snippet(boundaryLabel(b), 24))
		if len(titles) == 3 {
			break
		}
	}
	s := strings.Join(titles, " / ")
	if len(bs) > len(titles) {
		s += fmt.Sprintf(" (tổng %d chỗ)", len(bs))
	}
	return s
}

// chunkValidator mang ngữ cảnh kiểm tra lúc gọi của một lần phân tách: unit_id ngoài phần chiếu là bịa; ranh giới vùng owned
// còn phải có kind hợp lệ, anchor phân giải được, không xung đột ngữ nghĩa cùng vị trí; khối đầu phải có ranh giới bao điểm đầu văn bản.
// Các giá trị xấu này nếu không chặn lúc gọi sẽ theo khối vào cache: digest luôn khớp, chạy lại đọc lại đúng dữ liệu xấu đó mà không gọi mô hình,
// thất bại tái hiện tất định (RFC §8.3). Phán đoán ngữ nghĩa (giữ cái nào, mở đầu là gì) trả lại mô hình qua hỏi lại,
// Go không trả lời thay; ranh giới vùng ngữ cảnh chắc chắn bị kỷ luật tọa độ cắt nên không hỏi lại vì chúng.
type chunkValidator struct {
	projIDs, ownedIDs map[string]bool
	unitByID          map[string]SourceUnit
	normalized        []byte
	coverStart        bool // khối đầu: văn bản không rỗng trước điểm bắt đầu phải có ranh giới gán
}

func (v chunkValidator) validate(bs []BoundaryDecision) error {
	seen := make(map[int]BoundaryDecision)
	first := -1
	for _, b := range bs {
		if b.UnitID == "" {
			return fmt.Errorf("ranh giới thiếu unit_id")
		}
		if !v.projIDs[b.UnitID] {
			return fmt.Errorf("unit_id %q của ranh giới không có trong phần chiếu lần này", b.UnitID)
		}
		if !v.ownedIDs[b.UnitID] {
			continue
		}
		switch b.Kind {
		case kindChapter, kindGroup, kindFrontMatter, kindBackMatter:
		default:
			return fmt.Errorf("ranh giới %s kind không hợp lệ: %q (chỉ được chapter/group/front_matter/back_matter)", b.UnitID, b.Kind)
		}
		at, err := resolveBoundaryByte(v.unitByID, b.UnitID, b.Anchor)
		if err != nil {
			return err
		}
		// Hồi chiếu tiêu đề: tiêu đề của chapter/group phải thực sự có trong nguyên văn đơn vị ranh giới (bỏ qua khác biệt khoảng trắng):
		// tiêu đề bịa bị chặn tại đây bằng sự thật (thực tế một nguồn 157 chương có 67 chương là ranh giới mô hình bịa trên đoạn văn tiếp giữa chương +
		// tiêu đề tự đặt). Quyền cân nhắc ngữ nghĩa vẫn thuộc mô hình: nguồn thật sự không có quy ước tiêu đề có thể đặt uncertain để giữ tiêu đề tự khái quát;
		// tiêu đề mô tả của front/back matter rủi ro thấp, không kiểm.
		if (b.Kind == kindChapter || b.Kind == kindGroup) && !b.Uncertain {
			if t := squashSpace(b.Title); t != "" && !strings.Contains(squashSpace(v.unitByID[b.UnitID].Text), t) {
				return fmt.Errorf("không tìm thấy tiêu đề %[2]q của ranh giới %[1]s trong nguyên văn đơn vị đó: nếu đây là phần văn tiếp của chương trước thì đừng đặt ranh giới cho nó (thuộc về ranh giới phía trước, boundaries được phép rỗng); nếu nguồn ở đây đúng là không có dòng tiêu đề và tiêu đề là do bạn khái quát, hãy đặt uncertain=true",
					b.UnitID, snippet(b.Title, 24))
			}
		}
		// Xung đột cùng vị trí (kind/tiêu đề khác) là vấn đề ngữ nghĩa, giữ cái nào không do Go phán; trùng hoàn toàn
		// là dư thừa cơ học, cho qua rồi để resolve khử trùng âm thầm.
		if prev, ok := seen[at]; ok {
			if prev.Kind != b.Kind || boundaryLabel(prev) != boundaryLabel(b) {
				return fmt.Errorf("ranh giới %q và %q rơi vào cùng một vị trí (%s), xung đột ngữ nghĩa, hãy chỉ giữ cái đúng",
					boundaryLabel(prev), boundaryLabel(b), b.UnitID)
			}
		} else {
			seen[at] = b
		}
		if first < 0 || at < first {
			first = at
		}
	}
	if v.coverStart {
		head := first
		if head < 0 {
			head = len(v.normalized) // khối đầu không báo ranh giới owned nào: toàn bộ văn bản mở đầu chưa được gán
		}
		if head > 0 && strings.TrimSpace(string(v.normalized[:head])) != "" {
			return fmt.Errorf("%d byte văn bản mở đầu (%s…) chưa thuộc ranh giới nào, hãy bổ sung ranh giới cho phần đầu văn bản (front_matter/chapter/group)",
				head, snippet(string(v.normalized[:min(head, 48)]), 24))
		}
	}
	return nil
}
