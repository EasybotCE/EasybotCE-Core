package config

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"easybot/internal/store"
)

func TestConfigPathUsesExecutableDirectory(t *testing.T) {
	executableDir := filepath.Join(t.TempDir(), "bin")
	elsewhere := t.TempDir()
	t.Chdir(elsewhere)
	for _, test := range []struct{ name, configured, want string }{
		{"default", "", filepath.Join(executableDir, "config.json")},
		{"relative override", "settings/custom.json", filepath.Join(executableDir, "settings/custom.json")},
		{"absolute override", filepath.Join(elsewhere, "explicit.json"), filepath.Join(elsewhere, "explicit.json")},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := configPath(executableDir, test.configured)
			if path != test.want {
				t.Fatalf("path = %q, want %q", path, test.want)
			}
			settings, _, err := LoadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if settings.Path != test.want {
				t.Fatalf("settings path = %q", settings.Path)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "config.json")); !os.IsNotExist(err) {
		t.Fatalf("working directory must not receive config: %v", err)
	}
}

func TestBaseDirectoryIsExecutableDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	got, err := BaseDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Dir(executable) {
		t.Fatalf("got %q, want executable directory %q", got, filepath.Dir(executable))
	}
}

func legacyFixture(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE schema_migrations(version INTEGER); INSERT INTO schema_migrations VALUES(4); CREATE TABLE records(kind TEXT,detail TEXT)"); err != nil {
		t.Fatal(err)
	}
}

