package managedserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"easybot/internal/model"
)

func TestServerFilesListReadWrite(t *testing.T) {
	ctx := context.Background()
	m, _, root := newModuleTestManager(t, "paper")
	serverDir := filepath.Join(root, "server")
	if err := os.MkdirAll(filepath.Join(serverDir, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverDir, "server.properties"), []byte("motd=hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverDir, "config", "settings.yml"), []byte("enabled: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverDir, "world.bin"), []byte{0, 1, 2, 3}, 0600); err != nil {
		t.Fatal(err)
	}
	// 列表返回根目录，目录排在文件前，路径使用 / 分隔。
	list, err := m.ListServerFiles(ctx, "srv", "")
	if err != nil {
		t.Fatal(err)
	}
	if list.Path != "" || len(list.Entries) != 3 {
		t.Fatalf("root list = %+v", list)
	}
	if !list.Entries[0].IsDir || list.Entries[0].Name != "config" || list.Entries[0].Path != "config" {
		t.Fatalf("first entry = %+v", list.Entries[0])
	}
	sub, err := m.ListServerFiles(ctx, "srv", "config")
	if err != nil || len(sub.Entries) != 1 || sub.Entries[0].Path != "config/settings.yml" || sub.Entries[0].IsDir {
		t.Fatalf("config list = %+v err=%v", sub, err)
	}
	// 读取文本配置文件。
	file, err := m.ReadServerFile(ctx, "srv", "config/settings.yml")
	if err != nil || file.Content != "enabled: true\n" || file.Size != int64(len("enabled: true\n")) || file.Path != "config/settings.yml" {
		t.Fatalf("read = %+v err=%v", file, err)
	}
	if _, err := m.ReadServerFile(ctx, "srv", "world.bin"); err == nil {
		t.Fatal("binary extension accepted for editing")
	}
	if _, err := m.ReadServerFile(ctx, "srv", "config"); err == nil {
		t.Fatal("directory accepted as file")
	}
	// 写入已有文件。
	updated, err := m.WriteServerFile(ctx, "srv", "server.properties", "motd=world\n")
	if err != nil || updated.Content != "motd=world\n" {
		t.Fatalf("write existing = %+v err=%v", updated, err)
	}
	data, err := os.ReadFile(filepath.Join(serverDir, "server.properties"))
	if err != nil || string(data) != "motd=world\n" {
		t.Fatalf("persisted = %q err=%v", data, err)
	}
	// 新建文本配置文件。
	if _, err := m.WriteServerFile(ctx, "srv", "config/new.yml", "a: 1\n"); err != nil {
		t.Fatalf("write new: %v", err)
	}
	if got, err := m.ReadServerFile(ctx, "srv", "config/new.yml"); err != nil || got.Content != "a: 1\n" {
		t.Fatalf("read new = %+v err=%v", got, err)
	}
	if _, err := m.WriteServerFile(ctx, "srv", "server.jar", "x"); err == nil {
		t.Fatal("jar extension accepted for editing")
	}
	if _, err := m.WriteServerFile(ctx, "srv", "missing/new.yml", "x"); err == nil {
		t.Fatal("missing parent directory accepted")
	}
	if _, err := m.WriteServerFile(ctx, "srv", strings.Repeat("x", 600<<10), ""); err == nil {
		t.Fatal("oversized path accepted")
	}
}

func TestServerFilesRejectTraversalAndSymlinks(t *testing.T) {
	ctx := context.Background()
	m, _, root := newModuleTestManager(t, "paper")
	serverDir := filepath.Join(root, "server")
	if err := os.WriteFile(filepath.Join(serverDir, "server.properties"), []byte("a=1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../secret.txt", "config/../../secret.txt", "/etc/passwd", `..\secret.txt`, "C:/secret.txt", "a\x00b.txt"} {
		if _, err := m.ReadServerFile(ctx, "srv", bad); err == nil {
			t.Fatalf("read accepted traversal path %q", bad)
		}
		if _, err := m.WriteServerFile(ctx, "srv", bad, "x"); err == nil {
			t.Fatalf("write accepted traversal path %q", bad)
		}
		if _, err := m.ListServerFiles(ctx, "srv", bad); err == nil {
			t.Fatalf("list accepted traversal path %q", bad)
		}
	}
	link := filepath.Join(serverDir, "linked.txt")
	if err := os.Symlink(outside, link); err == nil {
		if _, err := m.ReadServerFile(ctx, "srv", "linked.txt"); err == nil {
			t.Fatal("read followed symlink")
		}
		if _, err := m.WriteServerFile(ctx, "srv", "linked.txt", "changed"); err == nil {
			t.Fatal("write followed symlink")
		}
		if data, err := os.ReadFile(outside); err != nil || string(data) != "secret" {
			t.Fatalf("symlink target modified: %q err=%v", data, err)
		}
		list, err := m.ListServerFiles(ctx, "srv", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range list.Entries {
			if entry.Name == "linked.txt" {
				t.Fatal("symlink listed")
			}
		}
	}
	// 过大文本文件拒绝读取。
	big := filepath.Join(serverDir, "big.log")
	if err := os.WriteFile(big, []byte(strings.Repeat("a", maxServerFileBytes+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReadServerFile(ctx, "srv", "big.log"); err == nil {
		t.Fatal("oversized text file accepted")
	}
}

func TestServerFilesRejectRemoteServer(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	repo := &moduleTestRepo{records: map[string]model.Record{}}
	repo.records["remote"] = model.Record{ID: "remote", Kind: "servers", Name: "远程服", Enabled: true, Detail: `{"mode":"remote","address":"mc.example.com"}`}
	m, err := New(root, repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.ListServerFiles(ctx, "remote", ""); err == nil {
		t.Fatal("remote server allowed local file listing")
	}
}
