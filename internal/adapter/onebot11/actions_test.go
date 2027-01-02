package onebot11

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"easybot/internal/model"
	"easybot/internal/store"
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
			case "set_friend_add_request":
				if p["flag"] != "friend-flag" || p["approve"] != true {
					t.Errorf("friend approval params %v", p)
				}
				data = nil
			case "set_group_add_request":
				if p["flag"] != "group-flag" || p["sub_type"] != "add" || p["approve"] != false {
					t.Errorf("group approval params %v", p)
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
	if _, err := m.Action(ctx, "ob", "send_like", nil); err == nil {
		t.Fatal("non-whitelisted action accepted")
	}
	// 好友/群邀请审批动作在 OneBot 审批场景开放。
	if _, err := m.Action(ctx, "ob", "set_friend_add_request", map[string]any{"flag": "friend-flag", "approve": true}); err != nil {
		t.Fatalf("friend approval: %v", err)
	}
	if _, err := m.Action(ctx, "ob", "set_group_add_request", map[string]any{"flag": "group-flag", "sub_type": "add", "approve": false}); err != nil {
		t.Fatalf("group approval: %v", err)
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

func TestOneBotNoticeAndRequestEventParsing(t *testing.T) {
	var events []Event
	r := NewRuntime("a", Config{}, func(event Event) { events = append(events, event) })
	deliver := func(raw string) {
		var packet map[string]any
		if err := json.Unmarshal([]byte(raw), &packet); err != nil {
			t.Fatal(err)
		}
		r.handleEvent([]byte(raw), packet)
	}
	deliver(`{"post_type":"notice","notice_type":"group_recall","group_id":12345,"user_id":42,"operator_id":43,"self_id":7,"time":1700000000}`)
	deliver(`{"post_type":"notice","notice_type":"friend_add","user_id":42,"self_id":7,"time":1700000001}`)
	deliver(`{"post_type":"request","request_type":"group","group_id":12345,"user_id":42,"comment":"let me in","flag":"f1","self_id":7,"time":1700000002}`)
	deliver(`{"post_type":"request","request_type":"friend","user_id":42,"comment":"add me","flag":"f2","self_id":7,"time":1700000003}`)
	deliver(`{"post_type":"meta_event","meta_event_type":"heartbeat","interval":15000,"self_id":7,"time":1700000004}`)
	deliver(`{"post_type":"notice","notice_type":"group_ban","group_id":12345,"user_id":42,"operator_id":43,"duration":600,"self_id":7,"time":1700000005}`)
	deliver(`{"post_type":"notice","notice_type":"group_upload","group_id":12345,"user_id":42,"file":{"name":"a.txt","size":123},"self_id":7,"time":1700000006}`)
	if len(events) != 7 {
		t.Fatalf("events = %d: %#v", len(events), events)
	}
	groupRecall := events[0]
	if groupRecall.Type != "notice" || groupRecall.NoticeType != "group_recall" || groupRecall.MessageType != "group" || groupRecall.PeerID != "12345" || groupRecall.SenderID != "42" || groupRecall.OperatorID != "43" {
		t.Fatalf("group recall = %+v", groupRecall)
	}
	friendAdd := events[1]
	if friendAdd.Type != "notice" || friendAdd.NoticeType != "friend_add" || friendAdd.MessageType != "private" || friendAdd.PeerID != "42" || friendAdd.SenderID != "42" {
		t.Fatalf("friend add = %+v", friendAdd)
	}
	groupRequest := events[2]
	if groupRequest.Type != "request" || groupRequest.SubType != "group" || groupRequest.MessageType != "group" || groupRequest.PeerID != "12345" || groupRequest.SenderID != "42" || groupRequest.Content != "let me in" || groupRequest.Comment != "let me in" || groupRequest.Flag != "f1" {
		t.Fatalf("group request = %+v", groupRequest)
	}
	friendRequest := events[3]
	if friendRequest.Type != "request" || friendRequest.SubType != "friend" || friendRequest.MessageType != "private" || friendRequest.PeerID != "42" || friendRequest.Content != "add me" || friendRequest.Flag != "f2" {
		t.Fatalf("friend request = %+v", friendRequest)
	}
	if events[4].Type != "meta_event" || events[4].MetaEventType != "heartbeat" {
		t.Fatalf("meta event = %+v", events[4])
	}
	groupBan := events[5]
	if groupBan.Type != "notice" || groupBan.NoticeType != "group_ban" || groupBan.MessageType != "group" || groupBan.PeerID != "12345" || groupBan.SenderID != "42" || groupBan.OperatorID != "43" || groupBan.Duration != 600 {
		t.Fatalf("group ban = %+v", groupBan)
	}
	groupUpload := events[6]
	if groupUpload.Type != "notice" || groupUpload.NoticeType != "group_upload" || groupUpload.FileName != "a.txt" || groupUpload.FileSize != 123 {
		t.Fatalf("group upload = %+v", groupUpload)
	}
	// 事件准入只接受 OneBot 消息、QQ 官方群通知以及 OneBot 群/私聊通知与请求。
	cases := []struct {
		event Event
		want  bool
	}{
		{Event{Type: "message", Platform: "qq"}, true},
		{Event{Type: "notice", Platform: "qq", MessageType: "group", PeerID: "1", SenderID: "2"}, true},
		{Event{Type: "notice", Platform: "qq", MessageType: "private", PeerID: "2", SenderID: "2"}, true},
		{Event{Type: "request", Platform: "qq", MessageType: "group", PeerID: "1", SenderID: "2"}, true},
		{Event{Type: "notice", Platform: "qq", MessageType: "group", PeerID: "1"}, false},
		{Event{Type: "meta_event", Platform: "qq"}, false},
		{Event{Type: "notice", Platform: "qqbot", MessageType: "group"}, true},
		{Event{Type: "request", Platform: "qqbot", MessageType: "group", PeerID: "1", SenderID: "2"}, false},
		{Event{Type: "request", Platform: "qqbot", NoticeType: "group_join_request", MessageType: "group", PeerID: "1", SenderID: "2"}, true},
		{Event{Type: "request", Platform: "qqbot", NoticeType: "group_join_request", MessageType: "group", PeerID: "1"}, false},
		{Event{Type: "request", Platform: "qqbot", NoticeType: "group_join_request", MessageType: "private", PeerID: "1", SenderID: "2"}, false},
	}
	for _, test := range cases {
		if got := acceptedSocialEvent(test.event); got != test.want {
			t.Fatalf("acceptedSocialEvent(%+v) = %v, want %v", test.event, got, test.want)
		}
	}
}

func TestQQJoinRequestReachesPersistentInbox(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "inbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewManager(ctx, db, func(string, Event) {})
	e := Event{ID: "j1", Type: "request", Platform: "qqbot", NoticeType: "group_join_request", SubType: "group", MessageType: "group", PeerID: "g1", SenderID: "u1", Flag: "j1"}
	for i := 0; i < 2; i++ {
		if err := m.enqueue("adapter", e); err != nil {
			t.Fatal(err)
		}
	}
	items, err := db.PendingSocial(ctx, "adapter")
	if err != nil || len(items) != 1 || items[0].Event.Flag != "j1" || items[0].Event.Type != "request" {
		t.Fatalf("requests = %+v, err = %v", items, err)
	}
}
