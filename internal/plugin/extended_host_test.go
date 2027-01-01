package plugin

import (
	"context"
	"strconv"
	"testing"
	"time"
)

type stubRouteAPI struct {
	calls    int
	serverID string
}

func (s *stubRouteAPI) List(_ context.Context, serverID string) ([]map[string]any, error) {
	s.calls++
	s.serverID = serverID
	return []map[string]any{{"id": "route-1", "type": "message", "serverId": serverID}}, nil
}

type stubServerAPI struct{ stubbedCalls []string }

func (s *stubServerAPI) record(op, serverID string) {
	s.stubbedCalls = append(s.stubbedCalls, op+":"+serverID)
}
func (s *stubServerAPI) Status(_ context.Context, serverID string) (map[string]any, error) {
	s.record("status", serverID)
	return map[string]any{"serverId": serverID, "name": "Survival", "managed": true}, nil
}
func (s *stubServerAPI) Start(_ context.Context, serverID string) (map[string]any, error) {
	s.record("start", serverID)
	return map[string]any{"accepted": true, "operation": "start", "serverId": serverID}, nil
}
func (s *stubServerAPI) Stop(_ context.Context, serverID string) (map[string]any, error) {
	s.record("stop", serverID)
	return map[string]any{"accepted": true, "operation": "stop", "serverId": serverID}, nil
}
func (s *stubServerAPI) Restart(_ context.Context, serverID string) (map[string]any, error) {
	s.record("restart", serverID)
	return map[string]any{"accepted": true, "operation": "restart", "serverId": serverID}, nil
}
func (s *stubServerAPI) Console(_ context.Context, serverID, command string) (map[string]any, error) {
	s.record("console:"+command, serverID)
	return map[string]any{"serverId": serverID, "command": command, "accepted": true}, nil
}
func (s *stubServerAPI) SendChat(_ context.Context, serverID, text string) error {
	s.record("sendChat:"+text, serverID)
	return nil
}
func (s *stubServerAPI) RunCommand(_ context.Context, serverID, player, command string) (map[string]any, error) {
	s.record("runCommand:"+player+":"+command, serverID)
	return map[string]any{"serverId": serverID, "playerName": player, "command": command, "output": "ok"}, nil
}
func (s *stubServerAPI) Backup(_ context.Context, serverID string) (map[string]any, error) {
	s.record("backup", serverID)
	return map[string]any{"accepted": true, "operation": "backup", "serverId": serverID}, nil
}
func (s *stubServerAPI) Backups(_ context.Context, serverID string) ([]map[string]any, error) {
	s.record("backups", serverID)
	return []map[string]any{{"name": "backup.zip"}}, nil
}
func (s *stubServerAPI) Restore(_ context.Context, serverID, file string) (map[string]any, error) {
	s.record("restore:"+file, serverID)
	return map[string]any{"accepted": true, "file": file, "serverId": serverID}, nil
}
func (s *stubServerAPI) Config(_ context.Context, serverID string) (map[string]any, error) {
	s.record("config", serverID)
	return map[string]any{"core": "paper", "minMemoryMb": 1024, "maxMemoryMb": 2048}, nil
}
func (s *stubServerAPI) UpdateConfig(_ context.Context, serverID string, minMemoryMB, maxMemoryMB int, jvmArgs []string) (map[string]any, error) {
	s.record("updateConfig", serverID)
	return map[string]any{"minMemoryMb": minMemoryMB, "maxMemoryMb": maxMemoryMB, "requiresRestart": true}, nil
}
func (s *stubServerAPI) Upgrade(_ context.Context, serverID, core, minecraftVersion, versionID string) (map[string]any, error) {
	s.record("upgrade:"+versionID, serverID)
	return map[string]any{"accepted": true, "versionId": versionID, "serverId": serverID}, nil
}
func (s *stubServerAPI) Delete(_ context.Context, serverID string, deleteFiles bool) (map[string]any, error) {
	s.record("delete", serverID)
	return map[string]any{"accepted": true, "serverId": serverID, "deleteFiles": deleteFiles}, nil
}
func (s *stubServerAPI) Install(_ context.Context, options map[string]any) (map[string]any, error) {
	name, _ := options["name"].(string)
	s.stubbedCalls = append(s.stubbedCalls, "install:"+name)
	return map[string]any{"accepted": true, "jobId": "job-1", "serverId": "server-new"}, nil
}
func (s *stubServerAPI) Files(_ context.Context, serverID, path string) (map[string]any, error) {
	s.record("files:"+path, serverID)
	return map[string]any{"path": path, "entries": []any{map[string]any{"name": "server.properties", "path": "server.properties"}}}, nil
}
func (s *stubServerAPI) ReadFile(_ context.Context, serverID, path string) (map[string]any, error) {
	s.record("readFile:"+path, serverID)
	return map[string]any{"path": path, "content": "difficulty=normal"}, nil
}
func (s *stubServerAPI) WriteFile(_ context.Context, serverID, path, content string) (map[string]any, error) {
	s.record("writeFile:"+path+":"+content, serverID)
	return map[string]any{"path": path, "content": content}, nil
}
func (s *stubServerAPI) Modules(_ context.Context, serverID, kind string) ([]map[string]any, error) {
	s.record("modules:"+kind, serverID)
	return []map[string]any{{"name": "Demo.jar", "directory": kind, "enabled": true, "meta": map[string]any{"name": "Demo", "version": "1.0.0"}}}, nil
}
func (s *stubServerAPI) SetModuleEnabled(_ context.Context, serverID, kind, name string, enabled bool) (map[string]any, error) {
	s.record("setModuleEnabled:"+kind+":"+name+":"+strconv.FormatBool(enabled), serverID)
	return map[string]any{"name": name, "directory": kind, "enabled": enabled}, nil
}
func (s *stubServerAPI) DeleteModule(_ context.Context, serverID, kind, name string) error {
	s.record("deleteModule:"+kind+":"+name, serverID)
	return nil
}
func (s *stubServerAPI) Bridge(_ context.Context, serverID string, refresh bool) (map[string]any, error) {
	s.record("bridge:"+strconv.FormatBool(refresh), serverID)
	return map[string]any{"serverId": serverID, "refresh": refresh, "connection": map[string]any{"state": "online"}}, nil
}
func (s *stubServerAPI) LockBackup(_ context.Context, serverID, name string, locked bool) (map[string]any, error) {
	s.record("lockBackup:"+name+":"+strconv.FormatBool(locked), serverID)
	return map[string]any{"name": name, "locked": locked}, nil
}
func (s *stubServerAPI) DeleteBackup(_ context.Context, serverID, name string) error {
	s.record("deleteBackup:"+name, serverID)
	return nil
}
func (s *stubServerAPI) SetBackupRetention(_ context.Context, serverID string, retention int) (map[string]any, error) {
	s.record("setBackupRetention:"+strconv.Itoa(retention), serverID)
	return map[string]any{"backupRetention": retention}, nil
}

