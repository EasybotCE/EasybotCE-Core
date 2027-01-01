package qqbot

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type qqCapturedRequest struct {
	Path string
	Body map[string]any
	Auth string
}

func TestQQMarkdownMediaCardAndUpload(t *testing.T) {
	var mu sync.Mutex
	var captured []qqCapturedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body map[string]any
		if req.Body != nil {
			_ = json.NewDecoder(req.Body).Decode(&body)
		}
		mu.Lock()
		captured = append(captured, qqCapturedRequest{Path: req.URL.Path, Body: body, Auth: req.Header.Get("Authorization")})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(req.URL.Path, "/files"):
			if strings.Contains(req.URL.Path, "/groups/") {
				_, _ = w.Write([]byte(`{"file_uuid":"fu-group","file_info":"FI-GROUP","ttl":300}`))
			} else {
				_, _ = w.Write([]byte(`{"file_uuid":"fu-user","file_info":"FI-USER","ttl":600}`))
			}
		default:
			_, _ = w.Write([]byte(`{"id":"m-ok"}`))
		}
	}))
	defer server.Close()
	r := connectedQQRuntime(server.URL)
	ctx := context.Background()

	if id, err := r.SendMarkdown(ctx, "group", "g1", "# 标题", "ref1"); err != nil || id != "m-ok" {
		t.Fatalf("send markdown #1 = %q err=%v", id, err)
	}
	if _, err := r.SendMarkdown(ctx, "group", "g1", "第二条", "ref1"); err != nil {
		t.Fatalf("send markdown #2: %v", err)
	}
	if id, err := r.SendMedia(ctx, "group", "g1", "FI-GROUP", ""); err != nil || id != "m-ok" {
		t.Fatalf("send media = %q err=%v", id, err)
	}
	card := map[string]any{"type": "tuwen", "content": map[string]any{
		"title": "标题", "description": "描述", "url": "https://example.com/a", "pic_url": "https://example.com/p.png",
	}}
	if id, err := r.SendCard(ctx, "private", "u1", card, "ref2"); err != nil || id != "m-ok" {
		t.Fatalf("send card = %q err=%v", id, err)
	}
	if _, err := r.SendMarkdown(ctx, "channel", "c1", "**hello**", "ref3"); err != nil {
		t.Fatalf("channel markdown: %v", err)
	}
	uploaded, err := r.UploadMedia(ctx, "group", "g1", 1, "https://example.com/a.png")
	if err != nil || uploaded["fileInfo"] != "FI-GROUP" || uploaded["fileUuid"] != "fu-group" || uploaded["ttl"] != 300 {
		t.Fatalf("upload group = %#v err=%v", uploaded, err)
	}
	uploaded, err = r.UploadMedia(ctx, "private", "u1", 4, "http://example.com/file.bin")
	if err != nil || uploaded["fileInfo"] != "FI-USER" || uploaded["ttl"] != 600 {
		t.Fatalf("upload private = %#v err=%v", uploaded, err)
	}
	if len(captured) != 7 {
		t.Fatalf("captured = %d: %#v", len(captured), captured)
	}
	// 1/2：群 Markdown，引用同一 msg_id 时 msg_seq 递增。
	first, second := captured[0], captured[1]
	if first.Path != "/v2/groups/g1/messages" || first.Auth != "QQBot token-value" {
		t.Fatalf("first request = %+v", first)
	}
	if first.Body["msg_type"] != float64(2) || first.Body["msg_id"] != "ref1" || first.Body["msg_seq"] != float64(1) {
		t.Fatalf("first markdown body = %#v", first.Body)
	}
	if strings.ToLower(first.Body["markdown"].(map[string]any)["content"].(string)) != "# 标题" {
		t.Fatalf("markdown content = %#v", first.Body)
	}
	if second.Body["msg_seq"] != float64(2) {
		t.Fatalf("second markdown seq = %#v", second.Body)
	}
	// 3：富媒体消息。
	media := captured[2]
	if media.Path != "/v2/groups/g1/messages" || media.Body["msg_type"] != float64(7) {
		t.Fatalf("media request = %+v", media)
	}
	if media.Body["media"].(map[string]any)["file_info"] != "FI-GROUP" {
		t.Fatalf("media body = %#v", media.Body)
	}
	if _, ok := media.Body["msg_id"]; ok {
		t.Fatalf("media without reference sent msg_id: %#v", media.Body)
	}
	// 4：私聊图文卡片。
	cardReq := captured[3]
	if cardReq.Path != "/v2/users/u1/messages" || cardReq.Body["msg_type"] != float64(8) || cardReq.Body["msg_id"] != "ref2" || cardReq.Body["msg_seq"] != float64(1) {
		t.Fatalf("card request = %+v", cardReq)
	}
	cardBody := cardReq.Body["card"].(map[string]any)
	if cardBody["type"] != "tuwen" || cardBody["content"].(map[string]any)["title"] != "标题" {
		t.Fatalf("card body = %#v", cardBody)
	}
	// 5：频道 Markdown 不带 msg_type/msg_seq。
	channelReq := captured[4]
	if channelReq.Path != "/channels/c1/messages" || channelReq.Body["msg_id"] != "ref3" || channelReq.Body["markdown"].(map[string]any)["content"] != "**hello**" {
		t.Fatalf("channel request = %+v", channelReq)
	}
	if _, ok := channelReq.Body["msg_type"]; ok {
		t.Fatalf("channel sent msg_type: %#v", channelReq.Body)
	}
	if _, ok := channelReq.Body["msg_seq"]; ok {
		t.Fatalf("channel sent msg_seq: %#v", channelReq.Body)
	}
	// 6/7：URL 上传分别为群聊与私聊，不直接发送。
	groupUpload, userUpload := captured[5], captured[6]
	if groupUpload.Path != "/v2/groups/g1/files" || groupUpload.Body["file_type"] != float64(1) || groupUpload.Body["url"] != "https://example.com/a.png" || groupUpload.Body["srv_send_msg"] != false {
		t.Fatalf("group upload = %+v", groupUpload)
	}
	if userUpload.Path != "/v2/users/u1/files" || userUpload.Body["file_type"] != float64(4) || userUpload.Body["url"] != "http://example.com/file.bin" {
		t.Fatalf("user upload = %+v", userUpload)
	}
}

