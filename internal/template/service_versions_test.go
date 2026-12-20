package template

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRollbackUsesRevisionIDForDuplicateVersions(t *testing.T) {
	root := t.TempDir()
	repo, err := NewFileRepository(filepath.Join(root, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	write := func(dir, value string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "content.txt"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	live := filepath.Join(root, "demo")
	a, b := filepath.Join(root, "demo.a"), filepath.Join(root, "demo.b")
	write(live, "C")
	write(a, "A")
	write(b, "B")
	item := Installed{
		Manifest: Manifest{ID: "demo", Name: "Demo", Version: "1.0.0"}, Root: live,
		Versions: []Version{
			{Version: "1.0.0", Manifest: Manifest{ID: "demo", Name: "A", Version: "1.0.0"}, Root: a},
			{Version: "1.0.0", Manifest: Manifest{ID: "demo", Name: "B", Version: "1.0.0"}, Root: b},
		},
	}
	if err := repo.Save(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	service := NewService(root, repo)
	versions, err := service.ListVersions(context.Background(), "demo")
	if err != nil || len(versions) != 2 || versions[0].ID == "" || versions[1].ID == "" || versions[0].ID == versions[1].ID {
		t.Fatalf("unexpected revisions: %#v err=%v", versions, err)
	}
	if _, err := service.Rollback(context.Background(), "demo", versions[0].ID); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(live, "content.txt"))
	if err != nil || string(content) != "A" {
		t.Fatalf("live content=%q err=%v", content, err)
	}
	remaining, err := service.ListVersions(context.Background(), "demo")
	if err != nil || len(remaining) != 2 {
		t.Fatalf("remaining revisions=%#v err=%v", remaining, err)
	}
	if remaining[0].ID == versions[0].ID {
		t.Fatal("selected revision remained in history")
	}
	if remaining[1].ID == versions[0].ID {
		t.Fatal("selected revision remained in history")
	}
	if _, err := service.Rollback(context.Background(), "demo", versions[1].ID); err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(filepath.Join(live, "content.txt"))
	if err != nil || string(content) != "B" {
		t.Fatalf("second rollback content=%q err=%v", content, err)
	}
}
