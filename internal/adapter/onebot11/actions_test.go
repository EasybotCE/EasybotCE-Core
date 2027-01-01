package onebot11

import (
	"context"
	"strings"
	"testing"
	"time"

	"easybot/internal/model"
	"github.com/gorilla/websocket"
)

type adapterActionRepo struct{ items []model.Record }

func (r adapterActionRepo) List(context.Context, string) ([]model.Record, error) {
	return r.items, nil
}

func startActionMock(t *testing.T) (*Runtime, func()) {
	t.Helper()
	mock := newOneBotMock(t, func(conn *websocket.Conn) {
		for {
			var req struct {
				Action string
				Params map[string]any
				Echo   string
			}
			if conn.ReadJSON(&req) != nil {
				return
			}
			p := req.Params
			var data any
			switch req.Action {
			case "get_login_info":
				data = map[string]any{"user_id": 7, "nickname": "bot"}
			case "get_friend_list":
				data = []any{map[string]any{"user_id": 10001, "nickname": "Alice"}}
			case "get_group_info":
				if p["group_id"] != float64(987654321) || p["no_cache"] != true {
					t.Errorf("group info params %v", p)
				}
				data = map[string]any{"group_id": 987654321, "group_name": "测试群"}
			case "get_stranger_info":
				if p["user_id"] != float64(10001) || p["no_cache"] != true {
					t.Errorf("stranger params %v", p)
				}
				data = map[string]any{"user_id": 10001, "nickname": "Alice"}
			case "delete_msg":
				if p["message_id"] != float64(12345) {
					t.Errorf("delete params %v", p)
				}
				data = nil
			case "set_group_ban":
				if p["group_id"] != float64(987654321) || p["user_id"] != float64(10001) || p["duration"] != float64(600) {
					t.Errorf("ban params %v", p)
				}
				data = nil
			case "set_group_kick":
				if p["group_id"] != float64(987654321) || p["user_id"] != float64(10001) || p["reject_add_request"] != false {
					t.Errorf("kick params %v", p)
				}
				data = nil
			case "get_status":
				data = map[string]any{"online": true, "good": true}
			default:
				t.Errorf("unexpected action %s", req.Action)
			}
			if conn.WriteJSON(map[string]any{"status": "ok", "retcode": 0, "echo": req.Echo, "data": data}) != nil {
				return
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	r := NewRuntime("a", Config{WsURL: "ws" + strings.TrimPrefix(mock.URL, "http"), AccessToken: "mock-token", HeartBeatInterval: 6000}, nil)
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Stop(context.Background()) })
	if err := waitForStatus(ctx, r, StateConnected); err != nil {
		t.Fatal(err)
	}
	return r, mock.Close
}

func TestRuntimeExtendedActions(t *testing.T) {
	r, closeMock := startActionMock(t)
	defer closeMock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	friends, err := r.Friends(ctx)
	if err != nil || len(friends) != 1 || friends[0]["nickname"] != "Alice" {
		t.Fatalf("friends = %v err=%v", friends, err)
	}
	group, err := r.GroupInfo(ctx, "987654321")
	if err != nil || group["group_name"] != "测试群" {
		t.Fatalf("group info = %v err=%v", group, err)
	}
	stranger, err := r.StrangerInfo(ctx, "10001")
	if err != nil || stranger["nickname"] != "Alice" {
		t.Fatalf("stranger = %v err=%v", stranger, err)
	}
	if err := r.DeleteMessage(ctx, "12345"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := r.SetGroupBan(ctx, "987654321", "10001", 600); err != nil {
		t.Fatalf("ban: %v", err)
	}
	if err := r.SetGroupKick(ctx, "987654321", "10001", false); err != nil {
		t.Fatalf("kick: %v", err)
	}
	// 非数字 ID 与越界时长在本地拒绝，不发送到协议端。
	if _, err := r.GroupInfo(ctx, "abc"); err == nil {
		t.Fatal("non-numeric group accepted")
	}
	if _, err := r.StrangerInfo(ctx, "abc"); err == nil {
		t.Fatal("non-numeric user accepted")
	}
	if err := r.DeleteMessage(ctx, "abc"); err == nil {
		t.Fatal("non-numeric message accepted")
	}
	if err := r.SetGroupBan(ctx, "987654321", "10001", -1); err == nil {
		t.Fatal("negative ban duration accepted")
	}
}

func TestManagerActionWhitelistAndDispatch(t *testing.T) {
	r, closeMock := startActionMock(t)
	defer closeMock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	repo := adapterActionRepo{items: []model.Record{
		{ID: "ob", Kind: "adapters", Enabled: true, Detail: `{"adapterType":"Onebot11","config":{}}`},
		{ID: "qq", Kind: "adapters", Enabled: true, Detail: `{"adapterType":"QQBot","config":{}}`},
	}}
	m := &Manager{store: repo, items: map[string]runtimeAdapter{"ob": r}}

	packet, err := m.Action(ctx, "ob", "get_status", nil)
	if err != nil || packet["retcode"] != float64(0) {
		t.Fatalf("allowed action = %v err=%v", packet, err)
	}
	if _, err := m.Action(ctx, "ob", "set_friend_add_request", nil); err == nil {
		t.Fatal("non-whitelisted action accepted")
	}
	if _, err := m.Action(ctx, "qq", "get_status", nil); err == nil {
		t.Fatal("QQ adapter accepted as OneBot")
	}
	if err := m.SetGroupBan(ctx, "qq", "987654321", "10001", 600); err == nil {
		t.Fatal("QQ adapter accepted for OneBot ban")
	}
	if err := m.SetGroupBan(ctx, "ob", "987654321", "10001", 600); err != nil {
		t.Fatalf("manager ban: %v", err)
	}
	if err := m.Recall(ctx, "ob", "group", "987654321", "12345"); err != nil {
		t.Fatalf("manager recall: %v", err)
	}
	if err := m.Recall(ctx, "ob", "channel", "c", "12345"); err == nil {
		t.Fatal("OneBot channel recall accepted")
	}
	if _, err := m.GroupInfo(ctx, "ob", "987654321"); err != nil {
		t.Fatalf("manager group info: %v", err)
	}
	if _, err := m.Friends(ctx, "ob"); err != nil {
		t.Fatalf("manager friends: %v", err)
	}
}
