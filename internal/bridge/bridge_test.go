package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	adaptertypes "easybot/internal/adapter/types"
	"easybot/internal/model"
	"easybot/internal/store"

	"github.com/gorilla/websocket"
)

const testToken = "secret-server-token"

type captureSocial struct {
	mu    sync.Mutex
	calls []sentMessage
}

type sentMessage struct {
	adapterID string
	message   string
	peerID    string
	text      string
}

func (c *captureSocial) Send(_ context.Context, adapterID, messageType, peerID, message string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, sentMessage{adapterID: adapterID, message: messageType, peerID: peerID, text: message})
	return "message-id", nil
}

func (c *captureSocial) last() (sentMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) == 0 {
		return sentMessage{}, false
	}
	return c.calls[len(c.calls)-1], true
}

func newTestStack(t *testing.T) (*store.Store, *Manager, *Router, *captureSocial, string, string) {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/EasybotCE.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	adapter, err := db.Save(ctx, store.Record{Kind: "adapters", Name: "测试适配器", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "999", Name: "测试群"}); err != nil {
		t.Fatal(err)
	}
	server, err := db.Save(ctx, store.Record{Kind: "servers", Name: "生存服", Detail: `{"token":"` + testToken + `","port":25565}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetServerSocialGroup(ctx, server.ID, model.ServerSocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "999", Linked: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	rule, err := db.Save(ctx, store.Record{
		Kind:    "routes",
		Name:    "官方群 <-> 生存服",
		Detail:  `{"serverId":"` + server.ID + `","adapterId":"` + adapter.ID + `","groupId":"999","direction":"both"}`,
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	social := &captureSocial{}
	manager := NewManager(db, logger, Callbacks{})
	t.Cleanup(manager.Close)
	router := NewRouter(db, manager, social, logger)
	manager.call.OnChat = router.OnMinecraftChat
	return db, manager, router, social, server.ID, rule.ID
}

// dialPlugin connects a simulated original plugin and completes the handshake.
func dialPlugin(t *testing.T, manager *Manager, token string, serverIDs ...string) *websocket.Conn {
	t.Helper()
	server := httptest.NewServer(manager)
	t.Cleanup(server.Close)
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/bridge"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))

	var hello map[string]any
	if err := conn.ReadJSON(&hello); err != nil {
		t.Fatalf("reading hello: %v", err)
	}
	if op, _ := hello["op"].(float64); OpCode(op) != OpHello {
		t.Fatalf("first packet must be Hello, got %#v", hello)
	}
	for _, field := range []string{"op", "version", "system", "dotnet", "session_id", "token", "interval"} {
		if _, ok := hello[field]; !ok {
			t.Fatalf("hello is missing %q: %#v", field, hello)
		}
	}
	servers, err := manager.db.List(context.Background(), "servers")
	if err != nil || len(servers) == 0 {
		t.Fatalf("loading test server: %v", err)
	}
	if len(hello) != 7 || hello["token"] == token || hello["token"] == "" || hello["session_id"] == "" || hello["interval"] != float64(120) {
		t.Fatal("unexpected Java Bridge Hello fields")
	}
	serverID := servers[0].ID
	if len(serverIDs) > 0 {
		serverID = serverIDs[0]
	}
	record, err := manager.db.Get(context.Background(), "servers", serverID)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(map[string]any{
		"op": 1, "token": token, "plugin_version": "2.3.0", "server_description": "Paper 1.21",
	}); err != nil {
		t.Fatal(err)
	}
	var success map[string]any
	if err := conn.ReadJSON(&success); err != nil {
		t.Fatalf("reading identify success: %v", err)
	}
	if op, _ := success["op"].(float64); OpCode(op) != OpIdentifySuccess {
		t.Fatalf("expected IdentifySuccess, got %#v", success)
	}
	if len(success) != 3 || success["server_name"] != record.Name || success["support_get_plugin_list"] != false {
		t.Fatalf("unexpected server_name: %#v", success)
	}
	return conn
}

func TestPluginHandshakeAndChatForwardingToSocial(t *testing.T) {
	_, manager, _, social, serverID, _ := newTestStack(t)
	conn := dialPlugin(t, manager, testToken)

	status, err := manager.Status(serverID)
	if err != nil || status.State != "online" || status.PluginVersion != "2.3.0" {
		t.Fatalf("unexpected status: %#v error %v", status, err)
	}

	packet := map[string]any{"op": OpPacket, "callback_id": "cb-1", "exec_op": ExecSyncMessage,
		"player": map[string]any{"player_name": "Steve", "player_uuid": "uuid-1"}, "message": "大家好", "use_command": false}
	if err := conn.WriteJSON(packet); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if call, ok := social.last(); ok {
			if call.adapterID != adapterOf(t, manager) || call.peerID != "999" || call.message != "group" {
				t.Fatalf("wrong routing target: %#v", call)
			}
			if call.text != "[生存服] Steve: 大家好" {
				t.Fatalf("unexpected formatted text: %q", call.text)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("minecraft chat was never forwarded to the social adapter")
}

func TestSendToChatImageUsesModSegmentFormat(t *testing.T) {
	_, manager, _, _, serverID, _ := newTestStack(t)
	conn := dialPlugin(t, manager, testToken)
	defer conn.Close()
	err := manager.SendToChatSegments(serverID, "[群] Alice:", []adaptertypes.Segment{
		{Type: "text", Data: map[string]string{"text": "[群] Alice:"}},
		{Type: "image", Data: map[string]string{"url": "https://img.test/a.png", "summary": "[图片]"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var packet map[string]any
	if err := conn.ReadJSON(&packet); err != nil {
		t.Fatal(err)
	}
	extra, ok := packet["extra"].([]any)
	if !ok || len(extra) != 2 {
		t.Fatalf("unexpected extra %#v", packet["extra"])
	}
	image, ok := extra[1].(map[string]any)
	if !ok || image["type"] != float64(3) || image["url"] != "https://img.test/a.png" || image["summary"] != "[图片]" {
		t.Fatalf("unexpected image segment %#v", image)
	}
}

func TestSocialImageRoutesKeepTextAroundImageInPlace(t *testing.T) {
	tests := []struct {
		name, sender, content, format string
		segments                      []adaptertypes.Segment
		wantText                      string
		wantExtra                     []map[string]any
	}{
		{
			name:   "interleaved text around image",
			sender: "Alice", content: "看[图片]图",
			segments: []adaptertypes.Segment{
				{Type: "text", Data: map[string]string{"text": "看"}},
				{Type: "image", Data: map[string]string{"url": "https://img.test/a.png", "summary": "[图片]"}},
				{Type: "text", Data: map[string]string{"text": "图"}},
			},
			wantText: "[999] Alice: 看图",
			wantExtra: []map[string]any{
				{"type": float64(2), "text": "[999] Alice: 看"},
				{"type": float64(3), "url": "https://img.test/a.png", "summary": "[图片]"},
				{"type": float64(2), "text": "图"},
			},
		},
		{
			name:   "image only",
			sender: "Alice", content: "[图片]",
			segments: []adaptertypes.Segment{{Type: "image", Data: map[string]string{"url": "https://img.test/a.png", "summary": "[图片]"}}},
			wantText: "[999] Alice:",
			wantExtra: []map[string]any{
				{"type": float64(2), "text": "[999] Alice: "},
				{"type": float64(3), "url": "https://img.test/a.png", "summary": "[图片]"},
			},
		},
		{
			name:   "image before trailing text",
			sender: "Alice", content: "[图片]后",
			segments: []adaptertypes.Segment{
				{Type: "image", Data: map[string]string{"url": "https://img.test/a.png", "summary": "[图片]"}},
				{Type: "text", Data: map[string]string{"text": "后"}},
			},
			wantText: "[999] Alice: 后",
			wantExtra: []map[string]any{
				{"type": float64(2), "text": "[999] Alice: "},
				{"type": float64(3), "url": "https://img.test/a.png", "summary": "[图片]"},
				{"type": float64(2), "text": "后"},
			},
		},
		{
			name:   "sender equals body and template has suffix",
			sender: "看图", content: "看[图片]图", format: "{sender}：{content}！",
			segments: []adaptertypes.Segment{
				{Type: "text", Data: map[string]string{"text": "看"}},
				{Type: "image", Data: map[string]string{"url": "https://img.test/a.png", "summary": "[图片]"}},
				{Type: "text", Data: map[string]string{"text": "图"}},
			},
			wantText: "看图：看图！",
			wantExtra: []map[string]any{
				{"type": float64(2), "text": "看图：看"},
				{"type": float64(3), "url": "https://img.test/a.png", "summary": "[图片]"},
				{"type": float64(2), "text": "图！"},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, manager, router, _, _, ruleID := newTestStack(t)
			if test.format != "" {
				rule, err := db.Get(context.Background(), "routes", ruleID)
				if err != nil {
					t.Fatal(err)
				}
				var detail Route
				if err := json.Unmarshal([]byte(rule.Detail), &detail); err != nil {
					t.Fatal(err)
				}
				detail.SocialFmt = test.format
				raw, _ := json.Marshal(detail)
				rule.Detail = string(raw)
				if _, err := db.Save(context.Background(), rule); err != nil {
					t.Fatal(err)
				}
			}
			conn := dialPlugin(t, manager, testToken)
			defer conn.Close()
			router.OnSocialEventSegments("image-event", adapterOf(t, manager), "999", test.sender, test.content, test.segments)
			var packet map[string]any
			if err := conn.ReadJSON(&packet); err != nil {
				t.Fatal(err)
			}
			if packet["text"] != test.wantText {
				t.Fatalf("formatted body = %#v, want %q", packet["text"], test.wantText)
			}
			extra, ok := packet["extra"].([]any)
			if !ok || len(extra) != len(test.wantExtra) {
				t.Fatalf("unexpected image route payload %#v", packet)
			}
			for i, want := range test.wantExtra {
				got := extra[i].(map[string]any)
				for key, value := range want {
					if got[key] != value {
						t.Fatalf("extra[%d][%q] = %#v, want %#v in %#v", i, key, got[key], value, extra)
					}
				}
			}
			if strings.Contains(fmt.Sprint(packet["text"]), "看图看图") {
				t.Fatalf("message body duplicated: %#v", packet)
			}
		})
	}
}

func TestSocialPlainTextRouteOmitsExtra(t *testing.T) {
	_, manager, router, _, _, _ := newTestStack(t)
	conn := dialPlugin(t, manager, testToken)
	defer conn.Close()
	router.OnSocialEvent("text-event", adapterOf(t, manager), "999", "Alice", "hello")
	var packet map[string]any
	if err := conn.ReadJSON(&packet); err != nil {
		t.Fatal(err)
	}
	if packet["text"] != "[999] Alice: hello" {
		t.Fatalf("unexpected formatted text %#v", packet["text"])
	}
	if _, exists := packet["extra"]; exists {
		t.Fatalf("plain text unexpectedly contains extra: %#v", packet["extra"])
	}
}

func TestMinecraftCommandsAreNotForwardedToSocial(t *testing.T) {
	_, manager, _, social, serverID, _ := newTestStack(t)
	_ = dialPlugin(t, manager, testToken)
	manager.call.OnChat(serverID, SyncMessagePacket{Message: "/op Alice", UseCommand: true, Player: PlayerInfo{PlayerName: "Steve"}})
	if _, ok := social.last(); ok {
		t.Fatal("plugin command leaked to the linked social group")
	}
}

func TestSocialEventReplayIsDeliveredOnlyOnce(t *testing.T) {
	_, manager, router, _, _, _ := newTestStack(t)
	conn := dialPlugin(t, manager, testToken)
	router.OnSocialEvent("event-1", adapterOf(t, manager), "999", "Alice", "repeat")
	router.OnSocialEvent("event-1", adapterOf(t, manager), "999", "Alice", "repeat")
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var packet map[string]any
	if err := conn.ReadJSON(&packet); err != nil || packet["exec_op"] != ExecSendToChat {
		t.Fatalf("expected first event delivery, packet=%#v err=%v", packet, err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if err := conn.ReadJSON(&packet); err == nil {
		t.Fatalf("replayed event caused a duplicate delivery: %#v", packet)
	}
}

func TestSocialMessageReachesMinecraftAndDoesNotEcho(t *testing.T) {
	_, manager, router, social, _, _ := newTestStack(t)
	conn := dialPlugin(t, manager, testToken)

	router.OnSocialMessage(adapterOf(t, manager), "999", "Alice", "群里的消息")

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var packet map[string]any
	if err := conn.ReadJSON(&packet); err != nil {
		t.Fatalf("plugin did not receive the chat push: %v", err)
	}
	if op, _ := packet["op"].(float64); OpCode(op) != OpPacket {
		t.Fatalf("expected an op=Packet frame, got %#v", packet)
	}
	if packet["exec_op"] != ExecSendToChat {
		t.Fatalf("expected SEND_TO_CHAT, got %#v", packet)
	}
	text, _ := packet["text"].(string)
	if text != "[999] Alice: 群里的消息" {
		t.Fatalf("unexpected text: %q", text)
	}

	// A plugin reporting the pushed line back must not bounce into the group.
	router.OnMinecraftChat(serverOf(t, manager), SyncMessagePacket{Message: text, Player: PlayerInfo{PlayerName: "Alice"}})
	if call, ok := social.last(); ok {
		t.Fatalf("echo was forwarded back to the social platform: %#v", call)
	}
}

func TestUnknownTokenIsRejected(t *testing.T) {
	_, manager, _, _, _, _ := newTestStack(t)
	server := httptest.NewServer(manager)
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/bridge"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var hello map[string]any
	if err := conn.ReadJSON(&hello); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(map[string]any{"op": OpIdentify, "token": "wrong", "plugin_version": "2.3.0"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Fatalf("expected policy rejection for an invalid token, got %v", err)
	}
}

func TestStatusesListConfiguredServersAsOffline(t *testing.T) {
	_, manager, _, _, serverID, _ := newTestStack(t)
	statuses, err := manager.Statuses()
	if err != nil {
		t.Fatal(err)
	}
	status, ok := statuses[serverID]
	if !ok || status.State != "offline" {
		t.Fatalf("expected an offline entry, got %#v", statuses)
	}
	if err := manager.SendToChat(serverID, "x"); err != ErrServerOffline {
		t.Fatalf("expected ErrServerOffline, got %v", err)
	}
}

func serverOf(t *testing.T, manager *Manager) string {
	t.Helper()
	statuses, err := manager.Statuses()
	if err != nil || len(statuses) != 1 {
		t.Fatalf("unexpected statuses: %#v %v", statuses, err)
	}
	for id := range statuses {
		return id
	}
	return ""
}

func TestServerTokenExtraction(t *testing.T) {
	cases := map[string]string{
		`{"token":"abc"}`:         "abc",
		`{"Token":"legacy"}`:      "legacy",
		`{"serverToken":"snake"}`: "snake",
		`{}`:                      "",
		`not json`:                "",
	}
	for detail, want := range cases {
		if got := ServerToken(store.Record{Detail: detail}); got != want {
			t.Fatalf("ServerToken(%s) = %q, want %q", detail, got, want)
		}
	}
}

func TestRenderKeepsUnknownPlaceholders(t *testing.T) {
	if got := render("", defaultMinecraft, map[string]string{"server": "S", "player": "P", "content": "C"}); got != "[S] P: C" {
		t.Fatalf("unexpected default render: %q", got)
	}
	if got := render("{server} {unknown}", defaultMinecraft, map[string]string{"server": "S"}); got != "S {unknown}" {
		t.Fatalf("unknown placeholders must be preserved: %q", got)
	}
}

func TestPluginJoinIsAdmittedWithoutBinding(t *testing.T) {
	_, manager, _, _, _, _ := newTestStack(t)
	conn := dialPlugin(t, manager, testToken)
	packet := map[string]any{"op": OpPacket, "callback_id": "join-1", "exec_op": ExecPlayerJoin,
		"player": map[string]any{"player_name": "Steve", "player_uuid": "uuid-1"}}
	if err := conn.WriteJSON(packet); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var callback map[string]any
	if err := conn.ReadJSON(&callback); err != nil {
		t.Fatalf("no login callback: %v", err)
	}
	if callback["callback_id"] != "join-1" || callback["kick"] != false {
		t.Fatalf("unexpected login callback: %#v", callback)
	}
	if op, _ := callback["op"].(float64); OpCode(op) != OpCallBack {
		t.Fatalf("expected op=CallBack, got %#v", callback)
	}
}

func TestDisabledServerRejectsToken(t *testing.T) {
	db, manager, _, _, serverID, _ := newTestStack(t)
	record, err := db.Get(context.Background(), "servers", serverID)
	if err != nil {
		t.Fatal(err)
	}
	record.Enabled = false
	if _, err := db.Save(context.Background(), record); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(manager)
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/bridge"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := conn.ReadJSON(&map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(map[string]any{"op": OpIdentify, "token": testToken, "plugin_version": "2.3.0"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("a disabled server must reject a valid token")
	}
}

func TestDisconnectServerClosesSession(t *testing.T) {
	_, manager, _, _, serverID, _ := newTestStack(t)
	conn := dialPlugin(t, manager, testToken)
	if !manager.Online(serverID) {
		t.Fatal("expected the bridge session to be online")
	}

	manager.DisconnectServer(serverID)

	deadline := time.Now().Add(2 * time.Second)
	online := true
	for time.Now().Before(deadline) {
		if !manager.Online(serverID) {
			online = false
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if online {
		t.Fatal("expected the bridge session to be offline after DisconnectServer")
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("expected the plugin socket to be closed after DisconnectServer")
	}
}

func TestJavaHandshakeHeartbeatAndRejectReplayedIdentify(t *testing.T) {
	_, manager, _, _, serverID, _ := newTestStack(t)
	conn := dialPlugin(t, manager, testToken)
	before, err := manager.Status(serverID)
	if err != nil || before.ProtocolVersion != 1 || before.ConnectionID == "" || before.LastSeenAt == nil {
		t.Fatalf("status=%#v err=%v", before, err)
	}
	for i := 0; i < 2; i++ {
		// Two local frames can arrive within the same Windows clock tick.
		stale := time.Now().Add(-time.Minute)
		manager.mu.Lock()
		before.LastSeenAt = &stale
		manager.statuses[serverID] = before
		manager.mu.Unlock()
		if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"op":2}`)); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(time.Second)
		for {
			after, err := manager.Status(serverID)
			if err != nil || after.State != "online" || after.LastSeenAt == nil {
				t.Fatalf("heartbeat status=%#v err=%v", after, err)
			}
			if after.LastSeenAt.After(*before.LastSeenAt) {
				before = after
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("heartbeat was not recorded")
			}
			time.Sleep(time.Millisecond)
		}
	}
	for _, frame := range []string{
		`{"op":4,"exec_op":"SERVER_STATE_CHANGED","callback_id":"","players":"Steve,Alex,"}`,
		`{"op":4,"exec_op":"NEED_SYNC_SETTING","callback_id":""}`,
	} {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
			t.Fatal(err)
		}
	}
	var update map[string]any
	if err := conn.ReadJSON(&update); err != nil || update["op"] != float64(4) || update["exec_op"] != "SYNC_SETTINGS_UPDATED" || update["sync_money"] != float64(0) || update["sync_mode"] != float64(0) || update["callback_id"] == "" {
		t.Fatalf("settings=%v err=%v", update, err)
	}
	after, err := manager.Status(serverID)
	if err != nil || after.State != "online" || !after.PlayersKnown || after.OnlinePlayers != 2 {
		t.Fatalf("Bukkit online player count=%#v err=%v", after, err)
	}
	if err := conn.WriteJSON(IdentifyPacket{Op: OpIdentify, Token: testToken}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseProtocolError) {
		t.Fatalf("repeated Identify: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for manager.Online(serverID) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if manager.Online(serverID) {
		t.Fatal("replayed Identify did not disconnect")
	}
}

