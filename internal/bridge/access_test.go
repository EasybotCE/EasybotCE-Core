package bridge

import (
	"context"
	"easybot/internal/model"
	"encoding/json"
	"testing"
	"time"
)

func TestAccessOnBridgeJoin(t *testing.T) {
	db, m, _, _, sid, _ := newTestStack(t)
	conn := dialPlugin(t, m, testToken, sid)
	defer conn.Close()
	old := time.Now().Add(-time.Hour)
	for i, tc := range []struct {
		a    model.Access
		kick bool
	}{
		{model.Access{Whitelist: true}, true},
		{model.Access{Whitelist: true, Entries: []model.AccessEntry{{Identity: "name:steve", Allow: true}}}, false},
		{model.Access{Entries: []model.AccessEntry{{Identity: "uuid-1"}}}, true},
		{model.Access{Entries: []model.AccessEntry{{Identity: "uuid-1", Expires: &old}}}, false},
	} {
		if e := db.WriteState(context.Background(), "access", sid, "policy", tc.a, true); e != nil {
			t.Fatal(e)
		}
		packet := map[string]any{"op": OpPacket, "callback_id": "join", "exec_op": ExecPlayerJoin, "player": map[string]any{"player_uuid": "uuid-1", "player_name": "Steve"}}
		if e := conn.WriteJSON(packet); e != nil {
			t.Fatal(e)
		}
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		var v map[string]any
		if e := conn.ReadJSON(&v); e != nil || v["kick"] != tc.kick {
			t.Fatal(i, v, e)
		}
	}
}

func TestLiveAccessEnforcement(t *testing.T) {
	db, m, _, _, sid, _ := newTestStack(t)
	conn := dialPlugin(t, m, testToken, sid)
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	now := time.Now()
	previous := model.Access{Entries: []model.AccessEntry{{Identity: "name:old"}, {Identity: "name:alex", Allow: true}, {Identity: "uuid-1", Expires: &now}}}
	policy := model.Access{Whitelist: true, Entries: []model.AccessEntry{{Identity: "name:old"}, {Identity: "name:alex"}, {Identity: "uuid-1", Reason: "reason"}, {Identity: "name:expired", Expires: &now}, {Identity: "name:allowed", Allow: true}}}
	added := policy.NewBans(previous, now)
	if len(added.Entries) != 2 || len(policy.NewBans(policy, now).Entries) != 0 {
		t.Fatal(added)
	}
	if err := db.WriteState(ctx, "access", sid, "policy", policy, true); err != nil {
		t.Fatal(err)
	}
	if got := m.EnforceBans(ctx, "other", added); got.State != "offline" {
		t.Fatal(got)
	}
	results := make(chan BanResult, 1)
	exchange := func(op, name string, fields map[string]any) {
		t.Helper()
		var packet map[string]any
		if err := conn.ReadJSON(&packet); err != nil || packet["exec_op"] != op {
			t.Fatal(err, packet)
		}
		if name != "" && packet["player_name"] != name {
			t.Fatal(packet)
		}
		if name == "Steve" && packet["kick_message"] != "已被本服禁止进入。reason" {
			t.Fatal(packet)
		}
		fields["op"], fields["callback_id"], fields["exec_op"] = OpCallBack, packet["callback_id"], op
		if err := conn.WriteJSON(fields); err != nil {
			t.Fatal(err)
		}
	}
	roster := map[string]any{"list": []any{"Alex2", "Old", "Expired", "Allowed", PlayerInfo{PlayerName: "Steve", PlayerUUID: "uuid-1"}, "Alex"}}
	go func() { results <- m.EnforceBans(ctx, sid, added) }()
	exchange("PLAYER_LIST", "", roster)
	exchange("UN_BIND_NOTIFY", "Steve", map[string]any{})
	exchange("UN_BIND_NOTIFY", "Alex", map[string]any{"error": true})
	if got := <-results; got.State != "failed" || got.Acknowledged != 1 || got.Failed != 1 {
		t.Fatal(got)
	}
	if err := db.WriteState(ctx, "access", sid, "policy", model.Access{Whitelist: true}, true); err != nil {
		t.Fatal(err)
	}
	go func() { results <- m.EnforceBans(ctx, sid, added) }()
	exchange("PLAYER_LIST", "", roster)
	if got := <-results; got.State != "no_match" {
		t.Fatal(got)
	}
	go func() { results <- m.EnforceBans(ctx, sid, added) }()
	exchange("PLAYER_LIST", "", map[string]any{"error": true})
	if got := <-results; got.State != "failed" || got.Acknowledged != 0 {
		t.Fatal(got)
	}
}

func TestBoundRosterNamePreservesCaseAndRejectsAmbiguity(t *testing.T) {
	alex := json.RawMessage("{\"player_uuid\":\"uuid-1\",\"player_name\":\"Alex\"}")
	for _, entry := range []json.RawMessage{alex, json.RawMessage("\"Alex\"")} {
		if name, ok := boundRosterName([]json.RawMessage{entry}, "alex"); !ok || name != "Alex" {
			t.Fatalf("name = %q, ok = %v", name, ok)
		}
	}
	if _, ok := boundRosterName([]json.RawMessage{alex, json.RawMessage("\"alex\"")}, "alex"); ok {
		t.Fatal("selected an ambiguous player")
	}
	if _, ok := boundRosterName([]json.RawMessage{alex}, "alex2"); ok {
		t.Fatal("accepted partial name")
	}
}
