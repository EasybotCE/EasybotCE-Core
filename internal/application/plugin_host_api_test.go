package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	adaptertypes "easybot/internal/adapter/types"
	"easybot/internal/bridge"
	"easybot/internal/managedserver"
	"easybot/internal/model"
	"easybot/internal/runtime"
	"easybot/internal/store"
)

type pluginManagedFake struct {
	instances []managedserver.Instance
	commands  []string
	started   chan string
	stopped   chan string
	restarted chan string
	backedUp  chan string
	restored  chan string
	backups   []managedserver.BackupInfo
	configs   []string
	upgraded  chan string
	deleted   chan string
	installs  []string
	fileOps   []string
	moduleOps []string
	backupOps []string
}

func (f *pluginManagedFake) List() ([]managedserver.Instance, error) { return f.instances, nil }
func (f *pluginManagedFake) Start(_ context.Context, id string) error {
	if f.started != nil {
		f.started <- id
	}
	return nil
}
func (f *pluginManagedFake) Stop(_ context.Context, id string) error {
	if f.stopped != nil {
		f.stopped <- id
	}
	return nil
}
func (f *pluginManagedFake) Restart(_ context.Context, id string) error {
	if f.restarted != nil {
		f.restarted <- id
	}
	return nil
}
func (f *pluginManagedFake) Command(id, command string) error {
	f.commands = append(f.commands, id+":"+command)
	return nil
}
func (f *pluginManagedFake) Backup(_ context.Context, id string) (string, error) {
	if f.backedUp != nil {
		f.backedUp <- id
	}
	return "backup.zip", nil
}
func (f *pluginManagedFake) BackupDetails(string) ([]managedserver.BackupInfo, error) {
	return f.backups, nil
}
func (f *pluginManagedFake) BackupPath(_ string, name string) (string, error) {
	for _, item := range f.backups {
		if item.Name == name {
			return "/backups/" + name, nil
		}
	}
	return "", os.ErrNotExist
}
func (f *pluginManagedFake) Restore(_ context.Context, id, name string) error {
	if f.restored != nil {
		f.restored <- id + ":" + name
	}
	return nil
}
func (f *pluginManagedFake) RuntimeConfig(_ context.Context, id string) (managedserver.RuntimeConfig, error) {
	return managedserver.RuntimeConfig{Mode: "managed", Core: "paper", MinecraftVersion: "1.21.4", MinMemoryMB: 1024, MaxMemoryMB: 2048, JVMArgs: []string{"-Dfile.encoding=UTF-8"}, EULAAccepted: true}, nil
}
func (f *pluginManagedFake) UpdateRuntimeConfig(_ context.Context, id string, minMemoryMB, maxMemoryMB int, jvmArgs []string) (managedserver.RuntimeConfig, error) {
	f.configs = append(f.configs, id+":"+fmt.Sprint(minMemoryMB)+":"+fmt.Sprint(maxMemoryMB)+":"+strings.Join(jvmArgs, ","))
	return managedserver.RuntimeConfig{Mode: "managed", Core: "paper", MinecraftVersion: "1.21.4", MinMemoryMB: minMemoryMB, MaxMemoryMB: maxMemoryMB, JVMArgs: jvmArgs}, nil
}
func (f *pluginManagedFake) UpgradeToVersion(_ context.Context, id, core, minecraftVersion, versionID string) error {
	if f.upgraded != nil {
		f.upgraded <- id + ":" + versionID
	}
	return nil
}
func (f *pluginManagedFake) Delete(_ context.Context, id string, deleteFiles bool) error {
	if f.deleted != nil {
		f.deleted <- id + ":" + fmt.Sprint(deleteFiles)
	}
	return nil
}
func (f *pluginManagedFake) StartInstall(_ context.Context, req managedserver.InstallRequest) (managedserver.Job, error) {
	f.installs = append(f.installs, req.Server.Name+":"+req.Core+":"+req.MinecraftVersion+":"+req.Version.ID+":"+req.Version.Download+":"+req.Subdirectory+":"+fmt.Sprint(req.MinMemory)+":"+fmt.Sprint(req.MaxMemory))
	return managedserver.Job{ID: "job-1", ServerID: "server-new", State: "queued", Stage: "waiting"}, nil
}
func (f *pluginManagedFake) ListModules(_ context.Context, id, kind string) ([]managedserver.ModuleFile, error) {
	f.moduleOps = append(f.moduleOps, "list:"+id+":"+kind)
	return []managedserver.ModuleFile{{Name: "Demo.jar", Directory: kind, Enabled: true, Size: 2048, Meta: &managedserver.ModuleMetadata{ID: "demo", Name: "Demo", Version: "1.0.0"}}}, nil
}
func (f *pluginManagedFake) SetModuleEnabled(_ context.Context, id, kind, name string, enabled bool) (managedserver.ModuleFile, error) {
	f.moduleOps = append(f.moduleOps, "enable:"+id+":"+kind+":"+name+":"+fmt.Sprint(enabled))
	return managedserver.ModuleFile{Name: name, Directory: kind, Enabled: enabled}, nil
}
func (f *pluginManagedFake) DeleteModule(_ context.Context, id, kind, name string) error {
	f.moduleOps = append(f.moduleOps, "delete:"+id+":"+kind+":"+name)
	return nil
}
func (f *pluginManagedFake) ListServerFiles(_ context.Context, id, relPath string) (managedserver.ServerFileList, error) {
	f.fileOps = append(f.fileOps, "list:"+id+":"+relPath)
	entryPath := "server.properties"
	if relPath != "" {
		entryPath = relPath + "/server.properties"
	}
	return managedserver.ServerFileList{Path: relPath, Entries: []managedserver.ServerFileEntry{{Name: "server.properties", Path: entryPath, Size: 16, Modified: time.Now().UTC()}}}, nil
}
func (f *pluginManagedFake) ReadServerFile(_ context.Context, id, relPath string) (managedserver.ServerFileContent, error) {
	f.fileOps = append(f.fileOps, "read:"+id+":"+relPath)
	content := "difficulty=normal"
	return managedserver.ServerFileContent{Path: relPath, Size: int64(len(content)), Content: content, Modified: time.Now().UTC()}, nil
}
func (f *pluginManagedFake) WriteServerFile(_ context.Context, id, relPath, content string) (managedserver.ServerFileContent, error) {
	f.fileOps = append(f.fileOps, "write:"+id+":"+relPath)
	return managedserver.ServerFileContent{Path: relPath, Size: int64(len(content)), Content: content, Modified: time.Now().UTC()}, nil
}
func (f *pluginManagedFake) LockBackup(id, name string, locked bool) error {
	f.backupOps = append(f.backupOps, "lock:"+id+":"+name+":"+fmt.Sprint(locked))
	return nil
}
func (f *pluginManagedFake) DeleteBackup(id, name string) error {
	f.backupOps = append(f.backupOps, "delete:"+id+":"+name)
	return nil
}
func (f *pluginManagedFake) SetBackupRetention(_ context.Context, id string, retention int) error {
	f.backupOps = append(f.backupOps, "retention:"+id+":"+fmt.Sprint(retention))
	return nil
}

