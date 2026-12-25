package imp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voocel/agentcore"
)

func TestUnitLessNumericNotLexical(t *testing.T) {
	// Thứ tự từ điển sẽ cho L900 > L1000, L1257.2 > L1800; thứ tự số phải ngược lại.
	if !unitLess(SourceUnit{Line: 900}, SourceUnit{Line: 1000}) {
		t.Fatal("L900 phải < L1000 (thứ tự số)")
	}
	if !unitLess(SourceUnit{Line: 1257, Part: 2}, SourceUnit{Line: 1800}) {
		t.Fatal("L1257.2 phải < L1800")
	}
	if !unitLess(SourceUnit{Line: 1257, Part: 1}, SourceUnit{Line: 1257, Part: 2}) {
		t.Fatal("part cùng dòng phải theo thứ tự số")
	}
	if unitLess(SourceUnit{Line: 5}, SourceUnit{Line: 5}) {
		t.Fatal("bằng nhau thì không được less")
	}
}

func TestBuildSourceUnitsRoundtrip(t *testing.T) {
	norm := []byte("Chương 1\nNội dung một\n\nChương 2\nNội dung hai")
	units := buildSourceUnits(norm, 0)
	// Ghép lại: văn bản từng unit + '\n' giữa các dòng phải khôi phục đúng văn bản chuẩn hóa.
	var b strings.Builder
	for i, u := range units {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(u.Text)
		if u.Text != string(norm[u.StartByte:u.EndByte]) {
			t.Fatalf("phạm vi byte của unit %s không khớp văn bản", u.ID)
		}
	}
	if b.String() != string(norm) {
		t.Fatalf("ghép lại không khớp: %q", b.String())
	}
	if units[0].ID != "L1" || units[3].ID != "L4" {
		t.Fatalf("ID không khớp: %s %s", units[0].ID, units[3].ID)
	}
}

func TestBuildSourceUnitsVirtualShard(t *testing.T) {
	// Một dòng vượt xa ngân sách → tách thành nhiều unit ảo, ranh giới nằm ở ranh giới ký tự UTF-8.
	long := strings.Repeat("ữ", 100) // mỗi chữ 3 byte = 300 byte
	units := buildSourceUnits([]byte(long), 30)
	if len(units) < 2 {
		t.Fatalf("dòng vượt ngân sách phải được phân mảnh, được %d", len(units))
	}
	var b strings.Builder
	for _, u := range units {
		if u.Line != 1 || u.Part == 0 {
			t.Fatalf("phân mảnh ảo phải cùng Line, Part>=1: %+v", u)
		}
		b.WriteString(u.Text) // các mảnh cùng một dòng, không có ký tự xuống dòng ngăn cách
	}
	if b.String() != long {
		t.Fatal("ghép phân mảnh ảo bị mất chữ")
	}
}

func TestResolveBoundaryByteAnchor(t *testing.T) {
	units := []SourceUnit{{ID: "L1", Line: 1, StartByte: 0, EndByte: 10, Text: "mở gió nổi mở"}}
	m := map[string]SourceUnit{"L1": units[0]}
	if _, err := resolveBoundaryByte(m, "L1", "gió nổi"); err != nil {
		t.Fatalf("anchor duy nhất phải thành công: %v", err)
	}
	if _, err := resolveBoundaryByte(m, "L1", "mở"); err == nil {
		t.Fatal("anchor trùng lặp phải thất bại")
	}
	if _, err := resolveBoundaryByte(m, "L1", "thiếu"); err == nil {
		t.Fatal("anchor không tồn tại phải thất bại")
	}
	if _, err := resolveBoundaryByte(m, "L9", ""); err == nil {
		t.Fatal("unit không tồn tại phải thất bại")
	}
}

func TestPlanChunksCoversWithoutGap(t *testing.T) {
	units := buildSourceUnits([]byte(strings.Repeat("nội dung dòng\n", 50)), 0)
	chunks := planChunks(units, 40)
	if len(chunks) < 2 {
		t.Fatalf("phải chia nhiều khối, được %d", len(chunks))
	}
	// Không hở, không chồng và phủ đủ.
	if chunks[0][0] != 0 || chunks[len(chunks)-1][1] != len(units) {
		t.Fatal("chưa phủ đủ")
	}
	for i := 1; i < len(chunks); i++ {
		if chunks[i][0] != chunks[i-1][1] {
			t.Fatalf("khối %d không nối tiếp khối trước: %v", i, chunks)
		}
	}
}

