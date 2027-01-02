package managedserver

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"easybot/internal/model"
)

type moduleTestRepo struct{ records map[string]model.Record }

func (r *moduleTestRepo) Get(_ context.Context, kind, id string) (model.Record, error) {
	if kind == "servers" {
		if rec, ok := r.records[id]; ok {
			return rec, nil
		}
	}
	return model.Record{}, os.ErrNotExist
}
func (r *moduleTestRepo) List(_ context.Context, kind string) ([]model.Record, error) {
	var out []model.Record
	for _, rec := range r.records {
		if rec.Kind == kind {
			out = append(out, rec)
		}
	}
	return out, nil
}
func (r *moduleTestRepo) Save(_ context.Context, rec model.Record) (model.Record, error) {
	r.records[rec.ID] = rec
	return rec, nil
}
func (r *moduleTestRepo) Delete(context.Context, string, string) error { return nil }

func newModuleTestManager(t *testing.T, core string) (*Manager, *moduleTestRepo, string) {
	t.Helper()
	root := t.TempDir()
	repo := &moduleTestRepo{records: map[string]model.Record{}}
	repo.records["srv"] = model.Record{ID: "srv", Kind: "servers", Name: "测试服", Enabled: true,
		Detail: `{"mode":"managed","directory":"server","core":"` + core + `","minecraftVersion":"1.21.4","eulaAccepted":true}`}
	m, err := New(root, repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "server"), 0700); err != nil {
		t.Fatal(err)
	}
	return m, repo, root
}

func TestModuleLifecycle(t *testing.T) {
	ctx := context.Background()
	m, _, root := newModuleTestManager(t, "paper")
	if got := DefaultModuleDirectory("paper"); got != ModulePlugins {
		t.Fatalf("paper directory = %q", got)
	}
	if got := DefaultModuleDirectory("fabric"); got != ModuleMods {
		t.Fatalf("fabric directory = %q", got)
	}

	// 空目录返回空列表而不是错误。
	items, err := m.ListModules(ctx, "srv", ModulePlugins)
	if err != nil || len(items) != 0 {
		t.Fatalf("empty list = %v, err = %v", items, err)
	}

	file, err := m.UploadModule(ctx, "srv", ModulePlugins, "ExamplePlugin-1.0.jar", bytes.NewBufferString("jar-bytes"))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if file.Name != "ExamplePlugin-1.0.jar" || !file.Enabled || file.Size != int64(len("jar-bytes")) {
		t.Fatalf("uploaded = %+v", file)
	}
	items, err = m.ListModules(ctx, "srv", ModulePlugins)
	if err != nil || len(items) != 1 || items[0].Name != file.Name {
		t.Fatalf("list = %+v, err = %v", items, err)
	}

	// 禁用重命名为 .disabled，文件内容不变。
	disabled, err := m.SetModuleEnabled(ctx, "srv", ModulePlugins, "ExamplePlugin-1.0.jar", false)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if disabled.Name != "ExamplePlugin-1.0.jar.disabled" || disabled.Enabled {
		t.Fatalf("disabled = %+v", disabled)
	}
	data, err := os.ReadFile(filepath.Join(root, "server", "plugins", disabled.Name))
	if err != nil || string(data) != "jar-bytes" {
		t.Fatalf("disabled content = %q, err = %v", data, err)
	}
	// 重复禁用保持不变。
	if again, err := m.SetModuleEnabled(ctx, "srv", ModulePlugins, disabled.Name, false); err != nil || again.Name != disabled.Name {
		t.Fatalf("repeat disable = %+v, err = %v", again, err)
	}
	enabled, err := m.SetModuleEnabled(ctx, "srv", ModulePlugins, disabled.Name, true)
	if err != nil || enabled.Name != "ExamplePlugin-1.0.jar" || !enabled.Enabled {
		t.Fatalf("enable = %+v, err = %v", enabled, err)
	}
	if err := m.DeleteModule(ctx, "srv", ModulePlugins, enabled.Name); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if items, err = m.ListModules(ctx, "srv", ModulePlugins); err != nil || len(items) != 0 {
		t.Fatalf("after delete = %+v, err = %v", items, err)
	}
}