type pluginSnapshotFake struct{}

func (f *pluginSnapshotFake) Read(_ context.Context, id string, refresh bool) (BridgeSnapshot, error) {
	return BridgeSnapshot{
		ServerID: id, Refresh: refresh, GeneratedAt: time.Now().UTC(),
		Connection: bridge.Status{ServerID: id, State: "online"},
	}, nil
}

type pluginAdapterFake struct {
	calls     []string
	members   []model.Member
	sendID    string
	actionOut map[string]any
	started   chan string
	stopped   chan string
	restarted chan string
	tested    []string
}

func (f *pluginAdapterFake) Status(id string) (adaptertypes.Status, error) {
	return adaptertypes.Status{State: adaptertypes.StateConnected, SelfID: "self-" + id}, nil
}
func (f *pluginAdapterFake) Groups(_ context.Context, id string) ([]map[string]any, error) {
	f.calls = append(f.calls, "groups:"+id)
	return []map[string]any{{"group_id": 100, "group_name": "测试群"}}, nil
}
func (f *pluginAdapterFake) GroupMembers(_ context.Context, id, group string) ([]model.Member, string, error) {
	f.calls = append(f.calls, "members:"+id+":"+group)
	return f.members, "", nil
}
func (f *pluginAdapterFake) Send(_ context.Context, id, kind, peer, message string) (string, error) {
	f.calls = append(f.calls, "send:"+id+":"+kind+":"+peer+":"+message)
	if f.sendID == "" {
		return "message-1", nil
	}
	return f.sendID, nil
}
func (f *pluginAdapterFake) Recall(_ context.Context, id, kind, peer, messageID string) error {
	f.calls = append(f.calls, "recall:"+id+":"+kind+":"+peer+":"+messageID)
	return nil
}
func (f *pluginAdapterFake) Info(_ context.Context, id, targetType, targetID string) (map[string]any, error) {
	f.calls = append(f.calls, "info:"+id+":"+targetType+":"+targetID)
	return map[string]any{"id": targetID, "name": "信息"}, nil
}
func (f *pluginAdapterFake) Friends(_ context.Context, id string) ([]map[string]any, error) {
	f.calls = append(f.calls, "friends:"+id)
	return []map[string]any{{"user_id": 10001}}, nil
}
func (f *pluginAdapterFake) Action(_ context.Context, id, action string, params map[string]any) (map[string]any, error) {
	f.calls = append(f.calls, "action:"+id+":"+action)
	if f.actionOut == nil {
		return map[string]any{"retcode": float64(0)}, nil
	}
	return f.actionOut, nil
}
func (f *pluginAdapterFake) Start(_ context.Context, id string) error {
	f.calls = append(f.calls, "start:"+id)
	if f.started != nil {
		f.started <- id
	}
	return nil
}
func (f *pluginAdapterFake) Stop(_ context.Context, id string) error {
	f.calls = append(f.calls, "stop:"+id)
	if f.stopped != nil {
		f.stopped <- id
	}
	return nil
}
func (f *pluginAdapterFake) Restart(_ context.Context, id string) error {
	f.calls = append(f.calls, "restart:"+id)
	if f.restarted != nil {
		f.restarted <- id
	}
	return nil
}
func (f *pluginAdapterFake) Test(_ context.Context, id string) (map[string]any, error) {
	f.calls = append(f.calls, "test:"+id)
	f.tested = append(f.tested, id)
	return map[string]any{"connected": true}, nil
}
func (f *pluginAdapterFake) SendMarkdown(_ context.Context, id, kind, peer, content, reference string) (string, error) {
	f.calls = append(f.calls, "sendMarkdown:"+id+":"+kind+":"+peer+":"+content+":"+reference)
	return "md-1", nil
}
func (f *pluginAdapterFake) SendMedia(_ context.Context, id, kind, peer, fileInfo, reference string) (string, error) {
	f.calls = append(f.calls, "sendMedia:"+id+":"+kind+":"+peer+":"+fileInfo+":"+reference)
	return "media-1", nil
}
func (f *pluginAdapterFake) SendCard(_ context.Context, id, kind, peer string, card map[string]any, reference string) (string, error) {
	f.calls = append(f.calls, "sendCard:"+id+":"+kind+":"+peer+":"+reference)
	return "card-1", nil
}
func (f *pluginAdapterFake) UploadMedia(_ context.Context, id, kind, peer string, fileType int, fileURL string) (map[string]any, error) {
	f.calls = append(f.calls, "uploadMedia:"+id+":"+kind+":"+peer+":"+fileURL)
	return map[string]any{"fileInfo": "fi-1", "fileUuid": "fu-1", "ttl": 300}, nil
}
func (f *pluginAdapterFake) QQAction(_ context.Context, id, action string, params map[string]any) (any, error) {
	f.calls = append(f.calls, "qq:"+id+":"+action)
	return map[string]any{"ok": true}, nil
}