func segFixture() ([]byte, []SourceUnit) {
	norm := []byte("Lời tựa\nCảm ơn đã đọc\nChương 1 Gió nổi\nNội dung một\nTập 2\nChương 2 Mây dâng\nNội dung hai")
	return norm, buildSourceUnits(norm, 0)
}

func TestResolveSegmentationHappy(t *testing.T) {
	norm, units := segFixture()
	// L1 lời tựa(front) / L3 chương 1 / L5 tập 2(group) / L6 chương 2
	decisions := []BoundaryDecision{
		{UnitID: "L1", Kind: kindFrontMatter, Title: "Lời tựa"},
		{UnitID: "L3", Kind: kindChapter, Title: "Chương 1 Gió nổi"},
		{UnitID: "L5", Kind: kindGroup, Title: "Tập 2"},
		{UnitID: "L6", Kind: kindChapter, Title: "Chương 2 Mây dâng"},
	}
	seg, err := resolveSegmentation(norm, units, decisions)
	if err != nil {
		t.Fatalf("kiểm tra độ phủ phải qua: %v", err)
	}
	if len(seg.Chapters) != 2 {
		t.Fatalf("số chương phải là 2 (group không tính), được %d", len(seg.Chapters))
	}
	if seg.Chapters[0].Number != 1 || seg.Chapters[1].Number != 2 {
		t.Fatal("số chương phải liên tục")
	}
	if !strings.Contains(seg.Content(norm, 0), "Nội dung một") {
		t.Fatalf("chính văn chương một không khớp: %q", seg.Content(norm, 0))
	}
	// Phủ: đoạn đầu (front_matter) bắt đầu từ 0, chương cuối phủ tới hết văn bản.
	if len(seg.Matter) == 0 || seg.Matter[0].Kind != kindFrontMatter || seg.Matter[0].Start != 0 {
		t.Fatalf("đoạn đầu phải là front_matter bắt đầu từ 0: %+v", seg.Matter)
	}
	if seg.Chapters[len(seg.Chapters)-1].End != len(norm) {
		t.Fatal("chương cuối phải phủ tới hết văn bản")
	}
}

