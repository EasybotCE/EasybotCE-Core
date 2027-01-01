package plugin

import (
	"context"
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
		`[route.list().length, server.status() === null, server.start() === null, adapter.list().length, adapter.send("a","group","1","x") === null, adapter.onebot("a","get_status",{}) === null]`)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := value.([]any)
	if len(list) != 6 || list[0] != float64(0) || list[1] != true || list[2] != true || list[3] != float64(0) || list[4] != true || list[5] != true {
		t.Fatalf("ungranted extended APIs not inert: %#v", value)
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
	if _, err = evalJS(t, runtime, "demo", "server-a", `server.start(); server.stop(); server.restart(); server.console("list"); server.sendChat("hello"); server.runCommand("Alice", "say hi")`); err != nil {
		t.Fatal(err)
	}
	wantServerCalls := []string{
		"status:server-a", "start:server-a", "stop:server-a", "restart:server-a",
		"console:list:server-a", "sendChat:hello:server-a", "runCommand:Alice:say hi:server-a",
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
		`adapter.list(); adapter.groups("adapter-1"); adapter.members("adapter-1","100"); adapter.send("adapter-1","group","100","hi"); adapter.recall("adapter-1","group","100","m1"); adapter.info("adapter-1","group","100"); adapter.friends("adapter-1"); adapter.onebot("adapter-1","get_status",{flag:true})`); err != nil {
		t.Fatal(err)
	}
	wantAdapterCalls := []string{
		"list:server-a", "groups:adapter-1:server-a", "members:adapter-1:100:server-a",
		"send:adapter-1:group:100:hi:server-a", "recall:adapter-1:group:100:m1:server-a",
		"info:adapter-1:group:100:server-a", "friends:adapter-1:server-a", "onebot:adapter-1:get_status:server-a",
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
