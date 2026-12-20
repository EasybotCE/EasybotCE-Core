package application_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"easybot/internal/plugin"
)

// fakePluginSource stands in for the plugin manager so the command system's
// plugin dispatch can be exercised without a real Goja runtime.
type fakePluginSource struct {
	mu       sync.Mutex
	commands []plugin.PluginCommandMeta
	invoked  []string
	result   any
	err      error
}

func (f *fakePluginSource) PluginCommands(serverID string) []plugin.PluginCommandMeta {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []plugin.PluginCommandMeta
	for _, meta := range f.commands {
		if meta.ServerID == serverID {
			out = append(out, meta)
		}
	}
	return out
}

func (f *fakePluginSource) InvokePluginCommand(_ context.Context, pluginID, serverID, id string, args []string) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invoked = append(f.invoked, pluginID+"/"+id+":"+strings.Join(args, ","))
	return f.result, f.err
}

func (f *fakePluginSource) invocations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.invoked...)
}

func pluginMeta(serverID, id, keyword, match, permission string, aliases ...string) plugin.PluginCommandMeta {
	return plugin.PluginCommandMeta{
		PluginID: "demo", ServerID: serverID, ID: id, Keyword: keyword, Prefix: "/",
		Match: match, Permission: permission, Aliases: aliases,
	}
}

