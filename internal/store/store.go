package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/errs"
)

// Store là gốc tổng hợp của quản lý trạng thái, giữ tất cả lưu trữ con.
type Store struct {
	dir string

	Progress       *ProgressStore
	Book           *BookStore
	Outline        *OutlineStore
	Drafts         *DraftStore
	Summaries      *SummaryStore
	RunMeta        *RunMetaStore
	UserRules      *UserRulesStore
	Dossier        *DossierStore
	Signals        *SignalStore
	Runtime        *RuntimeStore
	Characters     *CharacterStore
	World          *WorldStore
	Checkpoints    *CheckpointStore
	Sessions       *SessionStore
	Usage          *UsageStore
	Simulation     *SimulationStore
	Decisions      *DecisionStore
	ChapterRecords *ChapterRecordStore
	Revisions      *RevisionStore

	crossMu sync.Mutex // tuần tự hoá việc phối hợp liên miền; không có nghĩa là nhiều tệp có tính nguyên tử giao dịch
}

const (
	LegacyProjectFormatVersion        = 1
	ChapterRecordProjectFormatVersion = 2
	CurrentProjectFormatVersion       = 3
	projectFormatPath                 = "meta/format.json"
)

type projectFormat struct {
	Version int `json:"version"`
}

// NewStore tạo bộ quản lý trạng thái, dir là thư mục gốc đầu ra của tiểu thuyết.
func NewStore(dir string) *Store {
	io := newIO(dir)
	outline := NewOutlineStore(io)
	return &Store{
		dir:            dir,
		Progress:       NewProgressStore(newIO(dir)),
		Book:           NewBookStore(newIO(dir)),
		Outline:        outline,
		Drafts:         NewDraftStore(newIO(dir)),
		Summaries:      NewSummaryStore(newIO(dir), outline),
		RunMeta:        NewRunMetaStore(newIO(dir)),
		UserRules:      NewUserRulesStore(newIO(dir)),
		Dossier:        NewDossierStore(newIO(dir)),
		Signals:        NewSignalStore(newIO(dir)),
		Runtime:        NewRuntimeStore(newIO(dir)),
		Characters:     NewCharacterStore(newIO(dir), outline),
		World:          NewWorldStore(newIO(dir)),
		Checkpoints:    NewCheckpointStore(io),
		Sessions:       NewSessionStore(newIO(dir)),
		Usage:          NewUsageStore(newIO(dir)),
		Simulation:     NewSimulationStore(newIO(dir)),
		Decisions:      NewDecisionStore(newIO(dir)),
		ChapterRecords: NewChapterRecordStore(newIO(dir)),
		Revisions:      NewRevisionStore(newIO(dir)),
	}
}

// Dir trả về thư mục gốc đầu ra.
func (s *Store) Dir() string { return s.dir }

// LoadProjectFormatVersion trả về phiên bản định dạng dữ liệu của thư mục tác phẩm. Tác phẩm cũ không có tệp phiên bản
// được coi là v1, do bước di chuyển khi khởi động nâng cấp thống nhất, mã nghiệp vụ không cần giữ nhánh định dạng cũ.
func (s *Store) LoadProjectFormatVersion() (int, error) {
	var format projectFormat
	if err := s.Progress.io.ReadJSON(projectFormatPath, &format); err != nil {
		if os.IsNotExist(err) {
			return LegacyProjectFormatVersion, nil
		}
		return 0, err
	}
	if format.Version <= 0 {
		return 0, fmt.Errorf("phiên bản định dạng dự án không hợp lệ: %d", format.Version)
	}
	return format.Version, nil
}

// SaveProjectFormatVersion cập nhật nguyên tử phiên bản định dạng dự án sau khi một lần di chuyển hoàn tất toàn bộ.
func (s *Store) SaveProjectFormatVersion(version int) error {
	if version <= 0 {
		return fmt.Errorf("phiên bản định dạng dự án phải lớn hơn 0: %d", version)
	}
	return s.Progress.io.WriteJSON(projectFormatPath, projectFormat{Version: version})
}

