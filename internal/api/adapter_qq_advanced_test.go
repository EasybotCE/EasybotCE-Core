package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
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

func TestAdapterQQAdvancedActionsAndMediaFile(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := store.Open(filepath.Join(t.TempDir(), "qq-advanced.db"))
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
	putBodies := []string{}
	upgrader := websocket.Upgrader{}
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_, _ = w.Write([]byte(`{"access_token":"test-token","expires_in":7200}`))
		case r.URL.Path == "/ws":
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
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/put/"):
			data, _ := io.ReadAll(r.Body)
			mu.Lock()
			putBodies = append(putBodies, string(data))
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/markdown-put/img":
			if r.Header.Get("Authorization") != "" {
				t.Errorf("markdown presigned PUT carried Authorization")
			}
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/v2/media-images/prepare":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"upload_id":"img-up","presigned_url":"http://` + r.Host + `/markdown-put/img","expires_in":3600}`))
		case r.URL.Path == "/v2/media-images/complete":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"image_id":"img1","url":"qqbot-media://image/v1/token","ttl":7776000,"preview_url":"https://preview.example/img1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v2/media-images":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"images":[{"image_id":"img1","url":"qqbot-media://image/v1/token"}],"next_cursor":"","total":1}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v2/media-images/img1/delete":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case r.URL.Path == "/v2/groups/g1/bot_state":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"member_openid":"bot","member_role":"admin"}`))
		case r.URL.Path == "/v2/groups/g1/announces":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"announces":[{"content":"公告"}],"next_cursor":""}`))
		case r.URL.Path == "/v2/groups/g1/join_request_list":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"list":[{"join_request_id":"j1","member_openid":"u1"}],"next_cursor":""}`))
		case r.URL.Path == "/v2/groups/g1/approval_join_request/u1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v2/groups/g1/member_blacklist":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"users":[{"member_openid":"u2"}],"next_cursor":""}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v2/groups/g1/member_blacklist":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"fail_openids":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v2/groups/g1/restrict_chat_setting":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"global_rule":{"mode":"none"},"members":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v2/groups/g1/restrict_chat_setting":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v2/groups/join_approval_strategy":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"strategies":[{"strategy_id":"st1","is_enable":"on"}],"next_cursor":""}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v2/groups/join_approval_strategy":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"strategy_id":"st1","is_enable":"on","expire_at":"2027-08-05T15:30:16+08:00"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/v2/groups/join_approval_strategy/st1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"is_enable":"off","expire_at":"2027-08-05T15:30:16+08:00"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v2/groups/join_approval_strategy/st1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v2/groups/join_approval_strategy/st1/execute":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v2/groups/join_approval_strategy/st1/whitelist_users":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"strategy_id":"st1","whitelist_user_count":1,"updated_at":"2026-08-05T15:45:28+08:00"}`))
		case r.URL.Path == "/v2/groups/g1/upload_prepare":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"upload_id":"up1","block_size":"4","parts":[{"index":0,"presigned_url":"http://` + r.Host + `/put/0","block_size":"4"},{"index":1,"presigned_url":"http://` + r.Host + `/put/1","block_size":"4"}]}`))
		case r.URL.Path == "/v2/groups/g1/files":
			w.Header().Set("Content-Type", "application/json")
			if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				if err := r.ParseMultipartForm(8 << 20); err != nil {
					t.Errorf("parse multipart: %v", err)
				}
				file, _, err := r.FormFile("file_data")
				if err != nil {
					t.Errorf("missing file_data: %v", err)
				} else {
					data, _ := io.ReadAll(file)
					_ = file.Close()
					if string(data) != "binary-data" {
						t.Errorf("binary content = %q", data)
					}
				}
				_, _ = w.Write([]byte(`{"file_uuid":"fu-bin","file_info":"FI-BIN","ttl":300}`))
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			captured = append(captured, struct {
				Path string
				Body map[string]any
			}{r.URL.Path, body})
			mu.Unlock()
			if body["upload_id"] == "up1" {
				_, _ = w.Write([]byte(`{"file_uuid":"fu-chunk","file_info":"FI-CHUNK","ttl":300}`))
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		case r.URL.Path == "/v2/groups/g1/upload_part_finish", r.URL.Path == "/channels/c1/messages", r.URL.Path == "/dms/dm1/messages", r.URL.Path == "/users/@me/dms":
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
			case "/channels/c1/messages":
				_, _ = w.Write([]byte(`{"id":"channel-reply"}`))
			case "/dms/dm1/messages":
				_, _ = w.Write([]byte(`{"id":"dm-reply"}`))
			case "/users/@me/dms":
				_, _ = w.Write([]byte(`{"guild_id":"dm1","channel_id":"dmc","create_time":"1"}`))
			default:
				_, _ = w.Write([]byte(`{}`))
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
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
	call := func(method, path, contentType string, body io.Reader, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/"+path, body)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	qqCall := func(body any, want int) *httptest.ResponseRecorder {
		data, _ := json.Marshal(body)
		return call(http.MethodPost, "adapter/"+adapter.ID+"/qq", "application/json", bytes.NewReader(data), want)
	}
	embed := map[string]any{"title": "标题", "prompt": "通知", "fields": []any{map[string]any{"name": "字段"}}}
	w := qqCall(map[string]any{"action": "sendEmbed", "params": map[string]any{"channelId": "c1", "embed": embed, "reference": "ref-embed"}}, http.StatusOK)
	if !strings.Contains(w.Body.String(), "channel-reply") {
		t.Fatalf("sendEmbed response = %s", w.Body.String())
	}
	w = qqCall(map[string]any{"action": "createDM", "params": map[string]any{"recipientId": "u1", "sourceGuildId": "g1"}}, http.StatusOK)
	if !strings.Contains(w.Body.String(), "dm1") {
		t.Fatalf("createDM response = %s", w.Body.String())
	}
	w = qqCall(map[string]any{"action": "sendDM", "params": map[string]any{"guildId": "dm1", "content": "hello"}}, http.StatusOK)
	if !strings.Contains(w.Body.String(), "dm-reply") {
		t.Fatalf("sendDM response = %s", w.Body.String())
	}
	// QQ 群管理动作统一经 /qq 分发。
	for _, action := range []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"groupBotState", map[string]any{"groupId": "g1"}, "admin"},
		{"groupAnnounces", map[string]any{"groupId": "g1"}, "公告"},
		{"groupJoinRequests", map[string]any{"groupId": "g1"}, "j1"},
		{"approveGroupJoinRequest", map[string]any{"groupId": "g1", "memberOpenid": "u1", "op": "approve", "joinRequestId": "j1"}, "approved"},
		{"groupBlacklist", map[string]any{"groupId": "g1"}, "u2"},
		{"modifyGroupBlacklist", map[string]any{"groupId": "g1", "op": "add", "memberOpenids": []any{"u1"}}, "failOpenids"},
		{"getGroupRestrictChatSetting", map[string]any{"groupId": "g1"}, "global_rule"},
		{"setGroupRestrictChatSetting", map[string]any{"groupId": "g1", "members": []any{map[string]any{"op": "del", "memberOpenId": "u1"}}}, "updated"},
		{"markdownImages", map[string]any{}, "img1"},
		{"deleteMarkdownImage", map[string]any{"imageId": "img1"}, "deleted"},
		{"uploadMarkdownImage", map[string]any{"fileName": "a.png", "dataBase64": "ZmFrZS1wbmctYnl0ZXM="}, "qqbot-media://"},
		{"joinApprovalStrategies", map[string]any{}, "st1"},
		{"createJoinApprovalStrategy", map[string]any{"groupOpenids": []any{"g1"}}, "strategy_id"},
		{"updateJoinApprovalStrategy", map[string]any{"strategyId": "st1", "isEnable": "off"}, "off"},
		{"deleteJoinApprovalStrategy", map[string]any{"strategyId": "st1"}, "deleted"},
		{"executeJoinApprovalStrategy", map[string]any{"strategyId": "st1"}, "accepted"},
		{"updateJoinApprovalWhitelist", map[string]any{"strategyId": "st1", "op": "add", "whitelistUsers": []any{"123456"}}, "whitelist_user_count"},
	} {
		w = qqCall(map[string]any{"action": action.name, "params": action.params}, http.StatusOK)
		if !strings.Contains(w.Body.String(), action.want) {
			t.Fatalf("%s response = %s", action.name, w.Body.String())
		}
	}
	qqCall(map[string]any{"action": "not-open", "params": map[string]any{}}, http.StatusForbidden)
	qqCall(map[string]any{"action": "", "params": map[string]any{}}, http.StatusBadRequest)

	// multipart 二进制直传与分片上传。
	buildForm := func(mode string, fileType int, fileName string, content []byte) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		_ = writer.WriteField("peerType", "group")
		_ = writer.WriteField("peerId", "g1")
		_ = writer.WriteField("fileType", itoa(fileType))
		_ = writer.WriteField("fileName", fileName)
		_ = writer.WriteField("mode", mode)
		part, _ := writer.CreateFormFile("file", "upload.bin")
		_, _ = part.Write(content)
		_ = writer.Close()
		return &buf, writer.FormDataContentType()
	}
	body, ct := buildForm("binary", 1, "a.png", []byte("binary-data"))
	w = call(http.MethodPost, "adapter/"+adapter.ID+"/media-file", ct, body, http.StatusOK)
	if !strings.Contains(w.Body.String(), "FI-BIN") {
		t.Fatalf("binary upload response = %s", w.Body.String())
	}
	body, ct = buildForm("chunked", 4, "demo.bin", []byte("abcdefgh"))
	w = call(http.MethodPost, "adapter/"+adapter.ID+"/media-file", ct, body, http.StatusOK)
	if !strings.Contains(w.Body.String(), "FI-CHUNK") {
		t.Fatalf("chunked upload response = %s", w.Body.String())
	}
	// Markdown 素材图片上传使用专用 multipart 入口，返回 qqbot-media:// 引用。
	var markdownBuf bytes.Buffer
	markdownWriter := multipart.NewWriter(&markdownBuf)
	_ = markdownWriter.WriteField("fileName", "a.png")
	markdownPart, _ := markdownWriter.CreateFormFile("file", "a.png")
	_, _ = markdownPart.Write([]byte("fake-png-bytes"))
	_ = markdownWriter.Close()
	w = call(http.MethodPost, "adapter/"+adapter.ID+"/markdown-image", markdownWriter.FormDataContentType(), &markdownBuf, http.StatusOK)
	if !strings.Contains(w.Body.String(), "qqbot-media://image/v1/token") {
		t.Fatalf("markdown image upload response = %s", w.Body.String())
	}
	// 非 multipart 请求被中间件拒绝。
	call(http.MethodPost, "adapter/"+adapter.ID+"/media-file", "application/json", strings.NewReader(`{}`), http.StatusUnsupportedMediaType)
	call(http.MethodPost, "adapter/"+adapter.ID+"/markdown-image", "application/json", strings.NewReader(`{}`), http.StatusUnsupportedMediaType)

	mu.Lock()
	defer mu.Unlock()
	if strings.Join(putBodies, "|") != "abcd|efgh" {
		t.Fatalf("put bodies = %v", putBodies)
	}
	var embedReq, dmReq *map[string]any
	for i := range captured {
		switch captured[i].Path {
		case "/channels/c1/messages":
			embedReq = &captured[i].Body
		case "/dms/dm1/messages":
			dmReq = &captured[i].Body
		}
	}
	if embedReq == nil || (*embedReq)["msg_id"] != "ref-embed" || (*embedReq)["embed"].(map[string]any)["title"] != "标题" {
		t.Fatalf("embed request = %#v", embedReq)
	}
	if dmReq == nil || (*dmReq)["content"] != "hello" {
		t.Fatalf("dm request = %#v", dmReq)
	}
}

func itoa(v int) string { return strconv.Itoa(v) }
