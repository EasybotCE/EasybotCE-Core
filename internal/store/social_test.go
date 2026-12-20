package store

import (
	"context"
	"easybot/internal/model"
	"path/filepath"
	"testing"
)

func TestSocialDiscoveryKeepsProfileAndIgnoresLaterNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "social.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	adapter, err := db.Save(ctx, Record{Kind: "adapters", Name: "a", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	g := model.SocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "same", Name: "群"}
	if err := db.ObserveSocialGroup(ctx, g); err != nil {
		t.Fatal(err)
	}
	got, err := db.SocialGroup(ctx, g.AdapterID, g.PeerType, g.PeerID)
	if err != nil || got.Name != "群" || got.PeerType != "group" || len(got.ServerIDs) != 0 {
		t.Fatalf("discovery row: %+v %v", got, err)
	}
	if err := db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "same", Name: "different"}); err != nil {
		t.Fatal(err)
	}
	channel := g
	channel.PeerType = "channel"
	if err := db.ObserveSocialGroup(ctx, channel); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	groups, err := db.SocialGroups(ctx, adapter.ID)
	if err != nil || len(groups) != 2 {
		t.Fatalf("groups: %+v %v", groups, err)
	}
	got, err = db.SocialGroup(ctx, adapter.ID, "group", "same")
	if err != nil || got.Name != "群" {
		t.Fatalf("discovery profile lost or overwritten: %+v %v", got, err)
	}
	got, err = db.SocialGroup(ctx, adapter.ID, "channel", "same")
	if err != nil || got.PeerType != "channel" || got.Name != "群" {
		t.Fatalf("channel row: %+v %v", got, err)
	}
	if err := db.Delete(ctx, "adapters", adapter.ID); err != nil {
		t.Fatal(err)
	}
	groups, err = db.SocialGroups(ctx, adapter.ID)
	if err != nil || len(groups) != 0 {
		t.Fatal("orphaned discovery rows")
	}
}

func TestSocialDiscoverySchemaHasNoConversationPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scope.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, column := range []string{"enabled", "commands_enabled", "allowed_commands", "activation_blocked"} {
		hasColumn, err := db.tableColumn(ctx, "social_groups", column)
		if err != nil {
			t.Fatal(err)
		}
		if hasColumn {
			t.Fatalf("social_groups still carries conversation-level %s", column)
		}
	}
	var applied int
	if err := db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version=?`, SchemaVersion).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Fatal("schema version not recorded")
	}
}

func TestSocialMigrationDropsLegacyConversationPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	adapter, err := db.Save(ctx, Record{Kind: "adapters", Name: "a", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "kept", Name: "保留"}); err != nil {
		t.Fatal(err)
	}
	// Recreate the pre-17 shape an existing development database would have.
	for _, statement := range []string{
		`ALTER TABLE social_groups ADD COLUMN enabled BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE social_groups ADD COLUMN commands_enabled BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE social_groups ADD COLUMN allowed_commands TEXT`,
		`ALTER TABLE social_groups ADD COLUMN activation_blocked BOOLEAN NOT NULL DEFAULT FALSE`,
		`CREATE TABLE IF NOT EXISTS social_group_activations(event_key VARCHAR(64) PRIMARY KEY, adapter_id VARCHAR(36) NOT NULL, state VARCHAR(32) NOT NULL, reply_state VARCHAR(32) NOT NULL, updated_at TIMESTAMP NOT NULL)`,
	} {
		if _, err := db.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.db.Exec(`DELETE FROM schema_migrations WHERE version>=17`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, column := range []string{"enabled", "commands_enabled", "allowed_commands", "activation_blocked"} {
		hasColumn, err := db.tableColumn(ctx, "social_groups", column)
		if err != nil {
			t.Fatal(err)
		}
		if hasColumn {
			t.Fatalf("upgrade kept legacy conversation column %s", column)
		}
	}
	var activations int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='social_group_activations'`).Scan(&activations); err != nil || activations != 0 {
		t.Fatalf("legacy activation table=%d err=%v", activations, err)
	}
	if group, err := db.SocialGroup(ctx, adapter.ID, "group", "kept"); err != nil || group.Name != "保留" {
		t.Fatalf("upgrade lost discovery profile: %+v %v", group, err)
	}
}

func TestSocialMigrationFromVersion7PreservesExistingRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upgrade.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	item, err := db.Save(context.Background(), Record{Kind: "commands", Name: "existing", Detail: `{"text":"保留"}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`DROP TABLE social_groups`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`DELETE FROM schema_migrations WHERE version>=8`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.Get(context.Background(), "commands", item.ID)
	if err != nil || got.Detail != item.Detail {
		t.Fatal("upgrade changed existing records")
	}
	if _, err := db.SocialGroups(context.Background(), "a"); err != nil {
		t.Fatal("social table was not migrated")
	}
}
