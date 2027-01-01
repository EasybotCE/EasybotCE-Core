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

func TestQQReplySequenceIncrementsPerReference(t *testing.T) {
	var seqs []float64
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v2/groups/g1/messages" {
			t.Errorf("unexpected path %s", req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		bodies = append(bodies, body)
		if seq, ok := body["msg_seq"].(float64); ok {
			seqs = append(seqs, seq)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"m"}`))
	}))
	defer server.Close()
	r := connectedQQRuntime(server.URL)
	ctx := context.Background()
	for _, call := range []struct{ message, reference string }{
		{"a", "ref1"}, {"b", "ref1"}, {"c", "ref2"}, {"d", ""},
	} {
		if _, err := r.SendReply(ctx, "group", "g1", call.message, call.reference); err != nil {
			t.Fatalf("send %q: %v", call.reference, err)
		}
	}
	if len(seqs) != 3 || seqs[0] != 1 || seqs[1] != 2 || seqs[2] != 1 {
		t.Fatalf("msg_seq sequence = %v, want [1 2 1]", seqs)
	}
	if _, ok := bodies[0]["msg_id"]; !ok || bodies[0]["msg_id"] != "ref1" {
		t.Fatalf("first body missing msg_id: %v", bodies[0])
	}
	if _, ok := bodies[3]["msg_seq"]; ok {
		t.Fatalf("message without reference must not send msg_seq: %v", bodies[3])
	}
}

func connectedQQRuntime(apiBase string) *QQRuntime {
	r := NewQQRuntime("test", QQConfig{APIBase: apiBase, TokenURL: apiBase + "/token", AppID: "app", AppSecret: "secret", Heartbeat: 30000}, nil)
	r.mu.Lock()
	r.status.State = StateConnected
	r.token = "token-value"
	r.tokenExpiry = time.Now().Add(time.Hour)
	r.mu.Unlock()
	return r
}

func TestQQActionEndpoints(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, req.Method+" "+req.URL.Path)
		if req.Header.Get("Authorization") != "QQBot token-value" {
			t.Errorf("missing authorization for %s", req.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method + " " + req.URL.Path {
		case "DELETE /v2/groups/g1/messages/m1", "DELETE /v2/users/u1/messages/m1", "DELETE /channels/c1/messages/m1":
			_, _ = w.Write([]byte(`{}`))
		case "GET /v2/groups/g1/info":
			_, _ = w.Write([]byte(`{"group_openid":"g1","group_name":"测试群"}`))
		case "GET /guilds/guild1":
			_, _ = w.Write([]byte(`{"id":"guild1","name":"频道服务器"}`))
		case "GET /guilds/guild1/channels":
			_, _ = w.Write([]byte(`[{"id":"c1","name":"综合","type":0}]`))
		case "GET /channels/c1":
			_, _ = w.Write([]byte(`{"id":"c1","name":"综合"}`))
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	r := connectedQQRuntime(server.URL)
	ctx := context.Background()

	for _, kind := range []string{"group", "private", "channel"} {
		peer := map[string]string{"group": "g1", "private": "u1", "channel": "c1"}[kind]
		if err := r.Recall(ctx, kind, peer, "m1"); err != nil {
			t.Fatalf("recall %s: %v", kind, err)
		}
	}
	if err := r.Recall(ctx, "group", "g1", ""); err == nil {
		t.Fatal("empty message ID accepted")
	}
	if err := r.Recall(ctx, "unknown", "g1", "m1"); err == nil {
		t.Fatal("unknown target kind accepted")
	}
	group, err := r.GroupInfo(ctx, "g1")
	if err != nil || group["group_name"] != "测试群" {
		t.Fatalf("group info = %v err=%v", group, err)
	}
	guild, err := r.GuildInfo(ctx, "guild1")
	if err != nil || guild["name"] != "频道服务器" {
		t.Fatalf("guild info = %v err=%v", guild, err)
	}
	channels, err := r.GuildChannels(ctx, "guild1")
	if err != nil || len(channels) != 1 || channels[0]["peerType"] != "channel" || channels[0]["peerId"] != "c1" {
		t.Fatalf("guild channels = %v err=%v", channels, err)
	}
	channel, err := r.ChannelInfo(ctx, "c1")
	if err != nil || channel["name"] != "综合" {
		t.Fatalf("channel info = %v err=%v", channel, err)
	}
	wantCalls := []string{
		"DELETE /v2/groups/g1/messages/m1", "DELETE /v2/users/u1/messages/m1", "DELETE /channels/c1/messages/m1",
		"GET /v2/groups/g1/info", "GET /guilds/guild1", "GET /guilds/guild1/channels", "GET /channels/c1",
	}
	if strings.Join(calls, "|") != strings.Join(wantCalls, "|") {
		t.Fatalf("calls = %v, want %v", calls, wantCalls)
	}
}

func TestQQActionsRequireConnection(t *testing.T) {
	r := NewQQRuntime("test", QQConfig{APIBase: "http://127.0.0.1:1", TokenURL: "http://127.0.0.1:1/token"}, nil)
	ctx := context.Background()
	if err := r.Recall(ctx, "group", "g1", "m1"); err == nil {
		t.Fatal("offline recall succeeded")
	}
	if _, err := r.GroupInfo(ctx, "g1"); err == nil {
		t.Fatal("offline group info succeeded")
	}
	if _, err := r.GuildInfo(ctx, "g1"); err == nil {
		t.Fatal("offline guild info succeeded")
	}
	if _, err := r.GuildChannels(ctx, "g1"); err == nil {
		t.Fatal("offline guild channels succeeded")
	}
	if _, err := r.ChannelInfo(ctx, "c1"); err == nil {
		t.Fatal("offline channel info succeeded")
	}
	connected := connectedQQRuntime("http://127.0.0.1:1")
	if _, err := connected.GuildInfo(ctx, ""); err == nil {
		t.Fatal("empty guild id accepted")
	}
	if _, err := connected.ChannelInfo(ctx, " "); err == nil {
		t.Fatal("blank channel id accepted")
	}
}
