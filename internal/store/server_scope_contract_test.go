package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"easybot/internal/adapter/types"
	"easybot/internal/model"
	"github.com/google/uuid"
)

// SQLite and the CI MySQL/PostgreSQL matrix exercise the same observable contract.
// Each fixture owns its IDs and removes its audit rows after verification.
func TestServerScopeContract(t *testing.T) {
	for _, backend := range []string{"sqlite", "external"} {
		t.Run(backend, func(t *testing.T) {
			dsn := t.TempDir() + "/server-scope-contract.db"
			if backend == "external" {
				dsn = os.Getenv("EASYBOT_TEST_DATABASE_DSN")
				if dsn == "" {
					t.Skip("set EASYBOT_TEST_DATABASE_DSN to verify the external server scope contract")
				}
			}
			db, err := Open(dsn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			for _, tc := range []struct {
				name string
				run  func(*testing.T, *scopeContractFixture)
			}{
				{"shared-group-isolation", assertSharedGroupIsolationContract},
				{"allowlist-scope", assertAllowlistScopeContract},
				{"command-references", assertCommandReferencesContract},
				{"server-deletion", assertServerDeletionContract},
				{"adapter-deletion", assertAdapterDeletionContract},
			} {
				t.Run(tc.name, func(t *testing.T) { tc.run(t, newScopeContractFixture(t, db)) })
			}
		})
	}
}

type scopeContractFixture struct {
	ctx        context.Context
	db         *Store
	servers    []model.Record
	adapters   []model.Record
	commands   []model.Record
	identities []model.Record
	records    []model.Record
}

func newScopeContractFixture(t *testing.T, db *Store) *scopeContractFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	f := &scopeContractFixture{ctx: ctx, db: db}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, server := range f.servers {
			for _, table := range []string{"server_social_groups", "server_binding_settings", "player_bindings", "binding_challenges", "binding_audit", "command_executions"} {
				if _, err := db.db.ExecContext(ctx, db.query(`DELETE FROM `+table+` WHERE server_id=?`), server.ID); err != nil {
					t.Errorf("cleanup %s: %v", table, err)
				}
			}
		}
		for _, adapter := range f.adapters {
			for _, table := range []string{"server_social_groups", "social_groups", "social_inbox"} {
				if _, err := db.db.ExecContext(ctx, db.query(`DELETE FROM `+table+` WHERE adapter_id=?`), adapter.ID); err != nil {
					t.Errorf("cleanup %s: %v", table, err)
				}
			}
		}
		for _, record := range f.records {
			if _, err := db.db.ExecContext(ctx, db.query(`DELETE FROM ai_chat_targets WHERE record_id=?`), record.ID); err != nil {
				t.Errorf("cleanup ai-chat target: %v", err)
			}
			if _, err := db.db.ExecContext(ctx, db.query(`DELETE FROM records WHERE id=?`), record.ID); err != nil {
				t.Errorf("cleanup record: %v", err)
			}
		}
	})
	for i := 0; i < 3; i++ {
		f.servers = append(f.servers, f.save(t, "servers", ""))
		f.commands = append(f.commands, f.save(t, "commands", f.servers[i].ID))
		f.identities = append(f.identities, f.save(t, "command-identities", f.servers[i].ID))
	}
	for i := 0; i < 2; i++ {
		f.adapters = append(f.adapters, f.save(t, "adapters", ""))
	}
	return f
}

