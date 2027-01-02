package qqbot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestQQGroupManagementEndpoints(t *testing.T) {
	var calls []string
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "QQBot token-value" {
			t.Errorf("missing authorization for %s", req.URL.Path)
		}
		calls = append(calls, req.Method+" "+req.URL.RequestURI())
		if req.Method == http.MethodPost {
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Errorf("decode body for %s: %v", req.URL.Path, err)
			}
			bodies = append(bodies, body)
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method + " " + req.URL.Path {
		case "GET /v2/groups/g1/bot_state":
			_, _ = w.Write([]byte(`{"member_openid":"bot","member_role":"admin","recv_msg_setting":"all"}`))
		case "GET /v2/groups/g1/announces":
			if req.URL.Query().Get("limit") != "10" || req.URL.Query().Get("cursor") != "c1" {
				t.Errorf("announces query = %s", req.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"announces":[{"content":"公告","type":"announcement"}],"next_cursor":""}`))
		case "GET /v2/groups/g1/join_request_list":
			if req.URL.Query().Get("limit") != "20" || req.URL.Query().Get("cursor") != "c2" {
				t.Errorf("join request query = %s", req.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"list":[{"join_request_id":"j1","member_openid":"u1"}],"next_cursor":""}`))
		case "POST /v2/groups/g1/approval_join_request/u1":
			_, _ = w.Write([]byte(`{}`))
		case "GET /v2/groups/g1/member_blacklist":
			if req.URL.Query().Get("limit") != "20" || req.URL.Query().Get("cursor") != "c3" {
				t.Errorf("blacklist query = %s", req.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"users":[{"member_openid":"u2"}],"next_cursor":""}`))
		case "POST /v2/groups/g1/member_blacklist":
			_, _ = w.Write([]byte(`{"fail_openids":["u9"]}`))
		case "GET /v2/groups/g1/restrict_chat_setting":
			_, _ = w.Write([]byte(`{"global_rule":{"mode":"none"},"members":[{"member_openid":"u1"}]}`))
		case "POST /v2/groups/g1/restrict_chat_setting":
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	r := connectedQQRuntime(server.URL)
	ctx := context.Background()

	state, err := r.GroupBotState(ctx, "g1")
	if err != nil || state["member_role"] != "admin" || state["recv_msg_setting"] != "all" {
		t.Fatalf("bot state = %#v err=%v", state, err)
	}
	announces, err := r.GroupAnnounces(ctx, "g1", "c1", 0)
	if err != nil || len(announces["announces"].([]any)) != 1 {
		t.Fatalf("announces = %#v err=%v", announces, err)
	}
	requests, err := r.GroupJoinRequests(ctx, "g1", "c2", 0)
	if err != nil || len(requests["list"].([]any)) != 1 {
		t.Fatalf("join requests = %#v err=%v", requests, err)
	}
	if err := r.ApproveGroupJoinRequest(ctx, "g1", "u1", "approve", "j1", "", false); err != nil {
		t.Fatalf("approve join request: %v", err)
	}
	if err := r.ApproveGroupJoinRequest(ctx, "g1", "u1", "decline", "j2", "不合规", true); err != nil {
		t.Fatalf("decline join request: %v", err)
	}
	blacklist, err := r.GroupBlacklist(ctx, "g1", "c3", 0)
	if err != nil || len(blacklist["users"].([]any)) != 1 {
		t.Fatalf("blacklist = %#v err=%v", blacklist, err)
	}
	modified, err := r.ModifyGroupBlacklist(ctx, "g1", "add", []string{"u1", "u1", "u2"})
	if err != nil || !reflect.DeepEqual(modified["failOpenids"], []string{"u9"}) {
		t.Fatalf("modify blacklist = %#v err=%v", modified, err)
	}
	restrict, err := r.GroupRestrictChatSetting(ctx, "g1")
	if err != nil || restrict["global_rule"] == nil {
		t.Fatalf("restrict chat setting = %#v err=%v", restrict, err)
	}
	members := []map[string]any{
		{"op": "add", "memberOpenId": "u1", "muteExpireAt": "2027-01-01T12:00:00+08:00"},
		{"op": "update", "member_openid": "u2", "mute_expire_at": "2027-01-01T13:00:00+08:00"},
		{"op": "del", "memberOpenId": "u3"},
	}
	if err := r.SetGroupRestrictChatSetting(ctx, "g1", members); err != nil {
		t.Fatalf("set restrict chat setting: %v", err)
	}

	wantCalls := []string{
		"GET /v2/groups/g1/bot_state",
		"GET /v2/groups/g1/announces?cursor=c1&limit=10",
		"GET /v2/groups/g1/join_request_list?cursor=c2&limit=20",
		"POST /v2/groups/g1/approval_join_request/u1",
		"POST /v2/groups/g1/approval_join_request/u1",
		"GET /v2/groups/g1/member_blacklist?cursor=c3&limit=20",
		"POST /v2/groups/g1/member_blacklist",
		"GET /v2/groups/g1/restrict_chat_setting",
		"POST /v2/groups/g1/restrict_chat_setting",
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %v, want %v", calls, wantCalls)
	}
	if len(bodies) != 4 {
		t.Fatalf("post bodies = %#v", bodies)
	}
	if bodies[0]["op"] != "approve" || bodies[0]["join_request_id"] != "j1" || bodies[0]["reject_reason"] != nil {
		t.Fatalf("approve body = %#v", bodies[0])
	}
	if bodies[1]["op"] != "decline" || bodies[1]["join_request_id"] != "j2" || bodies[1]["reject_reason"] != "不合规" || bodies[1]["add_to_member_blacklist"] != true {
		t.Fatalf("decline body = %#v", bodies[1])
	}
	if bodies[2]["op"] != "add" || !reflect.DeepEqual(bodies[2]["member_openids"], []any{"u1", "u2"}) {
		t.Fatalf("blacklist body = %#v", bodies[2])
	}
	postedMembers, _ := bodies[3]["members"].([]any)
	if len(postedMembers) != 3 {
		t.Fatalf("mute members = %#v", bodies[3])
	}
	if first, _ := postedMembers[0].(map[string]any); first["op"] != "add" || first["member_openid"] != "u1" || first["mute_expire_at"] != "2027-01-01T12:00:00+08:00" {
		t.Fatalf("first mute member = %#v", postedMembers[0])
	}
	if third, _ := postedMembers[2].(map[string]any); third["op"] != "del" || third["mute_expire_at"] != nil {
		t.Fatalf("third mute member = %#v", postedMembers[2])
	}
}

func TestQQGroupManagementValidation(t *testing.T) {
	r := connectedQQRuntime("http://127.0.0.1:1")
	ctx := context.Background()
	if _, err := r.GroupAnnounces(ctx, "g1", "", 51); err == nil {
		t.Fatal("announces limit above maximum accepted")
	}
	if _, err := r.GroupJoinRequests(ctx, "g1", "", 51); err == nil {
		t.Fatal("join request limit above maximum accepted")
	}
	if _, err := r.GroupBlacklist(ctx, "g1", "", 101); err == nil {
		t.Fatal("blacklist limit above maximum accepted")
	}
	if _, err := r.GroupAnnounces(ctx, "", "", 0); err == nil {
		t.Fatal("empty group accepted")
	}
	if err := r.ApproveGroupJoinRequest(ctx, "g1", "u1", "reject", "j1", "", false); err == nil {
		t.Fatal("invalid approval op accepted")
	}
	if err := r.ApproveGroupJoinRequest(ctx, "g1", "", "approve", "j1", "", false); err == nil {
		t.Fatal("empty member accepted")
	}
	if _, err := r.ModifyGroupBlacklist(ctx, "g1", "remove", []string{"u1"}); err == nil {
		t.Fatal("invalid blacklist op accepted")
	}
	if _, err := r.ModifyGroupBlacklist(ctx, "g1", "add", nil); err == nil {
		t.Fatal("empty blacklist accepted")
	}
	if _, err := r.ModifyGroupBlacklist(ctx, "g1", "add", []string{"u1", "u2", "u3", "u4", "u5", "u6", "u7", "u8", "u9", "u10", "u11", "u12", "u13", "u14", "u15", "u16", "u17", "u18", "u19", "u20", "u21"}); err == nil {
		t.Fatal("blacklist above 20 accepted")
	}
	if err := r.SetGroupRestrictChatSetting(ctx, "g1", nil); err == nil {
		t.Fatal("empty mute members accepted")
	}
	if err := r.SetGroupRestrictChatSetting(ctx, "g1", []map[string]any{{"op": "add", "memberOpenId": "u1"}}); err == nil {
		t.Fatal("mute without expiry accepted")
	}
	if err := r.SetGroupRestrictChatSetting(ctx, "g1", []map[string]any{{"op": "add", "memberOpenId": "u1", "muteExpireAt": "tomorrow"}}); err == nil {
		t.Fatal("invalid mute expiry accepted")
	}
	if err := r.SetGroupRestrictChatSetting(ctx, "g1", []map[string]any{{"op": "ban", "memberOpenId": "u1", "muteExpireAt": "2027-01-01T12:00:00+08:00"}}); err == nil {
		t.Fatal("invalid mute op accepted")
	}
}

func TestQQGroupManagementPermissionErrorsAreActionable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":11253,"message":"no permission"}`))
	}))
	defer server.Close()
	r := connectedQQRuntime(server.URL)
	if _, err := r.GroupJoinRequests(context.Background(), "g1", "", 0); err == nil || !strings.Contains(err.Error(), "11253") {
		t.Fatalf("permission error = %v", err)
	}
}
