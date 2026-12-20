package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"easybot/internal/model"
	"github.com/google/uuid"
)

func TestBindingChallengeIsSingleUseAndUnique(t *testing.T) {
	db, err := Open(t.TempDir() + "/bindings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	challenge, err := db.CreateBindingChallenge(ctx, "player-1", "", "", 5*time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := db.ConfirmBinding(ctx, challenge.Code, "onebot11", "qq-1", "Player", "")
	if err != nil {
		t.Fatal(err)
	}
	if binding.PlayerUUID != "player-1" || binding.AccountID != "qq-1" {
		t.Fatalf("unexpected binding %#v", binding)
	}
	if _, err = db.ConfirmBinding(ctx, challenge.Code, "onebot11", "qq-2", "Another", ""); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("challenge replay accepted: %v", err)
	}
	other, err := db.CreateBindingChallenge(ctx, "player-2", "", "", 5*time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ConfirmBinding(ctx, other.Code, "onebot11", "qq-1", "Private profile", "different-group"); err != nil {
		t.Fatalf("same platform identity should link another game player: %v", err)
	}
	items, err := db.ListBindings(ctx)
	if err != nil || len(items) != 2 {
		t.Fatalf("expected two game players linked to one social identity: %#v %v", items, err)
	}
}

func TestBindingChallengeConcurrentConsumeOnlyOnce(t *testing.T) {
	db, err := Open(t.TempDir() + "/concurrent.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	challenge, err := db.CreateBindingChallenge(ctx, "player-1", "", "", 5*time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	success := 0
	var mu sync.Mutex
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := db.ConfirmBinding(ctx, challenge.Code, "onebot11", string(rune('a'+i)), "", "")
			if err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if success != 1 {
		t.Fatalf("expected one successful consume, got %d", success)
	}
	items, err := db.ListBindings(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("unexpected bindings %#v %v", items, err)
	}
}

func TestSocialAccountCanBindAtMostDefaultPlayersAndChallengeIsNotGroupLocked(t *testing.T) {
	db, err := Open(t.TempDir() + "/limit.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for i := 1; i <= 2; i++ {
		challenge, err := db.CreateBindingChallenge(ctx, fmt.Sprintf("p%d", i), "", "", 5*time.Minute, 5)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ConfirmBinding(ctx, challenge.Code, "onebot11", "same-social", "", fmt.Sprintf("group-%d", i)); err != nil {
			t.Fatalf("link %d: %v", i, err)
		}
	}
	challenge, err := db.CreateBindingChallenge(ctx, "p3", "", "", 5*time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ConfirmBinding(ctx, challenge.Code, "onebot11", "same-social", "", "another-group"); !errors.Is(err, ErrBindingLimit) {
		t.Fatalf("third link err=%v, want ErrBindingLimit", err)
	}
	var attempts int
	if err = db.db.QueryRow(`SELECT attempts FROM binding_challenges WHERE code=?`, challenge.Code).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("rejected confirmation attempts = %d, %v; want persisted attempt 1", attempts, err)
	}
}

func TestBindingChallengeExpiryAndUnbindAudit(t *testing.T) {
	db, err := Open(t.TempDir() + "/expiry.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	challenge, err := db.CreateBindingChallenge(ctx, "player-1", "", "", time.Minute, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.Exec(`UPDATE binding_challenges SET expires_at=? WHERE code=?`, time.Now().Add(-time.Second), challenge.Code); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ConfirmBinding(ctx, challenge.Code, "onebot11", "qq-1", "", ""); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("expired challenge accepted: %v", err)
	}
	fresh, err := db.CreateBindingChallenge(ctx, "player-1", "", "", time.Minute, 2)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := db.ConfirmBinding(ctx, fresh.Code, "onebot11", "qq-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.DeleteBinding(ctx, binding.ID); err != nil {
		t.Fatal(err)
	}
	bound, err := db.IsPlayerBound(ctx, "player-1")
	if err != nil || bound {
		t.Fatalf("binding still active: %v %v", bound, err)
	}
	audit, err := db.BindingAudit(ctx, 20)
	if err != nil || len(audit) != 2 {
		t.Fatalf("expected bind/unbind audit, got %#v %v", audit, err)
	}
}

func TestMaxPlayersPerAccountDefaultsAndPersists(t *testing.T) {
	db, err := Open(t.TempDir() + "/settings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	limit, err := db.MaxPlayersPerAccount(ctx)
	if err != nil || limit != 2 {
		t.Fatalf("default limit = %d, %v; want 2", limit, err)
	}
	for _, tc := range []struct {
		input, want int
	}{
		{input: 1, want: 1},
		{input: 6, want: 6},
		{input: 0, want: 2},    // 非法值回落到默认
		{input: -3, want: 2},   // 负数回落到默认
		{input: 999, want: 32}, // 超出上限被夹住
	} {
		saved, err := db.SetMaxPlayersPerAccount(ctx, tc.input)
		if err != nil {
			t.Fatalf("set %d: %v", tc.input, err)
		}
		if saved != tc.want {
			t.Fatalf("set %d -> %d, want %d", tc.input, saved, tc.want)
		}
		read, err := db.MaxPlayersPerAccount(ctx)
		if err != nil || read != tc.want {
			t.Fatalf("read after set %d = %d, %v; want %d", tc.input, read, err, tc.want)
		}
	}
}

func bindingTestServer(t *testing.T, db *Store, name string) model.Record {
	t.Helper()
	server, err := db.Save(context.Background(), model.Record{Kind: "servers", Name: name, Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func TestBindingsAreIsolatedAcrossServers(t *testing.T) {
	db, err := Open(t.TempDir() + "/servers.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	one, two := bindingTestServer(t, db, "one"), bindingTestServer(t, db, "two")
	first, err := db.StartBinding(ctx, "", "Steve", one.ID, time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.StartBinding(ctx, "", "Steve", two.ID, time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	reused, err := db.StartBinding(ctx, "", "Steve", one.ID, time.Minute, 5)
	if err != nil || reused.Code != first.Code || first.Code == second.Code {
		t.Fatalf("per-server challenges: first=%+v second=%+v reused=%+v err=%v", first, second, reused, err)
	}
	if _, err := db.ConfirmBindingForServer(ctx, two.ID, first.Code, "qq", "account", "", ""); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("cross-server confirmation err=%v", err)
	}
	if _, err := db.ConfirmBinding(ctx, first.Code, "qq", "account", "", ""); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("legacy confirmation consumed scoped challenge: %v", err)
	}
	boundOne, err := db.ConfirmBindingForServer(ctx, one.ID, first.Code, "qq", "account", "", "")
	if err != nil || boundOne.ServerID != one.ID {
		t.Fatalf("first binding=%+v err=%v", boundOne, err)
	}
	boundTwo, err := db.ConfirmBindingForServer(ctx, two.ID, second.Code, "discord", "different-account", "", "")
	if err != nil || boundTwo.ServerID != two.ID {
		t.Fatalf("same player on another platform/server=%+v err=%v", boundTwo, err)
	}
	if _, err := db.ConfirmBindingForServer(ctx, one.ID, first.Code, "qq", "replay", "", ""); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("replayed confirmation err=%v", err)
	}
	for _, serverID := range []string{one.ID, two.ID} {
		items, err := db.ListBindingsForServer(ctx, serverID)
		if err != nil || len(items) != 1 || items[0].ServerID != serverID {
			t.Fatalf("server %s bindings=%+v err=%v", serverID, items, err)
		}
	}
	if items, err := db.ListBindings(ctx); err != nil || len(items) != 0 {
		t.Fatalf("scoped bindings leaked to legacy scope: %+v %v", items, err)
	}
	if err := db.DeleteBindingForServer(ctx, two.ID, boundOne.ID); !errors.Is(err, ErrBindingNotFound) {
		t.Fatalf("cross-server unbind err=%v", err)
	}
	if err := db.DeleteBinding(ctx, boundOne.ID); !errors.Is(err, ErrBindingNotFound) {
		t.Fatalf("legacy unbind removed scoped binding: %v", err)
	}
	if err := db.DeleteBindingForServer(ctx, one.ID, boundOne.ID); err != nil {
		t.Fatal(err)
	}
	if bound, err := db.IsPlayerBoundForServer(ctx, one.ID, "name:steve"); err != nil || bound {
		t.Fatalf("first server after unbind: bound=%v err=%v", bound, err)
	}
	if binding, err := db.SocialAccountForPlayer(ctx, two.ID, "name:steve"); err != nil || binding.ID != boundTwo.ID {
		t.Fatalf("other server's binding changed: %+v %v", binding, err)
	}
	for _, tc := range []struct {
		server string
		want   int
	}{{one.ID, 2}, {two.ID, 1}, {"", 0}} {
		audit, err := db.BindingAuditForServer(ctx, tc.server, 10)
		if err != nil || len(audit) != tc.want {
			t.Fatalf("server %q audit=%+v err=%v", tc.server, audit, err)
		}
		for _, entry := range audit {
			if entry["serverId"] != tc.server {
				t.Fatalf("audit crossed server scope: %+v", entry)
			}
		}
	}
}

func TestBindingLimitsAreIndependentAcrossServers(t *testing.T) {
	db, err := Open(t.TempDir() + "/server-limits.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	one, two := bindingTestServer(t, db, "one"), bindingTestServer(t, db, "two")
	if _, err := db.SetServerBindingSettings(ctx, one.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetServerBindingSettings(ctx, two.ID, 3); err != nil {
		t.Fatal(err)
	}
	// A deliberately different legacy setting must not override either server.
	if _, err := db.SetMaxPlayersPerAccount(ctx, 2); err != nil {
		t.Fatal(err)
	}
	var rejected BindingChallenge
	for _, tc := range []struct {
		server string
		limit  int
	}{{one.ID, 1}, {two.ID, 3}} {
		for i := 0; i <= tc.limit; i++ {
			challenge, err := db.StartBinding(ctx, fmt.Sprintf("player-%d", i), "", tc.server, time.Minute, 2)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.ConfirmBindingForServer(ctx, tc.server, challenge.Code, "qq", "shared-account", "", "")
			if i < tc.limit && err != nil || i == tc.limit && !errors.Is(err, ErrBindingLimit) {
				t.Fatalf("server=%s player=%d limit=%d err=%v", tc.server, i, tc.limit, err)
			}
			if tc.server == one.ID && i == tc.limit {
				rejected = challenge
			}
		}
	}
	if _, err := db.ConfirmBindingForServer(ctx, one.ID, rejected.Code, "qq", "shared-account", "", ""); !errors.Is(err, ErrBindingLimit) {
		t.Fatalf("second quota attempt=%v", err)
	}
	if _, err := db.ConfirmBindingForServer(ctx, one.ID, rejected.Code, "qq", "other-account", "", ""); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("exhausted challenge accepted=%v", err)
	}
	fresh, err := db.StartBinding(ctx, rejected.PlayerUUID, "", one.ID, time.Minute, 2)
	if err != nil || fresh.Code == rejected.Code {
		t.Fatalf("exhausted challenge reused: %+v err=%v", fresh, err)
	}
	if _, err := db.ConfirmBindingForServer(ctx, one.ID, fresh.Code, "qq", "other-account", "", ""); err != nil {
		t.Fatalf("fresh challenge could not bind: %v", err)
	}
}

func TestBindingConversationAuthorizationAndServerDisable(t *testing.T) {
	db, err := Open(t.TempDir() + "/conversation-bindings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	one, two := bindingTestServer(t, db, "one"), bindingTestServer(t, db, "two")
	adapter, err := db.Save(ctx, model.Record{Kind: "adapters", Name: "adapter", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, peer := range []string{"shared", "other"} {
		if err := db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: peer, Name: peer}); err != nil {
			t.Fatal(err)
		}
	}
	allowedCommands := make(map[string]string)
	for _, server := range []model.Record{one, two} {
		command, err := db.Save(ctx, model.Record{Kind: "commands", ServerID: server.ID, Name: "unrelated command", Detail: `{}`, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		allowedCommands[server.ID] = command.ID
	}
	link := func(server string, enabled, commands bool) {
		t.Helper()
		if err := db.SetServerSocialGroup(ctx, server, model.ServerSocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "shared", Linked: true, Enabled: enabled, CommandsEnabled: commands, AllowedCommands: []string{allowedCommands[server]}}); err != nil {
			t.Fatal(err)
		}
	}
	link(one.ID, true, true)
	link(two.ID, true, false)
	challenge, err := db.StartBinding(ctx, "player", "", two.ID, time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ expected, adapter, peerType, peer string }{
		{one.ID, adapter.ID, "group", "shared"},
		{"", "wrong-adapter", "group", "shared"},
		{"", adapter.ID, "private", "shared"},
		{"", adapter.ID, "group", "other"},
		{"", "", "group", "shared"},
	} {
		if _, err := db.ConfirmBindingFromConversation(ctx, tc.expected, challenge.Code, "qq", "account", "", tc.adapter, tc.peerType, tc.peer); !errors.Is(err, ErrChallengeInvalid) {
			t.Fatalf("unauthorized conversation %+v err=%v", tc, err)
		}
	}
	link(two.ID, false, false)
	if _, err := db.ConfirmBindingFromConversation(ctx, "", challenge.Code, "qq", "account", "", adapter.ID, "group", "shared"); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("disabled link confirmation=%v", err)
	}
	link(two.ID, true, false)
	two.Enabled = false
	if _, err := db.Save(ctx, two); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StartBinding(ctx, "another", "", two.ID, time.Minute, 5); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("disabled server started challenge=%v", err)
	}
	for _, confirm := range []func() error{
		func() error {
			_, err := db.ConfirmBindingForServer(ctx, two.ID, challenge.Code, "qq", "account", "", "")
			return err
		},
		func() error {
			_, err := db.ConfirmBindingFromConversation(ctx, "", challenge.Code, "qq", "account", "", adapter.ID, "group", "shared")
			return err
		},
	} {
		if err := confirm(); !errors.Is(err, ErrChallengeInvalid) {
			t.Fatalf("disabled server consumed challenge=%v", err)
		}
	}
	if _, err := db.StartBinding(ctx, "player", "", "missing", time.Minute, 5); !errors.Is(err, ErrChallengeInvalid) {
		t.Fatalf("missing server started challenge=%v", err)
	}
	two.Enabled = true
	if _, err := db.Save(ctx, two); err != nil {
		t.Fatal(err)
	}
	binding, err := db.ConfirmBindingFromConversation(ctx, "", challenge.Code, "qq", "account", "", adapter.ID, "group", "shared")
	if err != nil || binding.ServerID != two.ID {
		t.Fatalf("shared group should bind challenge server despite another command owner: %+v %v", binding, err)
	}
	// Authorization failures above must not exhaust or consume the challenge.
	var attempts int
	if err := db.db.QueryRow(`SELECT attempts FROM binding_challenges WHERE code=?`, challenge.Code).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("authorization failures changed attempts=%d err=%v", attempts, err)
	}
}

func TestScopedChallengeConcurrentConsumeOnlyOnce(t *testing.T) {
	db, err := Open(t.TempDir() + "/scoped-concurrent.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	server := bindingTestServer(t, db, "server")
	challenge, err := db.StartBinding(ctx, "player", "", server.ID, time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := db.ConfirmBindingForServer(ctx, server.ID, challenge.Code, "qq", fmt.Sprintf("account-%d", i), "", "")
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else if !errors.Is(err, ErrChallengeInvalid) {
			t.Fatalf("unexpected concurrent consume error=%v", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful consumes=%d want 1", success)
	}
	audit, err := db.BindingAuditForServer(ctx, server.ID, 10)
	if err != nil || len(audit) != 1 {
		t.Fatalf("concurrent bind audit=%+v err=%v", audit, err)
	}
}

func TestSQLiteBindingScopeMigrationPreservesDataAndUniqueness(t *testing.T) {
	db, err := Open(t.TempDir() + "/migration.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	// Reconstruct the v13 binding contract, including a reversed legacy key.
	for _, statement := range []string{
		`DROP TABLE player_bindings`,
		`CREATE TABLE player_bindings(id VARCHAR(36) PRIMARY KEY,player_uuid VARCHAR(128) NOT NULL,server_id VARCHAR(36) NOT NULL DEFAULT '',platform_type VARCHAR(48) NOT NULL,account_id VARCHAR(128) NOT NULL,display_name VARCHAR(255) NOT NULL DEFAULT '',bound_at TIMESTAMP NOT NULL,UNIQUE(platform_type,player_uuid))`,
	} {
		if _, err := db.db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().UTC()
	if _, err := db.db.ExecContext(ctx, `INSERT INTO player_bindings VALUES(?,?,?,?,?,?,?)`, "legacy", "player", "one", "qq", "account", "name", at); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := db.migrateSQLiteBindingScope(ctx); err != nil {
			t.Fatalf("migration run %d: %v", i, err)
		}
	}
	items, err := db.ListBindingsForServer(ctx, "one")
	if err != nil || len(items) != 1 || items[0].ID != "legacy" || items[0].DisplayName != "name" || !items[0].BoundAt.Equal(at) {
		t.Fatalf("migration changed data: %+v %v", items, err)
	}
	if _, err := db.db.ExecContext(ctx, `INSERT INTO player_bindings VALUES(?,?,?,?,?,?,?)`, "cross-server", "player", "two", "qq", "account", "", at); err != nil {
		t.Fatalf("same player on another server rejected: %v", err)
	}
	if _, err := db.db.ExecContext(ctx, `INSERT INTO player_bindings VALUES(?,?,?,?,?,?,?)`, "duplicate", "player", "one", "qq", "other-account", "", at); err == nil {
		t.Fatal("same server/player/platform duplicate accepted")
	}
	if _, err := db.db.ExecContext(ctx, `INSERT INTO player_bindings VALUES(?,?,?,?,?,?,?)`, "second-player", "other-player", "one", "qq", "account", "", at); err != nil {
		t.Fatalf("schema incorrectly limits an account to one player: %v", err)
	}
}

func TestSQLiteBindingScopeMigrationRepairsMissingUniqueConstraint(t *testing.T) {
	db, err := Open(t.TempDir() + "/repair.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, statement := range []string{
		`DROP TABLE player_bindings`,
		`CREATE TABLE player_bindings(id VARCHAR(36) PRIMARY KEY,player_uuid VARCHAR(128) NOT NULL,server_id VARCHAR(36) NOT NULL DEFAULT '',platform_type VARCHAR(48) NOT NULL,account_id VARCHAR(128) NOT NULL,display_name VARCHAR(255) NOT NULL DEFAULT '',bound_at TIMESTAMP NOT NULL)`,
	} {
		if _, err := db.db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := db.migrateSQLiteBindingScope(ctx); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().UTC()
	if _, err := db.db.ExecContext(ctx, `INSERT INTO player_bindings VALUES(?,?,?,?,?,?,?)`, "one", "player", "server", "qq", "account", "", at); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.ExecContext(ctx, `INSERT INTO player_bindings VALUES(?,?,?,?,?,?,?)`, "two", "player", "server", "qq", "other", "", at); err == nil {
		t.Fatal("migration did not restore scoped uniqueness")
	}
}

// The existing CI matrix sets this DSN for both MySQL and PostgreSQL. Keep
// fixtures scoped and remove them so the broader external contract stays valid.
func TestExternalBindingScopeContract(t *testing.T) {
	dsn := os.Getenv("EASYBOT_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("set EASYBOT_TEST_DATABASE_DSN to verify the external binding scope contract")
	}
	db, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var servers []model.Record
	defer func() {
		for _, server := range servers {
			for _, table := range []string{"binding_challenges", "player_bindings", "binding_audit", "server_binding_settings"} {
				if _, err := db.db.ExecContext(ctx, db.query(`DELETE FROM `+table+` WHERE server_id=?`), server.ID); err != nil {
					t.Errorf("cleanup %s: %v", table, err)
				}
			}
			if err := db.Delete(ctx, "servers", server.ID); err != nil {
				t.Errorf("cleanup server: %v", err)
			}
		}
		db.Close()
	}()
	for i := 1; i <= 2; i++ {
		server := bindingTestServer(t, db, fmt.Sprintf("binding-contract-%d", i))
		servers = append(servers, server)
		if _, err := db.SetServerBindingSettings(ctx, server.ID, i); err != nil {
			t.Fatal(err)
		}
	}
	identity, account := uuid.NewString(), uuid.NewString()
	for i, server := range servers {
		challenge, err := db.StartBinding(ctx, identity, "", server.ID, time.Minute, 5)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ConfirmBindingForServer(ctx, server.ID, challenge.Code, "qq", account, "", ""); err != nil {
			t.Fatalf("same player across servers: %v", err)
		}
		challenge, err = db.StartBinding(ctx, identity+"-other", "", server.ID, time.Minute, 5)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.ConfirmBindingForServer(ctx, server.ID, challenge.Code, "qq", account, "", "")
		if i == 0 && !errors.Is(err, ErrBindingLimit) || i == 1 && err != nil {
			t.Fatalf("server-specific account quota: server=%d err=%v", i, err)
		}
		if _, err := db.db.ExecContext(ctx, db.query(`INSERT INTO player_bindings(id,player_uuid,server_id,platform_type,account_id,display_name,bound_at) VALUES(?,?,?,?,?,?,?)`), uuid.NewString(), identity, server.ID, "qq", uuid.NewString(), "", time.Now().UTC()); err == nil {
			t.Fatal("database accepted a duplicate server/player/platform identity")
		}
	}
	// Re-running the DDL must retain the constraint after the old global key has
	// already gone; this also verifies the native catalog query and quoting.
	switch db.dialect {
	case "mysql":
		err = db.migrateMySQLBindingScope(ctx)
	case "postgres":
		err = db.migratePostgresBindingScope(ctx)
	}
	if err != nil {
		t.Fatalf("repeat binding scope migration: %v", err)
	}
	var challenges []BindingChallenge
	for i := 0; i < 8; i++ {
		challenge, err := db.StartBinding(ctx, fmt.Sprintf("%s-race-%d", identity, i), "", servers[0].ID, time.Minute, 5)
		if err != nil {
			t.Fatal(err)
		}
		challenges = append(challenges, challenge)
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(challenges))
	for _, challenge := range challenges {
		wg.Add(1)
		go func(challenge BindingChallenge) {
			defer wg.Done()
			_, err := db.ConfirmBindingForServer(ctx, servers[0].ID, challenge.Code, "qq", account+"-race", "", "")
			errs <- err
		}(challenge)
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else if !errors.Is(err, ErrBindingLimit) {
			t.Fatalf("concurrent server quota: %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("concurrent server quota allowed %d bindings, want 1", success)
	}
}

func TestBindingSettingsRecoversWithoutSeedRow(t *testing.T) {
	db, err := Open(t.TempDir() + "/settings-recover.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.db.Exec(`DELETE FROM binding_settings`); err != nil {
		t.Fatal(err)
	}
	if limit, err := db.MaxPlayersPerAccount(ctx); err != nil || limit != 2 {
		t.Fatalf("missing row limit = %d, %v; want default 2", limit, err)
	}
	if _, err := db.SetMaxPlayersPerAccount(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetMaxPlayersPerAccount(ctx, 5); err != nil {
		t.Fatal(err)
	}
	var rows, value int
	if err := db.db.QueryRow(`SELECT COUNT(*), MAX(max_players_per_account) FROM binding_settings`).Scan(&rows, &value); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || value != 5 {
		t.Fatalf("rows=%d value=%d; want single row with 5", rows, value)
	}
}

func TestCustomLimitIsEnforcedWhenConfirming(t *testing.T) {
	db, err := Open(t.TempDir() + "/custom-limit.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	// 上限定为 1，验证自定义值（而非默认 2）真正生效。
	if _, err := db.SetMaxPlayersPerAccount(ctx, 1); err != nil {
		t.Fatal(err)
	}
	first, err := db.CreateBindingChallenge(ctx, "p1", "", "", 5*time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ConfirmBinding(ctx, first.Code, "onebot11", "limited", "", ""); err != nil {
		t.Fatalf("first link: %v", err)
	}
	challenge, err := db.CreateBindingChallenge(ctx, "p2", "", "", 5*time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ConfirmBinding(ctx, challenge.Code, "onebot11", "limited", "", ""); !errors.Is(err, ErrBindingLimit) {
		t.Fatalf("second link err=%v, want ErrBindingLimit", err)
	}
}
