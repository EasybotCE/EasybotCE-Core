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
