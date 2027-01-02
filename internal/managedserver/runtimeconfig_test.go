package managedserver

import (
	"context"
	"strings"
	"testing"

	"easybot/internal/model"
)

func TestRuntimeConfigReadAndUpdate(t *testing.T) {
	ctx := context.Background()
	m, repo, _ := newModuleTestManager(t, "paper")
	before, err := m.RuntimeConfig(ctx, "srv")
	if err != nil || before.Mode != "managed" || before.Core != "paper" {
		t.Fatalf("runtime config = %+v err=%v", before, err)
	}
	updated, err := m.UpdateRuntimeConfig(ctx, "srv", 2048, 4096, []string{" -Dfile.encoding=UTF-8 ", "", "-Xss1m"})
	if err != nil || updated.MinMemoryMB != 2048 || updated.MaxMemoryMB != 4096 || len(updated.JVMArgs) != 2 || updated.JVMArgs[0] != "-Dfile.encoding=UTF-8" || updated.JVMArgs[1] != "-Xss1m" {
		t.Fatalf("updated = %+v err=%v", updated, err)
	}
	// 持久化后的详情可被重新读取。
	fresh, err := m.RuntimeConfig(ctx, "srv")
	if err != nil || fresh.MinMemoryMB != 2048 || fresh.MaxMemoryMB != 4096 || len(fresh.JVMArgs) != 2 {
		t.Fatalf("reread = %+v err=%v", fresh, err)
	}
	if detail := repo.records["srv"].Detail; !strings.Contains(detail, `"maxMemoryMb":4096`) || !strings.Contains(detail, `"minMemoryMb":2048`) {
		t.Fatalf("stored detail = %s", detail)
	}
	for _, test := range []struct {
		name   string
		min    int
		max    int
		args   []string
		expect string
	}{
		{"min too small", 256, 2048, nil, "内存范围无效"},
		{"max below min", 4096, 2048, nil, "内存范围无效"},
		{"max too large", 1024, 300000, nil, "内存范围无效"},
		{"newline arg", 1024, 2048, []string{"-Dx=a\nb"}, "200 字节"},
		{"long arg", 1024, 2048, []string{strings.Repeat("x", 201)}, "200 字节"},
		{"too many args", 1024, 2048, make([]string, 65), "64 项"},
	} {
		if _, err := m.UpdateRuntimeConfig(ctx, "srv", test.min, test.max, test.args); err == nil || !strings.Contains(err.Error(), test.expect) {
			t.Fatalf("%s: err=%v, want %q", test.name, err, test.expect)
		}
	}
	repo.records["remote"] = model.Record{ID: "remote", Kind: "servers", Name: "远程服", Enabled: true, Detail: `{"mode":"remote","address":"mc.example.com"}`}
	if _, err := m.RuntimeConfig(ctx, "remote"); err == nil {
		t.Fatal("remote runtime config accepted")
	}
	if _, err := m.UpdateRuntimeConfig(ctx, "remote", 1024, 2048, nil); err == nil {
		t.Fatal("remote runtime config update accepted")
	}
	if err := m.UpgradeToVersion(ctx, "remote", "paper", "1.21.4", "v1"); err == nil {
		t.Fatal("remote upgrade accepted")
	}
}

func TestManagedUpdatesPreserveBindingPolicy(t *testing.T) {
	ctx := context.Background()
	m, repo, _ := newModuleTestManager(t, "paper")
	rec := repo.records["srv"]
	rec.Detail = "{\"mode\":\"managed\",\"requireBinding\":true,\"address\":\"mc.local\",\"kickMessage\":\"bind\",\"custom\":9007199254740993}"
	repo.records["srv"] = rec
	if err := m.SetBackupRetention(ctx, "srv", 7); err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateRuntimeConfig(ctx, "srv", 1024, 2048, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.updateFields(ctx, "srv", map[string]any{"minecraftVersion": "1.21.5"}); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"\"requireBinding\":true", "\"kickMessage\":\"bind\"", "\"address\":\"mc.local\"", "\"custom\":9007199254740993", "\"backupRetention\":7", "\"maxMemoryMb\":2048"} {
		if !strings.Contains(repo.records["srv"].Detail, field) {
			t.Fatalf("lost %s in %s", field, repo.records["srv"].Detail)
		}
	}
}

func TestInstallerUpgradeRejectedBeforeBackup(t *testing.T) {
	ctx := context.Background()
	for _, core := range []string{"quilt", "forge", "neoforge", "paper"} {
		m, repo, _ := newModuleTestManager(t, core)
		before := repo.records["srv"].Detail
		v := Version{Core: core, Minecraft: "1.21.5", Download: "https://example.invalid/file.jar", Installer: core == "paper"}
		if err := m.Upgrade(ctx, "srv", v); err == nil || !strings.Contains(err.Error(), "安装器") {
			t.Fatalf("upgrade %s: %v", core, err)
		}
		items, err := m.BackupList("srv")
		if err != nil || len(items) != 0 || repo.records["srv"].Detail != before {
			t.Fatalf("unexpected side effects for %s: %+v, %v", core, items, err)
		}
	}
}
