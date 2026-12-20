package qqbot

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/gorilla/websocket"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQQEventDiagnosticsIncludeUnknownTypesWithoutMessageBody(t *testing.T) {
	var output bytes.Buffer
	r := NewQQRuntime("adapter-test", QQConfig{}, nil)
	r.SetLogger(slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err := r.dispatch("FUTURE_EVENT", json.RawMessage(`{"content":"private message must not be logged"}`)); err != nil {
		t.Fatal(err)
	}
	got := output.String()
	if !strings.Contains(got, "FUTURE_EVENT") || !strings.Contains(got, "adapter-test") || !strings.Contains(got, "gateway") || !strings.Contains(got, "尚未处理") || strings.Contains(got, "private message") {
		t.Fatal(got)
	}
}

func TestOfficialMessageIdentitiesAndConversationTypes(t *testing.T) {
	cases := []struct{ kind, raw, typ, peer, sender string }{
		{"GROUP_AT_MESSAGE_CREATE", `{"id":"m","group_openid":"g","content":" hi ","author":{"member_openid":"u"}}`, "group", "g", "u"},
		{"C2C_MESSAGE_CREATE", `{"id":"m","author":{"user_openid":"u"}}`, "private", "u", "u"},
		{"AT_MESSAGE_CREATE", `{"id":"m","channel_id":"c","author":{"id":"u"}}`, "channel", "c", "u"},
	}
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			var got Event
			r := NewQQRuntime("a", QQConfig{}, func(e Event) { got = e })
			r.status.SelfID = "bot"
			r.dispatch(c.kind, json.RawMessage(c.raw))
			if got.Type != "message" || got.MessageType != c.typ || got.PeerID != c.peer || got.SenderID != c.sender || got.SelfID != "bot" || got.SenderRole != "unknown" {
				t.Fatalf("event: %+v", got)
			}
		})
	}
}

func TestChannelAtCommandStripsOnlyLeadingMention(t *testing.T) {
	var got Event
	r := NewQQRuntime("a", QQConfig{}, func(e Event) { got = e })
	if err := r.dispatch("AT_MESSAGE_CREATE", json.RawMessage(`{"id":"m","content":"<@!123> /hello <@456>","channel_id":"c","author":{"id":"u"}}`)); err != nil {
		t.Fatal(err)
	}
	if got.Content != "/hello <@456>" {
		t.Fatal(got.Content)
	}
}

func TestGroupMentionNormalization(t *testing.T) {
	for _, content := range []string{" 启用 ", "<@!123> 启用", "<@123> 启用"} {
		var got Event
		r := NewQQRuntime("a", QQConfig{}, func(e Event) { got = e })
		raw, _ := json.Marshal(map[string]any{"id": "source", "content": content, "group_openid": "real-group", "author": map[string]string{"member_openid": "member"}})
		if err := r.dispatch("GROUP_AT_MESSAGE_CREATE", raw); err != nil {
			t.Fatal(err)
		}
		if got.Content != "启用" || got.PeerID != "real-group" || got.MessageID != "source" || got.SubType != "GROUP_AT_MESSAGE_CREATE" {
			t.Fatalf("invalid activation event: %+v", got)
		}
	}
}

func TestGeneralGroupMessageMentionDetection(t *testing.T) {
	for _, tc := range []struct {
		content  string
		mentions []map[string]string
		want     bool
	}{
		{"<@!123> 启用", nil, true},
		{"<@456> 启用", nil, true},
		{"启用", []map[string]string{{"id": "123"}}, true},
		{"启用", nil, false},
		{"<@999> 启用", []map[string]string{{"id": "999"}}, false},
	} {
		var got Event
		r := NewQQRuntime("a", QQConfig{AppID: "456"}, func(e Event) { got = e })
		r.status.SelfID = "123"
		raw, _ := json.Marshal(map[string]any{"id": "m", "content": tc.content, "mentions": tc.mentions, "group_openid": "g", "author": map[string]string{"member_openid": "u"}})
		if err := r.dispatch("GROUP_MESSAGE_CREATE", raw); err != nil {
			t.Fatal(err)
		}
		if got.Type != "message" || got.PeerID != "g" || got.Mentioned != tc.want || (tc.want && got.Content != "启用") {
			t.Fatalf("event: %+v", got)
		}
	}
}

func TestGeneralGroupMessageAuthorIDFallback(t *testing.T) {
	for _, author := range []map[string]string{{"id": "general-member"}, {"id": "legacy-id", "member_openid": "preferred-member"}} {
		var got Event
		r := NewQQRuntime("a", QQConfig{}, func(e Event) { got = e })
		raw, _ := json.Marshal(map[string]any{"id": "m", "content": "启用", "group_openid": "g", "author": author})
		if err := r.dispatch("GROUP_MESSAGE_CREATE", raw); err != nil {
			t.Fatal(err)
		}
		want := author["member_openid"]
		if want == "" {
			want = author["id"]
		}
		if got.SenderID != want {
			t.Fatalf("sender=%q want=%q", got.SenderID, want)
		}
	}
}

