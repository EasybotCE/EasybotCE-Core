package config

import (
	"os"
	"path/filepath"
	"testing"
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

func TestLoadFileSelectsLegacyDatabaseOnlyWhenUninitialized(t *testing.T) {
	t.Run("legacy default", func(t *testing.T) {
		base := t.TempDir()
		if err := os.MkdirAll(filepath.Join(base, "appdata"), 0700); err != nil {
			t.Fatal(err)
		}
		legacyDB := filepath.Join(base, "appdata", "easybot.db")
		if err := os.WriteFile(legacyDB, []byte("legacy"), 0600); err != nil {
			t.Fatal(err)
		}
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
		if err := os.WriteFile(legacyDB, []byte("legacy"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "appsettings.json"), []byte(`{"ConnectionStrings":{"Default":"Data Source=data/keep.db"}}`), 0600); err != nil {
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