// CheckConsistency thực hiện một lần kiểm tra nông ở lớp thực tế, dùng để tạo cảnh báo khi khởi động/khôi phục.
// Chỉ đọc thuần túy: không sửa dữ liệu, chỉ trả về mô tả vấn đề có thể đọc được. Bên gọi quyết định cách hiển thị (log / UI).
// Để tránh tốn IO khi quét toàn bộ thư mục, chỉ kiểm tra các điểm then chốt của Progress:
//   - Chương đã hoàn thành cuối cùng phải có bản cuối trong chapters/
//   - Ở chế độ Layered, Volume/Arc hiện tại phải tìm được trong layered_outline
func (s *Store) CheckConsistency() []string {
	var warnings []string
	progress, err := s.Progress.Load()
	if err != nil {
		return append(warnings, fmt.Sprintf("đọc progress thất bại: %v", err))
	}
	if progress == nil {
		return warnings
	}
	if n := len(progress.CompletedChapters); n > 0 {
		lastCh := progress.CompletedChapters[n-1]
		if text, err := s.Drafts.LoadChapterText(lastCh); err != nil {
			warnings = append(warnings, fmt.Sprintf("đọc bản cuối chương %d thất bại: %v", lastCh, err))
		} else if text == "" {
			warnings = append(warnings, fmt.Sprintf("progress đánh dấu chương %d đã hoàn thành, nhưng chapters/%02d.md không tồn tại hoặc rỗng", lastCh, lastCh))
		}
	}
	if progress.Layered && progress.CurrentVolume > 0 && progress.CurrentArc > 0 {
		volumes, err := s.Outline.LoadLayeredOutline()
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("đọc dàn ý phân tầng thất bại: %v", err))
		} else if len(volumes) > 0 {
			found := false
			for _, v := range volumes {
				if v.Index != progress.CurrentVolume {
					continue
				}
				for _, a := range v.Arcs {
					if a.Index == progress.CurrentArc {
						found = true
						break
					}
				}
				break
			}
			if !found {
				warnings = append(warnings, fmt.Sprintf("progress hiện tại V%d A%d không tìm thấy mục tương ứng trong dàn ý phân tầng", progress.CurrentVolume, progress.CurrentArc))
			}
		}
	}
	return warnings
}

// FoundationMissing trả về thông tin tác phẩm và thiết lập nền tảng còn thiếu trong quy hoạch ban đầu, theo thứ tự ổn định.
// Chế độ trường thiên (đã có layered_outline) yêu cầu thêm compass. Đọc thất bại phải trả nguyên trạng, không được
// coi tạo phẩm hỏng hoặc không có quyền đọc là "chưa tạo", nếu không caller có thể ghi đè dữ liệu thật.
func (s *Store) FoundationMissing() ([]string, error) {
	var missing []string
	book, err := s.Book.Load()
	if err != nil {
		return nil, fmt.Errorf("load book metadata: %w", err)
	}
	if book == nil {
		missing = append(missing, "book")
	}
	premise, err := s.Outline.LoadPremise()
	if err != nil {
		return nil, fmt.Errorf("load premise: %w", err)
	}
	if premise == "" {
		missing = append(missing, "premise")
	}
	outline, err := s.Outline.LoadOutline()
	if err != nil {
		return nil, fmt.Errorf("load outline: %w", err)
	}
	if len(outline) == 0 {
		missing = append(missing, "outline")
	}
	characters, err := s.Characters.Load()
	if err != nil {
		return nil, fmt.Errorf("load characters: %w", err)
	}
	if len(characters) == 0 {
		missing = append(missing, "characters")
	}
	rules, err := s.World.LoadWorldRules()
	if err != nil {
		return nil, fmt.Errorf("load world rules: %w", err)
	}
	if len(rules) == 0 {
		missing = append(missing, "world_rules")
	}
	layered, err := s.Outline.LoadLayeredOutline()
	if err != nil {
		return nil, fmt.Errorf("load layered outline: %w", err)
	}
	if len(layered) > 0 {
		compass, err := s.Outline.LoadCompass()
		if err != nil {
			return nil, fmt.Errorf("load compass: %w", err)
		}
		if compass == nil {
			missing = append(missing, "compass")
		}
	}
	// Sách mới chỉ được từ hoạch định sang viết sau khi mô hình rà soát ngữ nghĩa tường minh các tạo phẩm đã ghi đĩa.
	// PhaseWriting/Complete đại diện sách cũ hoặc sách mới đã rà soát, giữ tương thích dự án lịch sử; việc rà soát bản thân
	// là một hành động chứ không phải thiếu tệp, nên chỉ thêm vào khi các tạo phẩm khác đã đủ.
	if len(missing) == 0 {
		progress, err := s.Progress.Load()
		if err != nil {
			return nil, fmt.Errorf("load progress: %w", err)
		}
		if progress == nil || (progress.Phase != domain.PhaseWriting && progress.Phase != domain.PhaseComplete) {
			missing = append(missing, "foundation_audit")
		}
	}
	return missing, nil
}

