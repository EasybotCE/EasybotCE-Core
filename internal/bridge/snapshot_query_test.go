package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestSnapshotQueryUsesAuthenticatedFlatPacketAndCallback(t *testing.T) {
	_, manager, _, _, serverID, _ := newTestStack(t)
	conn := dialPlugin(t, manager, testToken, serverID)
	for _, operation := range []string{"GET_SERVER_INFO", "GET_EXTENSIONS", "PLAYER_LIST"} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		result := make(chan []byte, 1)
		failure := make(chan error, 1)
		go func() {
			raw, err := manager.Query(ctx, serverID, operation)
			if err != nil {
				failure <- err
				return
			}
			result <- raw
		}()
		var packet map[string]any
		if err := conn.ReadJSON(&packet); err != nil {
			cancel()
			t.Fatal(err)
		}
		id, ok := packet["callback_id"].(string)
		if len(packet) != 3 || packet["op"] != float64(4) || packet["exec_op"] != operation || !ok || id == "" || !manager.Online(serverID) {
			cancel()
			t.Fatalf("invalid observation packet: %#v", packet)
		}
		response := map[string]any{"op": OpCallBack, "exec_op": operation, "callback_id": id, "server_name": "测试服", "extensions": map[string]any{}, "list": []any{}}
		if err := conn.WriteJSON(response); err != nil {
			cancel()
			t.Fatal(err)
		}
		select {
		case raw := <-result:
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded["callback_id"] != id {
				t.Fatalf("wrong callback: %s", raw)
			}
		case err := <-failure:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		cancel()
	}
}

func TestSnapshotQueryRejectsWritesAndCleansCancelledWaiter(t *testing.T) {
	_, manager, _, _, serverID, _ := newTestStack(t)
	if _, err := manager.Query(context.Background(), serverID, "GET_SERVER_INFO"); !errors.Is(err, ErrServerOffline) {
		t.Fatalf("offline query: %v", err)
	}
	conn := dialPlugin(t, manager, testToken, serverID)
	for _, operation := range []string{"RUN_COMMAND", "GET_INSTALLED_PLUGIN", "SYNC_SETTINGS_UPDATED", ""} {
		if _, err := manager.Query(context.Background(), serverID, operation); err == nil {
			t.Fatalf("accepted operation %q", operation)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { _, err := manager.Query(ctx, serverID, "PLAYER_LIST"); result <- err }()
	var packet map[string]any
	if err := conn.ReadJSON(&packet); err != nil {
		cancel()
		t.Fatal(err)
	}
	if packet["exec_op"] != "PLAYER_LIST" {
		cancel()
		t.Fatalf("invalid query reached plugin: %#v", packet)
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel result: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("query did not stop after cancellation")
	}
	session := manager.session(serverID)
	session.pendingMu.Lock()
	count := len(session.pending)
	session.pendingMu.Unlock()
	if count != 0 {
		t.Fatalf("leaked pending callbacks: %d", count)
	}
	if _, err := manager.Query(context.Background(), "another-server", "PLAYER_LIST"); !errors.Is(err, ErrServerOffline) {
		t.Fatalf("cross-server query: %v", err)
	}
}