func TestLoadFileSelectsLegacyDatabaseOnlyWhenUninitialized(t *testing.T) {
	t.Run("legacy default", func(t *testing.T) {
		base := t.TempDir()
		if err := os.MkdirAll(filepath.Join(base, "appdata"), 0700); err != nil {
			t.Fatal(err)
		}
		legacyDB := filepath.Join(base, "appdata", "easybot.db")
		legacyFixture(t, legacyDB)
		settings, created, err := LoadFile(filepath.Join(base, "config.json"))
		if err != nil || !created {
			t.Fatalf("LoadFile: created=%v err=%v", created, err)
		}
		if settings.SQLitePath != legacyDB {
			t.Fatalf("SQLitePath = %q, want %q", settings.SQLitePath, legacyDB)
		}
	})
	t.Run("legacy custom database", func(t *testing.T) {
		base := t.TempDir()
		if err := os.MkdirAll(filepath.Join(base, "data"), 0700); err != nil {
			t.Fatal(err)
		}
		legacyDB := filepath.Join(base, "data", "keep.db")
		legacyFixture(t, legacyDB)
		if err := os.WriteFile(filepath.Join(base, "appsettings.json"), []byte(`{"Database":{"SQLitePath":"data/keep.db"}}`), 0600); err != nil {
			t.Fatal(err)
		}
		packaged, err := os.ReadFile("config.example.json")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(base, "config.json"), packaged, 0600); err != nil {
			t.Fatal(err)
		}
		settings, _, err := LoadFile(filepath.Join(base, "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		if settings.SQLitePath != legacyDB {
			t.Fatalf("SQLitePath = %q, want %q", settings.SQLitePath, legacyDB)
		}
	})
	t.Run("existing new config is preserved", func(t *testing.T) {
		base := t.TempDir()
		custom := filepath.Join(base, "data", "new.db")
		if err := os.MkdirAll(filepath.Dir(custom), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(custom, []byte("new"), 0600); err != nil {
			t.Fatal(err)
		}
		config := `{"database":{"sqlitePath":"data/new.db"},"auth":{"password":"secret"}}`
		if err := os.WriteFile(filepath.Join(base, "config.json"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "appsettings.json"), []byte(`{}`), 0600); err != nil {
			t.Fatal(err)
		}
		settings, created, err := LoadFile(filepath.Join(base, "config.json"))
		if err != nil || created {
			t.Fatalf("LoadFile: created=%v err=%v", created, err)
		}
		if settings.SQLitePath != custom {
			t.Fatalf("SQLitePath = %q, want %q", settings.SQLitePath, custom)
		}
	})
}

func TestUnknownLegacyDatabaseRequiresSelection(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "appsettings.json"), []byte(`{"ConnectionStrings":{"Default":"Data Source=other.db"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadFile(filepath.Join(base, "config.json")); err == nil {
		t.Fatal("unrecognized configuration silently replaced")
	}
}

func TestPackagedPasswordDoesNotChooseDatabase(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "keep.db")
	legacyFixture(t, legacy)
	if err := os.WriteFile(filepath.Join(base, "appsettings.json"), []byte(`{"database":{"sqlitePath":"keep.db"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "config.json")
	if err := os.WriteFile(path, []byte(`{"auth":{"password":"preset"},"database":{"sqlitePath":"appdata/easybot.db"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		s, generated, err := LoadFile(path)
		if err != nil || generated || s.Password != "preset" || s.SQLitePath != legacy {
			t.Fatalf("load %d: generated=%t path=%q err=%v", i, generated, s.SQLitePath, err)
		}
	}
}

func TestAmbiguousDatabaseSelectionRequiresExplicitChoice(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "appdata"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"easybot.db", "EasybotCE.db"} {
		legacyFixture(t, filepath.Join(base, "appdata", name))
	}
	path := filepath.Join(base, "config.json")
	if _, _, err := LoadFile(path); err == nil || !strings.Contains(err.Error(), "easybot.db") || !strings.Contains(err.Error(), "EasybotCE.db") {
		t.Fatal("ambiguous database chosen or missing candidates", err)
	}
	if err := os.WriteFile(path, []byte(`{"auth":{"password":"preset"},"database":{"confirmed":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	s, _, err := LoadFile(path)
	if err != nil || s.SQLitePath != filepath.Join(base, "appdata", "easybot.db") {
		t.Fatal(s.SQLitePath, err)
	}
}

func TestConfirmedSQLiteRequiresExistingReadableFile(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "config.json")
	if err := os.WriteFile(path, []byte(`{"database":{"confirmed":true,"sqlitePath":"typo.db"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "typo.db")
	if _, _, err := LoadFile(path); err == nil || !strings.Contains(err.Error(), "typo.db") || !strings.Contains(err.Error(), "database.create=true") {
		t.Fatal("missing confirmed path", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("unexpected database", err)
	}
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadFile(path); err == nil {
		t.Fatal("directory accepted")
	}
	t.Setenv("EASYBOT_SQLITE_PATH", "override.db")
	if settings, _, err := LoadFile(path); err != nil || settings.SQLitePath != filepath.Join(base, "override.db") {
		t.Fatal(settings.SQLitePath, err)
	}
}

func TestSQLiteCreateIsExplicitAndNonDestructive(t *testing.T) {
	t.Setenv("EASYBOT_SQLITE_PATH", "")
	t.Setenv("EASYBOT_DATABASE", "")
	base := t.TempDir()
	path := filepath.Join(base, "config.json")
	target := filepath.Join(base, "data", "new.db")
	if err := os.WriteFile(path, []byte(`{"database":{"sqlitePath":"data/new.db","confirmed":true,"create":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	settings, generated, err := LoadFile(path)
	if err != nil || !generated || settings.SQLitePath != target {
		t.Fatal(settings.SQLitePath, err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	legacyFixture(t, target)
	before, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if settings, _, err = LoadFile(path); err != nil || settings.SQLitePath != target {
		t.Fatal(settings.SQLitePath, err)
	}
	after, err := os.ReadFile(target)
	if err != nil || string(before) != string(after) {
		t.Fatal("existing database was changed", err)
	}
	for _, invalid := range []string{"data", "", "   "} {
		if err := os.WriteFile(path, []byte(`{"database":{"sqlitePath":"`+invalid+`","create":true}}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadFile(path); err == nil {
			t.Fatal("invalid target accepted", invalid)
		}
	}
}

func TestSQLiteCreateOpensCustomPathAndPreservesItOnRestart(t *testing.T) {
	t.Setenv("EASYBOT_SQLITE_PATH", "")
	t.Setenv("EASYBOT_DATABASE", "")
	base := t.TempDir()
	path := filepath.Join(base, "config.json")
	target := filepath.Join(base, "custom", "core.db")
	for i, create := range []string{"true", "false"} {
		t.Setenv("EASYBOT_SQLITE_PATH", "")
		if err := os.WriteFile(path, []byte(`{"auth":{"password":"preset"},"database":{"sqlitePath":"custom/core.db","confirmed":true,"create":`+create+`}}`), 0600); err != nil {
			t.Fatal(err)
		}
		settings, _, err := LoadFile(path)
		if err != nil || settings.SQLitePath != target {
			t.Fatal(settings.SQLitePath, err)
		}
		t.Setenv("EASYBOT_SQLITE_PATH", settings.SQLitePath)
		db, err := store.Open(settings.Database)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			_, err = db.Save(t.Context(), store.Record{Name: "persistent", Kind: "servers", Detail: "{}"})
		}
		count, countErr := db.Count(t.Context(), "servers")
		closeErr := db.Close()
		if err != nil || countErr != nil || count != 1 || closeErr != nil {
			t.Fatal(err, countErr, count, closeErr)
		}
	}
}

func TestCreateIsClearedOnceDatabaseExists(t *testing.T) {
	t.Setenv("EASYBOT_SQLITE_PATH", "")
	t.Setenv("EASYBOT_DATABASE", "")
	base := t.TempDir()
	path := filepath.Join(base, "config.json")
	target := filepath.Join(base, "data", "core.db")
	config := `{"auth":{"password":"preset"},"database":{"sqlitePath":"data/core.db","confirmed":true,"create":true}}`
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	settings, _, err := LoadFile(path)
	if err != nil || !settings.Create {
		t.Fatalf("create=%v err=%v", settings.Create, err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("database created before the store opened it")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	legacyFixture(t, target)
	settings, _, err = LoadFile(path)
	if err != nil || settings.Create {
		t.Fatalf("create not cleared: create=%v err=%v", settings.Create, err)
	}
	content, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(content), `"create": true`) {
		t.Fatalf("config still requests creation: %s err=%v", content, err)
	}
	if settings, _, err = LoadFile(path); err != nil || settings.Create {
		t.Fatalf("reload create=%v err=%v", settings.Create, err)
	}
}

func TestCreateRejectsExistingNonSQLiteFile(t *testing.T) {
	t.Setenv("EASYBOT_SQLITE_PATH", "")
	t.Setenv("EASYBOT_DATABASE", "")
	base := t.TempDir()
	path := filepath.Join(base, "config.json")
	target := filepath.Join(base, "data", "core.db")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("this is not a sqlite database"), 0600); err != nil {
		t.Fatal(err)
	}
	config := `{"auth":{"password":"preset"},"database":{"sqlitePath":"data/core.db","confirmed":true,"create":true}}`
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadFile(path); err == nil || !strings.Contains(err.Error(), "不是 SQLite") {
		t.Fatalf("non-SQLite file accepted: %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != config {
		t.Fatalf("config rewritten after rejecting the target: %s err=%v", content, err)
	}
}

func TestCreateOnlyKeepConfirmedGuardAfterAutoClear(t *testing.T) {
	t.Setenv("EASYBOT_SQLITE_PATH", "")
	t.Setenv("EASYBOT_DATABASE", "")
	base := t.TempDir()
	path := filepath.Join(base, "config.json")
	target := filepath.Join(base, "data", "core.db")
	config := `{"auth":{"password":"preset"},"database":{"sqlitePath":"data/core.db","create":true}}`
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	settings, _, err := LoadFile(path)
	if err != nil || !settings.Create {
		t.Fatalf("create=%v err=%v", settings.Create, err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	legacyFixture(t, target)
	if settings, _, err = LoadFile(path); err != nil || settings.Create {
		t.Fatalf("create not cleared: create=%v err=%v", settings.Create, err)
	}
	content, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(content), `"create": true`) || !strings.Contains(string(content), `"confirmed": true`) {
		t.Fatalf("auto-clear did not keep confirmed: %s err=%v", content, err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadFile(path); err == nil || !strings.Contains(err.Error(), "database.create=true") {
		t.Fatalf("lost database was not rejected: %v", err)
	}
}

func TestConfigWriteBackPreservesUnknownFields(t *testing.T) {
	t.Setenv("EASYBOT_SQLITE_PATH", "")
	t.Setenv("EASYBOT_DATABASE", "")
	base := t.TempDir()
	path := filepath.Join(base, "config.json")
	target := filepath.Join(base, "data", "core.db")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	legacyFixture(t, target)
	config := `{"auth":{"password":"preset"},"database":{"sqlitePath":"data/core.db","confirmed":true,"create":true,"futureSwitch":"keep"},"server":{"address":"127.0.0.1:5001","allowedHosts":"*","extra":{"label":"keep"}},"customTop":{"count":3}}`
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if _, generated, err := LoadFile(path); err != nil || generated {
		t.Fatalf("generated=%v err=%v", generated, err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatalf("config is not valid JSON: %v\n%s", err, content)
	}
	database, _ := doc["database"].(map[string]any)
	if database == nil || database["confirmed"] != true {
		t.Fatalf("managed database fields missing: %s", content)
	}
	if _, exists := database["create"]; exists {
		t.Fatalf("create was not cleared: %s", content)
	}
	if database["futureSwitch"] != "keep" {
		t.Fatalf("unknown database field lost: %s", content)
	}
	server, _ := doc["server"].(map[string]any)
	if server == nil || server["address"] != "127.0.0.1:5001" {
		t.Fatalf("managed server field wrong: %s", content)
	}
	extra, _ := server["extra"].(map[string]any)
	if extra == nil || extra["label"] != "keep" {
		t.Fatalf("unknown server field lost: %s", content)
	}
	custom, _ := doc["customTop"].(map[string]any)
	if custom == nil || custom["count"] != float64(3) {
		t.Fatalf("unknown top-level field lost: %s", content)
	}
}