type stubLogsAPI struct {
	calls    []string
	serverID string
	options  map[string]any
}

func (s *stubLogsAPI) Query(_ context.Context, serverID string, options map[string]any) (map[string]any, error) {
	s.calls = append(s.calls, "query")
	s.serverID = serverID
	s.options = options
	return map[string]any{"items": []map[string]any{{"level": "info", "message": "server event"}}, "total": 2, "limit": 10, "offset": 0}, nil
}

type stubAdapterAPI struct{ calls []string }

func (s *stubAdapterAPI) log(op, serverID string) { s.calls = append(s.calls, op+":"+serverID) }
func (s *stubAdapterAPI) List(_ context.Context, serverID string) ([]map[string]any, error) {
	s.log("list", serverID)
	return []map[string]any{{"id": "adapter-1", "type": "Onebot11"}}, nil
}
func (s *stubAdapterAPI) Groups(_ context.Context, serverID, adapterID string) ([]map[string]any, error) {
	s.log("groups:"+adapterID, serverID)
	return []map[string]any{{"group_id": 100, "group_name": "群"}}, nil
}
func (s *stubAdapterAPI) Members(_ context.Context, serverID, adapterID, groupID string) ([]map[string]any, error) {
	s.log("members:"+adapterID+":"+groupID, serverID)
	return []map[string]any{{"id": "7", "name": "member"}}, nil
}
func (s *stubAdapterAPI) Send(_ context.Context, serverID, adapterID, peerType, peerID, message string) (string, error) {
	s.log("send:"+adapterID+":"+peerType+":"+peerID+":"+message, serverID)
	return "message-1", nil
}
func (s *stubAdapterAPI) Recall(_ context.Context, serverID, adapterID, peerType, peerID, messageID string) error {
	s.log("recall:"+adapterID+":"+peerType+":"+peerID+":"+messageID, serverID)
	return nil
}
func (s *stubAdapterAPI) Info(_ context.Context, serverID, adapterID, targetType, targetID string) (map[string]any, error) {
	s.log("info:"+adapterID+":"+targetType+":"+targetID, serverID)
	return map[string]any{"id": targetID, "name": "群信息"}, nil
}
func (s *stubAdapterAPI) Friends(_ context.Context, serverID, adapterID string) ([]map[string]any, error) {
	s.log("friends:"+adapterID, serverID)
	return []map[string]any{{"user_id": 10001}}, nil
}
func (s *stubAdapterAPI) OneBot(_ context.Context, serverID, adapterID, action string, params map[string]any) (map[string]any, error) {
	s.log("onebot:"+adapterID+":"+action, serverID)
	return map[string]any{"retcode": float64(0), "params": params}, nil
}
func (s *stubAdapterAPI) Start(_ context.Context, serverID, adapterID string) (map[string]any, error) {
	s.log("start:"+adapterID, serverID)
	return map[string]any{"accepted": true, "operation": "start", "adapterId": adapterID}, nil
}
func (s *stubAdapterAPI) Stop(_ context.Context, serverID, adapterID string) (map[string]any, error) {
	s.log("stop:"+adapterID, serverID)
	return map[string]any{"accepted": true, "operation": "stop", "adapterId": adapterID}, nil
}
func (s *stubAdapterAPI) Restart(_ context.Context, serverID, adapterID string) (map[string]any, error) {
	s.log("restart:"+adapterID, serverID)
	return map[string]any{"accepted": true, "operation": "restart", "adapterId": adapterID}, nil
}
func (s *stubAdapterAPI) Test(_ context.Context, serverID, adapterID string) (map[string]any, error) {
	s.log("test:"+adapterID, serverID)
	return map[string]any{"connected": true, "adapterId": adapterID}, nil
}
func (s *stubAdapterAPI) SendMarkdown(_ context.Context, serverID, adapterID, peerType, peerID, content, reference string) (string, error) {
	s.log("sendMarkdown:"+adapterID+":"+peerType+":"+peerID+":"+content+":"+reference, serverID)
	return "md-1", nil
}
func (s *stubAdapterAPI) SendMedia(_ context.Context, serverID, adapterID, peerType, peerID, fileInfo, reference string) (string, error) {
	s.log("sendMedia:"+adapterID+":"+peerType+":"+peerID+":"+fileInfo+":"+reference, serverID)
	return "media-1", nil
}
func (s *stubAdapterAPI) SendCard(_ context.Context, serverID, adapterID, peerType, peerID string, card map[string]any, reference string) (string, error) {
	s.log("sendCard:"+adapterID+":"+peerType+":"+peerID+":"+reference, serverID)
	return "card-1", nil
}
func (s *stubAdapterAPI) UploadMedia(_ context.Context, serverID, adapterID, peerType, peerID string, fileType int, fileURL string) (map[string]any, error) {
	s.log("uploadMedia:"+adapterID+":"+peerType+":"+peerID+":"+fileURL, serverID)
	return map[string]any{"fileInfo": "fi-1", "fileType": fileType}, nil
}
func (s *stubAdapterAPI) QQAction(_ context.Context, serverID, adapterID, action string, params map[string]any) (any, error) {
	s.log("qq:"+adapterID+":"+action, serverID)
	return map[string]any{"ok": true, "action": action}, nil
}

