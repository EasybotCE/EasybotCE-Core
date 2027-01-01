package managedserver

import (
	"archive/zip"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"easybot/internal/model"
	"easybot/internal/store"
)

func TestSafeSubdir(t *testing.T) {
	for _, value := range []string{"world", "servers/a", "a-b_2"} {
		if !safeSubdir(value) {
			t.Fatalf("expected safe directory %q", value)
		}
	}
	for _, value := range []string{"", ".", "..", "../outside", `C:\outside`, `/outside`, "servers//a"} {
		if safeSubdir(value) {
			t.Fatalf("expected unsafe directory %q", value)
		}
	}
}

func TestPersistentInstallJobIsRecoverableAfterRestart(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "easybot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	if err := db.SaveManagedJob(context.Background(), model.ManagedJobRecord{
		ID: "job-restart", ServerID: "server-1", State: "running", Stage: "download", Progress: 42,
		Message: "downloading", Payload: `{"request":{"core":"paper"},"directory":"server"}`, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	m, err := New(t.TempDir(), db, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	job, err := m.Job("job-restart")
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "failed" || job.Error == "" {
		t.Fatalf("interrupted job = %+v", job)
	}
}

func TestValidateZipPaths(t *testing.T) {
	good := []*zip.File{{FileHeader: zip.FileHeader{Name: "world/level.dat"}}}
	if err := validateZipPaths(good); err != nil {
		t.Fatal(err)
	}
	bad := []*zip.File{{FileHeader: zip.FileHeader{Name: "../../outside.txt"}}}
	if err := validateZipPaths(bad); err == nil {
		t.Fatal("expected traversal to be rejected")
	}
}

func TestJavaMajor(t *testing.T) {
	for version, expected := range map[string]int{"1.16.5": 8, "1.20.4": 17, "1.20.6": 21, "1.21.4": 21} {
		if actual := javaMajor(version); actual != expected {
			t.Fatalf("%s: got %d, want %d", version, actual, expected)
		}
	}
}

func TestBungeeCordFallsBackToManagedProcess(t *testing.T) {
	artifact, err := resolveBridgeArtifact(context.Background(), "bungeecord", "1.21.4")
	if err != nil {
		t.Fatal(err)
	}
	if artifact != "" {
		t.Fatalf("BungeeCord artifact = %q, want no Bridge artifact", artifact)
	}
}

func TestLeafUsesBukkitBridgeArtifact(t *testing.T) {
	artifact, err := resolveBridgeArtifact(context.Background(), "leaf", "1.21.8")
	if err != nil {
		t.Fatal(err)
	}
	if artifact != "https://files.inectar.cn/d/easybot_bukkit/EasyBot-2.4.0.jar" {
		t.Fatalf("Leaf artifact = %q, want the Bukkit Bridge artifact", artifact)
	}
}

func TestLeafUsesPluginModules(t *testing.T) {
	if got := DefaultModuleDirectory("leaf"); got != ModulePlugins {
		t.Fatalf("Leaf module directory = %q, want %q", got, ModulePlugins)
	}
}

func TestResolveKeepsManagedRoot(t *testing.T) {
	root := t.TempDir()
	m, err := New(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := m.resolve("server")
	if err != nil {
		t.Fatal(err)
	}
	// Windows can expose TEMP via a short name. Check directory identity
	// after resolution, not the spelling of the original temporary path.
	want, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := os.Stat(filepath.Dir(resolved))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(parent, want) || filepath.Base(resolved) != "server" {
		t.Fatalf("resolved outside root %q: %s", root, resolved)
	}
}

func TestInstallerLaunchConfiguration(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "run.sh"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := findLaunchScript(dir); got != "run.sh" && got != "run.bat" {
		t.Fatalf("launch script = %q", got)
	}
	if !safeLaunchScript("run.sh") || !safeLaunchScript("run.bat") || safeLaunchScript("custom.sh") {
		t.Fatal("unexpected launch script validation")
	}
	req := InstallRequest{MinMemory: 1024, MaxMemory: 4096, JVMArgs: []string{"-Dfile.encoding=UTF-8"}}
	if err := writeLaunchArguments(dir, req); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "user_jvm_args.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-Xms1024M", "-Xmx4096M", "-Dfile.encoding=UTF-8"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("launch arguments %q missing from %q", want, data)
		}
	}
}
