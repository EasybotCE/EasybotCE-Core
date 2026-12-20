package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeRuntimePlugin(t *testing.T, root, code string, permissions ...string) string {
	t.Helper()
	entry := filepath.Join(root, "main.js")
	if err := os.WriteFile(entry, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	_ = permissions
	return entry
}

func TestGojaHostAPIsRespectGrantedPermissions(t *testing.T) {
	root := t.TempDir()
	entry := writeRuntimePlugin(t, root, `
module.exports = {
  hasStorage: typeof storage,
  hasHTTP: typeof http,
  hasConfig: typeof config
}`)
	runtime := NewGojaRuntime(time.Second, nil)
	stop, err := runtime.Start(context.Background(), Manifest{ID: "demo"}, entry, Host{
		Root: root, ServerID: "server-a", Permissions: map[string]bool{"log": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	// Without storage/http/config grants the globals must be undefined.
	value, err := evalJS(t, runtime, "demo", "server-a", `[typeof storage, typeof http, typeof config]`)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := value.([]any)
	if len(list) != 3 || strings.Join(sprintAll(list), ",") != "undefined,undefined,undefined" {
		t.Fatalf("ungranted host APIs leaked: %#v", value)
	}
}

func TestGojaCommandAliasArrayAndStopCleanup(t *testing.T) {
	root := t.TempDir()
	entry := writeRuntimePlugin(t, root, `registerCommand("echo", "hello", {alias: ["hi", "hey"], handler: function () { return "ok"; }}); module.exports = {};`)
	commands := NewCommandRegistry()
	runtime := NewGojaRuntime(time.Second, nil)
	stop, err := runtime.Start(context.Background(), Manifest{ID: "demo"}, entry, Host{
		Root: root, ServerID: "server-a", Permissions: map[string]bool{"command": true}, Commands: commands,
	})
	if err != nil {
		t.Fatal(err)
	}
	items := commands.ListForServer("server-a")
	if len(items) != 1 || strings.Join(items[0].Aliases, ",") != "hi,hey" {
		t.Fatalf("aliases=%+v", items)
	}
	stop()
	if got := commands.ListForServer("server-a"); len(got) != 0 {
		t.Fatalf("plugin commands survived stop: %+v", got)
	}
}

func TestGojaGrantedStorageIsBoundAndPersistent(t *testing.T) {
	root := t.TempDir()
	entry := writeRuntimePlugin(t, root, `module.exports = {ready:true}`)
	config, storage, err := NewHostData(t.TempDir(), "demo", "server-a", json.RawMessage(`{"limit":5}`))
	if err != nil {
		t.Fatal(err)
	}
	runtime := NewGojaRuntime(time.Second, nil)
	stop, err := runtime.Start(context.Background(), Manifest{ID: "demo"}, entry, Host{
		Root: root, ServerID: "server-a", Permissions: map[string]bool{"log": true, "config": true, "storage": true},
		Config: config, Storage: storage,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if _, err = evalJS(t, runtime, "demo", "server-a", `storage.set("key", {value: 1}); storage.set("key", {value: 2})`); err != nil {
		t.Fatal(err)
	}
	value, err := evalJS(t, runtime, "demo", "server-a", `storage.get("key")`)
	if err != nil {
		t.Fatal(err)
	}
	if object, ok := value.(map[string]any); !ok || object["value"] != float64(2) {
		t.Fatalf("storage round trip: %#v", value)
	}
	// Config falls back to the binding defaults exposed through Host.ConfigValues.
	configValue, err := evalJS(t, runtime, "demo", "server-a", `config.get("limit")`)
	if err != nil || configValue != float64(5) {
		t.Fatalf("config defaults: %#v err=%v", configValue, err)
	}
}

func TestManifestConfigSchemaDefaultsAreAppliedBeforeBindingValues(t *testing.T) {
	merged := mergeConfigSchemaDefaults(json.RawMessage(`{"type":"object","properties":{"greeting":{"default":"hello"},"limit":{"default":3}}}`), json.RawMessage(`{"limit":9}`))
	var values map[string]any
	if err := json.Unmarshal(merged, &values); err != nil {
		t.Fatal(err)
	}
	if values["greeting"] != "hello" || values["limit"] != float64(9) {
		t.Fatalf("defaults=%s", merged)
	}
}

func TestGojaRequireCannotEscapeInstallation(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "plugin")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "secret.js"), []byte(`module.exports = "secret"`), 0600); err != nil {
		t.Fatal(err)
	}
	entry := writeRuntimePlugin(t, root, `module.exports = 1`)
	runtime := NewGojaRuntime(time.Second, nil)
	stop, err := runtime.Start(context.Background(), Manifest{ID: "demo"}, entry, Host{Root: root, ServerID: "server-a", Permissions: map[string]bool{"log": true}})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for _, specifier := range []string{`../secret`, `../secret.js`, filepath.Join(parent, "secret.js")} {
		_, err = evalJS(t, runtime, "demo", "server-a", `require(`+quoteJS(specifier)+`)`)
		if err == nil {
			t.Fatalf("require escaped installation: %s", specifier)
		}
	}
}

func TestGojaCallbackTimeoutInterruptsRunawayLoop(t *testing.T) {
	root := t.TempDir()
	entry := writeRuntimePlugin(t, root, `
on("demo.loop", function () { while (true) {} })`)
	runtime := NewGojaRuntime(50*time.Millisecond, nil)
	events := NewEventBus()
	events.SetAuthorizer(func(pluginID, serverID string) bool { return serverID == "server-a" })
	stop, err := runtime.Start(context.Background(), Manifest{ID: "demo"}, entry, Host{
		Root: root, ServerID: "server-a", Permissions: map[string]bool{"log": true, "events": true}, Events: events,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	started := time.Now()
	result, err := events.Publish(context.Background(), EventEnvelope{Type: "demo.loop", ServerID: "server-a"})
	if err == nil && len(result.Errors) == 0 {
		t.Fatal("expected timeout error")
	}
	if time.Since(started) > 5*time.Second {
		t.Fatalf("runaway loop not interrupted promptly: %s", time.Since(started))
	}
	// The runtime must remain usable after a timed-out callback.
	if _, err = evalJS(t, runtime, "demo", "server-a", `1+1`); err != nil {
		t.Fatalf("runtime unusable after timeout: %v", err)
	}
}

func TestGojaRepeatedFailuresOpenCircuit(t *testing.T) {
	root := t.TempDir()
	entry := writeRuntimePlugin(t, root, `on("demo.fail", function () { throw new Error("boom") })`)
	runtime := NewGojaRuntime(200*time.Millisecond, nil)
	events := NewEventBus()
	events.SetAuthorizer(func(string, string) bool { return true })
	failures := make(chan error, 4)
	stop, err := runtime.Start(context.Background(), Manifest{ID: "demo"}, entry, Host{
		Root: root, ServerID: "server-a", Permissions: map[string]bool{"log": true, "events": true}, Events: events,
		OnFailure: func(failure error) { failures <- failure },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for range 3 {
		_, _ = events.Publish(context.Background(), EventEnvelope{Type: "demo.fail", ServerID: "server-a"})
	}
	select {
	case <-failures:
	case <-time.After(3 * time.Second):
		t.Fatal("circuit breaker never reported a failure")
	}
}

// evalJS runs a script inside a live plugin VM through the same serialized,
// deadline-bounded entry point used for event and page callbacks.
func evalJS(t *testing.T, runtime *GojaRuntime, pluginID, serverID, script string) (any, error) {
	t.Helper()
	instance := runtime.getRuntime(pluginID, serverID)
	if instance == nil {
		return nil, os.ErrNotExist
	}
	var out any
	err := runtime.execute(instance, context.Background(), func() error {
		value, err := instance.vm.RunString(script)
		if err != nil {
			return err
		}
		exported := value.Export()
		if exported == nil {
			return nil
		}
		data, err := json.Marshal(exported)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, &out)
	})
	return out, err
}

func sprintAll(values []any) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, valueString(value))
	}
	return out
}

func valueString(value any) string {
	switch typed := value.(type) {
	case nil:
		return "undefined"
	case string:
		return typed
	default:
		data, _ := json.Marshal(typed)
		return string(data)
	}
}

func quoteJS(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func TestInvalidConfigIsNotSilentlyReplaced(t *testing.T) {
	good := json.RawMessage(`{"custom":42}`)
	if string(mergeConfigSchemaDefaults(nil, good)) != string(good) {
		t.Fatal("lost binding without schema")
	}
	bad := json.RawMessage(`[]`)
	if string(mergeConfigSchemaDefaults(good, bad)) != string(bad) {
		t.Fatal("corruption hidden")
	}
}
func TestGojaRejectsOversizedAliasArray(t *testing.T) {
	root := t.TempDir()
	entry := writeRuntimePlugin(t, root, `registerCommand("echo","hello",{alias:new Array(17),handler:function(){}});`)
	runtime := NewGojaRuntime(time.Second, nil)
	commands := NewCommandRegistry()
	stop, err := runtime.Start(context.Background(), Manifest{ID: "demo"}, entry, Host{Root: root, ServerID: "s", Permissions: map[string]bool{"command": true}, Commands: commands})
	if stop != nil {
		defer stop()
	}
	if err == nil || len(commands.ListForServer("s")) != 0 {
		t.Fatal("oversized aliases accepted")
	}
}
