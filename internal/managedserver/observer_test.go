package managedserver

import (
	"context"
	"io"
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

func TestStopBroadcastsCompletionToAllWaiters(t *testing.T) {
	m, _, _ := newModuleTestManager(t, "paper")
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	p := &managedProcess{state: "running", input: writer, done: make(chan struct{})}
	m.process["srv"] = p
	finished := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { finished <- m.Stop(context.Background(), "srv") }()
	}
	var command [5]byte
	if _, err := io.ReadFull(reader, command[:]); err != nil || string(command[:]) != "stop\n" {
		t.Fatalf("stop = %q, %v", command, err)
	}
	m.mu.Lock()
	p.state = "stopped"
	close(p.done)
	m.mu.Unlock()
	for i := 0; i < 2; i++ {
		select {
		case err := <-finished:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("stop waiter remained blocked")
		}
	}
}

func TestStartReservationIsPerServerAndReleasedOnFailure(t *testing.T) {
	m, _, _ := newModuleTestManager(t, "paper")
	ctx := context.Background()
	release, err := m.reserve("srv")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, "srv"); err == nil {
		t.Fatal("start entered an occupied lifecycle")
	}
	other, err := m.reserve("other")
	if err != nil {
		t.Fatal("unrelated instance blocked", err)
	}
	other()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := m.Stop(cancelled, "srv"); err != context.Canceled {
		t.Fatalf("stop: %v", err)
	}
	release()
	if err := m.Start(ctx, "srv"); err == nil {
		t.Fatal("missing jar accepted")
	}
	again, err := m.reserve("srv")
	if err != nil {
		t.Fatal("failed start leaked reservation", err)
	}
	again()
}