func TestPluginCommandDispatchedBeforeDatabaseCommand(t *testing.T) {
	source := &fakePluginSource{result: "pong:世界"}
	_, service, sender, _, event := fixture(t)
	source.commands = []plugin.PluginCommandMeta{pluginMeta(event.ServerID, "ping", "hello", "exact", "all")}
	service.SetPluginCommands(source)

	if err := service.Handle(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	// The plugin command must win over the database command with the same
	// keyword, and its string result must be sent as the reply.
	invoked := source.invocations()
	if len(invoked) != 1 || !strings.HasPrefix(invoked[0], "demo/ping:") {
		t.Fatalf("plugin command not invoked: %v", invoked)
	}
	if len(sender.messages) != 1 || sender.messages[0] != "pong:世界" {
		t.Fatalf("plugin reply not sent: %v", sender.messages)
	}
	if !strings.HasSuffix(invoked[0], "世界") {
		t.Fatalf("args not forwarded: %v", invoked)
	}
}

func TestPluginCommandFallsThroughToDatabaseWhenNotMatched(t *testing.T) {
	source := &fakePluginSource{result: "unused"}
	_, service, sender, _, event := fixture(t)
	source.commands = []plugin.PluginCommandMeta{pluginMeta(event.ServerID, "ping", "ping", "exact", "all")}
	service.SetPluginCommands(source)

	// Content is "/hello 世界": matches the database command, not the plugin one.
	if err := service.Handle(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if len(source.invocations()) != 0 {
		t.Fatalf("plugin command invoked for unrelated content: %v", source.invocations())
	}
	if len(sender.messages) != 1 || sender.messages[0] != "你好 用户 世界" {
		t.Fatalf("database command did not run: %v", sender.messages)
	}
}

func TestPluginCommandPermissionDeniedForMember(t *testing.T) {
	for _, permission := range []string{"admin", "owner"} {
		t.Run(permission, func(t *testing.T) {
			source := &fakePluginSource{result: "should-not-run"}
			_, service, sender, _, event := fixture(t)
			source.commands = []plugin.PluginCommandMeta{pluginMeta(event.ServerID, "admincmd", "hello", "exact", permission)}
			service.SetPluginCommands(source)

			if err := service.Handle(context.Background(), event); err != nil {
				t.Fatal(err)
			}
			if len(source.invocations()) != 0 {
				t.Fatalf("%s command ran for a member: %v", permission, source.invocations())
			}
			if len(sender.messages) != 0 {
				t.Fatalf("%s command replied to a member: %v", permission, sender.messages)
			}
		})
	}
}

func TestPluginCommandAllowedForAdminAndOwner(t *testing.T) {
	cases := []struct{ permission, role string }{
		{"admin", "admin"}, {"admin", "owner"}, {"owner", "owner"},
	}
	for _, test := range cases {
		t.Run(test.permission+"/"+test.role, func(t *testing.T) {
			source := &fakePluginSource{result: "ok"}
			_, service, sender, _, event := fixture(t)
			event.SenderRole = test.role
			source.commands = []plugin.PluginCommandMeta{pluginMeta(event.ServerID, "cmd", "hello", "exact", test.permission)}
			service.SetPluginCommands(source)

			if err := service.Handle(context.Background(), event); err != nil {
				t.Fatal(err)
			}
			if len(source.invocations()) != 1 {
				t.Fatalf("expected the command to run for %s, got %v", test.role, source.invocations())
			}
			if len(sender.messages) != 1 || sender.messages[0] != "ok" {
				t.Fatalf("reply missing: %v", sender.messages)
			}
		})
	}
}

func TestPluginCommandFailureIsContained(t *testing.T) {
	source := &fakePluginSource{err: errors.New("plugin exploded")}
	_, service, sender, _, event := fixture(t)
	source.commands = []plugin.PluginCommandMeta{pluginMeta(event.ServerID, "boom", "hello", "exact", "all")}
	service.SetPluginCommands(source)

	// A failing plugin command must not propagate an error that stops the
	// message pipeline, and must not fall through to the database command.
	if err := service.Handle(context.Background(), event); err != nil {
		t.Fatalf("plugin failure escaped: %v", err)
	}
	if len(source.invocations()) != 1 {
		t.Fatalf("command not attempted: %v", source.invocations())
	}
	if len(sender.messages) != 0 {
		t.Fatalf("failed command still replied: %v", sender.messages)
	}
}

func TestPluginCommandOnlyMatchesOwnServer(t *testing.T) {
	source := &fakePluginSource{result: "leaked"}
	_, service, sender, _, event := fixture(t)
	// The command belongs to a different server than the conversation's.
	source.commands = []plugin.PluginCommandMeta{pluginMeta("other-server", "cmd", "hello", "exact", "all")}
	service.SetPluginCommands(source)

	if err := service.Handle(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if len(source.invocations()) != 0 {
		t.Fatalf("cross-server plugin command ran: %v", source.invocations())
	}
	// The database command on the correct server still runs.
	if len(sender.messages) != 1 || sender.messages[0] != "你好 用户 世界" {
		t.Fatalf("database command did not run: %v", sender.messages)
	}
}

func TestPluginCommandRegexAndAliasMatching(t *testing.T) {
	// Regex form captures groups as arguments.
	regexSource := &fakePluginSource{result: "matched"}
	_, service, _, _, event := fixture(t)
	regexSource.commands = []plugin.PluginCommandMeta{pluginMeta(event.ServerID, "re", `hello\s+(\S+)`, "regex", "all")}
	service.SetPluginCommands(regexSource)
	if err := service.Handle(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if invoked := regexSource.invocations(); len(invoked) != 1 || !strings.HasSuffix(invoked[0], "世界") {
		t.Fatalf("regex capture not forwarded as args: %v", invoked)
	}

	// Alias matching uses the same paths as a database command.
	aliasSource := &fakePluginSource{result: "aliased"}
	_, service2, _, _, event2 := fixture(t)
	aliasSource.commands = []plugin.PluginCommandMeta{pluginMeta(event2.ServerID, "alias", "unmatched", "exact", "all", "hello")}
	service2.SetPluginCommands(aliasSource)
	if err := service2.Handle(context.Background(), event2); err != nil {
		t.Fatal(err)
	}
	if invoked := aliasSource.invocations(); len(invoked) != 1 {
		t.Fatalf("alias not matched: %v", invoked)
	}
}

func TestPluginCommandNilSourceKeepsDatabasePath(t *testing.T) {
	_, service, sender, _, event := fixture(t)
	// No SetPluginCommands call at all: the database command must behave exactly
	// as before the plugin feature existed.
	if err := service.Handle(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if len(sender.messages) != 1 || sender.messages[0] != "你好 用户 世界" {
		t.Fatalf("database command broken without a plugin source: %v", sender.messages)
	}
}
