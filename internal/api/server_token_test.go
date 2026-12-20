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

	"easybot/internal/runtime"
	"easybot/internal/store"
)

// storedServerToken 读取存储态服务器令牌，用于核对公开端点返回的是同一把密钥。
func storedServerToken(t *testing.T, db *store.Store, id string) string {
	t.Helper()
	record, err := db.Get(context.Background(), "servers", id)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := json.Unmarshal([]byte(record.Detail), &values); err != nil {
		t.Fatalf("stored detail invalid: %s", record.Detail)
	}
	token, _ := values["token"].(string)
	if token == "" {
		t.Fatalf("stored server has no token: %s", record.Detail)
	}
	return token
}

func TestServerTokenEndpointIsPerServerAndReadable(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "EasybotCE.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	handler := New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), runtime.NewLogs(20, nil))

	create := func(name, address string) string {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/records", strings.NewReader(`{"kind":"servers","name":"`+name+`","detail":"{\"address\":\"`+address+`\"}","enabled":true}`))
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusCreated {
			t.Fatalf("create %s returned %d: %s", name, response.Code, response.Body.String())
		}
		var created struct {
			ID     string `json:"id"`
			Detail string `json:"detail"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil || created.ID == "" {
			t.Fatalf("create %s response = %s", name, response.Body.String())
		}
		// 创建响应不得回显令牌。
		if strings.Contains(created.Detail, `"token"`) {
			t.Fatalf("create response leaked token: %s", created.Detail)
		}
		return created.ID
	}
	first, second := create("survival", "mc.example.com:25565"), create("creative", "creative.example.com:25566")

	readToken := func(id string) string {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/servers/"+id+"/token", nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("token %s returned %d: %s", id, response.Code, response.Body.String())
		}
		if cache := response.Header().Get("Cache-Control"); cache != "no-store" {
			t.Fatalf("token response cache = %q, want no-store", cache)
		}
		var result struct {
			ServerID string `json:"serverId"`
			Token    string `json:"token"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.ServerID != id || result.Token == "" {
			t.Fatalf("token %s response = %s", id, response.Body.String())
		}
		return result.Token
	}
	firstToken, secondToken := readToken(first), readToken(second)
	if len(firstToken) != 48 || len(secondToken) != 48 || firstToken == secondToken {
		t.Fatalf("每台服务器应各自生成令牌: %q %q", firstToken, secondToken)
	}
	if firstToken != storedServerToken(t, db, first) || secondToken != storedServerToken(t, db, second) {
		t.Fatal("token endpoint does not return the stored server token")
	}
	if again := readToken(first); again != firstToken {
		t.Fatalf("重复查看轮换了令牌: %q != %q", again, firstToken)
	}

	// 列表与详情不得回显令牌，改由令牌端点提供。
	for _, path := range []string{"/api/v1/servers", "/api/v1/servers/" + first, "/api/v1/records?kind=servers"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", path, response.Code, response.Body.String())
		}
		if body := response.Body.String(); strings.Contains(body, firstToken) || strings.Contains(body, `"token"`) {
			t.Fatalf("%s leaked token: %s", path, body)
		}
	}

	// 未认证请求必须被拒绝。
	request := httptest.NewRequest(http.MethodGet, "/api/v1/servers/"+first+"/token", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated token request returned %d", response.Code)
	}
	// 不存在的服务器返回 404。
	request = httptest.NewRequest(http.MethodGet, "/api/v1/servers/missing/token", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("missing server token returned %d: %s", response.Code, response.Body.String())
	}
}