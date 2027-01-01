package managedserver

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"easybot/internal/model"
)

func TestProcessObserverReportsStartAndExit(t *testing.T) {
	root := t.TempDir()
	repo := &moduleTestRepo{records: map[string]model.Record{}}
	launcher, script := "run.sh", "#!/bin/sh\nexit 0\n"
	if runtime.GOOS == "windows" {
		launcher, script = "run.bat", "@echo off\r\nexit /b 0\r\n"
	}
	repo.records["srv"] = model.Record{ID: "srv", Kind: "servers", Name: "srv", Enabled: true,
		Detail: `{"mode":"managed","directory":"server","core":"paper","minecraftVersion":"1.21.4","eulaAccepted":true,"launchScript":"` + launcher + `"}`}
	m, err := New(root, repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "server"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "server", launcher), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	events := make(chan ProcessEvent, 4)
	m.SetProcessObserver(func(event ProcessEvent) { events <- event })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := m.Start(ctx, "srv"); err != nil {
		t.Fatal(err)
	}
	first := <-events
	if first.ServerID != "srv" || first.State != "started" || first.PID <= 0 {
		t.Fatalf("start event = %+v", first)
	}
	select {
	case last := <-events:
		if last.ServerID != "srv" || last.State != "stopped" {
			t.Fatalf("exit event = %+v", last)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("process exit event not delivered")
	}
}
