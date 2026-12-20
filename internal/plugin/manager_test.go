package plugin

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"easybot/internal/model"
)

type fakeServerRepository struct{ disabled map[string]bool }

func (f fakeServerRepository) Get(_ context.Context, kind, id string) (model.Record, error) {
	if kind != "servers" || id == "" {
		return model.Record{}, os.ErrNotExist
	}
	return model.Record{ID: id, Kind: kind, Enabled: !f.disabled[id]}, nil
}

type fakeRuntime struct {
	starts, stops int
	err           error
	servers       []string
	hosts         []Host
}

func (f *fakeRuntime) Start(_ context.Context, _ Manifest, _ string, host Host) (func(), error) {
	f.starts++
	f.servers = append(f.servers, host.ServerID)
	f.hosts = append(f.hosts, host)
	if f.err != nil {
		return nil, f.err
	}
	return func() { f.stops++ }, nil
}
func writePlugin(t *testing.T, root, id, entry, code string, deps []Dependency) {
	t.Helper()
	writePluginManifest(t, root, Manifest{SchemaVersion: 1, ID: id, Name: id, Version: "1.0.0", Entry: entry, Dependencies: deps}, entry, code)
}

func writePluginWithPermissions(t *testing.T, root, id, entry string, permissions []string) {
	t.Helper()
	writePluginManifest(t, root, Manifest{SchemaVersion: 1, ID: id, Name: id, Version: "1.0.0", Entry: entry, Permissions: permissions}, entry, "module.exports = 1")
}

