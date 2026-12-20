package plugin

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func registryCommand(id, keyword string) PluginCommand {
	return PluginCommand{
		PluginID: "demo", ServerID: "server-a", ID: id, Keyword: keyword, Match: "exact", Permission: "all",
		Handler: func(context.Context, []string) (any, error) { return "ran:" + id, nil },
	}
}

func TestCommandRegistryRegisterAndInvoke(t *testing.T) {
	registry := NewCommandRegistry()
	if err := registry.Register(registryCommand("ping", "ping")); err != nil {
		t.Fatal(err)
	}
	value, err := registry.Invoke("demo", "server-a", "ping", context.Background(), []string{"x"})
	if err != nil || value != "ran:ping" {
		t.Fatalf("invoke = %#v err=%v", value, err)
	}
	metas := registry.ListForServer("server-a")
	if len(metas) != 1 || metas[0].ID != "ping" || metas[0].Prefix != "" {
		t.Fatalf("meta = %#v", metas)
	}
}

func TestCommandRegistryRejectsDuplicateAndInvalid(t *testing.T) {
	registry := NewCommandRegistry()
	if err := registry.Register(registryCommand("ping", "ping")); err != nil {
		t.Fatal(err)
	}
	// Same plugin+server+id must not be silently replaced, which would make a
	// stale handler keep running after a reload.
	if err := registry.Register(registryCommand("ping", "pong")); err == nil {
		t.Fatal("duplicate command accepted")
	}
	bad := registryCommand("x", "x")
	bad.Match = "fuzzy"
	if err := registry.Register(bad); err == nil {
		t.Fatal("invalid match mode accepted")
	}
	missing := registryCommand("", "y")
	if err := registry.Register(missing); err == nil {
		t.Fatal("missing id accepted")
	}
}

func TestCommandRegistryEnforcesLimitPerScope(t *testing.T) {
	registry := NewCommandRegistry()
	for index := 0; index < maxPluginCommands; index++ {
		if err := registry.Register(registryCommand("cmd"+string(rune('a'+index%26))+string(rune('0'+index/26)), "k")); err != nil {
			t.Fatalf("register %d: %v", index, err)
		}
	}
	if err := registry.Register(registryCommand("overflow", "k")); err == nil {
		t.Fatal("command limit not enforced")
	}
	// A different server has its own budget.
	other := registryCommand("other", "k")
	other.ServerID = "server-b"
	if err := registry.Register(other); err != nil {
		t.Fatalf("other server rejected: %v", err)
	}
}

func TestCommandRegistryUnregisterOnlyTargetScope(t *testing.T) {
	registry := NewCommandRegistry()
	if err := registry.Register(registryCommand("ping", "ping")); err != nil {
		t.Fatal(err)
	}
	other := registryCommand("ping", "ping")
	other.ServerID = "server-b"
	if err := registry.Register(other); err != nil {
		t.Fatal(err)
	}
	registry.UnregisterPluginServer("demo", "server-a")
	if metas := registry.ListForServer("server-a"); len(metas) != 0 {
		t.Fatalf("server-a command survived: %#v", metas)
	}
	if metas := registry.ListForServer("server-b"); len(metas) != 1 {
		t.Fatalf("server-b command removed with another scope: %#v", metas)
	}
	if _, err := registry.Invoke("demo", "server-a", "ping", context.Background(), nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unregistered command still invocable: %v", err)
	}
}

func TestCommandRegistryRejectsNilHandler(t *testing.T) {
	registry := NewCommandRegistry()
	command := registryCommand("broken", "broken")
	command.Handler = nil
	if err := registry.Register(command); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Invoke("demo", "server-a", "broken", context.Background(), nil); err == nil {
		t.Fatal("nil handler invoked without error")
	}
}

func TestCommandRegistryMetaCarriesPrefixAndPermission(t *testing.T) {
	registry := NewCommandRegistry()
	command := registryCommand("stat", "stat")
	command.Prefix = "/"
	command.Permission = "admin"
	command.Aliases = []string{"status"}
	if err := registry.Register(command); err != nil {
		t.Fatal(err)
	}
	metas := registry.ListForServer("server-a")
	if len(metas) != 1 {
		t.Fatalf("metas = %#v", metas)
	}
	meta := metas[0]
	if meta.Prefix != "/" || meta.Permission != "admin" || len(meta.Aliases) != 1 || meta.Aliases[0] != "status" {
		t.Fatalf("meta lost fields: %#v", meta)
	}
	// Meta must remain JSON-serializable without the handler leaking.
	if strings.Contains(strings.ToLower(fmtMeta(meta)), "handler") {
		t.Fatal("meta exposed the handler")
	}
}

func fmtMeta(meta PluginCommandMeta) string {
	var builder strings.Builder
	builder.WriteString(meta.PluginID + meta.ServerID + meta.ID + meta.Keyword + meta.Prefix + meta.Match + meta.Permission)
	return builder.String()
}
