package runtime

import (
	"context"
	"testing"
	"time"
)

func TestSampleLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var h HostMonitor
	done := make(chan struct{})
	dir := t.TempDir()
	go func() { defer close(done); h.Run(ctx, dir) }()
	timeout := time.After(6 * time.Second)
	for len(h.Snapshot()) == 0 {
		select {
		case <-timeout:
			t.Fatal("no sample")
		case <-time.After(20 * time.Millisecond):
		}
	}
	s := h.Snapshot()
	if s[0].At.IsZero() || s[0].RX != nil {
		t.Fatal("invalid initial sample")
	}
	s[0].At = time.Time{}
	if h.Snapshot()[0].At.IsZero() {
		t.Fatal("snapshot shares slice")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not stop")
	}
}
