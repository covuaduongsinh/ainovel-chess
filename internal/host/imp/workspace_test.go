package imp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDigestStableAndDistinct(t *testing.T) {
	a := Digest([]byte("Chương 1"))
	if a != Digest([]byte("Chương 1")) {
		t.Fatal("cùng đầu vào mà digest không ổn định")
	}
	if a == Digest([]byte("Chương 2")) {
		t.Fatal("đầu vào khác nhau mà digest giống")
	}
	if len(a) < 8 || a[:7] != "sha256:" {
		t.Fatalf("tiền tố digest không khớp: %s", a)
	}
}

func TestWorkspaceAtomicRoundtrip(t *testing.T) {
	w := &Workspace{dir: t.TempDir()}
	if err := w.writeAtomic("nested/x.txt", []byte("hello")); err != nil {
		t.Fatalf("writeAtomic: %v", err)
	}
	got, err := os.ReadFile(w.path("nested/x.txt"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("đọc lại không khớp: %q %v", got, err)
	}
}

func TestArtifactRoundtripPreservesIdentity(t *testing.T) {
	w := &Workspace{dir: t.TempDir()}
	type payload struct {
		N int `json:"n"`
	}
	if err := writeArtifact(w, "seg.json", "sha256:abc", payload{N: 7}); err != nil {
		t.Fatalf("writeArtifact: %v", err)
	}
	a, err := readArtifact[payload](w, "seg.json")
	if err != nil {
		t.Fatalf("readArtifact: %v", err)
	}
	if a.InputDigest != "sha256:abc" || a.Payload.N != 7 || a.SchemaVersion != workspaceSchemaVersion {
		t.Fatalf("danh tính không được giữ: %+v", a)
	}
}

func TestReadArtifactRejectsSchemaMismatch(t *testing.T) {
	w := &Workspace{dir: t.TempDir()}
	// Ghi trực tiếp một artifact có phiên bản schema không khớp.
	raw := Artifact[string]{SchemaVersion: 999, InputDigest: "sha256:x", Payload: "y"}
	if err := w.writeJSON("seg.json", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := readArtifact[string](w, "seg.json"); err == nil {
		t.Fatal("phiên bản schema không khớp phải bị từ chối")
	}
}

func TestCreateWorkspacePublishesAtomically(t *testing.T) {
	book := t.TempDir()
	norm := []byte("Chương 1\nNội dung\n")
	m := Manifest{
		Version:          workspaceSchemaVersion,
		SourceName:       "book.txt",
		NormalizedSHA256: Digest(norm),
		Encoding:         encodingUTF8,
	}
	ws, err := createWorkspace(book, m, Intent{Version: workspaceSchemaVersion}, norm)
	if err != nil {
		t.Fatalf("createWorkspace: %v", err)
	}
	if !ws.Active() {
		t.Fatal("sau khi phát hành workspace phải đang hoạt động")
	}
	for _, f := range []string{fileManifest, fileIntent, fileSource} {
		if !ws.has(f) {
			t.Fatalf("thiếu artifact %s", f)
		}
	}
	// createWorkspace thành công thì không được rò thư mục tạm khởi tạo dở (meta/import.init-*).
	if dirs, _ := filepath.Glob(filepath.Join(book, "meta", "import.init-*")); len(dirs) != 0 {
		t.Fatalf("phát hành thành công không được còn thư mục init: %v", dirs)
	}
	// Tạo lại phải thất bại vì đã tồn tại.
	if _, err := createWorkspace(book, m, Intent{}, norm); err == nil {
		t.Fatal("đã có workspace đang hoạt động thì tạo lại phải thất bại")
	}
}

func TestCreateWorkspaceRejectsInconsistentSnapshot(t *testing.T) {
	book := t.TempDir()
	m := Manifest{Version: workspaceSchemaVersion, NormalizedSHA256: Digest([]byte("A"))}
	// digest khai trong manifest khác với normalized thực ghi → kiểm tra trước phát hành phải chặn.
	if _, err := createWorkspace(book, m, Intent{}, []byte("B")); err == nil {
		t.Fatal("bản chụp nguồn và digest manifest không khớp thì phải từ chối phát hành")
	}
	if _, err := os.Stat(filepath.Join(book, "meta", "import")); !os.IsNotExist(err) {
		t.Fatal("phát hành thất bại thì không được để lại workspace đang hoạt động")
	}
}