func newPluginHostFixture(t *testing.T) (*PluginHostBackend, *bridgeRuntimeFake, *pluginManagedFake, *pluginAdapterFake, map[string]string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "plugin-host.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ids := map[string]string{}
	save := func(kind, name, detail string) string {
		rec, err := db.Save(ctx, model.Record{Kind: kind, Name: name, Detail: detail, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		return rec.ID
	}
	ids["serverA"] = save("servers", "生存服", `{"address":"mc.example.com"}`)
	ids["serverB"] = save("servers", "创造服", `{"address":"creative.example.com"}`)
	ids["managed"] = save("servers", "托管服", `{"mode":"managed","directory":"managed","core":"paper","minecraftVersion":"1.21.4","eulaAccepted":true,"token":"server-secret-token"}`)
	ids["adapterA"] = save("adapters", "QQ群机器人", `{"adapterType":"Onebot11","config":{"WsURL":"ws://secret.example"}}`)
	ids["adapterB"] = save("adapters", "频道机器人", `{"adapterType":"QQBot","config":{"AppID":"app","AppSecret":"secret-value"}}`)
	// 共享群关联到 serverA；另一群只关联 serverB。
	for _, group := range []string{"100", "200"} {
		if err := db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: ids["adapterA"], PeerType: "group", PeerID: group, Name: "群" + group}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetServerSocialGroup(ctx, ids["serverA"], model.ServerSocialGroup{AdapterID: ids["adapterA"], PeerType: "group", PeerID: "100", Linked: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetServerSocialGroup(ctx, ids["serverB"], model.ServerSocialGroup{AdapterID: ids["adapterA"], PeerType: "group", PeerID: "200", Linked: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	// 路由：serverA 的群消息连接、serverB 的连接、以及带网关密钥的玩家连接。
	routes := []string{
		`{"type":"message","serverId":"` + ids["serverA"] + `","adapterId":"` + ids["adapterA"] + `","groupId":"100","direction":"both","enabled":true,"events":["chat"]}`,
		`{"type":"message","serverId":"` + ids["serverB"] + `","adapterId":"` + ids["adapterA"] + `","groupId":"200","direction":"social2mc","enabled":true}`,
		`{"type":"player","serverId":"` + ids["serverA"] + `","mode":"proxy","bind":"127.0.0.1:25566","host":"mc.example.com","address":"127.0.0.1:25565","auth":"offline","forward":"legacy","secret":"gateway-secret-value"}`,
	}
	for _, detail := range routes {
		save("routes", "route", detail)
	}
	bridges := &bridgeRuntimeFake{status: bridge.Status{ServerID: ids["serverA"], ServerName: "插件上报服", State: "online", PluginVersion: "2.4.0", OnlinePlayers: 3, PlayersKnown: true}, runCommandOutput: []byte(`{"content":"players: 1"}`)}
	managed := &pluginManagedFake{
		instances: []managedserver.Instance{{ServerID: ids["managed"], Mode: "managed", State: "stopped", Directory: "managed", Core: "paper", MinecraftVersion: "1.21.4"}},
		started:   make(chan string, 1), stopped: make(chan string, 1), restarted: make(chan string, 1),
		backedUp: make(chan string, 1), restored: make(chan string, 1),
		upgraded: make(chan string, 1), deleted: make(chan string, 1),
		backups: []managedserver.BackupInfo{{Name: "backup.zip", Size: 1024, CreatedAt: time.Now().UTC()}},
	}
	adapters := &pluginAdapterFake{
		members: []model.Member{{ID: "7", Name: "Alice", Role: "member", Bot: false}},
		started: make(chan string, 1), stopped: make(chan string, 1), restarted: make(chan string, 1),
	}
	runtimeLogs := runtime.NewLogs(100, nil)
	runtimeLogs.New("bridge").Info("server A event", "server_id", ids["serverA"])
	runtimeLogs.New("bridge").Warn("server A warning", "server_id", ids["serverA"])
	runtimeLogs.New("bridge").Error("server B secret", "server_id", ids["serverB"])
	runtimeLogs.New("bridge").Info("global event")
	logService := NewLogs(db, runtimeLogs, nil)
	backend := &PluginHostBackend{Store: db, Routes: db, ServerRecords: db, Bridges: bridges, Managed: managed, Adapters: adapters, Snapshots: &pluginSnapshotFake{}, LogQuery: logService}
	return backend, bridges, managed, adapters, ids
}

func TestPluginRouteAPIScopesToServerAndDropsSecrets(t *testing.T) {
	ctx := context.Background()
	backend, _, _, _, ids := newPluginHostFixture(t)
	routes, err := backend.Route().List(ctx, ids["serverA"])
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) != 2 {
		t.Fatalf("routes for serverA = %d: %#v", len(routes), routes)
	}
	raw, _ := json.Marshal(routes)
	text := string(raw)
	if strings.Contains(text, "gateway-secret-value") || strings.Contains(text, "server-secret-token") || strings.Contains(text, "secret-value") {
		t.Fatalf("route output leaked secret: %s", text)
	}
	if strings.Contains(text, ids["serverB"]) {
		t.Fatalf("route output leaked other server route: %s", text)
	}
	if !strings.Contains(text, `"type":"player"`) || !strings.Contains(text, `"mode":"proxy"`) || !strings.Contains(text, `"type":"message"`) {
		t.Fatalf("route output missing fields: %s", text)
	}
	// 目标服务器也能看到以自己为目标的连接，但看不到来源服务器的其他连接。
	_, err = backend.Routes.List(ctx, "routes")
	if err != nil {
		t.Fatal(err)
	}
	other, err := backend.Route().List(ctx, ids["serverB"])
	if err != nil || len(other) != 1 || other[0]["serverId"] != ids["serverB"] {
		t.Fatalf("routes for serverB = %#v err=%v", other, err)
	}
	if empty, err := backend.Route().List(ctx, "missing-server"); err != nil || len(empty) != 0 {
		t.Fatalf("routes for missing server = %#v err=%v", empty, err)
	}
}

func TestPluginServerAPILifecycleAndCommands(t *testing.T) {
	ctx := context.Background()
	backend, bridges, managed, _, ids := newPluginHostFixture(t)

	status, err := backend.Server().Status(ctx, ids["serverA"])
	if err != nil {
		t.Fatal(err)
	}
	bridge, _ := status["bridge"].(map[string]any)
	if status["name"] != "生存服" || status["managed"] != false || bridge["state"] != "online" || bridge["pluginVersion"] != "2.4.0" {
		t.Fatalf("status = %#v", status)
	}
	// 远程接入服务器拒绝本机进程操作，避免把远程服务器误当托管进程。
	for _, call := range []func() error{
		func() error { _, err := backend.Server().Start(ctx, ids["serverA"]); return err },
		func() error { _, err := backend.Server().Stop(ctx, ids["serverA"]); return err },
		func() error { _, err := backend.Server().Restart(ctx, ids["serverA"]); return err },
	} {
		if err := call(); err == nil || !strings.Contains(err.Error(), "远程接入") {
			t.Fatalf("remote lifecycle error = %v", err)
		}
	}
	// 远程控制台通过 Bridge，返回可读输出。
	out, err := backend.Server().Console(ctx, ids["serverA"], "list")
	if err != nil || out["output"] != "players: 1" {
		t.Fatalf("console = %#v err=%v", out, err)
	}
	if len(bridges.runCommands) != 1 || bridges.runCommands[0] != ids["serverA"]+":"+":"+"list" {
		t.Fatalf("bridge commands = %v", bridges.runCommands)
	}
	if _, err := backend.Server().Console(ctx, ids["serverA"], "a\nb"); err == nil {
		t.Fatal("multi-line console command accepted")
	}
	if err := backend.Server().SendChat(ctx, ids["serverA"], "hello"); err != nil {
		t.Fatal(err)
	}
	if len(bridges.sends) != 1 || bridges.sends[0] != ids["serverA"]+":hello" {
		t.Fatalf("sends = %v", bridges.sends)
	}
	if err := backend.Server().SendChat(ctx, ids["serverA"], ""); err == nil {
		t.Fatal("empty chat accepted")
	}
	if command, err := backend.Server().RunCommand(ctx, ids["serverA"], "Alice", "say hi"); err != nil || command["output"] != "players: 1" {
		t.Fatalf("runCommand = %#v err=%v", command, err)
	}
	if len(bridges.runCommands) != 2 || bridges.runCommands[1] != ids["serverA"]+":Alice:say hi" {
		t.Fatalf("bridge commands = %v", bridges.runCommands)
	}

	// 托管服务器：状态含 instance，启停/重启异步受理并实际调用托管管理器。
	managedStatus, err := backend.Server().Status(ctx, ids["managed"])
	if err != nil {
		t.Fatal(err)
	}
	instance, _ := managedStatus["instance"].(map[string]any)
	if managedStatus["managed"] != true || instance["state"] != "stopped" || instance["core"] != "paper" {
		t.Fatalf("managed status = %#v", managedStatus)
	}
	accepted, err := backend.Server().Start(ctx, ids["managed"])
	if err != nil || accepted["accepted"] != true || accepted["async"] != true {
		t.Fatalf("start = %#v err=%v", accepted, err)
	}
	select {
	case id := <-managed.started:
		if id != ids["managed"] {
			t.Fatalf("started server = %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("managed start not invoked")
	}
	if _, err := backend.Server().Stop(ctx, ids["managed"]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-managed.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("managed stop not invoked")
	}
	if _, err := backend.Server().Restart(ctx, ids["managed"]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-managed.restarted:
	case <-time.After(2 * time.Second):
		t.Fatal("managed restart not invoked")
	}
	console, err := backend.Server().Console(ctx, ids["managed"], "say hi")
	if err != nil || console["accepted"] != true {
		t.Fatalf("managed console = %#v err=%v", console, err)
	}
	if len(managed.commands) != 1 || managed.commands[0] != ids["managed"]+":say hi" {
		t.Fatalf("managed commands = %v", managed.commands)
	}
	// 备份列表、异步备份与恢复仅适用于托管服务器。
	backups, err := backend.Server().Backups(ctx, ids["managed"])
	if err != nil || len(backups) != 1 || backups[0]["name"] != "backup.zip" {
		t.Fatalf("backups = %#v err=%v", backups, err)
	}
	if accepted, err := backend.Server().Backup(ctx, ids["managed"]); err != nil || accepted["accepted"] != true || accepted["async"] != true {
		t.Fatalf("backup = %#v err=%v", accepted, err)
	}
	select {
	case id := <-managed.backedUp:
		if id != ids["managed"] {
			t.Fatalf("backup server = %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("managed backup not invoked")
	}
	if _, err := backend.Server().Restore(ctx, ids["managed"], "missing.zip"); err == nil {
		t.Fatal("missing backup restore accepted")
	}
	if _, err := backend.Server().Restore(ctx, ids["managed"], "../escape.zip"); err == nil {
		t.Fatal("traversal backup name accepted")
	}
	if accepted, err := backend.Server().Restore(ctx, ids["managed"], "backup.zip"); err != nil || accepted["accepted"] != true {
		t.Fatalf("restore = %#v err=%v", accepted, err)
	}
	select {
	case got := <-managed.restored:
		if got != ids["managed"]+":backup.zip" {
			t.Fatalf("restore target = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("managed restore not invoked")
	}
	if _, err := backend.Server().Backup(ctx, ids["serverA"]); err == nil || !strings.Contains(err.Error(), "远程接入") {
		t.Fatalf("remote backup error = %v", err)
	}
	if _, err := backend.Server().Backups(ctx, ids["serverA"]); err == nil || !strings.Contains(err.Error(), "远程接入") {
		t.Fatalf("remote backups error = %v", err)
	}
	// 运行配置读取/更新与异步升级仅适用于托管服务器。
	config, err := backend.Server().Config(ctx, ids["managed"])
	if err != nil || config["core"] != "paper" || config["minMemoryMb"] != float64(1024) {
		t.Fatalf("runtime config = %#v err=%v", config, err)
	}
	updated, err := backend.Server().UpdateConfig(ctx, ids["managed"], 1024, 2048, []string{"-Dfile.encoding=UTF-8"})
	if err != nil || updated["requiresRestart"] != true || updated["minMemoryMb"] != float64(1024) {
		t.Fatalf("update config = %#v err=%v", updated, err)
	}
	if len(managed.configs) != 1 || managed.configs[0] != ids["managed"]+":1024:2048:-Dfile.encoding=UTF-8" {
		t.Fatalf("config updates = %v", managed.configs)
	}
	if _, err := backend.Server().Config(ctx, ids["serverA"]); err == nil || !strings.Contains(err.Error(), "远程接入") {
		t.Fatalf("remote config error = %v", err)
	}
	if _, err := backend.Server().UpdateConfig(ctx, ids["serverA"], 1024, 2048, nil); err == nil || !strings.Contains(err.Error(), "远程接入") {
		t.Fatalf("remote update config error = %v", err)
	}
	if accepted, err := backend.Server().Upgrade(ctx, ids["managed"], "paper", "1.21.4", "v1"); err != nil || accepted["accepted"] != true || accepted["versionId"] != "v1" {
		t.Fatalf("upgrade = %#v err=%v", accepted, err)
	}
	select {
	case got := <-managed.upgraded:
		if got != ids["managed"]+":v1" {
			t.Fatalf("upgrade target = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("managed upgrade not invoked")
	}
	if _, err := backend.Server().Upgrade(ctx, ids["managed"], "paper", "1.21.4", " "); err == nil {
		t.Fatal("empty version ID accepted")
	}
	if _, err := backend.Server().Upgrade(ctx, ids["serverA"], "paper", "1.21.4", "v1"); err == nil || !strings.Contains(err.Error(), "远程接入") {
		t.Fatalf("remote upgrade error = %v", err)
	}
	if accepted, err := backend.Server().Delete(ctx, ids["managed"], false); err != nil || accepted["accepted"] != true || accepted["deleteFiles"] != false {
		t.Fatalf("delete = %#v err=%v", accepted, err)
	}
	select {
	case got := <-managed.deleted:
		if got != ids["managed"]+":false" {
			t.Fatalf("delete target = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("managed delete not invoked")
	}
	if _, err := backend.Server().Delete(ctx, ids["serverA"], false); err == nil || !strings.Contains(err.Error(), "远程接入") {
		t.Fatalf("remote delete error = %v", err)
	}
	if _, err := backend.Server().Install(ctx, map[string]any{"name": "x"}); err == nil {
		t.Fatal("install without version accepted")
	}
	job, err := backend.Server().Install(ctx, map[string]any{
		"name": "新服务器", "subdirectory": "new-server", "core": "paper", "minecraftVersion": "1.21.4",
		"version":     map[string]any{"id": "1.21.4-100", "core": "paper", "minecraftVersion": "1.21.4", "downloadUrl": "https://api.papermc.io/v3/test.jar"},
		"minMemoryMb": 1024, "maxMemoryMb": 2048, "jvmArgs": []any{"-Dfile.encoding=UTF-8"}, "javaVendor": "temurin", "eulaAccepted": true,
	})
	if err != nil || job["jobId"] != "job-1" || job["serverId"] != "server-new" || job["accepted"] != true {
		t.Fatalf("install = %#v err=%v", job, err)
	}
	if len(managed.installs) != 1 || managed.installs[0] != "新服务器:paper:1.21.4:1.21.4-100:https://api.papermc.io/v3/test.jar:new-server:1024:2048" {
		t.Fatalf("install request = %v", managed.installs)
	}
}

func TestPluginAdapterAPIScopesToLinkedConversations(t *testing.T) {
	ctx := context.Background()
	backend, _, _, adapters, ids := newPluginHostFixture(t)
	adapterAPI := backend.Adapter()
	serverA, serverB := ids["serverA"], ids["serverB"]
	adapterA, adapterB := ids["adapterA"], ids["adapterB"]

	list, err := adapterAPI.List(ctx, serverA)
	if err != nil || len(list) != 1 || list[0]["id"] != adapterA || list[0]["type"] != "Onebot11" {
		t.Fatalf("adapter list = %#v err=%v", list, err)
	}
	listB, err := adapterAPI.List(ctx, serverB)
	if err != nil || len(listB) != 1 || listB[0]["id"] != adapterA {
		t.Fatalf("adapter list for serverB = %#v err=%v", listB, err)
	}
	// 未关联当前服务器的适配器被拒绝。
	if _, err := adapterAPI.Groups(ctx, serverA, adapterB); err == nil {
		t.Fatal("unlinked adapter groups accepted")
	}
	if _, err := adapterAPI.Groups(ctx, serverA, adapterA); err != nil {
		t.Fatalf("linked adapter groups: %v", err)
	}
	// 成员、发送、撤回仅允许当前服务器已关联会话。
	if _, err := adapterAPI.Members(ctx, serverA, adapterA, "100"); err != nil {
		t.Fatalf("members: %v", err)
	}
	if _, err := adapterAPI.Members(ctx, serverA, adapterA, "200"); err == nil {
		t.Fatal("members for conversation linked to other server accepted")
	}
	if id, err := adapterAPI.Send(ctx, serverA, adapterA, "group", "100", "hello"); err != nil || id != "message-1" {
		t.Fatalf("send = %q err=%v", id, err)
	}
	if _, err := adapterAPI.Send(ctx, serverA, adapterA, "group", "200", "hello"); err == nil {
		t.Fatal("send to conversation linked to other server accepted")
	}
	if _, err := adapterAPI.Send(ctx, serverA, adapterA, "group", "100", ""); err == nil {
		t.Fatal("empty message accepted")
	}
	if err := adapterAPI.Recall(ctx, serverA, adapterA, "group", "100", "m1"); err != nil {
		t.Fatalf("recall: %v", err)
	}
	if err := adapterAPI.Recall(ctx, serverA, adapterA, "group", "200", "m1"); err == nil {
		t.Fatal("recall for unlinked conversation accepted")
	}
	if err := adapterAPI.Recall(ctx, serverA, adapterA, "channel", "100", "m1"); err == nil {
		t.Fatal("recall for unlinked channel accepted")
	}
	// 群信息要求群关联到当前服务器；guild 仅要求适配器与当前服务器关联。
	if info, err := adapterAPI.Info(ctx, serverA, adapterA, "group", "100"); err != nil || info["id"] != "100" {
		t.Fatalf("group info = %#v err=%v", info, err)
	}
	if _, err := adapterAPI.Info(ctx, serverA, adapterA, "group", "200"); err == nil {
		t.Fatal("group info for unlinked group accepted")
	}
	if _, err := adapterAPI.Info(ctx, serverA, adapterA, "guild", "g1"); err != nil {
		t.Fatalf("guild info: %v", err)
	}
	if _, err := adapterAPI.Info(ctx, serverA, adapterA, "unknown", "x"); err == nil {
		t.Fatal("unknown info target accepted")
	}
	if _, err := adapterAPI.Friends(ctx, serverA, adapterA); err != nil {
		t.Fatalf("friends: %v", err)
	}
	if _, err := adapterAPI.Friends(ctx, serverA, adapterB); err == nil {
		t.Fatal("friends for unlinked adapter accepted")
	}
	if packet, err := adapterAPI.OneBot(ctx, serverA, adapterA, "get_status", map[string]any{"x": float64(1)}); err != nil || packet["retcode"] != float64(0) {
		t.Fatalf("onebot action = %#v err=%v", packet, err)
	}
	if _, err := adapterAPI.OneBot(ctx, serverA, adapterB, "get_status", nil); err == nil {
		t.Fatal("onebot action for unlinked adapter accepted")
	}
	// 适配器连接生命周期：仅已关联当前服务器的适配器可操作；启停/重启异步受理。
	if _, err := adapterAPI.Start(ctx, serverA, adapterA); err != nil {
		t.Fatalf("adapter start: %v", err)
	}
	select {
	case id := <-adapters.started:
		if id != adapterA {
			t.Fatalf("adapter started = %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("adapter start not invoked")
	}
	if _, err := adapterAPI.Stop(ctx, serverA, adapterA); err != nil {
		t.Fatalf("adapter stop: %v", err)
	}
	select {
	case <-adapters.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("adapter stop not invoked")
	}
	if _, err := adapterAPI.Restart(ctx, serverA, adapterA); err != nil {
		t.Fatalf("adapter restart: %v", err)
	}
	select {
	case <-adapters.restarted:
	case <-time.After(2 * time.Second):
		t.Fatal("adapter restart not invoked")
	}
	if result, err := adapterAPI.Test(ctx, serverA, adapterA); err != nil || result["connected"] != true {
		t.Fatalf("adapter test = %#v err=%v", result, err)
	}
	if _, err := adapterAPI.Start(ctx, serverA, adapterB); err == nil {
		t.Fatal("adapter start for unlinked adapter accepted")
	}
	if _, err := adapterAPI.Test(ctx, serverA, adapterB); err == nil {
		t.Fatal("adapter test for unlinked adapter accepted")
	}
	// QQ 官方 Bot 扩展消息同样受服务器会话关联约束。
	if id, err := adapterAPI.SendMarkdown(ctx, serverA, adapterA, "group", "100", "# 标题", "ref1"); err != nil || id != "md-1" {
		t.Fatalf("sendMarkdown = %q err=%v", id, err)
	}
	if _, err := adapterAPI.SendMarkdown(ctx, serverA, adapterA, "group", "200", "# 标题", ""); err == nil {
		t.Fatal("sendMarkdown to unlinked conversation accepted")
	}
	if _, err := adapterAPI.SendMarkdown(ctx, serverA, adapterA, "bad", "100", "# 标题", ""); err == nil {
		t.Fatal("sendMarkdown with invalid peer type accepted")
	}
	if id, err := adapterAPI.SendMedia(ctx, serverA, adapterA, "group", "100", "FI-1", "ref2"); err != nil || id != "media-1" {
		t.Fatalf("sendMedia = %q err=%v", id, err)
	}
	if _, err := adapterAPI.SendMedia(ctx, serverA, adapterA, "channel", "100", "FI-1", ""); err == nil {
		t.Fatal("sendMedia to channel accepted")
	}
	if id, err := adapterAPI.SendCard(ctx, serverA, adapterA, "group", "100", map[string]any{"type": "tuwen"}, "ref3"); err != nil || id != "card-1" {
		t.Fatalf("sendCard = %q err=%v", id, err)
	}
	if _, err := adapterAPI.SendCard(ctx, serverA, adapterA, "private", "200", map[string]any{"type": "tuwen"}, ""); err == nil {
		t.Fatal("sendCard to unlinked private conversation accepted")
	}
	if result, err := adapterAPI.UploadMedia(ctx, serverA, adapterA, "group", "100", 1, "https://example.com/a.png"); err != nil || result["fileInfo"] != "fi-1" {
		t.Fatalf("uploadMedia = %#v err=%v", result, err)
	}
	if _, err := adapterAPI.UploadMedia(ctx, serverA, adapterA, "channel", "100", 1, "https://example.com/a.png"); err == nil {
		t.Fatal("uploadMedia to channel accepted")
	}
	// QQ 高级动作：适配器需关联当前服务器；带 peerType+peerId 时还要求会话关联。
	if result, err := adapterAPI.QQAction(ctx, serverA, adapterA, "guildMembers", map[string]any{"guildId": "g1"}); err != nil || result.(map[string]any)["ok"] != true {
		t.Fatalf("QQAction = %#v err=%v", result, err)
	}
	if _, err := adapterAPI.QQAction(ctx, serverA, adapterA, "sendMediaUrl", map[string]any{"peerType": "group", "peerId": "200", "fileType": 1, "url": "https://example.com/a.png"}); err == nil {
		t.Fatal("QQAction with unlinked conversation accepted")
	}
	if _, err := adapterAPI.QQAction(ctx, serverA, adapterB, "guildMembers", map[string]any{"guildId": "g1"}); err == nil {
		t.Fatal("QQAction for unlinked adapter accepted")
	}
	if _, err := adapterAPI.QQAction(ctx, serverA, adapterA, "sendMediaUrl", map[string]any{"peerType": "group", "peerId": "100", "fileType": 1, "url": "https://example.com/a.png"}); err != nil {
		t.Fatalf("QQAction with linked conversation: %v", err)
	}
	// 实际运行时的调用日志应当只包含已授权服务器的调用。
	joined := strings.Join(adapters.calls, "|")
	if strings.Contains(joined, adapterB) || strings.Contains(joined, ":200") {
		t.Fatalf("unexpected adapter calls: %s", joined)
	}
	if !strings.Contains(joined, "send:"+adapterA+":group:100:hello") || !strings.Contains(joined, "action:"+adapterA+":get_status") {
		t.Fatalf("missing expected adapter calls: %s", joined)
	}
}

func TestPluginServerFilesModulesBackupsAndBridgeAPIs(t *testing.T) {
	ctx := context.Background()
	backend, _, managed, _, ids := newPluginHostFixture(t)
	serverAPI := backend.Server()
	managedID, remoteID := ids["managed"], ids["serverA"]

	files, err := serverAPI.Files(ctx, managedID, "plugins")
	if err != nil || files["path"] != "plugins" {
		t.Fatalf("files = %#v err=%v", files, err)
	}
	entries, ok := files["entries"].([]any)
	if !ok || len(entries) != 1 {
		t.Fatalf("file entries = %#v", files["entries"])
	}
	entry, ok := entries[0].(map[string]any)
	if !ok || entry["name"] != "server.properties" || entry["path"] != "plugins/server.properties" {
		t.Fatalf("file entry = %#v", entries[0])
	}
	read, err := serverAPI.ReadFile(ctx, managedID, "server.properties")
	if err != nil || read["content"] != "difficulty=normal" || read["path"] != "server.properties" {
		t.Fatalf("readFile = %#v err=%v", read, err)
	}
	written, err := serverAPI.WriteFile(ctx, managedID, "server.properties", "difficulty=hard")
	if err != nil || written["content"] != "difficulty=hard" || written["path"] != "server.properties" {
		t.Fatalf("writeFile = %#v err=%v", written, err)
	}

	modules, err := serverAPI.Modules(ctx, managedID, "plugins")
	if err != nil || len(modules) != 1 || modules[0]["name"] != "Demo.jar" || modules[0]["enabled"] != true {
		t.Fatalf("modules = %#v err=%v", modules, err)
	}
	meta, _ := modules[0]["meta"].(map[string]any)
	if meta["name"] != "Demo" || meta["version"] != "1.0.0" {
		t.Fatalf("module meta = %#v", modules[0]["meta"])
	}
	disabled, err := serverAPI.SetModuleEnabled(ctx, managedID, "plugins", "Demo.jar", false)
	if err != nil || disabled["name"] != "Demo.jar" || disabled["enabled"] != false {
		t.Fatalf("setModuleEnabled = %#v err=%v", disabled, err)
	}
	if err := serverAPI.DeleteModule(ctx, managedID, "plugins", "Old.jar"); err != nil {
		t.Fatalf("deleteModule: %v", err)
	}

	locked, err := serverAPI.LockBackup(ctx, managedID, "backup.zip", true)
	if err != nil || locked["name"] != "backup.zip" || locked["locked"] != true {
		t.Fatalf("lockBackup = %#v err=%v", locked, err)
	}
	if err := serverAPI.DeleteBackup(ctx, managedID, "backup.zip"); err != nil {
		t.Fatalf("deleteBackup: %v", err)
	}
	retention, err := serverAPI.SetBackupRetention(ctx, managedID, 5)
	if err != nil || retention["backupRetention"] != 5 {
		t.Fatalf("setBackupRetention = %#v err=%v", retention, err)
	}

	// 文件/模块/备份操作仅适用于本机托管服务器。
	remoteCalls := map[string]func() error{
		"files":        func() error { _, e := serverAPI.Files(ctx, remoteID, ""); return e },
		"readFile":     func() error { _, e := serverAPI.ReadFile(ctx, remoteID, "server.properties"); return e },
		"writeFile":    func() error { _, e := serverAPI.WriteFile(ctx, remoteID, "server.properties", "x"); return e },
		"modules":      func() error { _, e := serverAPI.Modules(ctx, remoteID, "plugins"); return e },
		"toggle":       func() error { _, e := serverAPI.SetModuleEnabled(ctx, remoteID, "plugins", "a.jar", false); return e },
		"deleteMod":    func() error { return serverAPI.DeleteModule(ctx, remoteID, "plugins", "a.jar") },
		"lockBackup":   func() error { _, e := serverAPI.LockBackup(ctx, remoteID, "backup.zip", true); return e },
		"deleteBkp":    func() error { return serverAPI.DeleteBackup(ctx, remoteID, "backup.zip") },
		"setRetention": func() error { _, e := serverAPI.SetBackupRetention(ctx, remoteID, 5); return e },
	}
	for name, call := range remoteCalls {
		if err := call(); err == nil || !strings.Contains(err.Error(), "远程接入") {
			t.Fatalf("%s on remote server error = %v", name, err)
		}
	}

	// Bridge 快照只读，远程与托管服务器均可读取，并透传 refresh。
	for _, target := range []struct {
		id      string
		refresh bool
	}{{remoteID, true}, {managedID, false}} {
		snapshot, err := serverAPI.Bridge(ctx, target.id, target.refresh)
		if err != nil || snapshot["serverId"] != target.id || snapshot["refresh"] != target.refresh {
			t.Fatalf("bridge snapshot = %#v err=%v", snapshot, err)
		}
	}

	wantFileOps := []string{"list:" + managedID + ":plugins", "read:" + managedID + ":server.properties", "write:" + managedID + ":server.properties"}
	wantModuleOps := []string{"list:" + managedID + ":plugins", "enable:" + managedID + ":plugins:Demo.jar:false", "delete:" + managedID + ":plugins:Old.jar"}
	wantBackupOps := []string{"lock:" + managedID + ":backup.zip:true", "delete:" + managedID + ":backup.zip", "retention:" + managedID + ":5"}
	for name, got := range map[string][]string{"file": managed.fileOps, "module": managed.moduleOps, "backup": managed.backupOps} {
		want := map[string][]string{"file": wantFileOps, "module": wantModuleOps, "backup": wantBackupOps}[name]
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("%s ops = %v, want %v", name, got, want)
		}
	}
}

func TestPluginLogsAPIScopedFiltersAndValidation(t *testing.T) {
	ctx := context.Background()
	backend, _, _, _, ids := newPluginHostFixture(t)
	logsAPI := backend.Logs()
	queryPage := func(serverID string, options map[string]any) LogPage {
		t.Helper()
		raw, err := logsAPI.Query(ctx, serverID, options)
		if err != nil {
			t.Fatalf("logs query %#v: %v", options, err)
		}
		data, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		var page LogPage
		if err := json.Unmarshal(data, &page); err != nil {
			t.Fatal(err)
		}
		return page
	}

	// serverId 参数被忽略：即使传入其他服务器，也只返回当前服务器日志。
	page := queryPage(ids["serverA"], map[string]any{
		"levels": []any{"info", "warn"}, "query": "event", "limit": float64(10), "serverId": ids["serverB"],
	})
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Level != "info" || !strings.Contains(page.Items[0].Message, "server A event") {
		t.Fatalf("filtered logs = %#v", page)
	}
	all := queryPage(ids["serverA"], map[string]any{})
	if all.Total != 2 || len(all.Items) != 2 {
		t.Fatalf("scoped logs = %#v", all)
	}
	for _, item := range all.Items {
		if !strings.Contains(item.Message, `"server_id"="`+ids["serverA"]+`"`) {
			t.Fatalf("logs leaked outside server scope: %+v", item)
		}
	}
	warn := queryPage(ids["serverA"], map[string]any{"level": "warn", "limit": "10"})
	if warn.Total != 1 || len(warn.Items) != 1 || warn.Items[0].Level != "warn" {
		t.Fatalf("warn logs = %#v", warn)
	}
	multi := queryPage(ids["serverA"], map[string]any{"levels": "info,warn"})
	if multi.Total != 2 {
		t.Fatalf("multi-level logs = %#v", multi)
	}

	tests := []struct {
		name    string
		options map[string]any
	}{
		{"bad level", map[string]any{"levels": []any{"verbose"}}},
		{"bad level type", map[string]any{"level": 1}},
		{"limit too low", map[string]any{"limit": 0}},
		{"limit too high", map[string]any{"limit": 201}},
		{"limit fractional", map[string]any{"limit": 1.5}},
		{"offset negative", map[string]any{"offset": -1}},
		{"bad from", map[string]any{"from": "not-a-time"}},
		{"from after to", map[string]any{"from": "2027-01-02T00:00:00Z", "to": "2027-01-01T00:00:00Z"}},
		{"bad query type", map[string]any{"query": 12}},
	}
	for _, test := range tests {
		if _, err := logsAPI.Query(ctx, ids["serverA"], test.options); err == nil {
			t.Fatalf("%s accepted: %#v", test.name, test.options)
		}
	}
	if _, err := logsAPI.Query(ctx, "", map[string]any{}); err == nil {
		t.Fatal("logs query without server scope accepted")
	}
}