func TestQQMessageValidation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"unexpected"}`))
	}))
	defer server.Close()
	r := connectedQQRuntime(server.URL)
	ctx := context.Background()
	card := map[string]any{"type": "tuwen", "content": map[string]any{
		"title": "标题", "description": "描述", "url": "https://example.com/a", "pic_url": "https://example.com/p.png",
	}}
	badCardType := map[string]any{"type": "other", "content": card["content"]}
	httpCard := map[string]any{"type": "tuwen", "content": map[string]any{
		"title": "标题", "description": "描述", "url": "http://example.com/a", "pic_url": "https://example.com/p.png",
	}}
	tests := []struct {
		name string
		run  func() error
	}{
		{"empty markdown", func() error { _, err := r.SendMarkdown(ctx, "group", "g1", "  ", ""); return err }},
		{"media to channel", func() error { _, err := r.SendMedia(ctx, "channel", "c1", "FI", ""); return err }},
		{"card bad type", func() error { _, err := r.SendCard(ctx, "group", "g1", badCardType, ""); return err }},
		{"card http url", func() error { _, err := r.SendCard(ctx, "group", "g1", httpCard, ""); return err }},
		{"card to channel", func() error { _, err := r.SendCard(ctx, "channel", "c1", card, ""); return err }},
		{"upload bad file type", func() error { _, err := r.UploadMedia(ctx, "group", "g1", 5, "https://example.com/a.png"); return err }},
		{"upload bad url", func() error { _, err := r.UploadMedia(ctx, "group", "g1", 1, "ftp://example.com/a.png"); return err }},
		{"upload to channel", func() error {
			_, err := r.UploadMedia(ctx, "channel", "c1", 1, "https://example.com/a.png")
			return err
		}},
	}
	for _, test := range tests {
		if err := test.run(); err == nil {
			t.Fatalf("%s was accepted", test.name)
		}
	}
}

func TestQQServerErrorRetriesAndTokenRefresh(t *testing.T) {
	t.Run("server error retries with same body", func(t *testing.T) {
		var mu sync.Mutex
		attempts := 0
		bodies := []map[string]any{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			mu.Lock()
			attempts++
			current := attempts
			bodies = append(bodies, body)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if current <= 2 {
				_, _ = w.Write([]byte(`{"err_code":50055001,"message":"server busy","trace_id":"trace-retry"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"ok-after-retry"}`))
		}))
		defer server.Close()
		r := connectedQQRuntime(server.URL)
		r.retryBaseDelay = time.Millisecond
		id, err := r.SendReply(context.Background(), "group", "g1", "hi", "ref-retry")
		if err != nil || id != "ok-after-retry" {
			t.Fatalf("retry result = %q err=%v", id, err)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
		for i := range bodies {
			if bodies[i]["msg_id"] != "ref-retry" || bodies[i]["msg_seq"] != float64(1) || bodies[i]["content"] != "hi" {
				t.Fatalf("retry body %d changed: %#v", i, bodies[i])
			}
		}
	})

	t.Run("server error retries exhausted", func(t *testing.T) {
		attempts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			attempts++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"err_code":50000000,"message":"internal"}`))
		}))
		defer server.Close()
		r := connectedQQRuntime(server.URL)
		r.retryBaseDelay = time.Millisecond
		_, err := r.SendReply(context.Background(), "group", "g1", "hi", "")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != "adapter_api_failed" || !apiErr.Retryable {
			t.Fatalf("exhausted error = %#v", err)
		}
		if attempts != 1+qqMaxServerRetries {
			t.Fatalf("attempts = %d, want %d", attempts, 1+qqMaxServerRetries)
		}
	})

	t.Run("expired token refreshes once", func(t *testing.T) {
		var mu sync.Mutex
		auths := []string{}
		tokenCalls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if req.URL.Path == "/token" {
				mu.Lock()
				tokenCalls++
				mu.Unlock()
				var body map[string]any
				_ = json.NewDecoder(req.Body).Decode(&body)
				if body["appId"] != "test-app" || body["clientSecret"] != "test-secret" {
					t.Errorf("token request body = %#v", body)
				}
				_, _ = w.Write([]byte(`{"access_token":"fresh-token","expires_in":"7200"}`))
				return
			}
			auth := req.Header.Get("Authorization")
			mu.Lock()
			auths = append(auths, auth)
			mu.Unlock()
			if auth == "QQBot fresh-token" {
				_, _ = w.Write([]byte(`{"id":"ok-refreshed"}`))
				return
			}
			_, _ = w.Write([]byte(`{"err_code":40011027,"message":"AccessToken无效或过期","trace_id":"trace-auth"}`))
		}))
		defer server.Close()
		r := NewQQRuntime("test", QQConfig{APIBase: server.URL, TokenURL: server.URL + "/token", AppID: "test-app", AppSecret: "test-secret", Heartbeat: 30000}, nil)
		r.mu.Lock()
		r.status.State = StateConnected
		r.token = "token-value"
		r.tokenExpiry = time.Now().Add(time.Hour)
		r.mu.Unlock()
		id, err := r.SendReply(context.Background(), "group", "g1", "hi", "")
		if err != nil || id != "ok-refreshed" {
			t.Fatalf("refresh result = %q err=%v", id, err)
		}
		if tokenCalls != 1 {
			t.Fatalf("token calls = %d, want 1", tokenCalls)
		}
		if len(auths) != 2 || auths[0] != "QQBot token-value" || auths[1] != "QQBot fresh-token" {
			t.Fatalf("authorization attempts = %v", auths)
		}
	})

	t.Run("business errors classify without retry", func(t *testing.T) {
		cases := []struct {
			body      string
			code      string
			retryable bool
		}{
			{`{"err_code":11253,"message":"应用无接口访问权限","trace_id":"trace-perm"}`, "adapter_permission_denied", false},
			{`{"err_code":40034005,"message":"回复消息msg_id已过期","trace_id":"trace-expired"}`, "adapter_api_failed", false},
			{`{"err_code":40023001,"message":"接口调用超过频率限制"}`, "adapter_rate_limited", true},
			{`{"err_code":40011035,"message":"Authorization登录态类型必须为QQBot"}`, "adapter_auth_failed", false},
		}
		for _, test := range cases {
			attempts := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				attempts++
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.body))
			}))
			r := connectedQQRuntime(server.URL)
			r.retryBaseDelay = time.Millisecond
			// 避免 429 后把 retryAt 写入影响后续；每次新建 runtime 即可。
			_, err := r.SendReply(context.Background(), "group", "g1", "hi", "")
			server.Close()
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Code != test.code || apiErr.Retryable != test.retryable {
				t.Fatalf("body %s: err=%#v", test.body, err)
			}
			if attempts != 1 {
				t.Fatalf("body %s retried %d times", test.body, attempts)
			}
		}
	})
}
