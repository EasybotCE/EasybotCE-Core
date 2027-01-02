package store

import (
	"context"
	"easybot/internal/adapter/types"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInboxSurvivesRestartAndErasesCompletedBody(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inbox.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	e := types.Event{ID: "e", Type: "message", MessageType: "group", PeerID: "g", SenderID: "u", Content: "private-body", OccurredAt: time.Now()}
	for i := 0; i < 2; i++ {
		if err = db.EnqueueSocial(ctx, "adapter", e); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	items, err := db.PendingSocial(ctx)
	if err != nil || len(items) != 1 || items[0].Event.Content != "private-body" {
		t.Fatalf("%+v %v", items, err)
	}
	if err = db.FinishSocial(ctx, items[0].Key); err != nil {
		t.Fatal(err)
	}
	if err = db.EnqueueSocial(ctx, "adapter", e); err != nil {
		t.Fatal(err)
	}
	items, err = db.PendingSocial(ctx)
	if err != nil || len(items) != 0 {
		t.Fatal("completed event redelivered", items, err)
	}
	var body string
	if err = db.db.QueryRow(`SELECT payload FROM social_inbox`).Scan(&body); err != nil || body != "" {
		t.Fatal("retained completed body", body, err)
	}
}

func TestSocialMigrationCanResumeAfterDDL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.Exec(`DELETE FROM schema_migrations WHERE version>=10`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal("migration did not resume", err)
	}
	defer db.Close()
	var version int
	if err = db.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatal(version, err)
	}
}

func TestInboxOnlyPreservesBoundedNoticeAndRequestRaw(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "inbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	raw := json.RawMessage("{\"verify_info\":{\"review_qa_list\":[{\"question\":\"Q\",\"answer\":\"A\"}]}}")
	large := json.RawMessage("{\"extra\":\"" + strings.Repeat("x", 33<<10) + "\"}")
	expanded := json.RawMessage("{\"extra\":\"" + strings.Repeat("<", 12000) + "\"}")
	for _, tc := range []struct {
		id, platform, kind string
		data               json.RawMessage
		keep               bool
	}{
		{"q", "qqbot", "request", raw, true},
		{"n", "qq", "notice", raw, true},
		{"m", "qq", "message", raw, false},
		{"large", "qq", "notice", large, false},
		{"escaped", "qqbot", "request", expanded, false},
		{"invalid", "qq", "notice", json.RawMessage("{"), false},
	} {
		e := types.Event{ID: tc.id, Type: tc.kind, Platform: tc.platform, Raw: tc.data, PeerID: "g", SenderID: "u", Flag: "flag"}
		if err := db.EnqueueSocial(ctx, "adapter", e); err != nil {
			t.Fatal(err)
		}
		items, err := db.PendingSocial(ctx)
		if err != nil || len(items) != 1 {
			t.Fatalf("%s pending: %+v %v", tc.id, items, err)
		}
		got := items[0].Event
		if got.Flag != "flag" || tc.keep && string(got.Raw) != string(raw) || !tc.keep && len(got.Raw) != 0 {
			t.Fatalf("%s raw size: %d", tc.id, len(got.Raw))
		}
		if err := db.FinishSocial(ctx, items[0].Key); err != nil {
			t.Fatal(err)
		}
		var body string
		if err := db.db.QueryRow("SELECT payload FROM social_inbox WHERE event_key=?", items[0].Key).Scan(&body); err != nil || body != "" {
			t.Fatalf("finished data retained: %v", err)
		}
	}
}