func TestResolveSegmentationRejections(t *testing.T) {
	norm, units := segFixture()
	cases := []struct {
		name string
		ds   []BoundaryDecision
	}{
		{"không có chương", []BoundaryDecision{
			{UnitID: "L1", Kind: kindFrontMatter},
		}},
		{"kind không hợp lệ", []BoundaryDecision{
			{UnitID: "L1", Kind: "verse"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := resolveSegmentation(norm, units, c.ds); err == nil {
				t.Fatalf("phải bị từ chối: %s", c.name)
			}
		})
	}
}

// TestResolveSegmentationReordersAndDedups canh kỷ luật tọa độ của phương án bù cuối: thứ tự sai lẻ tẻ trong khối của mô hình được
// khôi phục tất định bằng sắp xếp theo byte (thực tế 319 ranh giới từng đổ vì 1 chỗ đảo, và cache khối khiến thất bại tái hiện tất định);
// trùng cùng byte thì giữ cái xuất hiện trước và ghi Notes cho bản xem trước xác nhận.
func TestResolveSegmentationReordersAndDedups(t *testing.T) {
	norm, units := segFixture()
	seg, err := resolveSegmentation(norm, units, []BoundaryDecision{
		{UnitID: "L3", Kind: kindChapter, Title: "Chương 1 Gió nổi"},
		{UnitID: "L1", Kind: kindChapter, Title: "Mở đầu"}, // sai thứ tự: vị trí nằm trước L3
		{UnitID: "L6", Kind: kindChapter, Title: "Chương 2 Mây dâng"},
		{UnitID: "L6", Kind: kindChapter, Title: "Chương 2 lặp"}, // trùng cùng byte
	})
	if err != nil {
		t.Fatalf("sai thứ tự/trùng lặp phải được sửa tất định thay vì từ chối: %v", err)
	}
	if len(seg.Chapters) != 3 {
		t.Fatalf("phải được 3 chương, được %d: %+v", len(seg.Chapters), seg.Chapters)
	}
	if seg.Chapters[0].Title != "Mở đầu" || seg.Chapters[0].Start != 0 {
		t.Fatalf("sau sắp xếp chương đầu phải là ranh giới đứng trước nhất: %+v", seg.Chapters[0])
	}
	if seg.Chapters[2].Title != "Chương 2 Mây dâng" {
		t.Fatalf("trùng cùng byte phải giữ cái xuất hiện trước: %+v", seg.Chapters[2])
	}
	if len(seg.Notes) != 1 || !strings.Contains(seg.Notes[0], "trùng nhau") {
		t.Fatalf("ranh giới trùng phải được ghi vào Notes: %v", seg.Notes)
	}
}

// TestResolveSegmentationAbsorbsLeadingText canh việc sửa tất định khi bỏ sót điểm đầu: giới thiệu/quảng cáo đầu sách không rỗng
// nếu bị mô hình bỏ sót ranh giới thì không được bác bỏ ở bước cuối: phần bỏ sót đã vào cache khối, bác bỏ sẽ khiến chạy lại tái hiện
// thất bại mà không gọi mô hình. Go bù một front_matter bao [0, first) và ghi Notes cho bản xem trước xác nhận.
func TestResolveSegmentationAbsorbsLeadingText(t *testing.T) {
	norm, units := segFixture()
	// Chỉ báo các chương từ L3: văn bản không rỗng ở L1/L2 không thuộc đâu.
	seg, err := resolveSegmentation(norm, units, []BoundaryDecision{
		{UnitID: "L3", Kind: kindChapter, Title: "Chương 1 Gió nổi"},
		{UnitID: "L6", Kind: kindChapter, Title: "Chương 2 Mây dâng"},
	})
	if err != nil {
		t.Fatalf("văn bản mở đầu chưa gán phải được thu vào front_matter thay vì từ chối: %v", err)
	}
	if len(seg.Matter) != 1 || seg.Matter[0].Kind != kindFrontMatter || seg.Matter[0].Start != 0 {
		t.Fatalf("phải bù một front_matter bắt đầu từ 0: %+v", seg.Matter)
	}
	if len(seg.Chapters) != 2 || seg.Chapters[0].Start == 0 {
		t.Fatalf("chương không được nuốt văn bản đầu: %+v", seg.Chapters)
	}
	if len(seg.Notes) != 1 || !strings.Contains(seg.Notes[0], "không được mô hình gán") {
		t.Fatalf("phải ghi chú để kiểm tra thủ công: %v", seg.Notes)
	}
}

// TestResolveSegmentationNotesDuplicateTitles canh khả năng nhìn thấy chương trùng tên: nguồn có quy ước tiêu đề thì tên chương
// không nên lặp, lặp là tín hiệu tất định của "một chương bị cắt nhầm": chỉ ghi Notes (chặn --yes, hiện ở xem trước) để người
// kiểm tra, có gộp hay không không do Go phán.
func TestResolveSegmentationNotesDuplicateTitles(t *testing.T) {
	norm, units := segFixture()
	seg, err := resolveSegmentation(norm, units, []BoundaryDecision{
		{UnitID: "L1", Kind: kindFrontMatter, Title: "Lời tựa"},
		{UnitID: "L3", Kind: kindChapter, Title: "Chương 1 Gió nổi"},
		{UnitID: "L6", Kind: kindChapter, Title: "Chương1Giónổi"}, // trùng tên (bỏ qua khác biệt khoảng trắng)
	})
	if err != nil {
		t.Fatalf("chương trùng tên phải cho qua và ghi Notes: %v", err)
	}
	if len(seg.Chapters) != 2 {
		t.Fatalf("phải được 2 chương, được %d", len(seg.Chapters))
	}
	if len(seg.Notes) != 1 || !strings.Contains(seg.Notes[0], "trùng tiêu đề") {
		t.Fatalf("phải ghi một ghi chú trùng tên: %v", seg.Notes)
	}
}

// TestChunkValidatorOwnedDiscipline canh độ phủ của kiểm tra lúc gọi: kind không hợp lệ, anchor hỏng, xung đột ngữ nghĩa cùng vị trí
// trong vùng owned, và điểm đầu chưa gán của khối đầu đều phải hỏi lại kèm phản hồi ngay lúc gọi: cho qua là theo khối vào cache,
// đến resolve cuối mới phát hiện thì chạy lại đọc lại đúng dữ liệu xấu mà không gọi mô hình; ranh giới vùng ngữ cảnh chắc chắn bị cắt nên không hỏi lại;
// trùng hoàn toàn cùng vị trí là dư thừa cơ học, cho qua rồi để resolve khử trùng âm thầm.
func TestChunkValidatorOwnedDiscipline(t *testing.T) {
	norm, units := segFixture()
	unitByID := map[string]SourceUnit{}
	proj, owned := map[string]bool{}, map[string]bool{}
	for _, u := range units {
		unitByID[u.ID] = u
		proj[u.ID] = true
	}
	owned["L1"], owned["L2"], owned["L3"] = true, true, true
	v := chunkValidator{projIDs: proj, ownedIDs: owned, unitByID: unitByID, normalized: norm}

	cases := []struct {
		name    string
		bs      []BoundaryDecision
		wantErr bool
	}{
		{"owned kind không hợp lệ", []BoundaryDecision{{UnitID: "L1", Kind: "volume"}}, true},
		{"owned anchor hỏng", []BoundaryDecision{{UnitID: "L3", Kind: kindChapter, Anchor: "anchor không tồn tại"}}, true},
		{"owned anchor hợp lệ", []BoundaryDecision{{UnitID: "L3", Kind: kindChapter, Anchor: "Chương 1"}}, false},
		{"vùng ngữ cảnh kind không hợp lệ không hỏi lại", []BoundaryDecision{{UnitID: "L6", Kind: "volume"}}, false},
		{"ID bịa ngoài phần chiếu", []BoundaryDecision{{UnitID: "L99", Kind: kindChapter}}, true},
		{"xung đột ngữ nghĩa cùng vị trí thì hỏi lại", []BoundaryDecision{
			{UnitID: "L1", Kind: kindChapter, Title: "Lời tựa"},
			{UnitID: "L1", Kind: kindFrontMatter, Title: "Lời tựa"},
		}, true},
		{"trùng hoàn toàn cùng vị trí thì cho qua", []BoundaryDecision{
			{UnitID: "L1", Kind: kindChapter, Title: "Lời tựa"},
			{UnitID: "L1", Kind: kindChapter, Title: "Lời tựa"},
		}, false},
		// Hồi chiếu tiêu đề: tên chương/tập phải thực sự có trong nguyên văn đơn vị ranh giới: tiêu đề bịa của ranh giới ma bị chặn ở đây.
		{"bịa tiêu đề chương thì hỏi lại", []BoundaryDecision{{UnitID: "L2", Kind: kindChapter, Title: "Chương X tôi bịa"}}, true},
		{"tiêu đề tự khái quát đặt uncertain thì cho qua", []BoundaryDecision{{UnitID: "L2", Kind: kindChapter, Title: "Chương X tôi bịa", Uncertain: true}}, false},
		{"hồi chiếu chấp nhận khác biệt khoảng trắng", []BoundaryDecision{{UnitID: "L3", Kind: kindChapter, Title: "Chương1Giónổi"}}, false},
		{"bịa tên tập thì hỏi lại", []BoundaryDecision{{UnitID: "L2", Kind: kindGroup, Title: "Tập 9"}}, true},
		{"tiêu đề mô tả của phần phụ không kiểm", []BoundaryDecision{{UnitID: "L2", Kind: kindFrontMatter, Title: "Dẫn nhập"}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := v.validate(c.bs); (err != nil) != c.wantErr {
				t.Fatalf("wantErr=%v, được %v", c.wantErr, err)
			}
		})
	}

	// Phủ điểm đầu của khối đầu: L1/L2 không rỗng mà không có ranh giới gán → hỏi lại; bổ sung ranh giới điểm đầu thì qua.
	vs := v
	vs.coverStart = true
	if err := vs.validate([]BoundaryDecision{{UnitID: "L3", Kind: kindChapter}}); err == nil {
		t.Fatal("điểm đầu khối đầu chưa gán thì phải hỏi lại")
	}
	if err := vs.validate([]BoundaryDecision{
		{UnitID: "L1", Kind: kindFrontMatter}, {UnitID: "L3", Kind: kindChapter},
	}); err != nil {
		t.Fatalf("điểm đầu đã phủ thì phải qua: %v", err)
	}
	if err := vs.validate(nil); err == nil {
		t.Fatal("khối đầu không có ranh giới nào thì phải hỏi lại (toàn bộ văn bản đầu chưa gán)")
	}
}

// TestSegmentClearsChunksOnResolveFailure canh chốt chặn "cache tái hiện tất định": khi hợp nhất bước cuối thất bại
// thì cache khối hết giá trị (digest luôn khớp, chạy lại đọc lại đúng loạt ranh giới mà không gọi mô hình rồi chết lần nữa), bắt buộc xóa để đổi lấy
// cơ hội cho mô hình phân tách lại lần sau; bản chụp quyết định đi qua errSemantic ghi vào failures/.
func TestSegmentClearsChunksOnResolveFailure(t *testing.T) {
	norm, units := segFixture()
	// Mô hình gắn cả sách thành front_matter: không có chương, Go không sửa tất định được, thất bại ở bước cuối.
	m := &mockModel{responses: []string{boundariesJSON(boundaryFixture("L1", "", kindFrontMatter, "Lời tựa"))}}
	w := &Workspace{dir: t.TempDir()}
	_, err := Segment(context.Background(), m, "sys", norm, units, "", 0, 0, 4096, callProfile{}, w, "id-1")
	if err == nil {
		t.Fatal("không có chương thì phải thất bại ở bước cuối")
	}
	var se *errSemantic
	if !errors.As(err, &se) {
		t.Fatalf("thất bại bước cuối phải là errSemantic (ghi thống nhất vào failures/), được %T", err)
	}
	if _, statErr := os.Stat(filepath.Join(w.dir, dirSegmentChunks)); !os.IsNotExist(statErr) {
		t.Fatalf("sau thất bại bước cuối cache khối phải được xóa: %v", statErr)
	}
}

// mockModel trả lần lượt các phản hồi đặt sẵn, dùng cho test hợp đồng typed-call.
// stops chỉ định stop reason cho từng lần gọi; mặc định dùng stop hoặc StopReasonStop.
type mockModel struct {
	responses []string
	stops     []agentcore.StopReason
	i         int
	stop      agentcore.StopReason
}

func (m *mockModel) Generate(_ context.Context, _ []agentcore.Message, _ []agentcore.ToolSpec, _ ...agentcore.CallOption) (*agentcore.LLMResponse, error) {
	idx := m.i
	r := m.responses[idx%len(m.responses)]
	sr := m.stop
	if idx < len(m.stops) {
		sr = m.stops[idx]
	}
	if sr == "" {
		sr = agentcore.StopReasonStop
	}
	m.i++
	return &agentcore.LLMResponse{Message: agentcore.Message{
		Role:       agentcore.RoleAssistant,
		Content:    []agentcore.ContentBlock{agentcore.TextBlock(r)},
		StopReason: sr,
	}}, nil
}

// TestResolveSegmentationSingleLineChapters canh #9: đoạn một dòng không xuống dòng (tình huống cắt theo anchor) thì cả đoạn là chính văn,
// tiểu thuyết một dòng/nhiều chương trên một dòng không được bị từ chối nhầm vì "chính văn rỗng".
func TestResolveSegmentationSingleLineChapters(t *testing.T) {
	normalized := []byte("Chương 1 truyện Giáp. Chương 2 truyện Ất.") // cả bài một dòng, không xuống dòng
	units := buildSourceUnits(normalized, 0)
	decisions := []BoundaryDecision{
		{UnitID: "L1", Kind: kindChapter, Title: "Chương 1"},                     // không anchor → byte 0
		{UnitID: "L1", Anchor: "Chương 2", Kind: kindChapter, Title: "Chương 2"}, // anchor trong dòng cắt ra chương 2
	}
	seg, err := resolveSegmentation(normalized, units, decisions)
	if err != nil {
		t.Fatalf("một dòng nhiều chương phải được chấp nhận: %v", err)
	}
	if len(seg.Chapters) != 2 {
		t.Fatalf("phải cắt được 2 chương, được %d", len(seg.Chapters))
	}
	if got := seg.Content(normalized, 0); got != "Chương 1 truyện Giáp. " {
		t.Fatalf("phạm vi chính văn chương đầu sai: %q", got)
	}
}

func TestSegmentWithMockModel(t *testing.T) {
	norm, units := segFixture()
	resp := boundariesJSON(
		boundaryFixture("L1", "", kindFrontMatter, "Lời tựa"),
		boundaryFixture("L3", "", kindChapter, "Chương 1 Gió nổi"),
		boundaryFixture("L5", "", kindGroup, "Tập 2"),
		boundaryFixture("L6", "", kindChapter, "Chương 2 Mây dâng"),
	)
	m := &mockModel{responses: []string{resp}}
	seg, err := Segment(context.Background(), m, "sys", norm, units, "", 0, 0, 4096, callProfile{}, nil, "")
	if err != nil {
		t.Fatalf("Segment: %v", err)
	}
	if len(seg.Chapters) != 2 {
		t.Fatalf("phải được 2 chương, được %d", len(seg.Chapters))
	}
}

// TestResolveSegmentationAbsorbsEmptyChapter canh dung lỗi nguồn bẩn: nguồn tiểu thuyết mạng thật hay có tiêu đề giữ chỗ "chương đã khóa/trả phí"
// (có tiêu đề, thiếu chính văn). Loại ranh giới này không được làm thất bại cả lần: bác bỏ ở bước cuối sẽ phí toàn bộ lần gọi mô hình của giai đoạn phân tách;
// đoạn giữ chỗ gộp vào đoạn trước (không mất chữ), ghi vào Notes để bản xem trước xác nhận hiển thị cho người kiểm tra.
func TestResolveSegmentationAbsorbsEmptyChapter(t *testing.T) {
	norm, units := segFixture()
	// Dòng "Tập 2" ở L5 bị mô hình gắn thành tiêu đề chương: span [L5,L6) không có chính văn → gộp vào chương một.
	decisions := []BoundaryDecision{
		{UnitID: "L1", Kind: kindFrontMatter, Title: "Lời tựa"},
		{UnitID: "L3", Kind: kindChapter, Title: "Chương 1 Gió nổi"},
		{UnitID: "L5", Kind: kindChapter, Title: "Chương 5 [Chương này đã khóa]"},
		{UnitID: "L6", Kind: kindChapter, Title: "Chương 2 Mây dâng"},
	}
	seg, err := resolveSegmentation(norm, units, decisions)
	if err != nil {
		t.Fatalf("chương giữ chỗ không chính văn phải được hấp thụ thay vì thất bại cả lần: %v", err)
	}
	if len(seg.Chapters) != 2 {
		t.Fatalf("phải được 2 chương (giữ chỗ gộp vào đoạn trước), được %d", len(seg.Chapters))
	}
	if got := seg.Content(norm, 0); !strings.Contains(got, "Tập 2") {
		t.Fatalf("đoạn giữ chỗ phải gộp vào chương một (không mất văn bản): %q", got)
	}
	if len(seg.Notes) != 1 || !strings.Contains(seg.Notes[0], "đã khóa") {
		t.Fatalf("phải ghi một ghi chú kiểm tra thủ công: %v", seg.Notes)
	}
	// Điểm đầu tiên đã là chương không chính văn: không có đoạn trước để gộp → thành front_matter, cũng không thất bại.
	seg, err = resolveSegmentation(norm, units, []BoundaryDecision{
		{UnitID: "L1", Kind: kindChapter, Title: "Giữ chỗ"}, // [L1,L2) tiêu đề một dòng không chính văn
		{UnitID: "L2", Kind: kindChapter, Title: "Chương 1"},
	})
	if err != nil {
		t.Fatalf("điểm đầu không chính văn phải thành front_matter: %v", err)
	}
	if len(seg.Matter) != 1 || seg.Matter[0].Kind != kindFrontMatter {
		t.Fatalf("điểm đầu không chính văn phải là front_matter: %+v", seg.Matter)
	}
}

// TestSegmentClipsContextBoundaries canh việc Go thực thi kỷ luật tọa độ: ranh giới mô hình trả trong vùng ngữ cảnh
// không kích hoạt hỏi lại ngữ nghĩa (mô hình yếu hay đốt hết 3 lần làm đổ cả khối), code cắt thẳng: ranh giới đó thuộc khối kề,
// khối kề sẽ báo nó trong khoảng owned của mình, giữ lại sẽ gây trùng/sai thứ tự xuyên khối.
func TestSegmentClipsContextBoundaries(t *testing.T) {
	norm, units := segFixture()
	chunks := planChunks(units, planningBudget(70, "sys", "")) // khớp với kế hoạch bên trong Segment
	if len(chunks) < 2 {
		t.Fatalf("fixture phải chia ít nhất 2 khối, được %d", len(chunks))
	}
	// Phản hồi mỗi khối: một ranh giới chương ở đơn vị đầu owned (không tiêu đề thì lùi về firstLine, né kiểm hồi chiếu tiêu đề:
	// ở đây test kỷ luật tọa độ); khối đầu kèm thêm một ranh giới ở đơn vị đầu của khối kế (vùng ngữ cảnh).
	responses := make([]string, len(chunks))
	for ci, owned := range chunks {
		boundaries := []map[string]any{boundaryFixture(units[owned[0]].ID, "", kindChapter, "")}
		if ci == 0 {
			boundaries = append(boundaries, boundaryFixture(units[chunks[1][0]].ID, "", kindChapter, ""))
		}
		responses[ci] = boundariesJSON(boundaries...)
	}
	// Thông báo cắt đi qua hiển thị tiến độ thường (kỷ luật tọa độ thường lệ, không phải cảnh báo: màu warn khiến người dùng tưởng có lỗi).
	var clipNotes int
	prof := callProfile{progress: func(_, _ int, s string) {
		if strings.Contains(s, "Đã cắt") {
			clipNotes++
		}
	}}
	seg, err := Segment(context.Background(), &mockModel{responses: responses}, "sys", norm, units, "", 70, 2, 4096, prof, nil, "")
	if err != nil {
		t.Fatalf("ranh giới vùng ngữ cảnh phải bị cắt thay vì thất bại: %v", err)
	}
	if len(seg.Chapters) != len(chunks) {
		t.Fatalf("phải được %d chương (ranh giới vượt biên không tính lặp), được %d", len(chunks), len(seg.Chapters))
	}
	if clipNotes != 1 {
		t.Fatalf("phải hiển thị 1 thông báo cắt, được %d", clipNotes)
	}
}

// TestSegmentReusesChunkArtifacts canh điểm dừng cấp khối: phân tách lưu cache ranh giới từng khối, chạy lại thì khối khớp digest
// được tái dùng mà không gọi mô hình: phân tách là giai đoạn đắt nhất, khối nào thất bại cũng không nên trả lại cho khối đã xong (cùng triết lý analyze/synthesize).
func TestSegmentReusesChunkArtifacts(t *testing.T) {
	norm, units := segFixture()
	chunks := planChunks(units, planningBudget(40, "sys", "")) // khớp với kế hoạch bên trong Segment
	responses := make([]string, len(chunks))
	for ci, owned := range chunks {
		responses[ci] = boundariesJSON(boundaryFixture(units[owned[0]].ID, "", kindChapter, ""))
	}
	w := &Workspace{dir: t.TempDir()}
	m1 := &mockModel{responses: responses}
	seg1, err := Segment(context.Background(), m1, "sys", norm, units, "", 40, 2, 4096, callProfile{}, w, "id-1")
	if err != nil {
		t.Fatalf("lần chạy đầu: %v", err)
	}
	if m1.i != len(chunks) {
		t.Fatalf("lần chạy đầu phải gọi %d lần, được %d", len(chunks), m1.i)
	}
	m2 := &mockModel{responses: responses}
	seg2, err := Segment(context.Background(), m2, "sys", norm, units, "", 40, 2, 4096, callProfile{}, w, "id-1")
	if err != nil {
		t.Fatalf("chạy lại: %v", err)
	}
	if m2.i != 0 {
		t.Fatalf("khối khớp digest phải tái dùng không gọi mô hình, thực tế gọi %d lần", m2.i)
	}
	if len(seg2.Chapters) != len(seg1.Chapters) {
		t.Fatalf("kết quả tái dùng phải nhất quán: %d != %d", len(seg2.Chapters), len(seg1.Chapters))
	}
	// Danh tính đổi (đổi phiên bản prompt/chỉ dẫn/nguồn) → cache tự mất khớp, làm lại toàn bộ.
	m3 := &mockModel{responses: responses}
	if _, err := Segment(context.Background(), m3, "sys", norm, units, "", 40, 2, 4096, callProfile{}, w, "id-2"); err != nil {
		t.Fatalf("chạy lại khi danh tính đổi: %v", err)
	}
	if m3.i != len(chunks) {
		t.Fatalf("danh tính đổi phải làm lại toàn bộ (%d lần gọi), được %d", len(chunks), m3.i)
	}
}

// TestSegmentShrinksChunkOnTruncation canh vòng ngân sách đầu ra: nhiều chương ngắn khiến JSON ranh giới của một khối
// vượt đầu ra nhìn thấy (stop=length), phải chia đôi khối thử lại thay vì thất bại cả lần: cùng triết lý thu nhỏ lô của analyze.
func TestSegmentShrinksChunkOnTruncation(t *testing.T) {
	norm, units := segFixture() // 7 unit, một khối [0,7), mid=3
	left := boundariesJSON(boundaryFixture("L1", "", kindChapter, ""))
	right := boundariesJSON(boundaryFixture("L6", "", kindChapter, "Chương 2 Mây dâng"))
	m := &mockModel{
		responses: []string{`{"boundaries":[]}`, left, right},
		stops:     []agentcore.StopReason{agentcore.StopReasonLength}, // lần gọi đầu bị cắt, hai nửa khối bình thường
	}
	seg, err := Segment(context.Background(), m, "sys", norm, units, "", 0, 0, 4096, callProfile{}, nil, "")
	if err != nil {
		t.Fatalf("bị cắt phải thu nhỏ khối thử lại thay vì thất bại: %v", err)
	}
	if m.i != 3 {
		t.Fatalf("phải là 1 lần bị cắt + 2 lần gọi nửa khối, được %d", m.i)
	}
	if len(seg.Chapters) != 2 {
		t.Fatalf("kết quả thu nhỏ khối phải phủ đủ (2 chương), được %d", len(seg.Chapters))
	}
}

// TestPlanningBudget canh việc trừ chi phí cấu trúc trong ngân sách kế hoạch phân tách: chính văn owned chỉ là một phần của request.
func TestPlanningBudget(t *testing.T) {
	if got := planningBudget(0, "sys", "g"); got != 0 {
		t.Fatalf("không có ngân sách thì truyền nguyên, được %d", got)
	}
	if got := planningBudget(1000, strings.Repeat("s", 100), strings.Repeat("g", 100)); got != 600 {
		t.Fatalf("(1000-200)*3/4 phải là 600, được %d", got)
	}
	if got := planningBudget(1000, strings.Repeat("s", 2000), ""); got != 250 {
		t.Fatalf("prompt siêu dài phải kích hoạt sàn chunkBytes/4=250, được %d", got)
	}
}

// TestBuildProjectionContextByteCap canh giới hạn byte vùng ngữ cảnh: phân mảnh ảo của dòng siêu dài (một mảnh có thể tới
// MaxUnitBytes) sẽ nuốt ngân sách đầu vào, ngữ cảnh chỉ là thông tin tham khảo, co theo giới hạn byte chứ không nhận hết.
func TestBuildProjectionContextByteCap(t *testing.T) {
	_, units := segFixture()
	if _, ids := buildProjection(units, [2]int{2, 3}, 2, 1, ""); len(ids) != 1 || !ids["L3"] {
		t.Fatalf("giới hạn byte phải cắt đơn vị ngữ cảnh, chỉ còn owned: %v", ids)
	}
	if _, ids := buildProjection(units, [2]int{2, 3}, 2, 0, ""); len(ids) != 5 {
		t.Fatalf("không giới hạn byte thì phải gồm 2 đơn vị ngữ cảnh mỗi phía (tổng 5), được %v", ids)
	}
}

func TestCallStructuredTruncation(t *testing.T) {
	m := &mockModel{responses: []string{`{"boundaries":[]}`}, stop: agentcore.StopReasonLength}
	_, err := callStructured[boundaryBatch](context.Background(), m, segmentContract, "s", "p", 16, callProfile{}, nil)
	var trunc *errTruncated
	if err == nil || !asTruncated(err, &trunc) {
		t.Fatalf("bị cắt do độ dài phải trả *errTruncated, được %v", err)
	}
}

func asTruncated(err error, target **errTruncated) bool {
	t, ok := err.(*errTruncated)
	if ok {
		*target = t
	}
	return ok
}