// FoundationFingerprint trả về dấu vân tay nội dung của tạo phẩm thiết định nền tảng hiện tại. Architect phải gửi trả
// nguyên giá trị đọc từ novel_context cho công cụ rà soát, bảo đảm kết luận nhắm đúng phiên bản đã ghi đĩa,
// không phải nội dung trong phiên chưa lưu hoặc đã lỗi thời.
func (s *Store) FoundationFingerprint() (string, error) {
	files := []string{"meta/book.json", "premise.md", "outline.json", "characters.json", "world_rules.json"}
	layered, err := s.Outline.LoadLayeredOutline()
	if err != nil {
		return "", fmt.Errorf("load layered outline: %w", err)
	}
	if len(layered) > 0 {
		files = append(files, "layered_outline.json", "meta/compass.json")
	}

	h := sha256.New()
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(s.dir, filepath.FromSlash(rel)))
		if err != nil {
			return "", fmt.Errorf("read %s: %w", rel, err)
		}
		_, _ = h.Write([]byte(rel))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Init tạo cấu trúc thư mục con cần thiết.
func (s *Store) Init() error {
	if err := s.Checkpoints.InitError(); err != nil {
		return fmt.Errorf("load checkpoints: %w", err)
	}
	return s.Progress.io.EnsureDirs([]string{
		"chapters", "summaries", "drafts", "reviews", "meta", "meta/chapter_records", "meta/runtime", "meta/runtime/tasks", "meta/sessions", "meta/sessions/agents",
	})
}

// ── Phương thức phối hợp liên miền ──

// ArcPosition là vị trí tập-cung xác định theo thứ tự câu chuyện của dàn ý phân tầng.
type ArcPosition struct {
	Volume int
	Arc    int
}

// ExpandNextArc mở rộng cung kế tiếp sau cung đã hoàn thành hiện tại (Outline + Progress liên động).
// Đích được xác định chung bởi tiến độ đã ghi đĩa và dàn ý, mô hình chỉ lo phần nội dung sáng tác.
func (s *Store) ExpandNextArc(expansion domain.ArcExpansion) (ArcPosition, error) {
	s.crossMu.Lock()
	defer s.crossMu.Unlock()

	s.Outline.io.mu.Lock()
	defer s.Outline.io.mu.Unlock()

	var volumes []domain.VolumeOutline
	if err := s.Outline.io.ReadJSONUnlocked("layered_outline.json", &volumes); err != nil {
		return ArcPosition{}, fmt.Errorf("load layered_outline: %w", err)
	}
	repairMissingLayeredIndexes(volumes)

	s.Progress.io.mu.Lock()
	defer s.Progress.io.mu.Unlock()

	p, err := s.Progress.loadUnlocked()
	if err != nil {
		return ArcPosition{}, err
	}
	if p == nil {
		return ArcPosition{}, fmt.Errorf("progress chưa được khởi tạo: %w", errs.ErrToolPrecondition)
	}
	boundary := checkArcBoundary(volumes, p.LatestCompleted())
	if boundary == nil || !boundary.IsArcEnd || boundary.nextVolumePos < 0 {
		return ArcPosition{}, fmt.Errorf("tiến độ hiện tại không ở cuối cung, không có cung kế để mở rộng: %w", errs.ErrToolPrecondition)
	}
	position := ArcPosition{Volume: boundary.NextVolume, Arc: boundary.NextArc}
	volumes, err = s.Outline.expandArcAtUnlocked(volumes, boundary.nextVolumePos, boundary.nextArcPos, expansion)
	if err != nil {
		return ArcPosition{}, err
	}
	p.TotalChapters = domain.EstimatedChapterCapacity(volumes)
	if err := s.Progress.saveUnlocked(p); err != nil {
		return ArcPosition{}, err
	}
	return position, nil
}

// AppendVolume thêm tập mới vào cuối dàn ý phân tầng (Outline + Progress liên động).
func (s *Store) AppendVolume(vol domain.VolumeOutline) (domain.VolumeOutline, error) {
	s.crossMu.Lock()
	defer s.crossMu.Unlock()

	s.Outline.io.mu.Lock()
	defer s.Outline.io.mu.Unlock()

	volumes, saved, err := s.Outline.appendVolumeUnlocked(vol)
	if err != nil {
		return domain.VolumeOutline{}, err
	}

	s.Progress.io.mu.Lock()
	defer s.Progress.io.mu.Unlock()

	p, err := s.Progress.loadUnlocked()
	if err != nil {
		return domain.VolumeOutline{}, err
	}
	if p == nil {
		p = &domain.Progress{}
	}
	p.TotalChapters = domain.EstimatedChapterCapacity(volumes)
	if err := s.Progress.saveUnlocked(p); err != nil {
		return domain.VolumeOutline{}, err
	}
	return saved, nil
}