func TestVersionedEnvelopeCannotBeReplayedAsFlatPacket(t *testing.T) {
	_, m, _, social, _, _ := newTestStack(t)
	conn := dialPlugin(t, m, testToken)
	if err := conn.WriteJSON(map[string]any{"protocol_version": 2, "sequence": 1, "op": 4, "exec_op": "SYNC_MESSAGE", "message": "invalid", "payload": map[string]int{"op": 2}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseProtocolError) {
		t.Fatalf("unexpected envelope result: %v", err)
	}
	if _, ok := social.last(); ok {
		t.Fatal("versioned frame was forwarded")
	}
}

func TestRequiredBindingRejectsUnboundAndAllowsBoundPlayer(t *testing.T) {
	db, manager, _, _, serverID, _ := newTestStack(t)
	server, err := db.Get(context.Background(), "servers", serverID)
	if err != nil {
		t.Fatal(err)
	}
	server.Detail = `{"token":"` + testToken + `","requireBinding":true,"kickMessage":"先绑定"}`
	if _, err = db.Save(context.Background(), server); err != nil {
		t.Fatal(err)
	}
	join := func(callbackID string) bool {
		conn := dialPlugin(t, manager, testToken)
		defer conn.Close()
		packet := map[string]any{"op": OpPacket, "callback_id": callbackID, "exec_op": ExecPlayerJoin, "player": map[string]any{"player_name": "Steve", "player_uuid": "uuid-required"}}
		if err := conn.WriteJSON(packet); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		var response map[string]any
		if err := conn.ReadJSON(&response); err != nil {
			t.Fatal(err)
		}
		return response["kick"] == true
	}
	if !join("unbound") {
		t.Fatal("unbound player was admitted")
	}
	challenge, err := db.CreateBindingChallenge(context.Background(), "uuid-required", serverID, "", 5*time.Minute, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ConfirmBindingForServer(context.Background(), serverID, challenge.Code, "onebot11", "qq-required", "Steve", ""); err != nil {
		t.Fatal(err)
	}
	if join("bound") {
		t.Fatal("bound player was rejected")
	}
}

func TestIdentifyRejectsMissingAmbiguousOrVersionedCredentials(t *testing.T) {
	db, manager, _, _, id, _ := newTestStack(t)
	server := httptest.NewServer(manager)
	defer server.Close()
	for _, tc := range []struct {
		name   string
		packet map[string]any
		code   int
	}{
		{"missing", map[string]any{"op": 1}, 1008},
		{"empty", map[string]any{"op": 1, "token": ""}, 1008},
		{"wrong op", map[string]any{"op": 2, "token": testToken}, 1002},
		{"v2 proof", map[string]any{"op": 1, "protocol_version": 2, "server_id": id, "proof": "obsolete"}, 1002},
		{"mixed", map[string]any{"op": 1, "protocol_version": 2, "token": testToken}, 1002},
		{"duplicate", map[string]any{"op": 1, "token": testToken, "server_id": id}, 1008},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "duplicate" {
				if _, err := db.Save(context.Background(), model.Record{Kind: "servers", Name: "duplicate", Enabled: true, Detail: `{"token":"` + testToken + `"}`}); err != nil {
					t.Fatal(err)
				}
			}
			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/bridge", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			var hello HelloPacket
			if err := conn.ReadJSON(&hello); err != nil {
				t.Fatal(err)
			}
			if err := conn.WriteJSON(tc.packet); err != nil {
				t.Fatal(err)
			}
			if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, tc.code) || strings.Contains(err.Error(), testToken) {
				t.Fatalf("unexpected rejection: %v", err)
			}
			if manager.Online(id) {
				t.Fatal("invalid client registered")
			}
		})
	}
}

