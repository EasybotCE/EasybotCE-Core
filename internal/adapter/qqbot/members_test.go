package qqbot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQQMemberPaginationReviewAndPermissions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "QQBot test" {
			t.Error("missing authorization")
		}
		write := func(raw string) { _, _ = w.Write([]byte(raw)) }
		switch r.URL.RequestURI() {
		case "/v2/groups/chat/members?cursor=":
			write(`{"members":[{"member_openid":"first","bot":true}],"next_cursor":"a+b"}`)
		case "/v2/groups/chat/members?cursor=a%2Bb":
			write(`{"members":[{"member_openid":"target","bot":false}],"next_cursor":""}`)
		case "/v2/groups/chat/bot_state":
			write(`{"member_openid":"self","member_role":"admin","admin_permissions":[{"permission":"remove_member","group_authorized":true}]}`)
		case "/v2/groups/chat/members/target":
			write(`{"member_openid":"target","username":"Name","bot":false,"joined_at":"2025-08-20T09:15:00+08:00","member_role":"member"}`)
		case "/v2/groups/chat/batch_remove_members":
			var b map[string][]string
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&b) != nil || strings.Join(b["member_openids"], ",") != "target" {
				t.Errorf("body %v", b)
			}
			write(`{"remove_members_result":"success"}`)
		case "/v2/groups/no/members?cursor=":
			w.WriteHeader(403)
			write(`{"code":11253}`)
		case "/v2/groups/no/batch_remove_members":
			w.WriteHeader(403)
			write(`{"code":40103012}`)
		default:
			t.Errorf("unexpected %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	bot := NewQQRuntime("bot", QQConfig{APIBase: srv.URL}, nil)
	bot.status.State = StateConnected
	bot.token = "test"
	bot.tokenExpiry = time.Now().Add(time.Hour)
	ctx := context.Background()
	check, e := bot.CheckMembers(ctx, "chat", "")
	if e != nil || check.Platform != "qqbot" || !check.CanRemove || len(check.Members) != 2 || !check.Members[0].Bot {
		t.Fatal(check, e)
	}
	check, e = bot.CheckMembers(ctx, "chat", "target")
	if e != nil || len(check.Members) != 1 || check.Members[0].Joined <= 0 || check.Self != "self" {
		t.Fatal(check, e)
	}
	if e = bot.RemoveMember(ctx, "chat", "target", check.Self, check.RuntimeID); e != nil {
		t.Fatal(e)
	}
	if _, e = bot.Members(ctx, "no"); e == nil || !strings.Contains(e.Error(), "白名单") {
		t.Fatal(e)
	}
	if e = bot.RemoveMember(ctx, "no", "target", "self", check.RuntimeID); e == nil || !strings.Contains(e.Error(), "群主") {
		t.Fatal(e)
	}
}