// ReviseOutline thay phần đuôi kế hoạch chưa diễn ra tính từ fromChapter.
// Dàn ý phẳng thay phần đuôi cả sách; dàn ý phân tầng chỉ thay phần đuôi của cung chứa chương đích. Định nghĩa này khiến
// phát lại cùng một payload cho cùng kết quả, đồng thời tránh phải liệt kê thao tác kiểu JSON Patch hay insert/delete.
func (s *Store) ReviseOutline(fromChapter int, replacement []domain.OutlineEntry) (int, error) {
	if fromChapter <= 0 {
		return 0, fmt.Errorf("from_chapter must be > 0: %w", errs.ErrToolArgs)
	}

	s.crossMu.Lock()
	defer s.crossMu.Unlock()

	s.Outline.io.mu.Lock()
	defer s.Outline.io.mu.Unlock()
	s.Progress.io.mu.Lock()
	defer s.Progress.io.mu.Unlock()

	p, err := s.Progress.loadUnlocked()
	if err != nil {
		return 0, fmt.Errorf("load progress: %w: %w", errs.ErrStoreRead, err)
	}
	if p == nil {
		return 0, fmt.Errorf("progress chưa được khởi tạo: %w", errs.ErrToolPrecondition)
	}
	if p.Phase == domain.PhaseComplete {
		return 0, fmt.Errorf("toàn sách đã hoàn tất, không được sửa dàn ý: %w", errs.ErrToolPrecondition)
	}
	protected := p.InProgressChapter
	if latest := p.LatestCompleted(); latest > protected {
		protected = latest
	}
	if fromChapter <= protected {
		return 0, fmt.Errorf("chương %d đã hoàn thành hoặc đang viết; việc sửa dàn ý phải bắt đầu sau chương %d: %w",
			fromChapter, protected, errs.ErrToolPrecondition)
	}

	if p.Layered {
		volumes, err := s.Outline.reviseLayeredTailUnlocked(fromChapter, replacement)
		if err != nil {
			return 0, err
		}
		p.TotalChapters = domain.EstimatedChapterCapacity(volumes)
		if err := s.Progress.saveUnlocked(p); err != nil {
			return 0, fmt.Errorf("save progress: %w: %w", errs.ErrStoreWrite, err)
		}
		return p.TotalChapters, nil
	}

	outline, err := s.Outline.reviseFlatTailUnlocked(fromChapter, replacement)
	if err != nil {
		return 0, err
	}
	p.TotalChapters = len(outline)
	if err := s.Progress.saveUnlocked(p); err != nil {
		return 0, fmt.Errorf("save progress: %w: %w", errs.ErrStoreWrite, err)
	}
	return p.TotalChapters, nil
}

// ClearHandledSteer xóa PendingSteer và đặt lại trạng thái FlowSteering bản cũ.
// Hai tệp không thể tạo thành giao dịch hệ tệp, nên ghi Progress (lặp lại được) trước, cuối cùng mới xóa ý định khôi phục;
// bất kỳ bước nào thất bại cũng còn giữ PendingSteer, lần Resume kế tiếp phát lại an toàn.
func (s *Store) ClearHandledSteer() error {
	s.crossMu.Lock()
	defer s.crossMu.Unlock()

	s.RunMeta.io.mu.Lock()
	defer s.RunMeta.io.mu.Unlock()
	s.Progress.io.mu.Lock()
	defer s.Progress.io.mu.Unlock()

	meta, err := s.RunMeta.loadUnlocked()
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	p, err := s.Progress.loadUnlocked()
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if p != nil && p.Flow == domain.FlowSteering {
		if err := domain.ValidateFlowTransition(p.Flow, domain.FlowWriting); err != nil {
			return err
		}
		p.Flow = domain.FlowWriting
		if err := s.Progress.saveUnlocked(p); err != nil {
			return err
		}
	}
	if meta != nil && meta.PendingSteer != "" {
		meta.PendingSteer = ""
		if err := s.RunMeta.saveUnlocked(*meta); err != nil {
			return err
		}
	}
	return nil
}