func (f *scopeContractFixture) save(t *testing.T, kind, serverID string) model.Record {
	t.Helper()
	record, err := f.db.Save(f.ctx, model.Record{Kind: kind, ServerID: serverID, Name: "scope-contract-" + uuid.NewString(), Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f.records = append(f.records, record)
	return record
}

func (f *scopeContractFixture) discover(t *testing.T, adapter int, peerType, peerID, name string) {
	t.Helper()
	if err := f.db.ObserveSocialGroup(f.ctx, model.SocialGroup{AdapterID: f.adapters[adapter].ID, PeerType: peerType, PeerID: peerID, Name: name}); err != nil {
		t.Fatal(err)
	}
}

func (f *scopeContractFixture) link(server int, peerType, peerID string, commands bool) model.ServerSocialGroup {
	return model.ServerSocialGroup{AdapterID: f.adapters[0].ID, PeerType: peerType, PeerID: peerID, Linked: true, Enabled: true, CommandsEnabled: commands, AllowedCommands: []string{f.commands[server].ID}}
}

func (f *scopeContractFixture) count(t *testing.T, statement string, want int, args ...any) {
	t.Helper()
	var got int
	if err := f.db.db.QueryRowContext(f.ctx, f.db.query(statement), args...).Scan(&got); err != nil || got != want {
		t.Fatalf("row count=%d want=%d query=%s err=%v", got, want, statement, err)
	}
}

func assertSharedGroupIsolationContract(t *testing.T, f *scopeContractFixture) {
	const peer = "shared-peer"
	f.discover(t, 0, "group", peer, "共享群")
	for i := 0; i < 2; i++ {
		if err := f.db.SetServerSocialGroup(f.ctx, f.servers[i].ID, f.link(i, "group", peer, true)); err != nil {
			t.Fatalf("link server %d: %v", i, err)
		}
	}
	f.count(t, `SELECT COUNT(*) FROM server_social_groups WHERE adapter_id=? AND peer_type=? AND peer_id=?`, 2, f.adapters[0].ID, "group", peer)
	for i := 0; i < 2; i++ {
		group, err := f.db.ServerSocialGroup(f.ctx, f.servers[i].ID, f.adapters[0].ID, "group", peer)
		if err != nil || !group.Linked || !group.Enabled || !group.CommandsEnabled || !reflect.DeepEqual(group.AllowedCommands, []string{f.commands[i].ID}) {
			t.Fatalf("server %d group settings=%+v err=%v", i, group, err)
		}
	}
	first := f.link(0, "group", peer, false)
	first.AllowedCommands = []string{}
	if err := f.db.SetServerSocialGroup(f.ctx, f.servers[0].ID, first); err != nil {
		t.Fatal(err)
	}
	one, err := f.db.ServerSocialGroup(f.ctx, f.servers[0].ID, f.adapters[0].ID, "group", peer)
	if err != nil || one.CommandsEnabled || len(one.AllowedCommands) != 0 {
		t.Fatalf("server A update not saved: %+v %v", one, err)
	}
	two, err := f.db.ServerSocialGroup(f.ctx, f.servers[1].ID, f.adapters[0].ID, "group", peer)
	if err != nil || !two.CommandsEnabled || !reflect.DeepEqual(two.AllowedCommands, []string{f.commands[1].ID}) {
		t.Fatalf("server A update leaked into server B: %+v %v", two, err)
	}
}

func assertAllowlistScopeContract(t *testing.T, f *scopeContractFixture) {
	f.discover(t, 0, "group", "allowlist", "命令范围群")
	original := f.link(0, "group", "allowlist", false)
	if err := f.db.SetServerSocialGroup(f.ctx, f.servers[0].ID, original); err != nil {
		t.Fatal(err)
	}
	before, err := f.db.ServerSocialGroup(f.ctx, f.servers[0].ID, f.adapters[0].ID, "group", "allowlist")
	if err != nil {
		t.Fatal(err)
	}
	for _, foreign := range []string{f.commands[1].ID, uuid.NewString()} {
		attempt := original
		attempt.AllowedCommands = []string{foreign}
		if err := f.db.SetServerSocialGroup(f.ctx, f.servers[0].ID, attempt); err == nil {
			t.Fatal("foreign or missing command accepted into server allowlist")
		}
		after, err := f.db.ServerSocialGroup(f.ctx, f.servers[0].ID, f.adapters[0].ID, "group", "allowlist")
		if err != nil || !reflect.DeepEqual(after, before) {
			t.Fatalf("rejected allowlist changed saved state: before=%+v after=%+v err=%v", before, after, err)
		}
	}
	private := f.link(0, "private", "private-allowlist", true)
	private.AllowedCommands = []string{f.commands[1].ID}
	if err := f.db.SetServerSocialGroup(f.ctx, f.servers[0].ID, private); err == nil {
		t.Fatal("private conversation accepted foreign allowlist")
	}
	if _, err := f.db.ServerSocialGroup(f.ctx, f.servers[0].ID, f.adapters[0].ID, private.PeerType, private.PeerID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("failed private allowlist created link: %v", err)
	}
	other, err := f.db.Get(f.ctx, "commands", f.commands[1].ID)
	if err != nil || other.ServerID != f.servers[1].ID {
		t.Fatalf("allowlist validation changed foreign command: %+v %v", other, err)
	}
}

func assertCommandReferencesContract(t *testing.T, f *scopeContractFixture) {
	f.discover(t, 0, "group", "named", "当前服务器的群")
	link := f.link(0, "group", "named", false)
	if err := f.db.SetServerSocialGroup(f.ctx, f.servers[0].ID, link); err != nil {
		t.Fatal(err)
	}
	var dependency *model.RecordDependencyError
	if err := f.db.Delete(f.ctx, "commands", f.commands[0].ID); !errors.As(err, &dependency) || dependency.Name != "当前服务器的群" || dependency.ID != f.adapters[0].ID+"/group/named" {
		t.Fatalf("referenced command did not preserve dependency conflict: dependency=%+v err=%v", dependency, err)
	}
	// A foreign server's allowlist must not own this command. Keep the invalid
	// reference to prove only the server-owned allowlist blocks deletion.
	raw, _ := json.Marshal([]string{f.commands[0].ID})
	foreign := f.link(1, "group", "named", false)
	if err := f.db.SetServerSocialGroup(f.ctx, f.servers[1].ID, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.db.ExecContext(f.ctx, f.db.query(`UPDATE server_social_groups SET allowed_commands=? WHERE server_id=? AND adapter_id=? AND peer_type='group' AND peer_id='named'`), string(raw), f.servers[1].ID, f.adapters[0].ID); err != nil {
		t.Fatal(err)
	}
	link.AllowedCommands = []string{}
	if err := f.db.SetServerSocialGroup(f.ctx, f.servers[0].ID, link); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Delete(f.ctx, "commands", f.commands[0].ID); err != nil {
		t.Fatalf("foreign/global allowlist blocked deleting unreferenced command: %v", err)
	}
	if _, err := f.db.Get(f.ctx, "commands", f.commands[1].ID); err != nil {
		t.Fatalf("deleting first server's command changed foreign command: %v", err)
	}
	// Private accounts have no discovery row. The dependency name must still be
	// usable in the management API's existing conflict response.
	privateCommand := f.save(t, "commands", f.servers[0].ID)
	private := f.link(0, "private", "account-without-directory", false)
	private.AllowedCommands = []string{privateCommand.ID}
	if err := f.db.SetServerSocialGroup(f.ctx, f.servers[0].ID, private); err != nil {
		t.Fatal(err)
	}
	dependency = nil
	if err := f.db.Delete(f.ctx, "commands", privateCommand.ID); !errors.As(err, &dependency) || dependency.Name != private.PeerID {
		t.Fatalf("private dependency did not fall back to peer ID: dependency=%+v err=%v", dependency, err)
	}
	private.Linked = false
	if err := f.db.SetServerSocialGroup(f.ctx, f.servers[0].ID, private); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Delete(f.ctx, "commands", privateCommand.ID); err != nil {
		t.Fatalf("released private dependency still blocked command: %v", err)
	}
}

func populateScopeRuntimeData(t *testing.T, f *scopeContractFixture, server int) {
	t.Helper()
	id := f.servers[server].ID
	if _, err := f.db.SetServerBindingSettings(f.ctx, id, server+1); err != nil {
		t.Fatal(err)
	}
	challenge, err := f.db.StartBinding(f.ctx, "bound-player", "", id, time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ConfirmBindingForServer(f.ctx, id, challenge.Code, "qq", "scope-account", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.StartBinding(f.ctx, "unbound-player", "", id, time.Minute, 5); err != nil {
		t.Fatal(err)
	}
	audit := model.CommandAudit{ID: uuid.NewString(), ServerID: id, CommandID: f.commands[server].ID, AdapterID: f.adapters[0].ID, PeerType: "group", PeerID: "cleanup", SenderID: "sender", EventID: uuid.NewString(), State: "complete", Reason: "contract"}
	if ok, err := f.db.ReserveCommand(f.ctx, audit); err != nil || !ok {
		t.Fatalf("reserve audit=%v %v", ok, err)
	}
}

func assertServerDeletionContract(t *testing.T, f *scopeContractFixture) {
	f.discover(t, 0, "group", "cleanup", "保留发现目录")
	for i := 0; i < 2; i++ {
		if err := f.db.SetServerSocialGroup(f.ctx, f.servers[i].ID, f.link(i, "group", "cleanup", i == 0)); err != nil {
			t.Fatal(err)
		}
		populateScopeRuntimeData(t, f, i)
	}
	if err := f.db.SetServerPrivateAccount(f.ctx, f.servers[0].ID, f.adapters[0].ID, "cleanup-private", true); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Delete(f.ctx, "servers", f.servers[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Get(f.ctx, "servers", f.servers[0].ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted server still exists: %v", err)
	}
	for _, table := range []string{"server_social_groups", "server_binding_settings", "player_bindings", "binding_challenges"} {
		f.count(t, `SELECT COUNT(*) FROM `+table+` WHERE server_id=?`, 0, f.servers[0].ID)
	}
	f.count(t, `SELECT COUNT(*) FROM records WHERE server_id=? AND kind IN ('commands','command-identities')`, 0, f.servers[0].ID)
	for _, server := range f.servers[:2] {
		f.count(t, `SELECT COUNT(*) FROM binding_audit WHERE server_id=?`, 1, server.ID)
		f.count(t, `SELECT COUNT(*) FROM command_executions WHERE server_id=?`, 1, server.ID)
	}
	for _, tc := range []struct {
		table string
		count int
	}{{"server_social_groups", 1}, {"server_binding_settings", 1}, {"player_bindings", 1}, {"binding_challenges", 2}} {
		f.count(t, `SELECT COUNT(*) FROM `+tc.table+` WHERE server_id=?`, tc.count, f.servers[1].ID)
	}
	f.count(t, `SELECT COUNT(*) FROM records WHERE server_id=? AND kind IN ('commands','command-identities')`, 2, f.servers[1].ID)
	if _, err := f.db.SocialGroup(f.ctx, f.adapters[0].ID, "group", "cleanup"); err != nil {
		t.Fatalf("server deletion removed adapter discovery: %v", err)
	}
	if err := f.db.SetServerSocialGroup(f.ctx, f.servers[1].ID, f.link(1, "group", "cleanup", true)); err != nil {
		t.Fatalf("server deletion did not release shared group ownership: %v", err)
	}
	if err := f.db.SetServerPrivateAccount(f.ctx, f.servers[1].ID, f.adapters[0].ID, "cleanup-private", true); err != nil {
		t.Fatalf("server deletion did not release private ownership: %v", err)
	}
	if err := f.db.Delete(f.ctx, "servers", f.servers[0].ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("repeated server deletion=%v", err)
	}
}

func assertAdapterDeletionContract(t *testing.T, f *scopeContractFixture) {
	for adapter := range f.adapters {
		f.discover(t, adapter, "group", "adapter-cleanup", "适配器群")
		if err := f.db.EnqueueSocial(f.ctx, f.adapters[adapter].ID, types.Event{ID: uuid.NewString(), Type: "message", MessageType: "group", PeerID: "adapter-cleanup", SenderID: "sender", Content: "message"}); err != nil {
			t.Fatal(err)
		}
		for server := 0; server < 2; server++ {
			link := f.link(server, "group", "adapter-cleanup", server == 0)
			link.AdapterID = f.adapters[adapter].ID
			if err := f.db.SetServerSocialGroup(f.ctx, f.servers[server].ID, link); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := f.db.SetServerPrivateAccount(f.ctx, f.servers[0].ID, f.adapters[0].ID, "private-cleanup", true); err != nil {
		t.Fatal(err)
	}
	populateScopeRuntimeData(t, f, 0)
	chat0, err := f.db.Save(f.ctx, model.Record{Kind: "ai-chats", Name: "adapter-chat-0", Detail: `{"adapterId":"` + f.adapters[0].ID + `","peerType":"group","peerId":"100"}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	chat1, err := f.db.Save(f.ctx, model.Record{Kind: "ai-chats", Name: "adapter-chat-1", Detail: `{"adapterId":"` + f.adapters[1].ID + `","peerType":"group","peerId":"100"}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f.records = append(f.records, chat0, chat1)
	if err := f.db.Delete(f.ctx, "adapters", f.adapters[0].ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"server_social_groups", "social_groups", "social_inbox"} {
		f.count(t, `SELECT COUNT(*) FROM `+table+` WHERE adapter_id=?`, 0, f.adapters[0].ID)
	}
	if _, err := f.db.Get(f.ctx, "adapters", f.adapters[0].ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted adapter still exists: %v", err)
	}
	if _, err := f.db.Get(f.ctx, "ai-chats", chat0.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted adapter's AI chat still exists: %v", err)
	}
	f.count(t, `SELECT COUNT(*) FROM ai_chat_targets WHERE record_id=?`, 0, chat0.ID)
	if _, err := f.db.Get(f.ctx, "ai-chats", chat1.ID); err != nil {
		t.Fatalf("other adapter's AI chat removed: %v", err)
	}
	f.count(t, `SELECT COUNT(*) FROM ai_chat_targets WHERE record_id=?`, 1, chat1.ID)
	for _, tc := range []struct {
		table string
		count int
	}{{"server_social_groups", 2}, {"social_groups", 1}, {"social_inbox", 1}} {
		f.count(t, `SELECT COUNT(*) FROM `+tc.table+` WHERE adapter_id=?`, tc.count, f.adapters[1].ID)
	}
	for _, table := range []string{"player_bindings", "server_binding_settings", "binding_audit", "command_executions"} {
		f.count(t, `SELECT COUNT(*) FROM `+table+` WHERE server_id=?`, 1, f.servers[0].ID)
	}
	f.count(t, `SELECT COUNT(*) FROM records WHERE server_id=? AND kind IN ('commands','command-identities')`, 2, f.servers[0].ID)
	if owner, err := f.db.ServerForConversation(f.ctx, f.adapters[1].ID, "group", "adapter-cleanup"); err != nil || owner != f.servers[0].ID {
		t.Fatalf("adapter deletion changed another adapter's owner: %q %v", owner, err)
	}
	if err := f.db.Delete(f.ctx, "adapters", f.adapters[0].ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("repeated adapter deletion=%v", err)
	}
}

func TestServerScopeDeletionRollsBackOnCleanupFailure(t *testing.T) {
	for _, kind := range []string{"servers", "adapters"} {
		t.Run(kind, func(t *testing.T) {
			db, err := Open(t.TempDir() + "/rollback.db")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			f := newScopeContractFixture(t, db)
			f.discover(t, 0, "group", "rollback", "回滚群")
			if err := db.SetServerSocialGroup(f.ctx, f.servers[0].ID, f.link(0, "group", "rollback", true)); err != nil {
				t.Fatal(err)
			}
			populateScopeRuntimeData(t, f, 0)
			table, id := "player_bindings", f.servers[0].ID
			if kind == "adapters" {
				table, id = "social_groups", f.adapters[0].ID
			}
			if _, err := db.db.ExecContext(f.ctx, fmt.Sprintf(`CREATE TRIGGER fail_scope_cleanup BEFORE DELETE ON %s BEGIN SELECT RAISE(ABORT,'intentional cleanup failure'); END`, table)); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.db.ExecContext(context.Background(), `DROP TRIGGER IF EXISTS fail_scope_cleanup`) })
			if err := db.Delete(f.ctx, kind, id); err == nil {
				t.Fatal("cleanup failure was ignored")
			}
			if _, err := db.Get(f.ctx, kind, id); err != nil {
				t.Fatalf("cleanup failure did not restore parent record: %v", err)
			}
			if owner, err := db.ServerForConversation(f.ctx, f.adapters[0].ID, "group", "rollback"); err != nil || owner != f.servers[0].ID {
				t.Fatalf("cleanup failure did not restore command ownership: %q %v", owner, err)
			}
			for _, table := range []string{"server_binding_settings", "player_bindings", "binding_audit", "command_executions"} {
				f.count(t, `SELECT COUNT(*) FROM `+table+` WHERE server_id=?`, 1, f.servers[0].ID)
			}
			f.count(t, `SELECT COUNT(*) FROM records WHERE server_id=? AND kind IN ('commands','command-identities')`, 2, f.servers[0].ID)
			f.count(t, `SELECT COUNT(*) FROM binding_challenges WHERE server_id=?`, 2, f.servers[0].ID)
		})
	}
}
