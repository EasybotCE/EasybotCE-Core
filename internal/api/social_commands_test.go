package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"easybot/internal/adapter/onebot11"
	"easybot/internal/adapter/types"
	"easybot/internal/application"
	"easybot/internal/application/events"
	"easybot/internal/model"
	"easybot/internal/runtime"
	"easybot/internal/store"

	"github.com/gorilla/websocket"
)

// QQ 官方 Bot 只使用 Gateway 长连接：测试用本地 WebSocket 网关投递平台事件，
// 覆盖旧配置 Mode 忽略、收件箱持久化、命令匹配、去重、管理端模拟与审计。
func TestGatewayToPersistentCommandReplyAndAdminSimulation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := store.Open(filepath.Join(t.TempDir(), "e2e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	sent := make(chan map[string]any, 10)
	inbound := make(chan json.RawMessage, 16)
	upgrader := websocket.Upgrader{}
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			json.NewEncoder(w).Encode(map[string]any{"access_token": "test-token", "expires_in": 7200})
		case "/ws":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			if conn.WriteJSON(map[string]any{"op": 10, "d": map[string]int{"heartbeat_interval": 60000}}) != nil {
				return
			}
			var identify map[string]any
			if conn.ReadJSON(&identify) != nil {
				return
			}
			if conn.WriteJSON(map[string]any{"op": 0, "s": 1, "t": "READY", "d": map[string]any{"session_id": "s", "user": map[string]string{"id": "bot"}}}) != nil {
				return
			}
			disconnected := make(chan struct{})
			go func() {
				defer close(disconnected)
				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
				}
			}()
			for {
				select {
				case payload := <-inbound:
					if conn.WriteMessage(websocket.TextMessage, payload) != nil {
						return
					}
				case <-disconnected:
					return
				}
			}
		case "/v2/groups/g/messages", "/v2/users/u/messages", "/channels/c/messages":
			var message map[string]any
			json.NewDecoder(r.Body).Decode(&message)
			sent <- message
			json.NewEncoder(w).Encode(map[string]string{"id": "reply"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer platform.Close()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handlers := events.New(ctx, db, application.NewBindings(db), logger, logger)
	manager := onebot11.NewManager(ctx, db, handlers.OnSocialEvent)
	defer manager.Shutdown(context.Background())
	commands := application.NewCommands(db, manager, logger)
	handlers.SetSocialPipeline(events.NewSocialPipeline(db), nil)
	handlers.SetSocialProcessor(func(e types.Event) error { return commands.Handle(ctx, e) })
	manager.SetProcessor(handlers.ProcessSocialEvent)
	handlers.Connect(manager, nil)
	// 旧版本可能在存储里保留 "Mode":"webhook"；新实现忽略该字段，一律走 Gateway。
	config, _ := json.Marshal(map[string]any{"AppID": "app", "BotOpenID": "896A8B072B0CBB44EDB4DA5F0EDCF6B6", "AppSecret": "secret", "Mode": "webhook", "APIBase": platform.URL, "TokenURL": platform.URL + "/token", "GatewayURL": "ws" + strings.TrimPrefix(platform.URL, "http") + "/ws"})
	adapter, err := application.NewAdapters(db, manager, logger).Create(ctx, "QQBot", "测试网关", string(config))
	if err != nil {
		t.Fatal(err)
	}
	capabilities, err := manager.Capabilities(ctx, adapter.ID)
	if err != nil {
		t.Fatal(err)
	}
	hasGateway := false
	for _, capability := range capabilities {
		if capability == "webhook" {
			t.Fatalf("webhook capability must be removed: %v", capabilities)
		}
		if capability == "gateway" {
			hasGateway = true
		}
	}
	if !hasGateway {
		t.Fatalf("gateway capability missing: %v", capabilities)
	}
	server, err := application.NewRecords(db).Create(ctx, model.Record{Kind: "servers", Name: "测试服务器", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "g", Name: "g"}); err != nil {
		t.Fatal(err)
	}
	// A discovered conversation stays inert until a server links and enables it.
	if err = db.SetServerSocialGroup(ctx, server.ID, model.ServerSocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "g", Linked: true, Enabled: false, CommandsEnabled: false}); err != nil {
		t.Fatal(err)
	}
	commandConfig := application.TextCommand{Keyword: "hi", Prefix: "/", Match: "exact", Permission: "all", Reply: "hello {senderId}", PerMinute: 20, MaxArgs: 0}
	raw, _ := json.Marshal(commandConfig)
	item, err := application.NewRecords(db).Create(ctx, model.Record{Kind: "commands", ServerID: server.ID, Name: "测试回复", Detail: string(raw), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = manager.Start(ctx, adapter.ID); err != nil {
		t.Fatal(err)
	}
	wait, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	if err = manager.WaitForState(wait, adapter.ID, onebot11.StateConnected); err != nil {
		t.Fatal(err)
	}
	api := NewWithAdapterManager(db, logger, runtime.NewLogs(50, nil), manager)
	deliver := func(body string) {
		t.Helper()
		select {
		case inbound <- json.RawMessage(body):
		case <-time.After(3 * time.Second):
			t.Fatal("gateway delivery blocked")
		}
	}
	request := func(path string, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if auth {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	// 公开 QQ 回调路由随 Webhook 功能一并移除。
	if w := request("/callbacks/qq/"+adapter.ID, `{"op":0}`, false); w.Code != http.StatusNotFound {
		t.Fatalf("removed webhook callback returned %d: %s", w.Code, w.Body.String())
	}
	// The link exists but is disabled: the message is stored for discovery and
	// never executed or answered.
	disabled := `{"op":0,"t":"GROUP_MESSAGE_CREATE","d":{"id":"m0","content":"<@896A8B072B0CBB44EDB4DA5F0EDCF6B6> /hi","group_openid":"g","author":{"member_openid":"u"}}}`
	deliver(disabled)
	deadline := time.Now().Add(3 * time.Second)
	for {
		group, groupErr := db.SocialGroup(ctx, adapter.ID, "group", "g")
		if groupErr == nil && group.Name == "g" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("conversation discovery not persisted: %v", groupErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case message := <-sent:
		t.Fatal("disabled association replied", message)
	case <-time.After(300 * time.Millisecond):
	}
	// Enabling on the server is the only way to turn the conversation on.
	if err = db.SetServerSocialGroup(ctx, server.ID, model.ServerSocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "g", Linked: true, Enabled: true, CommandsEnabled: true}); err != nil {
		t.Fatal(err)
	}
	event := `{"op":0,"t":"GROUP_MESSAGE_CREATE","d":{"id":"m2","content":"<@896A8B072B0CBB44EDB4DA5F0EDCF6B6> /hi","group_openid":"g","author":{"member_openid":"u"}}}`
	deliver(event)
	select {
	case message := <-sent:
		if message["content"] != "hello u" || message["msg_id"] != "m2" {
			t.Fatal(message)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reply not received")
	}
	// Replaying the same platform event must not execute twice.
	deliver(event)
	select {
	case message := <-sent:
		t.Fatal("duplicate event replied", message)
	case <-time.After(500 * time.Millisecond):
	}
	// Simulation is authenticated, has no send side effect or execution receipt.
	simulation, _ := json.Marshal(types.Event{AdapterID: adapter.ID, Platform: "qqbot", Type: "message", MessageType: "group", PeerID: "g", SenderID: "u", Content: "/hi"})
	if w := request("/api/v1/servers/"+server.ID+"/commands/"+item.ID+"/simulate", string(simulation), false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request("/api/v1/servers/"+server.ID+"/commands/"+item.ID+"/simulate", string(simulation), true); w.Code != 200 || !strings.Contains(w.Body.String(), `"allowed":true`) {
		t.Fatal(w.Code, w.Body)
	}
	select {
	case message := <-sent:
		t.Fatal("simulation sent", message)
	case <-time.After(300 * time.Millisecond):
	}
	rows, err := db.CommandAudits(ctx)
	if err != nil || len(rows) != 1 || rows[0].State != "accepted" || rows[0].ServerID != server.ID {
		t.Fatal(rows, err)
	}
	// Private/C2C and channel commands have explicit server scope and use their own platform endpoints.
	if err = db.SetServerPrivateAccount(ctx, server.ID, adapter.ID, "u", true); err != nil {
		t.Fatal(err)
	}
	if err = db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: adapter.ID, PeerType: "channel", PeerID: "c", Name: "频道"}); err != nil {
		t.Fatal(err)
	}
	if err = db.SetServerSocialGroup(ctx, server.ID, model.ServerSocialGroup{AdapterID: adapter.ID, PeerType: "channel", PeerID: "c", Linked: true, Enabled: true, CommandsEnabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"op":0,"t":"C2C_MESSAGE_CREATE","d":{"id":"private","content":"/hi","author":{"user_openid":"u"}}}`, `{"op":0,"t":"AT_MESSAGE_CREATE","d":{"id":"channel","content":"/hi","channel_id":"c","author":{"id":"u"}}}`} {
		deliver(body)
		select {
		case <-sent:
		case <-time.After(3 * time.Second):
			t.Fatal("conversation reply missing")
		}
	}
}
