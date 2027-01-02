package qqbot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestQQJoinApprovalStrategyManagement(t *testing.T) {
	var calls []string
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "QQBot token-value" {
			t.Errorf("missing authorization for %s", req.URL.Path)
		}
		calls = append(calls, req.Method+" "+req.URL.RequestURI())
		if req.Method == http.MethodPost || req.Method == http.MethodPatch {
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Errorf("decode body for %s: %v", req.URL.Path, err)
			}
			bodies = append(bodies, body)
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method + " " + req.URL.Path {
		case "GET /v2/groups/join_approval_strategy":
			if req.URL.Query().Get("cursor") != "c1" || req.URL.Query().Get("limit") != "20" {
				t.Errorf("list query = %s", req.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"strategies":[{"strategy_id":"st1","is_enable":"on"}],"next_cursor":""}`))
		case "POST /v2/groups/join_approval_strategy":
			_, _ = w.Write([]byte(`{"strategy_id":"st1","is_enable":"on","expire_at":"2027-08-05T15:30:16+08:00"}`))
		case "PATCH /v2/groups/join_approval_strategy/st1":
			_, _ = w.Write([]byte(`{"is_enable":"off","expire_at":"2027-08-05T15:30:16+08:00"}`))
		case "DELETE /v2/groups/join_approval_strategy/st1":
			_, _ = w.Write([]byte(`{}`))
		case "POST /v2/groups/join_approval_strategy/st1/execute":
			_, _ = w.Write([]byte(`{}`))
		case "POST /v2/groups/join_approval_strategy/st1/whitelist_users":
			_, _ = w.Write([]byte(`{"strategy_id":"st1","whitelist_user_count":2,"updated_at":"2026-08-05T15:45:28+08:00"}`))
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	r := connectedQQRuntime(server.URL)
	ctx := context.Background()

	list, err := r.JoinApprovalStrategies(ctx, "c1", 0)
	if err != nil || len(list["strategies"].([]any)) != 1 {
		t.Fatalf("list = %#v err=%v", list, err)
	}
	created, err := r.CreateJoinApprovalStrategy(ctx, map[string]any{
		"groupOpenids": []any{"g1", "g2"}, "isEnable": "on", "expireAt": "2027-08-05T15:30:16+08:00", "remark": "自动审批",
	})
	if err != nil || created["strategy_id"] != "st1" {
		t.Fatalf("create = %#v err=%v", created, err)
	}
	// groupIds 支持字符串或数字，并在本地转换为正整数数组。
	if _, err := r.CreateJoinApprovalStrategy(ctx, map[string]any{"groupIds": []any{"123456", float64(789012)}}); err != nil {
		t.Fatalf("create by group ids: %v", err)
	}
	updated, err := r.UpdateJoinApprovalStrategy(ctx, "st1", map[string]any{
		"isEnable": "off", "remark": "暂停",
		"groupAction": map[string]any{"op": "add", "groupOpenids": []any{"g3"}},
	})
	if err != nil || updated["is_enable"] != "off" {
		t.Fatalf("update = %#v err=%v", updated, err)
	}
	if err := r.DeleteJoinApprovalStrategy(ctx, "st1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := r.ExecuteJoinApprovalStrategy(ctx, "st1"); err != nil {
		t.Fatalf("execute: %v", err)
	}
	whitelist, err := r.UpdateJoinApprovalWhitelist(ctx, "st1", "add", []string{"1234567", "1234567", "1234568"})
	if err != nil || whitelist["whitelist_user_count"] != float64(2) {
		t.Fatalf("whitelist = %#v err=%v", whitelist, err)
	}

	wantCalls := []string{
		"GET /v2/groups/join_approval_strategy?cursor=c1&limit=20",
		"POST /v2/groups/join_approval_strategy",
		"POST /v2/groups/join_approval_strategy",
		"PATCH /v2/groups/join_approval_strategy/st1",
		"DELETE /v2/groups/join_approval_strategy/st1",
		"POST /v2/groups/join_approval_strategy/st1/execute",
		"POST /v2/groups/join_approval_strategy/st1/whitelist_users",
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %v, want %v", calls, wantCalls)
	}
	if len(bodies) != 5 {
		t.Fatalf("bodies = %#v", bodies)
	}
	if !reflect.DeepEqual(bodies[0]["group_openids"], []any{"g1", "g2"}) || bodies[0]["is_enable"] != "on" || bodies[0]["expire_at"] != "2027-08-05T15:30:16+08:00" || bodies[0]["remark"] != "自动审批" {
		t.Fatalf("create body = %#v", bodies[0])
	}
	if !reflect.DeepEqual(bodies[1]["group_ids"], []any{float64(123456), float64(789012)}) || bodies[1]["is_enable"] != nil {
		t.Fatalf("create group ids body = %#v", bodies[1])
	}
	if bodies[2]["is_enable"] != "off" || bodies[2]["remark"] != "暂停" {
		t.Fatalf("update body = %#v", bodies[2])
	}
	action, _ := bodies[2]["group_action"].(map[string]any)
	if action["op"] != "add" || !reflect.DeepEqual(action["group_openids"], []any{"g3"}) {
		t.Fatalf("update group action = %#v", bodies[2]["group_action"])
	}
	if len(bodies[3]) != 0 {
		t.Fatalf("execute body = %#v", bodies[3])
	}
	if bodies[4]["op"] != "add" || !reflect.DeepEqual(bodies[4]["whitelist_users"], []any{"1234567", "1234568"}) {
		t.Fatalf("whitelist body = %#v", bodies[4])
	}
}

func TestQQJoinApprovalStrategyValidation(t *testing.T) {
	r := connectedQQRuntime("http://127.0.0.1:1")
	ctx := context.Background()
	cases := []struct {
		name string
		call func() error
	}{
		{"create both group selectors", func() error {
			_, err := r.CreateJoinApprovalStrategy(ctx, map[string]any{"groupOpenids": []any{"g1"}, "groupIds": []any{"123"}})
			return err
		}},
		{"create no group selector", func() error {
			_, err := r.CreateJoinApprovalStrategy(ctx, map[string]any{})
			return err
		}},
		{"create too many groups", func() error {
			groups := make([]any, 101)
			for i := range groups {
				groups[i] = "g" + strings.Repeat("x", i+1)
			}
			_, err := r.CreateJoinApprovalStrategy(ctx, map[string]any{"groupOpenids": groups})
			return err
		}},
		{"create bad enable", func() error {
			_, err := r.CreateJoinApprovalStrategy(ctx, map[string]any{"groupOpenids": []any{"g1"}, "isEnable": "maybe"})
			return err
		}},
		{"create bad expire", func() error {
			_, err := r.CreateJoinApprovalStrategy(ctx, map[string]any{"groupOpenids": []any{"g1"}, "expireAt": "tomorrow"})
			return err
		}},
		{"create long remark", func() error {
			_, err := r.CreateJoinApprovalStrategy(ctx, map[string]any{"groupOpenids": []any{"g1"}, "remark": strings.Repeat("备", 256)})
			return err
		}},
		{"create bad group id", func() error {
			_, err := r.CreateJoinApprovalStrategy(ctx, map[string]any{"groupIds": []any{"abc"}})
			return err
		}},
		{"update empty", func() error {
			_, err := r.UpdateJoinApprovalStrategy(ctx, "st1", map[string]any{})
			return err
		}},
		{"update invalid strategy id", func() error {
			_, err := r.UpdateJoinApprovalStrategy(ctx, "bad/id", map[string]any{"isEnable": "off"})
			return err
		}},
		{"update bad group action", func() error {
			_, err := r.UpdateJoinApprovalStrategy(ctx, "st1", map[string]any{"groupAction": map[string]any{"op": "move", "groupOpenids": []any{"g1"}}})
			return err
		}},
		{"delete invalid strategy id", func() error { return r.DeleteJoinApprovalStrategy(ctx, "") }},
		{"execute invalid strategy id", func() error { return r.ExecuteJoinApprovalStrategy(ctx, "../st1") }},
		{"whitelist bad op", func() error {
			_, err := r.UpdateJoinApprovalWhitelist(ctx, "st1", "replace", []string{"123"})
			return err
		}},
		{"whitelist empty", func() error {
			_, err := r.UpdateJoinApprovalWhitelist(ctx, "st1", "add", nil)
			return err
		}},
		{"whitelist nonnumeric", func() error {
			_, err := r.UpdateJoinApprovalWhitelist(ctx, "st1", "add", []string{"abc"})
			return err
		}},
		{"whitelist too many", func() error {
			users := make([]string, 10001)
			for i := range users {
				users[i] = strconv.Itoa(100000 + i)
			}
			_, err := r.UpdateJoinApprovalWhitelist(ctx, "st1", "add", users)
			return err
		}},
	}
	for _, test := range cases {
		if err := test.call(); err == nil {
			t.Fatalf("%s accepted", test.name)
		}
	}
}
