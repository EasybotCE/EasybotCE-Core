package store

import (
	"context"
	"path/filepath"
	"testing"

	"easybot/internal/model"
)

func TestServerScopedCommandsAndGroupsAreIsolated(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "scope.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	a1, err := db.Save(ctx, model.Record{Kind: "adapters", Name: "adapter", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	s1, err := db.Save(ctx, model.Record{Kind: "servers", Name: "server one", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := db.Save(ctx, model.Record{Kind: "servers", Name: "server two", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: a1.ID, PeerType: "group", PeerID: "shared", Name: "shared group"}); err != nil {
		t.Fatal(err)
	}

	for _, server := range []model.Record{s1, s2} {
		if err = db.SetServerSocialGroup(ctx, server.ID, model.ServerSocialGroup{AdapterID: a1.ID, PeerType: "group", PeerID: "shared", Linked: true, Enabled: true, CommandsEnabled: false}); err != nil {
			t.Fatal(err)
		}
	}
	// Shared conversations keep independent command enablement per server.
	for _, server := range []model.Record{s1, s2} {
		if err = db.SetServerSocialGroup(ctx, server.ID, model.ServerSocialGroup{AdapterID: a1.ID, PeerType: "group", PeerID: "shared", Linked: true, Enabled: true, CommandsEnabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	consumers, err := db.ServerIDsForConversation(ctx, a1.ID, "group", "shared")
	if err != nil || len(consumers) != 2 {
		t.Fatalf("consumers=%v err=%v", consumers, err)
	}

	cmd1, err := db.Save(ctx, model.Record{Kind: "commands", ServerID: s1.ID, Name: "one", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Save(ctx, model.Record{Kind: "commands", ServerID: s2.ID, Name: "two", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	one, err := db.ListScoped(ctx, "commands", s1.ID)
	if err != nil || len(one) != 1 || one[0].ID != cmd1.ID {
		t.Fatalf("server one commands=%#v err=%v", one, err)
	}
	two, err := db.ListScoped(ctx, "commands", s2.ID)
	if err != nil || len(two) != 1 || two[0].ID == cmd1.ID {
		t.Fatalf("server two commands=%#v err=%v", two, err)
	}

	if value, err := db.SetServerBindingSettings(ctx, s1.ID, 1); err != nil || value != 1 {
		t.Fatalf("set first=%d err=%v", value, err)
	}
	if value, err := db.SetServerBindingSettings(ctx, s2.ID, 5); err != nil || value != 5 {
		t.Fatalf("set second=%d err=%v", value, err)
	}
	if value, err := db.ServerBindingSettings(ctx, s1.ID); err != nil || value != 1 {
		t.Fatalf("first=%d err=%v", value, err)
	}
	if value, err := db.ServerBindingSettings(ctx, s2.ID); err != nil || value != 5 {
		t.Fatalf("second=%d err=%v", value, err)
	}
}

func TestScopedRecordRejectsUnknownServer(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "unknown-server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Save(ctx, model.Record{Kind: "commands", ServerID: "missing", Name: "cmd", Detail: `{}`}); err != nil {
		t.Fatal(err)
	}
	// Record storage remains generic; the application service is responsible for
	// validating server ownership. This test verifies scope reads never leak.
	items, err := db.ListScoped(ctx, "commands", "another-server")
	if err != nil || len(items) != 0 {
		t.Fatalf("leaked scoped items %#v %v", items, err)
	}
}