func TestModuleRejectsUnsafeNamesAndExtensions(t *testing.T) {
	ctx := context.Background()
	m, _, root := newModuleTestManager(t, "paper")
	outside := filepath.Join(root, "server", "outside.jar")
	if err := os.WriteFile(outside, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../outside.jar", `..\outside.jar`, "sub/evil.jar", "evil.txt", "evil.exe", ".jar", ""} {
		if _, err := m.UploadModule(ctx, "srv", ModulePlugins, name, bytes.NewBufferString("x")); err == nil {
			// 上传会先取基础名，因此仅路径型文件名可能被归一化；任何结果都必须落在 plugins 目录内。
			if name == "../outside.jar" || name == `..\outside.jar` || name == "sub/evil.jar" {
				// 归一化后是 outside.jar/evil.jar，必须仍在 plugins 内且不覆盖目录外文件。
				if data, _ := os.ReadFile(outside); string(data) != "x" {
					t.Fatalf("upload %q overwrote file outside plugins", name)
				}
				continue
			}
			t.Fatalf("upload accepted unsafe name %q", name)
		}
	}
	// 禁用/删除/启用不接受任何路径字符。
	if _, err := m.SetModuleEnabled(ctx, "srv", ModulePlugins, "../outside.jar", false); err == nil {
		t.Fatal("enable/disable accepted traversal name")
	}
	if err := m.DeleteModule(ctx, "srv", ModulePlugins, "../outside.jar"); err == nil {
		t.Fatal("delete accepted traversal name")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside file was removed: %v", err)
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "x" {
		t.Fatalf("outside file changed: %q err=%v", data, err)
	}
	if _, err := m.ListModules(ctx, "srv", "other"); err == nil {
		t.Fatal("unknown module directory accepted")
	}
}

func TestModuleUploadEnforcesSizeLimit(t *testing.T) {
	ctx := context.Background()
	m, _, _ := newModuleTestManager(t, "paper")
	previous := maxModuleUploadBytes
	maxModuleUploadBytes = 8
	defer func() { maxModuleUploadBytes = previous }()
	if _, err := m.UploadModule(ctx, "srv", ModulePlugins, "big.jar", bytes.NewReader(make([]byte, 9))); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("oversized upload err = %v", err)
	}
	if items, err := m.ListModules(ctx, "srv", ModulePlugins); err != nil || len(items) != 0 {
		t.Fatalf("oversized upload left files: %+v err=%v", items, err)
	}
}

func TestModuleRejectsSymlinks(t *testing.T) {
	ctx := context.Background()
	m, _, root := newModuleTestManager(t, "paper")
	plugins := filepath.Join(root, "server", "plugins")
	if err := os.MkdirAll(plugins, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "secret.jar")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(plugins, "linked.jar")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable in this environment: %v", err)
	}
	if items, err := m.ListModules(ctx, "srv", ModulePlugins); err != nil || len(items) != 0 {
		t.Fatalf("symlink listed: %+v err=%v", items, err)
	}
	if err := m.DeleteModule(ctx, "srv", ModulePlugins, "linked.jar"); err == nil {
		t.Fatal("delete followed symlink")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("symlink target removed: %v", err)
	}
}

func (r *moduleTestRepo) UpdateServerDetail(ctx context.Context, id string, update func(string) (string, error)) error {
	rec, err := r.Get(ctx, "servers", id)
	if err != nil {
		return err
	}
	rec.Detail, err = update(rec.Detail)
	if err != nil {
		return err
	}
	_, err = r.Save(ctx, rec)
	return err
}

func (r *moduleTestRepo) CheckServerRoutes(context.Context, string) error { return nil }
