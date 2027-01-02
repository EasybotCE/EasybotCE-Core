package managedserver

import (
	"archive/zip"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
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

func TestManagedDirectoryOwnership(t *testing.T) {
	m, repo, root := newModuleTestManager(t, "paper")
	ctx := context.Background()
	for _, name := range []string{"server", "SERVER/lobby", "backups/srv", "Java", "java./x"} {
		if _, err := m.exclusiveDir(ctx, "", name); err == nil {
			t.Fatalf("unexpectedly available: %q", name)
		}
	}
	if _, err := m.exclusiveDir(ctx, "", "server2/lobby"); err != nil {
		t.Fatal(err)
	}
	repo.records["child"] = model.Record{ID: "child", Kind: "servers", Detail: "{\"mode\":\"managed\",\"directory\":\"server/lobby\"}"}
	if err := m.Delete(ctx, "srv", true); err == nil {
		t.Fatal("deleted a directory owned by another instance")
	}
	if _, err := os.Stat(filepath.Join(root, "server")); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreKeepsSiblingAndRollsBackFailedSwap(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "world")
	neighbor := dir + ".restore-old"
	stage := filepath.Join(root, "staged")
	for _, name := range []string{dir, neighbor, stage} {
		if err := os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(name, "level.dat"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(path, "level.dat"))
		if err != nil || string(got) != want {
			t.Fatalf("unexpected world %q at %s: %v", got, path, err)
		}
	}
	if err := replaceServerDirectory(dir, filepath.Join(root, "missing")); err == nil {
		t.Fatal("accepted missing replacement")
	}
	check(dir, dir)
	check(neighbor, neighbor)
	if err := replaceServerDirectory(dir, stage); err != nil {
		t.Fatal(err)
	}
	check(dir, stage)
	check(neighbor, neighbor)
}

func TestBackupPublishesOnlyCompletedFiles(t *testing.T) {
	m, _, root := newModuleTestManager(t, "paper")
	ctx := context.Background()
	world := filepath.Join(root, "server")
	if err := os.WriteFile(filepath.Join(world, "level.dat"), []byte("world"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := m.Backup(ctx, "srv")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.LockBackup("srv", filepath.Base(first), true); err != nil {
		t.Fatal(err)
	}
	second, err := m.Backup(ctx, "srv")
	if err != nil || first == second {
		t.Fatalf("backup collision: %q %q %v", first, second, err)
	}
	if err := os.Rename(world, world+".missing"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Backup(ctx, "srv"); err == nil {
		t.Fatal("accepted missing source")
	}
	items, err := m.BackupList("srv")
	if err != nil || len(items) != 2 {
		t.Fatalf("published failed backup: %v %v", items, err)
	}
	for _, name := range items {
		z, err := zip.OpenReader(filepath.Join(root, "backups", "srv", name))
		if err != nil {
			t.Fatal(err)
		}
		z.Close()
		if len(z.File) != 1 || z.File[0].Name != "level.dat" {
			t.Fatal("incomplete archive")
		}
	}
}

func TestForgeInstallerWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	for _, core := range []string{"forge", "neoforge"} {
		dir := filepath.Join(root, "instance with spaces", core)
		artifact := filepath.Join(dir, core+"-installer.jar")
		cmd := forgeInstallCommand(context.Background(), filepath.Join(root, "java"), artifact, dir)
		if cmd.Dir != dir || len(cmd.Args) != 4 || cmd.Args[2] != artifact || cmd.Args[3] != "--installServer" {
			t.Fatalf("%s installation dir=%q args=%q", core, cmd.Dir, cmd.Args)
		}
	}
}

func TestQuiltWritesFabricBridgeConfiguration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("EASYBOT_BRIDGE_URL", "ws://localhost:26991/bridge")
	if err := writeBridgeConfig(dir, "quilt", "instance-token"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "config", "easybot", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]string
	if err := json.Unmarshal(data, &config); err != nil || config["token"] != "instance-token" || config["ws"] != "ws://localhost:26991/bridge" {
		t.Fatalf("bridge config = %s, err = %v", data, err)
	}
	if err := writeBridgeConfig(dir, "unknown", "x"); err == nil {
		t.Fatal("missing writer reported success")
	}
}

func TestScriptLaunchRefreshesJavaAndArguments(t *testing.T) {
	dir := t.TempDir()
	if err := writeLaunchArguments(dir, InstallRequest{MinMemory: 512, MaxMemory: 1024}); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "jdk", "bin")
	cmd := &exec.Cmd{Dir: dir}
	d := detail{MinMemory: 2048, MaxMemory: 4096, JVMArgs: []string{"-Dlabel=hello world"}}
	if err := prepareScriptLaunch(cmd, filepath.Join(bin, "java"), d); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "user_jvm_args.txt"))
	if err != nil || !strings.Contains(string(data), "-Xms2048M\n-Xmx4096M\n\"-Dlabel=hello world\"") || strings.Contains(string(data), "1024M") {
		t.Fatalf("arguments = %q: %v", data, err)
	}
	if !strings.Contains(strings.Join(cmd.Env, "\n"), "PATH="+bin+string(os.PathListSeparator)) {
		t.Fatal("selected java missing from script PATH")
	}
}
