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
	"testing"
	"time"

	"easybot/internal/adapter/onebot11"
	"easybot/internal/application"
	"easybot/internal/model"
	"easybot/internal/runtime"
	"easybot/internal/store"

	"github.com/gorilla/websocket"
)

func TestAdapterExtendedManagementEndpoints(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := store.Open(filepath.Join(t.TempDir(), "adapter-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	upgrader := websocket.Upgrader{}
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var req struct {
				Action string
				Params map[string]any
				Echo   string
			}
			if conn.ReadJSON(&req) != nil {
				return
			}
			var data any
			switch req.Action {
			case "get_login_info":
				data = map[string]any{"user_id": 7, "nickname": "bot"}
			case "get_status":
				data = map[string]any{"online": true, "good": true}
			case "get_friend_list":
				data = []any{map[string]any{"user_id": 10001, "nickname": "Alice"}}
			case "get_group_info":
				if req.Params["group_id"] != float64(123) {
					t.Errorf("group_id = %v", req.Params["group_id"])
				}
				data = map[string]any{"group_id": 123, "group_name": "测试群"}
			case "delete_msg", "set_group_ban", "set_group_kick", "set_friend_add_request":
				data = nil
			default:
				t.Errorf("unexpected action %s", req.Action)
			}
			if conn.WriteJSON(map[string]any{"status": "ok", "retcode": 0, "echo": req.Echo, "data": data}) != nil {
				return
			}
		}
	}))
	defer platform.Close()
	config, _ := json.Marshal(map[string]any{"WsUrl": "ws" + strings.TrimPrefix(platform.URL, "http"), "AccessToken": "token"})
	adapter, err := db.Save(ctx, model.Record{Kind: "adapters", Name: "测试 OneBot", Enabled: true,
		Detail: `{"adapterType":"Onebot11","config":` + string(config) + `}`})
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
			t.Fatalf("adapter did not connect: %+v", status)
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

	w := call(http.MethodGet, base+"/friends", nil, http.StatusOK)
	if !strings.Contains(w.Body.String(), "Alice") {
		t.Fatalf("friends = %s", w.Body.String())
	}
	w = call(http.MethodGet, base+"/info?targetType=group&targetId=123", nil, http.StatusOK)
	if !strings.Contains(w.Body.String(), "测试群") {
		t.Fatalf("info = %s", w.Body.String())
	}
	w = call(http.MethodPost, base+"/onebot", map[string]any{"action": "get_status", "params": map[string]any{}}, http.StatusOK)
	if !strings.Contains(w.Body.String(), `"retcode":0`) {
		t.Fatalf("onebot action = %s", w.Body.String())
	}
	call(http.MethodPost, base+"/recall", map[string]any{"peerType": "group", "peerId": "123", "messageId": "456"}, http.StatusNoContent)
	call(http.MethodPost, base+"/group-ban", map[string]any{"groupId": "123", "userId": "10001", "duration": 60}, http.StatusNoContent)
	call(http.MethodPost, base+"/group-kick", map[string]any{"groupId": "123", "userId": "10001"}, http.StatusNoContent)

	// 参数或白名单校验失败返回明确错误，不转发到协议端。
	call(http.MethodPost, base+"/recall", map[string]any{"peerType": "bad", "peerId": "123", "messageId": "456"}, http.StatusBadRequest)
	call(http.MethodPost, base+"/onebot", map[string]any{"action": "send_like", "params": map[string]any{}}, http.StatusForbidden)
	call(http.MethodGet, base+"/info?targetType=group", nil, http.StatusBadRequest)
	call(http.MethodPost, base+"/group-ban", map[string]any{"groupId": "", "userId": "1"}, http.StatusBadRequest)

	// 未登录拒绝。
	r := httptest.NewRequest(http.MethodGet, "/api/v1/"+base+"/friends", nil)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated friends: %d", w.Code)
	}
}
