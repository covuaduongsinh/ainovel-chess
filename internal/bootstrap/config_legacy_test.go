package bootstrap

import (
	"os"
	"path/filepath"
	"testing"
)

// Cấu hình do bản cũ sinh ra (gồm preset Claude Code) còn khai vai coordinator. Vai này không còn,
// nhưng không được vì thế mà chặn người dùng mở sách: bỏ qua khi nạp, các vai khác giữ nguyên.
func TestLoadConfigFileDropsLegacyCoordinatorRole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	data := `{"provider":"p","model":"m","providers":{"p":{"api_key":"sk-test-123456"}},
	"roles":{"coordinator":{"provider":"p","model":"m"},"writer":{"provider":"p","model":"m"}}}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Roles["coordinator"]; ok {
		t.Fatal("vai coordinator phải được bỏ khi nạp")
	}
	if _, ok := cfg.Roles["writer"]; !ok {
		t.Fatal("các vai khác phải được giữ")
	}
	if err := cfg.ValidateBase(); err != nil {
		t.Fatalf("cấu hình cũ phải dùng được: %v", err)
	}
}
