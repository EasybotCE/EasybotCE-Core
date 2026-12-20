package onebot11

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestMemberActionsUseNumericIDsAndFreshRole(t *testing.T) {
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
			if req.Action != "get_login_info" && p["group_id"] != float64(987654321) {
				t.Errorf("group %v", p)
			}
			row := func(uid int, role string) any {
				return map[string]any{"group_id": 987654321, "user_id": uid, "role": role, "join_time": 1670000000, "nickname": "member"}
			}
			var data any
			switch req.Action {
			case "get_login_info":
				data = map[string]int{"user_id": 7}
			case "get_group_member_list":
				if len(p) != 1 {
					t.Errorf("list %v", p)
				}
				data = []any{row(7, "admin"), row(8, "member")}
			case "get_group_member_info":
				if p["no_cache"] != true {
					t.Errorf("fresh %v", p)
				}
				switch p["user_id"] {
				case float64(7):
					data = row(7, "admin")
				case float64(8):
					data = row(8, "owner")
				default:
					t.Errorf("user %v", p)
				}
			case "set_group_kick":
				if p["user_id"] != float64(9) || p["reject_add_request"] != false {
					t.Errorf("kick %v", p)
				}
			default:
				t.Errorf("action %v", req.Action)
			}
			if conn.WriteJSON(map[string]any{"status": "ok", "retcode": 0, "echo": req.Echo, "data": data}) != nil {
				return
			}
		}
	})
	defer mock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := NewRuntime("a", Config{WsURL: "ws" + strings.TrimPrefix(mock.URL, "http"), AccessToken: "mock-token", HeartBeatInterval: 6000}, nil)
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer r.Stop(ctx)
	if err := waitForStatus(ctx, r, StateConnected); err != nil {
		t.Fatal(err)
	}
	m := &Manager{items: map[string]runtimeAdapter{"a": r}}
	check, err := m.CheckMembers(ctx, "a", "987654321", "")
	if err != nil || !check.CanRemove || len(check.Members) != 2 || !check.Members[0].Bot || check.Members[1].Role != "member" {
		t.Fatal(check, err)
	}
	check, err = m.CheckMembers(ctx, "a", "987654321", "8")
	if err != nil || !check.CanRemove || len(check.Members) != 2 || check.Members[1].Role != "owner" {
		t.Fatal(check, err)
	}
	if err = m.RemoveMember(ctx, "a", "987654321", "9", "7", ""); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"07", "0", "3.5", "3e9", "9007199254740993"} {
		if _, err := numberID(id); err == nil {
			t.Fatal(id)
		}
	}
}
