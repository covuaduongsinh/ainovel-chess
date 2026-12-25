package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain"
	"github.com/voocel/ainovel-cli/internal/llmcontract"
	"github.com/voocel/ainovel-cli/internal/store"
)

func completeShortFoundation(t *testing.T) *store.Store {
	t.Helper()
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(1); err != nil {
		t.Fatal(err)
	}
	if err := s.Book.Save(domain.BookMetadata{Title: "Kiểm thử rà soát", Synopsis: "Lâm Chu tìm đường sống trong thành giới nghiêm."}); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SavePremise("# Kiểm thử rà soát\n\n## Mục tiêu nhân vật chính\nLâm Chu cầu sinh"); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SaveOutline([]domain.OutlineEntry{{Chapter: 1, Title: "Cầu sinh", CoreEvent: "Lâm Chu thoát hiểm"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Characters.Save([]domain.Character{{Name: "Lâm Chu", Role: "nhan vat", Description: "người cầu sinh"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.World.SaveWorldRules([]domain.WorldRule{{Category: "society", Rule: "Cổng thành giới nghiêm", Boundary: "đóng khi trời tối"}}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAuditFoundationControlsWritingTransition(t *testing.T) {
	s := completeShortFoundation(t)
	tool := NewAuditFoundationTool(s)
	if !tool.StrictSchema() {
		t.Fatal("audit_foundation must use strict schema")
	}
	if err := llmcontract.ValidateStrictReady(tool.Schema()); err != nil {
		t.Fatalf("audit_foundation schema is not strict-ready: %v", err)
	}
	missing, err := s.FoundationMissing()
	if err != nil || len(missing) != 1 || missing[0] != "foundation_audit" {
		t.Fatalf("expected only foundation_audit, got %v, err=%v", missing, err)
	}
	fingerprint, err := s.FoundationFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	failed, _ := json.Marshal(map[string]any{
		"fingerprint": fingerprint,
		"ready":       false,
		"summary":     "tên nhân vật không khớp",
		"issues": []map[string]any{{
			"artifact": "characters", "description": "nhân vật không khớp", "evidence": "tiền đề là Lâm Chu, bảng nhân vật là người khác", "suggestion": "thống nhất nhân vật",
		}},
	})
	if _, err := tool.Execute(context.Background(), failed); err != nil {
		t.Fatalf("failed audit should persist guidance: %v", err)
	}
	if p, _ := s.Progress.Load(); p.Phase == domain.PhaseWriting {
		t.Fatal("failed audit must not enter writing")
	}

	passed, _ := json.Marshal(map[string]any{
		"fingerprint": fingerprint,
		"ready":       true,
		"summary":     "thiết lập nền tảng nhất quán",
		"issues":      []any{},
	})
	if _, err := tool.Execute(context.Background(), passed); err != nil {
		t.Fatalf("passed audit: %v", err)
	}
	if p, _ := s.Progress.Load(); p.Phase != domain.PhaseWriting {
		t.Fatalf("passed audit must enter writing, got %s", p.Phase)
	}
}

func TestSaveFoundationWaitsForSemanticAudit(t *testing.T) {
	s := store.NewStore(t.TempDir())
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	if err := s.Progress.Init(1); err != nil {
		t.Fatal(err)
	}
	if err := s.Book.Save(domain.BookMetadata{Title: "Sách kiểm thử", Synopsis: "Lâm Chu mạo hiểm vào thành giới nghiêm."}); err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SavePremise("# test"); err != nil {
		t.Fatal(err)
	}
	if err := s.Characters.Save([]domain.Character{{Name: "Lâm Chu", Role: "nhan vat"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.World.SaveWorldRules([]domain.WorldRule{{Category: "society", Rule: "Giới nghiêm", Boundary: "khi trời tối"}}); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{
		"type": "outline", "scale": "short",
		"content": []map[string]any{{"chapter": 1, "title": "Mo dau", "core_event": "Lâm Chu vào thành", "hook": "Giới nghiêm", "scenes": []string{"vào thành"}}},
	})
	result, err := NewSaveFoundationTool(s).Execute(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Ready     bool     `json:"foundation_ready"`
		Remaining []string `json:"remaining"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Ready || len(payload.Remaining) != 1 || payload.Remaining[0] != "foundation_audit" {
		t.Fatalf("save_foundation must wait for audit: %+v", payload)
	}
	if p, _ := s.Progress.Load(); p.Phase == domain.PhaseWriting {
		t.Fatal("save_foundation must not enter writing before audit")
	}
}

func TestAuditFoundationRejectsStaleFingerprint(t *testing.T) {
	s := completeShortFoundation(t)
	fingerprint, err := s.FoundationFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Outline.SavePremise("# Phiên bản đã sửa"); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{
		"fingerprint": fingerprint, "ready": true, "summary": "đạt", "issues": []any{},
	})
	if _, err := NewAuditFoundationTool(s).Execute(context.Background(), args); err == nil || !strings.Contains(err.Error(), "gọi lại novel_context") {
		t.Fatalf("expected stale fingerprint rejection, got %v", err)
	}
}
