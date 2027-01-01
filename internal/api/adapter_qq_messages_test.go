package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"easybot/internal/adapter/onebot11"
	"easybot/internal/application"
	"easybot/internal/model"
	"easybot/internal/runtime"
	"easybot/internal/store"

	"github.com/gorilla/websocket"
)

func TestAdapterQQMessageEndpoints(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := store.Open(filepath.Join(t.TempDir(), "qq-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	var mu sync.Mutex
	captured := []struct {
		Path string
		Body map[string]any
	}{}
	upgrader := websocket.Upgrader{}
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"test-token","expires_in":"7200"}`))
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
			if conn.WriteJSON(map[string]any{"op": 0, "s": 1, "t": "READY", "d": map[string]any{"session_id": "s", "user": map[string]string{"id": "bot", "username": "bot"}}}) != nil {
				return
			}
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		default:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			captured = append(captured, struct {
				Path string
				Body map[string]any
			}{r.URL.Path, body})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v2/groups/g1/files":
				_, _ = w.Write([]byte(`{"file_uuid":"fu-group","file_info":"FI-GROUP","ttl":300}`))
			case "/v2/groups/g1/messages":
				_, _ = w.Write([]byte(`{"id":"reply-group"}`))
			case "/v2/users/u1/messages":
				_, _ = w.Write([]byte(`{"id":"reply-user"}`))
			default:
				t.Errorf("unexpected path %s", r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		}
	}))
	defer platform.Close()
	config, _ := json.Marshal(map[string]any{
		"AppID": "app", "AppSecret": "secret", "BotOpenID": "bot",
		"APIBase": platform.URL, "TokenURL": platform.URL + "/token",
		"GatewayURL": "ws" + strings.TrimPrefix(platform.URL, "http") + "/ws",
	})
	adapter, err := db.Save(ctx, model.Record{Kind: "adapters", Name: "测试 QQ", Enabled: true,
		Detail: `{"adapterType":"QQBot","config":` + string(config) + `}`})
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	manager := onebot11.NewManager(ctx, db, nil)
	defer manager.Shutdown(context.Background())
	if err := manager.Start(ctx, adapter.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, _ := manager.Status(adapter.ID)
		if status.State == onebot11.StateConnected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("QQ adapter did not connect: %+v", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	handler := NewForListenerWithManagers(db, logger, runtime.NewLogs(20, nil), manager, nil, "", "", "", application.NewBridgeListener("", false), ManagerOptions{})
	call := func(method, path string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		var reader io.Reader
		if body != nil {
			data, _ := json.Marshal(body)
			reader = bytes.NewReader(data)
		}
		req := httptest.NewRequest(method, "/api/v1/"+path, reader)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	base := "adapter/" + adapter.ID
	markdown := call(http.MethodPost, base+"/send-markdown", map[string]any{"peerType": "group", "peerId": "g1", "content": "# 标题", "messageId": "ref1"}, http.StatusOK)
	if !strings.Contains(markdown.Body.String(), "reply-group") {
		t.Fatalf("markdown response = %s", markdown.Body.String())
	}
	media := call(http.MethodPost, base+"/send-media", map[string]any{"peerType": "group", "peerId": "g1", "fileInfo": "FI-GROUP"}, http.StatusOK)
	if !strings.Contains(media.Body.String(), "reply-group") {
		t.Fatalf("media response = %s", media.Body.String())
	}
	card := map[string]any{"type": "tuwen", "content": map[string]any{
		"title": "标题", "description": "描述", "url": "https://example.com/a", "pic_url": "https://example.com/p.png",
	}}
	sentCard := call(http.MethodPost, base+"/send-card", map[string]any{"peerType": "private", "peerId": "u1", "card": card, "messageId": "ref2"}, http.StatusOK)
	if !strings.Contains(sentCard.Body.String(), "reply-user") {
		t.Fatalf("card response = %s", sentCard.Body.String())
	}
	uploaded := call(http.MethodPost, base+"/upload-media", map[string]any{"peerType": "group", "peerId": "g1", "fileType": 1, "url": "https://example.com/a.png"}, http.StatusOK)
	if !strings.Contains(uploaded.Body.String(), `"fileInfo":"FI-GROUP"`) {
		t.Fatalf("upload response = %s", uploaded.Body.String())
	}
	// 参数校验：富媒体/上传仅支持群聊或单聊；卡片字段由适配器校验。
	call(http.MethodPost, base+"/send-media", map[string]any{"peerType": "channel", "peerId": "c1", "fileInfo": "FI"}, http.StatusBadRequest)
	call(http.MethodPost, base+"/upload-media", map[string]any{"peerType": "channel", "peerId": "c1", "fileType": 1, "url": "https://example.com/a.png"}, http.StatusBadRequest)
	badCard := map[string]any{"type": "tuwen", "content": map[string]any{"title": "标题", "description": "描述", "url": "http://example.com/a", "pic_url": "https://example.com/p.png"}}
	call(http.MethodPost, base+"/send-card", map[string]any{"peerType": "group", "peerId": "g1", "card": badCard}, http.StatusBadRequest)
	call(http.MethodPost, base+"/send-markdown", map[string]any{"peerType": "group", "peerId": "g1", "content": ""}, http.StatusBadRequest)

	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 4 {
		t.Fatalf("captured requests = %d: %#v", len(captured), captured)
	}
	if captured[0].Path != "/v2/groups/g1/messages" || captured[0].Body["msg_type"] != float64(2) || captured[0].Body["msg_seq"] != float64(1) {
		t.Fatalf("markdown request = %#v", captured[0])
	}
	if captured[0].Body["markdown"].(map[string]any)["content"] != "# 标题" {
		t.Fatalf("markdown body = %#v", captured[0].Body)
	}
	if captured[1].Path != "/v2/groups/g1/messages" || captured[1].Body["msg_type"] != float64(7) {
		t.Fatalf("media request = %#v", captured[1])
	}
	if captured[2].Path != "/v2/users/u1/messages" || captured[2].Body["msg_type"] != float64(8) || captured[2].Body["msg_id"] != "ref2" {
		t.Fatalf("card request = %#v", captured[2])
	}
	if captured[3].Path != "/v2/groups/g1/files" || captured[3].Body["file_type"] != float64(1) || captured[3].Body["srv_send_msg"] != false {
		t.Fatalf("upload request = %#v", captured[3])
	}
}