func TestGojaExtendedHostAPIsRequirePermission(t *testing.T) {
	root := t.TempDir()
	entry := writeRuntimePlugin(t, root, `module.exports = {ready: true}`)
	routes := &stubRouteAPI{}
	servers := &stubServerAPI{}
	adapters := &stubAdapterAPI{}
	runtime := NewGojaRuntime(time.Second, nil)
	stop, err := runtime.Start(context.Background(), Manifest{ID: "demo"}, entry, Host{
		Root: root, ServerID: "server-a",
		Permissions: map[string]bool{"log": true},
		Route:       routes, Server: servers, Adapter: adapters,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	value, err := evalJS(t, runtime, "demo", "server-a",
		`[route.list().length, server.status() === null, server.start() === null, server.backup() === null, server.backups() === null, server.restore("b.zip") === null, server.config() === null, server.updateConfig({minMemoryMb:1024,maxMemoryMb:2048}) === null, server.upgrade("","","v1") === null, server.delete({deleteFiles:false}) === null, server.install({name:"x"}) === null, adapter.list().length, adapter.send("a","group","1","x") === null, adapter.onebot("a","get_status",{}) === null, adapter.start("a") === null, adapter.stop("a") === null, adapter.restart("a") === null, adapter.test("a") === null, adapter.sendMarkdown("a","group","1","# hi","") === null, adapter.sendMedia("a","group","1","fi","") === null, adapter.sendCard("a","group","1",{type:"tuwen"},"") === null, adapter.uploadMedia("a","group","1",1,"https://example.com/a.png") === null, adapter.qq("a","guildMembers",{}) === null]`)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := value.([]any)
	if len(list) != 23 {
		t.Fatalf("ungranted extended APIs: %#v", value)
	}
	for i, item := range list {
		switch i {
		case 0, 11:
			if item != float64(0) {
				t.Fatalf("ungranted extended API %d = %#v", i, item)
			}
		default:
			if item != true {
				t.Fatalf("ungranted extended API %d = %#v", i, item)
			}
		}
	}
	if routes.calls != 0 || len(servers.stubbedCalls) != 0 || len(adapters.calls) != 0 {
		t.Fatalf("backend invoked without permission: route=%d server=%v adapter=%v", routes.calls, servers.stubbedCalls, adapters.calls)
	}
}

func TestGojaExtendedHostAPIsUseInjectedServerScope(t *testing.T) {
	root := t.TempDir()
	entry := writeRuntimePlugin(t, root, `module.exports = {ready: true}`)
	routes := &stubRouteAPI{}
	servers := &stubServerAPI{}
	adapters := &stubAdapterAPI{}
	runtime := NewGojaRuntime(2*time.Second, nil)
	stop, err := runtime.Start(context.Background(), Manifest{ID: "demo"}, entry, Host{
		Root: root, ServerID: "server-a",
		Permissions: map[string]bool{"log": true, "route": true, "server": true, "adapter": true},
		Route:       routes, Server: servers, Adapter: adapters,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	value, err := evalJS(t, runtime, "demo", "server-a", `route.list()`)
	if err != nil {
		t.Fatal(err)
	}
	items, _ := value.([]any)
	if len(items) != 1 || routes.serverID != "server-a" {
		t.Fatalf("route.list = %#v, server scope = %q", value, routes.serverID)
	}

	value, err = evalJS(t, runtime, "demo", "server-a", `server.status()`)
	if err != nil {
		t.Fatal(err)
	}
	status, _ := value.(map[string]any)
	if status["name"] != "Survival" || status["serverId"] != "server-a" {
		t.Fatalf("server.status = %#v", value)
	}
	if _, err = evalJS(t, runtime, "demo", "server-a", `server.start(); server.stop(); server.restart(); server.console("list"); server.sendChat("hello"); server.runCommand("Alice", "say hi"); server.backup(); server.backups(); server.restore("backup.zip"); server.config(); server.updateConfig({minMemoryMb:1024,maxMemoryMb:2048,jvmArgs:["-Dfile.encoding=UTF-8"]}); server.upgrade("paper","1.21.4","v1"); server.delete({deleteFiles:false}); server.install({name:"New"})`); err != nil {
		t.Fatal(err)
	}
	wantServerCalls := []string{
		"status:server-a", "start:server-a", "stop:server-a", "restart:server-a",
		"console:list:server-a", "sendChat:hello:server-a", "runCommand:Alice:say hi:server-a",
		"backup:server-a", "backups:server-a", "restore:backup.zip:server-a",
		"config:server-a", "updateConfig:server-a", "upgrade:v1:server-a",
		"delete:server-a", "install:New",
	}
	if len(servers.stubbedCalls) != len(wantServerCalls) {
		t.Fatalf("server calls = %v", servers.stubbedCalls)
	}
	for i := range wantServerCalls {
		if servers.stubbedCalls[i] != wantServerCalls[i] {
			t.Fatalf("server calls = %v", servers.stubbedCalls)
		}
	}

	if _, err = evalJS(t, runtime, "demo", "server-a",
		`adapter.list(); adapter.groups("adapter-1"); adapter.members("adapter-1","100"); adapter.send("adapter-1","group","100","hi"); adapter.recall("adapter-1","group","100","m1"); adapter.info("adapter-1","group","100"); adapter.friends("adapter-1"); adapter.onebot("adapter-1","get_status",{flag:true}); adapter.start("adapter-1"); adapter.stop("adapter-1"); adapter.restart("adapter-1"); adapter.test("adapter-1"); adapter.sendMarkdown("adapter-1","group","100","# hi","ref1"); adapter.sendMedia("adapter-1","group","100","FI","ref2"); adapter.sendCard("adapter-1","group","100",{type:"tuwen",content:{}},"ref3"); adapter.uploadMedia("adapter-1","group","100",1,"https://example.com/a.png"); adapter.qq("adapter-1","guildMembers",{guildId:"g1"})`); err != nil {
		t.Fatal(err)
	}
	wantAdapterCalls := []string{
		"list:server-a", "groups:adapter-1:server-a", "members:adapter-1:100:server-a",
		"send:adapter-1:group:100:hi:server-a", "recall:adapter-1:group:100:m1:server-a",
		"info:adapter-1:group:100:server-a", "friends:adapter-1:server-a", "onebot:adapter-1:get_status:server-a",
		"start:adapter-1:server-a", "stop:adapter-1:server-a", "restart:adapter-1:server-a", "test:adapter-1:server-a",
		"sendMarkdown:adapter-1:group:100:# hi:ref1:server-a", "sendMedia:adapter-1:group:100:FI:ref2:server-a",
		"sendCard:adapter-1:group:100:ref3:server-a", "uploadMedia:adapter-1:group:100:https://example.com/a.png:server-a",
		"qq:adapter-1:guildMembers:server-a",
	}
	if len(adapters.calls) != len(wantAdapterCalls) {
		t.Fatalf("adapter calls = %v", adapters.calls)
	}
	for i := range wantAdapterCalls {
		if adapters.calls[i] != wantAdapterCalls[i] {
			t.Fatalf("adapter calls = %v", adapters.calls)
		}
	}
	// 返回的标量值也应可读。
	value, err = evalJS(t, runtime, "demo", "server-a", `adapter.send("adapter-1","group","100","hi")`)
	if err != nil || value != "message-1" {
		t.Fatalf("adapter.send result = %#v err=%v", value, err)
	}
}

func TestGojaExpandedServerAndLogsAPIsRequirePermission(t *testing.T) {
	root := t.TempDir()
	entry := writeRuntimePlugin(t, root, `module.exports = {ready: true}`)
	servers := &stubServerAPI{}
	logsAPI := &stubLogsAPI{}
	runtime := NewGojaRuntime(time.Second, nil)
	stop, err := runtime.Start(context.Background(), Manifest{ID: "expanded-denied"}, entry, Host{
		Root: root, ServerID: "server-a",
		Permissions: map[string]bool{"log": true},
		Server:      servers, Logs: logsAPI,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	value, err := evalJS(t, runtime, "expanded-denied", "server-a",
		`[server.files("") === null, server.readFile("server.properties") === null, server.writeFile("server.properties","x") === null, server.modules("plugins") === null, server.setModuleEnabled("plugins","a.jar",false) === null, server.deleteModule("plugins","a.jar") === null, server.bridge() === null, server.lockBackup("b.zip",true) === null, server.deleteBackup("b.zip") === null, server.setBackupRetention(5) === null, logs.query({}).items.length]`)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := value.([]any)
	if len(list) != 11 {
		t.Fatalf("ungranted expanded APIs: %#v", value)
	}
	for i := 0; i < 10; i++ {
		if list[i] != true {
			t.Fatalf("ungranted expanded API %d = %#v", i, list[i])
		}
	}
	if list[10] != float64(0) {
		t.Fatalf("ungranted logs.query items = %#v", list[10])
	}
	if len(servers.stubbedCalls) != 0 || len(logsAPI.calls) != 0 {
		t.Fatalf("backend invoked without permission: server=%v logs=%v", servers.stubbedCalls, logsAPI.calls)
	}
}

func TestGojaExpandedServerAndLogsAPIsUseInjectedServerScope(t *testing.T) {
	root := t.TempDir()
	entry := writeRuntimePlugin(t, root, `module.exports = {ready: true}`)
	servers := &stubServerAPI{}
	logsAPI := &stubLogsAPI{}
	runtime := NewGojaRuntime(2*time.Second, nil)
	stop, err := runtime.Start(context.Background(), Manifest{ID: "expanded-scope"}, entry, Host{
		Root: root, ServerID: "server-a",
		Permissions: map[string]bool{"log": true, "server": true, "logs": true},
		Server:      servers, Logs: logsAPI,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	value, err := evalJS(t, runtime, "expanded-scope", "server-a", `
	var root = server.files();
	var listed = server.files("plugins");
	var read = server.readFile("server.properties");
	var written = server.writeFile("server.properties", "difficulty=hard");
	var mods = server.modules("plugins");
	var toggled = server.setModuleEnabled("plugins", "Demo.jar", false);
	var removed = server.deleteModule("plugins", "Old.jar");
	var defaultBridge = server.bridge();
	var freshBridge = server.bridge(true);
	var locked = server.lockBackup("backup.zip", true);
	var unlocked = server.lockBackup("backup.zip", false);
	var dropped = server.deleteBackup("backup.zip");
	var retention = server.setBackupRetention(5);
	var page = logs.query({levels: ["warn", "WARN"], query: "port", serverId: "other-server", limit: 10});
	[root.path, listed.path, read.content, written.content, mods[0].meta.name, toggled.enabled, removed,
	 defaultBridge.refresh, freshBridge.refresh, locked.locked, unlocked.locked, dropped,
	 retention.backupRetention, page.total, page.items.length]`)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := value.([]any)
	want := []any{"", "plugins", "difficulty=normal", "difficulty=hard", "Demo", false, true, false, true, true, false, true, float64(5), float64(2), float64(1)}
	if len(list) != len(want) {
		t.Fatalf("expanded API results = %#v", value)
	}
	for i := range want {
		if list[i] != want[i] {
			t.Fatalf("expanded API result %d = %#v, want %#v", i, list[i], want[i])
		}
	}
	wantServerCalls := []string{
		"files::server-a", "files:plugins:server-a", "readFile:server.properties:server-a",
		"writeFile:server.properties:difficulty=hard:server-a", "modules:plugins:server-a",
		"setModuleEnabled:plugins:Demo.jar:false:server-a", "deleteModule:plugins:Old.jar:server-a",
		"bridge:false:server-a", "bridge:true:server-a", "lockBackup:backup.zip:true:server-a",
		"lockBackup:backup.zip:false:server-a", "deleteBackup:backup.zip:server-a", "setBackupRetention:5:server-a",
	}
	if len(servers.stubbedCalls) != len(wantServerCalls) {
		t.Fatalf("server calls = %v", servers.stubbedCalls)
	}
	for i := range wantServerCalls {
		if servers.stubbedCalls[i] != wantServerCalls[i] {
			t.Fatalf("server calls = %v", servers.stubbedCalls)
		}
	}
	if len(logsAPI.calls) != 1 || logsAPI.serverID != "server-a" {
		t.Fatalf("logs calls = %v server=%q", logsAPI.calls, logsAPI.serverID)
	}
	if logsAPI.options["query"] != "port" || logsAPI.options["serverId"] != "other-server" {
		t.Fatalf("logs options = %#v", logsAPI.options)
	}
}