func TestJavaBindingQueriesUseAuthenticatedServer(t *testing.T) {
	db, m, _, _, sid, _ := newTestStack(t)
	ctx := context.Background()
	other, err := db.Save(ctx, model.Record{Kind: "servers", Name: "other", Enabled: true, Detail: `{"token":"other-token"}`})
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{sid, "Steve"}, {sid, "Alex"}, {other.ID, "Other"}} {
		ch, err := db.StartBinding(ctx, "", pair[1], pair[0], time.Minute, 3)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ConfirmBindingForServer(ctx, pair[0], ch.Code, "qq", "123", "Alice", ""); err != nil {
			t.Fatal(err)
		}
	}
	m.call.OnGetSocialAccount = func(id, name string) (model.Binding, error) {
		return db.SocialAccountForPlayer(ctx, id, "name:"+strings.ToLower(name))
	}
	conn := dialPlugin(t, m, testToken, sid)
	for _, op := range []string{"GET_SOCIAL_ACCOUNT", "GET_BIND_INFO", "QUERY_BIND_STATUS", "CONFIRM_BIND"} {
		if err := conn.WriteJSON(map[string]any{"op": 4, "exec_op": op, "callback_id": "cb", "player_name": "Steve", "server_id": other.ID}); err != nil {
			t.Fatal(err)
		}
		var response map[string]any
		if err := conn.ReadJSON(&response); err != nil || response["op"] != float64(5) || response["callback_id"] != "cb" || response["exec_op"] != op {
			t.Fatalf("%v %v", response, err)
		}
		switch op {
		case "GET_SOCIAL_ACCOUNT":
			if response["uuid"] != "123" || response["name"] != "Alice" || response["platform"] != "qq" {
				t.Fatal(response)
			}
		case "GET_BIND_INFO":
			if response["id"] != "123" || (response["bind_names"] != "steve,alex" && response["bind_names"] != "alex,steve") {
				t.Fatal(response)
			}
		case "QUERY_BIND_STATUS":
			accounts, ok := response["social_accounts"].([]any)
			if !ok || len(accounts) != 1 || response["is_bound"] != true || accounts[0].(map[string]any)["uuid"] != "123" {
				t.Fatal(response)
			}
		case "CONFIRM_BIND":
			if response["success"] != false || response["error"] != true {
				t.Fatal(response)
			}
		}
	}
}

