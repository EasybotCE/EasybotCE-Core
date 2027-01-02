package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"easybot/internal/model"
	"easybot/internal/runtime"
	"github.com/go-sql-driver/mysql"

	"github.com/google/uuid"
)

func TestOpenCreatesDatabaseDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "appdata", "nested", "EasybotCE.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer db.Close()
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		t.Fatalf("database file missing or invalid: info=%v err=%v", info, err)
	}
}
func TestRecordLifecycle(t *testing.T) {
	db, err := Open(t.TempDir() + "/EasybotCE.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ctx := context.Background()
	created, err := db.Save(ctx, Record{Kind: "commands", Name: "!status", Detail: `{"keyword":"status","match":"exact","reply":"ok","permission":"all","perMinute":30}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	items, err := db.List(ctx, "commands")
	if err != nil || len(items) != 1 || items[0].ID != created.ID {
		t.Fatalf("list returned %#v, error %v", items, err)
	}
	created.Name = "!server"
	created.Enabled = false
	updated, err := db.Save(ctx, created)
	if err != nil || updated.Name != "!server" || updated.Enabled {
		t.Fatalf("update returned %#v, error %v", updated, err)
	}
	if err := db.Delete(ctx, "commands", created.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(ctx, "commands", created.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected missing record error, got %v", err)
	}
}

func TestLegacyCommandsCanBeAssignedDisabled(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	server, err := db.Save(ctx, Record{Kind: "servers", Name: "Survival", Detail: `{}`})
	if err != nil {
		t.Fatal(err)
	}
	command, err := db.Save(ctx, Record{Kind: "commands", Name: "old command", Detail: `{"keyword":"hi","match":"exact","reply":"ok","permission":"all"}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := db.ListUnassignedCommands(ctx)
	if err != nil || len(legacy) != 1 || legacy[0].ID != command.ID {
		t.Fatalf("legacy=%+v err=%v", legacy, err)
	}
	if err := db.AssignUnassignedCommand(ctx, command.ID, server.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.AssignUnassignedCommand(ctx, command.ID, server.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second assignment err=%v", err)
	}
	assigned, err := db.Get(ctx, "commands", command.ID)
	if err != nil || assigned.ServerID != server.ID || assigned.Enabled {
		t.Fatalf("assigned=%+v err=%v", assigned, err)
	}
}

func TestMySQLURLQueryOptionsArePreserved(t *testing.T) {
	dsn, err := mysqlDSN("mysql://user:secret@db.example.test:3306/easybot?tls=true&timeout=5s&charset=utf8mb4")
	if err != nil {
		t.Fatal(err)
	}
	config, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if config.TLSConfig != "true" || config.Timeout != 5*time.Second || !config.ParseTime {
		t.Fatalf("MySQL options lost: params=%v timeout=%s parseTime=%v", config.Params, config.Timeout, config.ParseTime)
	}
}

func TestSaveRejectsInvalidInput(t *testing.T) {
	db, err := Open(t.TempDir() + "/EasybotCE.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Save(context.Background(), Record{Kind: "unknown", Name: "x"}); err == nil {
		t.Fatal("expected unsupported kind to fail")
	}
	if _, err := db.Save(context.Background(), Record{Kind: "servers"}); err == nil {
		t.Fatal("expected empty name to fail")
	}
}

func TestSchemaMigrationIsRecorded(t *testing.T) {
	path := t.TempDir() + "/EasybotCE.db"
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion {
		t.Fatalf("expected schema version %d, got %d", SchemaVersion, version)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatalf("reopening migrated database: %v", err)
	}
	defer db.Close()
	if err := db.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("repeated startup changed migration version to %d, error %v", version, err)
	}
}

func TestAIChatTargetsAndLongDetailsContract(t *testing.T) {
	for _, backend := range []string{"sqlite", "external"} {
		t.Run(backend, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "ai-contract.db")
			if backend == "external" {
				dsn = os.Getenv("EASYBOT_TEST_DATABASE_DSN")
				if dsn == "" {
					t.Skip("set EASYBOT_TEST_DATABASE_DSN to verify the external AI records contract")
				}
			}
			db, err := Open(dsn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			// MySQL utf8mb4 下 30000 个中文字符约 90 KB，超过 TEXT 的 64 KiB 上限。
			detail := `{"description":"长文本","content":"` + strings.Repeat("中", 30000) + `","source":"text"}`
			created, err := db.Save(ctx, Record{Kind: "ai-skills", Name: "long-skill-" + uuid.NewString(), Detail: detail, Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = db.Delete(context.Background(), "ai-skills", created.ID)
			})
			loaded, err := db.Get(ctx, "ai-skills", created.ID)
			if err != nil || loaded.Detail != detail {
				t.Fatalf("long detail roundtrip failed: len=%d err=%v", len(loaded.Detail), err)
			}

			adapterID := "adapter-" + uuid.NewString()
			peerID := "peer-" + uuid.NewString()
			chatDetail := `{"adapterId":"` + adapterID + `","peerType":"group","peerId":"` + peerID + `"}`
			first, err := db.Save(ctx, Record{Kind: "ai-chats", Name: "chat-1", Detail: chatDetail, Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = db.Delete(context.Background(), "ai-chats", first.ID)
			})
			if _, err := db.Save(ctx, Record{Kind: "ai-chats", Name: "chat-2", Detail: chatDetail, Enabled: true}); !errors.Is(err, model.ErrDuplicateAIChat) {
				t.Fatalf("duplicate group chat error = %v, want %v", err, model.ErrDuplicateAIChat)
			}
			first.Name = "chat-1-updated"
			if _, err := db.Save(ctx, first); err != nil {
				t.Fatalf("updating own ai-chat failed: %v", err)
			}
			if err := db.Delete(ctx, "ai-chats", first.ID); err != nil {
				t.Fatal(err)
			}
			var targets int
			if err := db.db.QueryRowContext(ctx, db.query(`SELECT COUNT(*) FROM ai_chat_targets WHERE record_id=?`), first.ID).Scan(&targets); err != nil || targets != 0 {
				t.Fatalf("target row not cleaned: count=%d err=%v", targets, err)
			}
			recreated, err := db.Save(ctx, Record{Kind: "ai-chats", Name: "chat-3", Detail: chatDetail, Enabled: true})
			if err != nil {
				t.Fatalf("recreate after delete failed: %v", err)
			}
			t.Cleanup(func() {
				_ = db.Delete(context.Background(), "ai-chats", recreated.ID)
			})
		})
	}
}

func TestAIChatMigrationRemovesHistoricalOrphans(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orphan-migration.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	adapter, err := db.Save(ctx, Record{Kind: "adapters", Name: "adapter", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	valid, err := db.Save(ctx, Record{Kind: "ai-chats", Name: "valid", Detail: `{"adapterId":"` + adapter.ID + `","peerType":"group","peerId":"peer-1"}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := db.Save(ctx, Record{Kind: "ai-chats", Name: "orphan", Detail: `{"adapterId":"missing-adapter","peerType":"group","peerId":"peer-2"}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`DELETE FROM schema_migrations WHERE version>=24`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = Open(path)
	if err != nil {
		t.Fatalf("reopen migration: %v", err)
	}
	defer db.Close()
	if _, err := db.Get(ctx, "ai-chats", orphan.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("orphan chat still exists: %v", err)
	}
	if _, err := db.Get(ctx, "ai-chats", valid.ID); err != nil {
		t.Fatalf("valid chat removed: %v", err)
	}
	var targets int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM ai_chat_targets WHERE record_id=?`, orphan.ID).Scan(&targets); err != nil || targets != 0 {
		t.Fatalf("orphan target rows = %d, err = %v", targets, err)
	}
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM ai_chat_targets WHERE record_id=?`, valid.ID).Scan(&targets); err != nil || targets != 1 {
		t.Fatalf("valid target rows = %d, err = %v", targets, err)
	}
	var version int
	if err := db.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("schema version = %d, want %d, err = %v", version, SchemaVersion, err)
	}
}

func TestAIChatMigrationRejectsDuplicateTargets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "duplicate-migration.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	adapter, err := db.Save(ctx, Record{Kind: "adapters", Name: "adapter", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	detail := `{"adapterId":"` + adapter.ID + `","peerType":"group","peerId":"same-peer"}`
	now := time.Now().UTC()
	for _, id := range []string{"chat-duplicate-a", "chat-duplicate-b"} {
		if _, err := db.db.ExecContext(ctx,
			db.query(`INSERT INTO records(id,kind,name,detail,enabled,created_at,updated_at,server_id) VALUES(?,?,?,?,?,?,?,?)`),
			id, "ai-chats", "duplicate", detail, true, now, now, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.db.Exec(`DELETE FROM schema_migrations WHERE version>=24`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if reopened, err := Open(path); err == nil {
		_ = reopened.Close()
		t.Fatal("expected duplicate AI chat migration to fail")
	} else if !strings.Contains(err.Error(), "chat-duplicate-a") || !strings.Contains(err.Error(), "chat-duplicate-b") {
		t.Fatalf("duplicate migration error = %v, want both conflicting record IDs", err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var version int
	if err := raw.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil || version >= 24 {
		t.Fatalf("duplicate migration marked version %d, err = %v", version, err)
	}
}

func TestAIChatMigrationRejectsMismatchedExistingTarget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "target-conflict.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	adapter, err := db.Save(ctx, Record{Kind: "adapters", Name: "adapter", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := db.Save(ctx, Record{Kind: "ai-chats", Name: "chat", Detail: `{"adapterId":"` + adapter.ID + `","peerType":"group","peerId":"peer-1"}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.ExecContext(ctx, db.query(`UPDATE ai_chat_targets SET peer_id=? WHERE record_id=?`), "different-peer", chat.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`DELETE FROM schema_migrations WHERE version>=25`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(path); err == nil {
		_ = reopened.Close()
		t.Fatal("expected mismatched target migration to fail")
	} else if !strings.Contains(err.Error(), chat.ID) || !strings.Contains(err.Error(), "目标表") {
		t.Fatalf("mismatched target migration error = %v", err)
	}
}

func TestAdapterDeletionCascadesAIChatsIgnoringIDCase(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "case-cascade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	adapter, err := db.Save(ctx, Record{Kind: "adapters", Name: "adapter", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := db.Save(ctx, Record{Kind: "ai-chats", Name: "chat", Detail: `{"adapterId":"` + strings.ToUpper(adapter.ID) + `","peerType":"group","peerId":"peer-1"}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(ctx, "adapters", adapter.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Get(ctx, "ai-chats", chat.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("case-variant chat config not cleaned: %v", err)
	}
	var targets int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM ai_chat_targets WHERE record_id=?`, chat.ID).Scan(&targets); err != nil || targets != 0 {
		t.Fatalf("case-variant target rows = %d, err = %v", targets, err)
	}
}

func TestExternalDatabaseContract(t *testing.T) {
	dsn := os.Getenv("EASYBOT_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("set EASYBOT_TEST_DATABASE_DSN to run the external database contract")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var version int
	if err := db.db.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("expected migration version %d, got %d, error %v", SchemaVersion, version, err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	job := model.ManagedJobRecord{ID: uuid.NewString(), ServerID: uuid.NewString(), State: "running", Stage: "download", Payload: "{}", CreatedAt: now, UpdatedAt: now}
	for _, message := range []string{"", "download failed"} {
		job.Error = message
		if err := db.SaveManagedJob(ctx, job); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetManagedJob(ctx, job.ID)
		if err != nil || got.Error != message {
			t.Fatalf("managed job error = %q, want %q, read error = %v", got.Error, message, err)
		}
	}
	if err := db.DeleteManagedJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := db.db.ExecContext(ctx,
		db.query(`INSERT INTO users(id,username,password_hash,created_at) VALUES(?,?,?,?)`),
		uuid.NewString(), "duplicate-user", "test-hash", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateInitialAdmin(ctx, "duplicate-user", "test-password", "duplicate-session", time.Now().Add(time.Hour)); err == nil {
		t.Fatal("expected duplicate username to fail")
	}
	complete, err := db.SetupComplete(ctx)
	if err != nil || complete {
		t.Fatalf("failed initialization did not roll back setup state: complete=%v error=%v", complete, err)
	}

	created, err := db.Save(ctx, Record{Kind: "servers", Name: "contract-server", Detail: `{"source":"integration-test"}`, Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	items, err := db.List(ctx, "servers")
	if err != nil || len(items) != 1 || items[0].ID != created.ID || items[0].Enabled {
		t.Fatalf("list did not preserve record fields: items=%#v error=%v", items, err)
	}
	created.Name = "contract-server-updated"
	created.Enabled = true
	updated, err := db.Save(ctx, created)
	if err != nil || updated.Name != created.Name || !updated.Enabled || updated.UpdatedAt.Before(updated.CreatedAt) {
		t.Fatalf("update did not preserve boolean/timestamps: updated=%#v error=%v", updated, err)
	}

	if _, err := db.CreateInitialAdmin(ctx, "contract-admin", "test-password", "contract-session", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.AuthenticateAdmin(ctx, "contract-admin", "test-password"); err != nil || !ok {
		t.Fatalf("admin authentication failed: ok=%v error=%v", ok, err)
	}
	var sessionCount int
	if err := db.db.QueryRowContext(ctx, db.query(`SELECT COUNT(*) FROM sessions WHERE token_hash=?`), "contract-session").Scan(&sessionCount); err != nil || sessionCount != 1 {
		t.Fatalf("session insert failed: count=%d error=%v", sessionCount, err)
	}
	if err := db.WriteLog(ctx, runtime.LogEntry{ID: "contract-log", Time: time.Now().UTC(), Level: "warn", Source: "contract", Message: "redacted token=[REDACTED]"}); err != nil {
		t.Fatal(err)
	}
	settings, err := db.GetLogSettings(ctx)
	if err != nil || !settings.Persistent || settings.RetentionDays != 30 || settings.MaxRows != 100000 {
		t.Fatalf("default log settings: %#v error %v", settings, err)
	}
	settings.RetentionDays = 90
	if err := db.SaveLogSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dsn)
	if err != nil {
		t.Fatalf("reopening migrated database failed: %v", err)
	}
	defer db.Close()
	if err := db.db.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("restart changed migration version: version=%d error=%v", version, err)
	}
	if got, err := db.List(ctx, "servers"); err != nil || len(got) != 1 || got[0].Name != "contract-server-updated" {
		t.Fatalf("record did not survive database restart: records=%#v error=%v", got, err)
	}
	if _, ok, err := db.AuthenticateAdmin(ctx, "contract-admin", "test-password"); err != nil || !ok {
		t.Fatalf("admin did not survive database restart: ok=%v error=%v", ok, err)
	}
	logs, total, err := db.ListLogs(ctx, LogFilter{Level: "warn", Component: "contract", Limit: 10})
	if err != nil || total != 1 || len(logs) != 1 || logs[0].Message != "redacted token=[REDACTED]" {
		t.Fatalf("runtime log did not survive restart/filter: logs=%#v total=%d error=%v", logs, total, err)
	}
	settings, err = db.GetLogSettings(ctx)
	if err != nil || settings.RetentionDays != 90 {
		t.Fatalf("log settings did not survive restart: %#v error %v", settings, err)
	}
}

func TestRuntimeLogsFilteringRedactionAndRetention(t *testing.T) {
	db, err := Open(t.TempDir() + "/EasybotCE.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	old := time.Now().UTC().Add(-48 * time.Hour)
	if err := db.WriteLog(ctx, runtime.LogEntry{ID: "old", Time: old, Level: "info", Source: "api", Message: "Bearer abcdef token=secret"}); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteLog(ctx, runtime.LogEntry{ID: "new-1", Time: time.Now().UTC(), Level: "error", Source: "api", Message: "request failed"}); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteLog(ctx, runtime.LogEntry{ID: "new-2", Time: time.Now().UTC().Add(time.Millisecond), Level: "warn", Source: "runtime", Message: "retained"}); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteLog(ctx, runtime.LogEntry{ID: "server-a", Time: time.Now().UTC().Add(2 * time.Millisecond), Level: "info", Source: "bridge", Message: `event "server_id"="server-a" "adapter_id"="adapter-a"`}); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteLog(ctx, runtime.LogEntry{ID: "server-b", Time: time.Now().UTC().Add(3 * time.Millisecond), Level: "info", Source: "bridge", Message: `event "server_id"="server-b" "adapter"="adapter-a"`}); err != nil {
		t.Fatal(err)
	}
	scopedLogs, scopedTotal, filterErr := db.ListLogs(ctx, LogFilter{ServerID: "server-a", AdapterID: "adapter-a", Limit: 10})
	if filterErr != nil || scopedTotal != 1 || len(scopedLogs) != 1 || scopedLogs[0].ID != "server-a" {
		t.Fatalf("scoped log filters: items=%#v total=%d error=%v", scopedLogs, scopedTotal, filterErr)
	}
	logs, total, err := db.ListLogs(ctx, LogFilter{Query: "request", Limit: 10})
	if err != nil || total != 1 || len(logs) != 1 {
		t.Fatalf("filtered log query: items=%#v total=%d error=%v", logs, total, err)
	}
	removed, err := db.CleanupLogs(ctx, time.Now().UTC().Add(-24*time.Hour), 100)
	if err != nil || removed != 1 {
		t.Fatalf("retention cleanup removed %d, error %v", removed, err)
	}
	logs, total, err = db.ListLogs(ctx, LogFilter{Limit: 10})
	if err != nil || total != 4 || len(logs) != 4 {
		t.Fatalf("retention result: items=%#v total=%d error=%v", logs, total, err)
	}
	for _, entry := range logs {
		if entry.ID == "old" || entry.Message == "Bearer abcdef token=secret" {
			t.Fatalf("old or unredacted log remains: %#v", entry)
		}
	}
}

func TestInitialAdminAndSessionLifecycle(t *testing.T) {
	db, err := Open(t.TempDir() + "/EasybotCE.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	expires := time.Now().Add(time.Hour)
	admin, err := db.CreateInitialAdmin(ctx, "admin", "a-long-test-password", "session-hash", expires)
	if err != nil {
		t.Fatal(err)
	}
	if complete, err := db.SetupComplete(ctx); err != nil || !complete {
		t.Fatalf("setup complete = %v, error = %v", complete, err)
	}
	if _, ok, err := db.AuthenticateAdmin(ctx, "admin", "a-long-test-password"); err != nil || !ok {
		t.Fatalf("valid credentials rejected: ok=%v error=%v", ok, err)
	}
	if _, ok, err := db.AuthenticateAdmin(ctx, "admin", "incorrect-password"); err != nil || ok {
		t.Fatalf("invalid credentials accepted: ok=%v error=%v", ok, err)
	}
	if _, err := db.CreateInitialAdmin(ctx, "other", "another-long-password", "other-hash", expires); err == nil {
		t.Fatal("expected initial admin creation to be one-time")
	}
	if user, ok, err := db.SessionAdmin(ctx, "session-hash"); err != nil || !ok || user.ID != admin.ID {
		t.Fatalf("session lookup returned %#v, ok=%v error=%v", user, ok, err)
	}
	if err := db.RevokeSession(ctx, "session-hash"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.SessionAdmin(ctx, "session-hash"); err != nil || ok {
		t.Fatalf("revoked session remained active: ok=%v error=%v", ok, err)
	}
}

func TestMySQLReservedOptions(t *testing.T) {
	const base = "mysql://user:p%40ss@db.test:3306/core?"
	for _, q := range []string{"parseTime=false", "charset=latin1", "tls=true&tls=false", "parseTime=true&parseTime=false", "timeout=%ZZ"} {
		if _, err := mysqlDSN(base + q); err == nil {
			t.Fatal(q)
		}
	}
	dsn, err := mysqlDSN(base + "parseTime=true&time_zone=%27%2B08%3A00%27")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || cfg.Passwd != "p@ss" || !cfg.ParseTime || cfg.Params["time_zone"] != "'+08:00'" {
		t.Fatal("URL escaping", err)
	}
}

func TestBindingMigrationPreservesSchemaObjects(t *testing.T) {
	for _, version := range []int{18, 19, 20} {
		db, err := Open(filepath.Join(t.TempDir(), "legacy.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		key := "platform_type,account_id"
		if version == 18 {
			key += ",server_id"
		}
		if _, err = db.db.Exec(`DROP TABLE player_bindings;
 CREATE TABLE player_bindings(id TEXT PRIMARY KEY,player_uuid TEXT,server_id TEXT,platform_type TEXT,account_id TEXT,display_name TEXT,bound_at TIMESTAMP,UNIQUE(` + key + `));
 INSERT INTO player_bindings VALUES('a','p','s','qq','1','Alice',CURRENT_TIMESTAMP);
 CREATE INDEX retained ON player_bindings(display_name);
 CREATE TABLE changes(id TEXT);
 CREATE TRIGGER on_bound AFTER INSERT ON player_bindings BEGIN INSERT INTO changes VALUES(NEW.id); END;
 DROP INDEX idx_records_server_updated;`); err != nil {
			t.Fatal(err)
		}
		if _, err = db.db.Exec("DELETE FROM schema_migrations WHERE version>?", version); err != nil {
			t.Fatal(err)
		}
		if err = db.migrate(context.Background()); err != nil {
			t.Fatal(version, err)
		}
		if _, err = db.db.Exec("INSERT INTO player_bindings VALUES('b','q','s','qq','1','Bob',CURRENT_TIMESTAMP)"); err != nil {
			t.Fatal(err)
		}
		var n int
		if err = db.db.QueryRow("SELECT COUNT(*) FROM player_bindings").Scan(&n); err != nil || n != 2 {
			t.Fatal(n, err)
		}
		if err = db.db.QueryRow("SELECT COUNT(*) FROM changes WHERE id='b'").Scan(&n); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		for table, index := range map[string]string{"player_bindings": "retained", "records": "idx_records_server_updated"} {
			if ok, err := db.indexExists(context.Background(), table, index); err != nil || !ok {
				t.Fatal(index, err)
			}
		}
	}
}

func TestDeleteServerRequiresRemovingRoutesFirst(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "routes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	a, err := db.Save(ctx, Record{Kind: "servers", Name: "A", Detail: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.Save(ctx, Record{Kind: "servers", Name: "B", Detail: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	rows := []Record{{ID: uuid.NewString(), Name: "message", Detail: "{\"serverId\":\"" + a.ID + "\",\"targetServerId\":\"" + b.ID + "\"}"}}
	if err := db.ApplyRoutes(ctx, 0, struct{}{}, rows, nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a.ID, b.ID} {
		var dep *model.RecordDependencyError
		if err := db.Delete(ctx, "servers", id); !errors.As(err, &dep) || dep.Kind != "routes" {
			t.Fatalf("deleted route endpoint: %v", err)
		}
	}
	if err := db.ApplyRoutes(ctx, 1, struct{}{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(ctx, "servers", a.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.ApplyRoutes(ctx, 2, struct{}{}, rows, nil); err == nil {
		t.Fatal("accepted deleted endpoint")
	}
}
