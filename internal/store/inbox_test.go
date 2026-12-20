package store

import (
	"context"
	"easybot/internal/adapter/types"
	"path/filepath"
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
