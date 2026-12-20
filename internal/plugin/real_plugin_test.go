package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"easybot/internal/model"
)

// realPluginMain exercises the documented guest surface end to end: lifecycle,
// event subscription, command registration, page registration, config and storage.
const realPluginMain = `
module.exports = { loaded: true }

var calls = []

on('demo.tick', function (event) {
  calls.push(event.type)
  return true
})

registerCommand('ping', 'ping', {
  match: 'exact',
  prefix: '/',
  permission: 'all',
  handler: function (input) {
    return 'pong:' + input.args.join(',')
  }
})

registerPage('status', 'Status', {
  type: 'object',
  fields: [
    { name: 'note', type: 'string', label: 'Note', default: 'hello' }
  ]
}, {
  load: function (req) {
    return { serverId: req.serverId, calls: calls.length, stored: storage.get('key') }
  },
  actions: {
    save: function (req) {
      storage.set('key', req.input)
      return { saved: req.input }
    }
  }
})
`

type sampleServerRepo struct{ disabled map[string]bool }

func (s sampleServerRepo) Get(_ context.Context, kind, id string) (model.Record, error) {
	if kind != "servers" || id == "" || s.disabled[id] {
		return model.Record{}, os.ErrNotExist
	}
	return model.Record{ID: id, Kind: kind, Name: "Server " + id, Enabled: true}, nil
}

func TestRealPluginFullLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real plugin integration in short mode")
	}
	root := t.TempDir()
	writePluginManifest(t, root, Manifest{
		SchemaVersion: 1, ID: "sample", Name: "Sample", Version: "1.0.0", Entry: "main.js",
		Permissions: []string{"events", "command", "ui", "storage", "config", "log"},
	}, "main.js", realPluginMain)

	repo := &FileRepository{Path: filepath.Join(root, "state.json")}
	dataRoot := filepath.Join(root, "data")
	hostFactory := func(pluginID, serverID string, _ []string, config json.RawMessage) Host {
		configAPI, storageAPI, _ := NewHostData(dataRoot, pluginID, serverID, config)
		return Host{Config: configAPI, Storage: storageAPI}
	}
	manager, err := NewManager(filepath.Join(root, "installed"), repo, NewGojaRuntime(3*time.Second, nil), hostFactory, sampleServerRepo{})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	ctx := context.Background()

	if _, err = manager.Install(ctx, Source{Path: filepath.Join(root, "sample")}); err != nil {
		t.Fatalf("install: %v", err)
	}
	granted := []string{"events", "command", "ui", "storage", "config", "log"}
	if _, err = manager.Bind(ctx, "server-a", "sample", BindingRequest{Enabled: true, GrantedPermissions: granted}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err = manager.EnableForServer(ctx, "server-a", "sample"); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// 1. Command registration reaches the command system, and the handler runs
	//    under the plugin VM deadline.
	metas := manager.PluginCommands("server-a")
	if len(metas) != 1 || metas[0].ID != "ping" || metas[0].Keyword != "ping" {
		t.Fatalf("unexpected plugin commands: %#v", metas)
	}
	// The prefix declared by the plugin must reach the command system, otherwise
	// a real chat message like "/ping a b" would never match.
	if metas[0].Prefix != "/" {
		t.Fatalf("command prefix not propagated: %#v", metas[0])
	}
	result, err := manager.InvokePluginCommand(ctx, "sample", "server-a", "ping", []string{"a", "b"})
	if err != nil {
		t.Fatalf("invoke command: %v", err)
	}
	if text, _ := result.(string); text != "pong:a,b" {
		t.Fatalf("command result = %#v", result)
	}

	// 2. Event subscription delivers into the plugin.
	published, err := manager.Events().Publish(ctx, EventEnvelope{Type: "demo.tick", ServerID: "server-a"})
	if err != nil || published.Delivered != 1 {
		t.Fatalf("publish: %#v err=%v", published, err)
	}

	// 3. Page registration, load and action round-trip through storage.
	if !manager.AuthorizePage("sample", "status", "server-a") {
		t.Fatal("page not authorized for the running server")
	}
	loaded, err := manager.PageRegistry().LoadForServer(ctx, "sample", "status", "server-a", PageRequest{})
	if err != nil {
		t.Fatalf("page load: %v", err)
	}
	payload, _ := loaded.(map[string]any)
	if payload["serverId"] != "server-a" || payload["calls"] != float64(1) {
		t.Fatalf("page data = %#v", payload)
	}
	if _, err = manager.PageRegistry().InvokeForServer(ctx, "sample", "status", "server-a", "save", ActionRequest{ServerID: "server-a", Input: json.RawMessage(`{"note":"saved"}`)}); err != nil {
		t.Fatalf("page action: %v", err)
	}
	loaded, err = manager.PageRegistry().LoadForServer(ctx, "sample", "status", "server-a", PageRequest{})
	if err != nil {
		t.Fatalf("page reload: %v", err)
	}
	payload, _ = loaded.(map[string]any)
	stored, _ := payload["stored"].(map[string]any)
	if stored["note"] != "saved" {
		t.Fatalf("storage not persisted through page action: %#v", payload)
	}

	// 4. A second server has its own isolated instance and cannot see the page.
	if _, err = manager.Bind(ctx, "server-b", "sample", BindingRequest{Enabled: false, GrantedPermissions: granted}); err != nil {
		t.Fatal(err)
	}
	if manager.AuthorizePage("sample", "status", "server-b") {
		t.Fatal("page leaked to a server without a running instance")
	}

	// 5. Disabling stops the instance: commands, events and pages all disappear.
	if err = manager.DisableForServer(ctx, "server-a", "sample"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if metas = manager.PluginCommands("server-a"); len(metas) != 0 {
		t.Fatalf("commands survived disable: %#v", metas)
	}
	if published, _ = manager.Events().Publish(ctx, EventEnvelope{Type: "demo.tick", ServerID: "server-a"}); published.Delivered != 0 {
		t.Fatalf("event delivered after disable: %#v", published)
	}
	if manager.AuthorizePage("sample", "status", "server-a") {
		t.Fatal("page survived disable")
	}
	if _, err = manager.InvokePluginCommand(ctx, "sample", "server-a", "ping", nil); err == nil {
		t.Fatal("command invocable after disable")
	}

	// 6. Re-enabling restores the surface, proving reload does not leak state.
	if err = manager.EnableForServer(ctx, "server-a", "sample"); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	if metas = manager.PluginCommands("server-a"); len(metas) != 1 {
		t.Fatalf("commands not restored: %#v", metas)
	}
}

func TestPluginCommandRejectedWithoutGrant(t *testing.T) {
	root := t.TempDir()
	writePluginManifest(t, root, Manifest{
		SchemaVersion: 1, ID: "sample", Name: "Sample", Version: "1.0.0", Entry: "main.js",
		Permissions: []string{"command", "events"},
	}, "main.js", realPluginMain)

	manager, err := NewManager(filepath.Join(root, "installed"), &FileRepository{Path: filepath.Join(root, "state.json")}, NewGojaRuntime(2*time.Second, nil), nil, sampleServerRepo{})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	ctx := context.Background()
	if _, err = manager.Install(ctx, Source{Path: filepath.Join(root, "sample")}); err != nil {
		t.Fatal(err)
	}
	// Granting only events must leave registerCommand unavailable, so the guest
	// script must not end up registering a command.
	if _, err = manager.Bind(ctx, "server-a", "sample", BindingRequest{Enabled: true, GrantedPermissions: []string{"events"}}); err != nil {
		t.Fatal(err)
	}
	if err = manager.EnableForServer(ctx, "server-a", "sample"); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if metas := manager.PluginCommands("server-a"); len(metas) != 0 {
		t.Fatalf("command registered without grant: %#v", metas)
	}
}