func TestObservedOpaqueGroupMentionNormalization(t *testing.T) {
	const own = "896A8B072B0CBB44EDB4DA5F0EDCF6B6"
	for _, tc := range []struct {
		text, want string
		mentioned  bool
	}{
		{"<@" + own + "> 启用", "启用", true},
		{"<@!" + own + "> /hi", "/hi", true},
		{"<@" + own + "> /hi <@999>", "/hi <@999>", true},
		{"<@999> 启用", "<@999> 启用", false},
		{"启用", "启用", false},
		{"/hi <@" + own + ">", "/hi <@" + own + ">", false},
	} {
		var got Event
		r := NewQQRuntime("a", QQConfig{AppID: "app", BotOpenID: own}, func(e Event) { got = e })
		r.status.SelfID = "2134984090818112598"
		raw, _ := json.Marshal(map[string]any{"id": "m", "content": tc.text, "group_openid": "g", "author": map[string]string{"member_openid": "member"}})
		if err := r.dispatch("GROUP_MESSAGE_CREATE", raw); err != nil {
			t.Fatal(err)
		}
		if got.Content != tc.want || got.Mentioned != tc.mentioned || got.OriginalContent != tc.text {
			t.Fatalf("unexpected normalization: %+v", got)
		}
	}
}

func TestQQGatewayDiscoveryAndReplyProtocol(t *testing.T) {
	events := make(chan Event, 2)
	sent := make(chan map[string]any, 3)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			json.NewEncoder(w).Encode(map[string]any{"access_token": "test-token", "expires_in": 7200})
		case "/ws":
			c, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer c.Close()
			c.WriteJSON(map[string]any{"op": 10, "d": map[string]int{"heartbeat_interval": 1000}})
			var identify map[string]any
			if c.ReadJSON(&identify) != nil {
				return
			}
			c.WriteJSON(map[string]any{"op": 0, "t": "READY", "d": map[string]any{"session_id": "s", "user": map[string]string{"id": "bot"}}})
			c.WriteJSON(map[string]any{"op": 0, "t": "GROUP_AT_MESSAGE_CREATE", "d": map[string]any{"id": "source", "group_openid": "g", "content": "hello", "author": map[string]string{"member_openid": "u"}}})
			for {
				if _, _, err := c.ReadMessage(); err != nil {
					return
				}
				if c.WriteJSON(map[string]any{"op": 11}) != nil {
					return
				}
			}
		case "/users/@me/guilds":
			json.NewEncoder(w).Encode([]map[string]string{{"id": "guild", "name": "频道"}})
		case "/guilds/guild/channels":
			json.NewEncoder(w).Encode([]map[string]any{{"id": "channel", "name": "文字频道", "type": 0}, {"id": "category", "type": 4}})
		case "/v2/groups/g/messages", "/channels/channel/messages":
			if r.Header.Get("Authorization") != "QQBot test-token" {
				w.WriteHeader(401)
				return
			}
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			body["path"] = r.URL.Path
			sent <- body
			json.NewEncoder(w).Encode(map[string]string{"id": "sent"})
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	config, err := ParseQQConfig(json.RawMessage(`{"AppID":"app","AppSecret":"secret","TokenURL":"` + server.URL + `/token","APIBase":"` + server.URL + `","GatewayURL":"ws` + strings.TrimPrefix(server.URL, "http") + `/ws"}`))
	if err != nil {
		t.Fatal(err)
	}
	r := NewQQRuntime("a", config, func(e Event) { events <- e })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	probe, err := TestQQConnection(ctx, config)
	if err != nil || probe["connected"] != false || probe["authenticated"] != true {
		t.Fatalf("token probe claimed a running connection: %+v %v", probe, err)
	}
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer r.Stop(context.Background())
	select {
	case e := <-events:
		if e.SenderID != "u" || r.Status().State != StateConnected {
			t.Fatal("Gateway event not normalized")
		}
	case <-ctx.Done():
		t.Fatal("Gateway receive timeout")
	}
	groups, err := r.Groups(ctx)
	if err != nil || len(groups) != 1 || groups[0]["peerType"] != "channel" || groups[0]["peerId"] != "channel" {
		t.Fatalf("directory: %+v %v", groups, err)
	}
	for _, kind := range []string{"group", "channel"} {
		peer := "g"
		if kind == "channel" {
			peer = "channel"
		}
		if _, err := r.SendReply(ctx, kind, peer, "reply", "source"); err != nil {
			t.Fatal(err)
		}
		body := <-sent
		if body["msg_id"] != "source" {
			t.Fatal("reply reference lost")
		}
		if kind == "group" && body["msg_type"] != float64(0) {
			t.Fatal("missing text message type")
		}
	}
	stop, c := context.WithTimeout(context.Background(), time.Second)
	defer c()
	if err := r.Stop(stop); err != nil {
		t.Fatal(err)
	}
	if r.Status().State != StateStopped {
		t.Fatal("stop did not update state")
	}
}