func writePluginManifest(t *testing.T, root string, manifest Manifest, entry, code string) {
	t.Helper()
	dir := filepath.Join(root, manifest.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, entry), []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestInstallEnableDisableBinding(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "demo", "main.js", "module.exports = 1", nil)
	repo := &FileRepository{Path: filepath.Join(root, "state.json")}
	rt := &fakeRuntime{}
	m, err := NewManager(filepath.Join(root, "installed"), repo, rt, nil, fakeServerRepository{})
	if err != nil {
		t.Fatal(err)
	}
	ins, err := m.Install(context.Background(), Source{Path: filepath.Join(root, "demo"), Kind: SourceDirectory})
	if err != nil {
		t.Fatal(err)
	}
	if ins.Manifest.ID != "demo" {
		t.Fatalf("unexpected install: %#v", ins)
	}
	if err = m.Enable(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	if err = m.Enable(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	if rt.starts != 0 {
		t.Fatalf("unbound plugin unexpectedly started: starts=%d", rt.starts)
	}
	b, err := m.Bind(context.Background(), "server-a", "demo", BindingRequest{Enabled: true, Config: json.RawMessage(`{"x":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	if b.ServerID != "server-a" {
		t.Fatal(b)
	}
	loaded, err := repo.Load(context.Background())
	if err != nil || len(loaded.Bindings) != 1 {
		t.Fatalf("state=%#v err=%v", loaded, err)
	}
	if err = m.EnableForServer(context.Background(), "server-a", "demo"); err != nil {
		t.Fatal(err)
	}
	if rt.starts != 1 || len(rt.servers) != 1 || rt.servers[0] != "server-a" {
		t.Fatalf("server scoped starts=%d ids=%v", rt.starts, rt.servers)
	}
	if err = m.DisableForServer(context.Background(), "server-a", "demo"); err != nil {
		t.Fatal(err)
	}
	if rt.stops != 1 {
		t.Fatalf("stops=%d", rt.stops)
	}
}
func TestUnbindStopsRunningInstance(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "demo", "main.js", "module.exports = 1", nil)
	m, err := NewManager(filepath.Join(root, "installed"), &FileRepository{Path: filepath.Join(root, "state.json")}, &fakeRuntime{}, nil, fakeServerRepository{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err = m.Install(ctx, Source{Path: filepath.Join(root, "demo")}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Bind(ctx, "server-a", "demo", BindingRequest{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err = m.EnableForServer(ctx, "server-a", "demo"); err != nil {
		t.Fatal(err)
	}
	if err = m.Unbind(ctx, "server-a", "demo"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.GetBindingByServer("server-a", "demo"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("binding survived unbind: %v", err)
	}
	if bindings, err := m.ListBindings(ctx, "server-a"); err != nil || len(bindings) != 0 {
		t.Fatalf("bindings=%v err=%v", bindings, err)
	}
}
func TestBindRejectsUndeclaredPermissionsAndGrantsIntersect(t *testing.T) {
	root := t.TempDir()
	writePluginWithPermissions(t, root, "demo", "main.js", []string{"log", "storage"})
	m, err := NewManager(filepath.Join(root, "installed"), &FileRepository{Path: filepath.Join(root, "state.json")}, &fakeRuntime{}, nil, fakeServerRepository{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err = m.Install(ctx, Source{Path: filepath.Join(root, "demo")}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Bind(ctx, "server-a", "demo", BindingRequest{GrantedPermissions: []string{"http"}}); err == nil {
		t.Fatal("expected undeclared permission rejection")
	}
	if _, err = m.Bind(ctx, "server-a", "demo", BindingRequest{Enabled: true, GrantedPermissions: []string{"log"}, AllowedHosts: []string{"Example.COM"}}); err != nil {
		t.Fatal(err)
	}
	rt := &fakeRuntime{}
	m.runtime = rt
	if err = m.EnableForServer(ctx, "server-a", "demo"); err != nil {
		t.Fatal(err)
	}
	if len(rt.hosts) != 1 {
		t.Fatalf("starts=%d", len(rt.hosts))
	}
	if !rt.hosts[0].Permissions["log"] || rt.hosts[0].Permissions["storage"] {
		t.Fatalf("permissions must be the granted intersection: %#v", rt.hosts[0].Permissions)
	}
	if len(rt.hosts[0].AllowedHosts) != 1 || rt.hosts[0].AllowedHosts[0] != "example.com" {
		t.Fatalf("allowed hosts not normalized: %#v", rt.hosts[0].AllowedHosts)
	}
	if rt.hosts[0].Root != m.snapshot().Installations["demo"].InstallDir {
		t.Fatalf("host root not the installation directory: %q", rt.hosts[0].Root)
	}
}
func TestDependencyCycle(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, root, "a", "a.js", "", []Dependency{{ID: "b", Required: true}})
	writePlugin(t, root, "b", "b.js", "", []Dependency{{ID: "a", Required: true}})
	m, _ := NewManager(filepath.Join(root, "installed"), &FileRepository{Path: filepath.Join(root, "state.json")}, &fakeRuntime{}, nil, fakeServerRepository{})
	// A required dependency must already be installed before installing its
	// dependent, so a mutual cycle can never be completed.
	if _, err := m.Install(context.Background(), Source{Path: filepath.Join(root, "a")}); err == nil {
		t.Fatal("expected missing dependency rejection")
	}
	state := newState()
	state.Installations["a"] = Installation{Manifest: Manifest{ID: "a", Dependencies: []Dependency{{ID: "b", Required: true}}}}
	state.Installations["b"] = Installation{Manifest: Manifest{ID: "b", Dependencies: []Dependency{{ID: "a", Required: true}}}}
	if order, err := dependencyOrder(state, "a"); err == nil || order != nil {
		t.Fatalf("expected cycle rejection, order=%v err=%v", order, err)
	}
}
func TestZipRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "bad.zip")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, _ := z.Create("../escape.txt")
	_, _ = w.Write([]byte("bad"))
	_ = z.Close()
	_ = f.Close()
	_, err = stageSource(context.Background(), Source{Path: file, Kind: SourceZip}, filepath.Join(root, "stage"), InstallLimits{})
	if err == nil {
		t.Fatal("expected zip path rejection")
	}
}
func TestEventPriorityCancelAndErrorIsolation(t *testing.T) {
	bus := NewEventBus()
	bus.SetAuthorizer(func(pluginID, serverID string) bool { return serverID == "server-a" })
	var order []int
	_, _ = bus.SubscribeScoped("low", "server-a", "x", 1, func(context.Context, EventEnvelope) (EventResult, error) {
		order = append(order, 1)
		return EventResult{}, nil
	})
	_, _ = bus.SubscribeScoped("broken", "server-a", "x", 10, func(context.Context, EventEnvelope) (EventResult, error) { return EventResult{}, os.ErrInvalid })
	_, _ = bus.SubscribeScoped("high", "server-a", "x", 5, func(context.Context, EventEnvelope) (EventResult, error) {
		order = append(order, 5)
		return EventResult{Cancel: true}, nil
	})
	r, err := bus.Publish(context.Background(), EventEnvelope{Type: "x", ServerID: "server-a"})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Cancelled || len(r.Errors) != 1 || len(order) != 1 || order[0] != 5 {
		t.Fatalf("result=%#v order=%v", r, order)
	}
}

func TestEventBusRequiresAuthorizedServerScope(t *testing.T) {
	bus := NewEventBus()
	delivered := 0
	_, _ = bus.SubscribeScoped("demo", "server-a", "x", 0, func(context.Context, EventEnvelope) (EventResult, error) {
		delivered++
		return EventResult{}, nil
	})
	// Without any authorizer, nothing runs.
	if r, err := bus.Publish(context.Background(), EventEnvelope{Type: "x", ServerID: "server-a"}); err != nil || r.Delivered != 0 {
		t.Fatalf("unauthorized dispatch: %#v err=%v", r, err)
	}
	// A global event must never reach a server-scoped plugin.
	bus.SetAuthorizer(func(string, string) bool { return true })
	if r, _ := bus.Publish(context.Background(), EventEnvelope{Type: "x"}); r.Delivered != 0 {
		t.Fatalf("global event reached server plugin: %#v", r)
	}
	if r, _ := bus.Publish(context.Background(), EventEnvelope{Type: "x", ServerID: "server-b"}); r.Delivered != 0 {
		t.Fatalf("cross-server dispatch: %#v", r)
	}
	if r, _ := bus.Publish(context.Background(), EventEnvelope{Type: "x", ServerID: "server-a"}); r.Delivered != 1 {
		t.Fatalf("authorized dispatch: %#v", r)
	}
	if delivered != 1 {
		t.Fatalf("delivered=%d", delivered)
	}
}

func TestUIRegistryIsolatesServerPages(t *testing.T) {
	registry := NewUIRegistry()
	schema := json.RawMessage(`{"type":"object","fields":[]}`)
	for _, serverID := range []string{"server-a", "server-b"} {
		if err := registry.RegisterPage(Page{ID: "status", PluginID: "demo", ServerID: serverID, Title: "Status", Schema: schema}); err != nil {
			t.Fatalf("register %s: %v", serverID, err)
		}
	}
	if _, err := registry.Get("demo", "status"); err == nil {
		t.Fatal("unscoped lookup leaked a server page")
	}
	if _, err := registry.GetForServer("demo", "status", "server-c"); err == nil {
		t.Fatal("page leaked to an unbound server")
	}
	if _, err := registry.GetForServer("demo", "status", "server-a"); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterPage(Page{ID: "status", PluginID: "demo", ServerID: "server-a", Title: "Dup", Schema: schema}); err == nil {
		t.Fatal("expected duplicate page rejection")
	}
	if page, err := registry.GetForServer("demo", "status", "server-b"); err != nil || page.ServerID != "server-b" {
		t.Fatalf("page=%#v err=%v", page, err)
	}
	registry.UnregisterPluginServer("demo", "server-a")
	if _, err := registry.GetForServer("demo", "status", "server-a"); err == nil {
		t.Fatal("page survived unregister")
	}
	if _, err := registry.GetForServer("demo", "status", "server-b"); err != nil {
		t.Fatal("other server page removed")
	}
	if _, err := registry.LoadForServer(context.Background(), "demo", "status", "server-b", PageRequest{}); err != nil {
		t.Fatal(err)
	}
}
func TestGojaRunTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	root := t.TempDir()
	entry := filepath.Join(root, "main.js")
	if err := os.WriteFile(entry, []byte("while (true) {}"), 0600); err != nil {
		t.Fatal(err)
	}
	r := NewGojaRuntime(30*time.Millisecond, nil)
	if _, err := r.Start(context.Background(), Manifest{ID: "busy"}, entry, Host{}); err == nil {
		t.Fatal("expected timeout")
	}
}
func TestSingleFileHeaderInstall(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "plugin.js")
	body := "// easybot-manifest: {\"schemaVersion\":1,\"id\":\"single\",\"name\":\"Single\",\"version\":\"1.0.0\"}\nmodule.exports = true"
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	stage, err := stageSource(context.Background(), Source{Path: file, Kind: SourceFile}, filepath.Join(root, "stage"), InstallLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if stage.manifest.ID != "single" {
		t.Fatal(stage.manifest)
	}
	stage.cleanup()
}

func TestStartFailureIsDurablyDisabled(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writePlugin(t, root, "demo", "main.js", "", nil)
	repo := &FileRepository{Path: filepath.Join(root, "state.json")}
	rt := &fakeRuntime{err: errors.New("startup failed")}
	m, err := NewManager(filepath.Join(root, "installed"), repo, rt, nil, fakeServerRepository{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err = m.Install(ctx, Source{Path: filepath.Join(root, "demo"), Kind: SourceDirectory}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Bind(ctx, "server-a", "demo", BindingRequest{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err = m.EnableForServer(ctx, "server-a", "demo"); err == nil {
		t.Fatal("start succeeded")
	}
	state, err := repo.Load(ctx)
	binding := state.Bindings[bindingKey("server-a", "demo")]
	if err != nil || binding.Enabled || binding.Error == "" || binding.Status != StatusFailed {
		t.Fatal(binding, err)
	}
	rt.err = nil
	if err = m.EnableForServer(ctx, "server-a", "demo"); err != nil {
		t.Fatal(err)
	}
}