func TestJavaRunCommandMatchesCallbackOnCurrentConnection(t *testing.T) {
	_, m, _, _, id, _ := newTestStack(t)
	conn := dialPlugin(t, m, testToken)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		raw, err := m.RunCommand(ctx, id, "", "list")
		var reply struct {
			Success bool
			Text    string
		}
		if err == nil && (json.Unmarshal(raw, &reply) != nil || !reply.Success || reply.Text != "two players") {
			err = errors.New("incorrect command reply")
		}
		result <- err
	}()
	var packet map[string]any
	if err := conn.ReadJSON(&packet); err != nil {
		t.Fatal(err)
	}
	cb, ok := packet["callback_id"].(string)
	if !ok || cb == "" || len(packet) != 6 || packet["op"] != float64(4) || packet["exec_op"] != "RUN_COMMAND" || packet["player_name"] != "" || packet["command"] != "list" || packet["enable_papi"] != false {
		t.Fatal(packet)
	}
	for _, key := range []string{"wrong", cb} {
		if err := conn.WriteJSON(map[string]any{"op": 5, "exec_op": "RUN_COMMAND", "callback_id": key, "success": key == cb, "text": "two players"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestPlaceholderQueryCallback(t *testing.T) {
	_, m, _, _, id, _ := newTestStack(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := m.QueryPlaceholders(ctx, id, "", "%server_online%"); !errors.Is(err, ErrServerOffline) {
		t.Fatalf("offline: %v", err)
	}
	conn := dialPlugin(t, m, testToken)
	const query = "%player_name%\n%server_online%"
	for _, success := range []bool{true, false} {
		result := make(chan error, 1)
		go func() {
			text, err := m.QueryPlaceholders(ctx, id, "Alex", query)
			if success && (err != nil || text != "Alex\n3") || !success && (err == nil || text != "") {
				result <- errors.New("unexpected PAPI response")
				return
			}
			result <- nil
		}()
		var packet map[string]any
		if err := conn.ReadJSON(&packet); err != nil {
			t.Fatal(err)
		}
		cb, ok := packet["callback_id"].(string)
		if !ok || cb == "" || len(packet) != 5 || packet["op"] != float64(4) || packet["exec_op"] != "PLACEHOLDER_API_QUERY" || packet["player_name"] != "Alex" || packet["query_text"] != query {
			t.Fatal(packet)
		}
		if err := conn.WriteJSON(map[string]any{"op": 5, "callback_id": cb, "exec_op": "PLACEHOLDER_API_QUERY", "success": success, "text": "Alex\n3"}); err != nil {
			t.Fatal(err)
		}
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
}

func TestOrderedCallbacksAndHandshakeRelease(t *testing.T) {
	_, m, _, _, id, _ := newTestStack(t)
	got := make(chan string, 3)
	gate := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(gate) })
	defer unblock()
	m.call.OnChat = func(_ string, p SyncMessagePacket) { <-gate; got <- p.Message }
	m.call.OnDeath = func(_ string, p SyncDeathMessagePacket) { got <- p.Raw }
	m.call.OnEnterExit = func(_ string, p SyncEnterExitMessagePacket) { got <- p.Player.PlayerName }
	conn := dialPlugin(t, m, testToken)
	if len(m.handshakes) != 0 {
		t.Fatal("active client occupies handshake")
	}
	for _, op := range []string{ExecSyncMessage, ExecSyncDeathMessage, ExecSyncEnterExitMessage} {
		if err := conn.WriteJSON(map[string]any{"op": OpPacket, "exec_op": op, "message": "first", "raw": "second", "player": map[string]string{"player_name": "third"}}); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-got:
		t.Fatal("overtook chat")
	case <-time.After(50 * time.Millisecond):
	}
	unblock()
	for _, want := range []string{"first", "second", "third"} {
		select {
		case v := <-got:
			if v != want {
				t.Fatal(v)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("event timed out", id)
		}
	}
}
func TestBridgeQueueBoundAndClamp(t *testing.T) {
	_, m, _, _, id, _ := newTestStack(t)
	dialPlugin(t, m, testToken)
	s := m.session(id)
	started := make(chan struct{})
	gate := make(chan struct{})
	unlock := sync.OnceFunc(func() { close(gate) })
	defer unlock()
	m.enqueueSocial(s, func() { close(started); <-gate })
	<-started
	for i := 0; i < 65; i++ {
		m.enqueueSocial(s, func() {})
	}
	if status, err := m.Status(id); err != nil || status.DroppedEvents != 1 {
		t.Fatal(status, err)
	}
	unlock()
	if got := clampChatLine("a\u2028b\u2029c\u202ed\u200b"); got != "a b cd" {
		t.Fatal(got)
	}
	if got := clampChatLine("👩‍💻\u2066👨‍👩‍👧\ufeff"); got != "👩‍💻👨‍👩‍👧" {
		t.Fatal(got)
	}
	if got := clampChatLine(strings.Repeat("中", 700)); len(got) != 1998 {
		t.Fatal(len(got))
	}
}
func TestHandshakePerIPLimit(t *testing.T) {
	m := NewManager(nil, nil, Callbacks{})
	for i := 0; i < 8; i++ {
		m.handshakes <- struct{}{}
		release := m.reserveHandshake("one")
		if release == nil {
			t.Fatal(i)
		}
		defer release(false)
	}
	if m.reserveHandshake("one") != nil {
		t.Fatal("limit not enforced")
	}
	m.handshakes <- struct{}{}
	release := m.reserveHandshake("two")
	if release == nil {
		t.Fatal("unrelated address blocked")
	}
	release(true)
}

func TestRouteCacheInvalidatesAfterConfigurationChange(t *testing.T) {
	db, _, router, _, serverID, _ := newTestStack(t)
	ctx := context.Background()
	if got := len(router.routes()); got != 1 {
		t.Fatalf("initial routes=%d", got)
	}
	rules, err := db.List(ctx, "routes")
	if err != nil || len(rules) != 1 {
		t.Fatal(rules, err)
	}
	added, err := db.Save(ctx, store.Record{Kind: "routes", Name: "第二条", Detail: rules[0].Detail, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(router.routes()); got != 2 {
		t.Fatalf("routes after adding a rule=%d", got)
	}
	if err := db.Delete(ctx, "routes", added.ID); err != nil {
		t.Fatal(err)
	}
	if got := len(router.routes()); got != 1 {
		t.Fatalf("routes after deleting a rule=%d", got)
	}
	if serverID == "" {
		t.Fatal("missing server")
	}
}

func TestRouteNotificationRedactedAndDeduplicated(t *testing.T) {
	_, _, r, social, sid, id := newTestStack(t)
	r.Notify(sid, "evt", "command", "private data")
	r.Notify(sid, "evt", "command", "private data")
	v, ok := social.last()
	if !ok || strings.Contains(v.text, "private data") || !strings.Contains(v.text, "命令已处理") || len(r.Recent(id)) != 1 || r.Metrics()[id][0] != 1 {
		t.Fatal(v, r.Recent(id))
	}
}
