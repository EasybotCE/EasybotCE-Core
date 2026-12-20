package api

import (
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

func TestServerConsoleEndpointGuardsAndErrors(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "EasybotCE.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	handler := New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), runtime.NewLogs(20, nil))

	create := httptest.NewRequest(http.MethodPost, "/api/v1/records", strings.NewReader(`{"kind":"servers","name":"console","detail":"{}","enabled":true}`))
	create.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
	create.Header.Set("Content-Type", "application/json")
	created := httptest.NewRecorder()
	handler.ServeHTTP(created, create)
	if created.Code != http.StatusCreated {
		t.Fatalf("create returned %d: %s", created.Code, created.Body.String())
	}
	var record struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &record); err != nil || record.ID == "" {
		t.Fatalf("create response = %s", created.Body.String())
	}

	console := func(serverID, body string, authenticated bool) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/servers/"+serverID+"/console", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		if authenticated {
			request.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	if response := console(record.ID, `{"command":"list"}`, false); response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated console returned %d", response.Code)
	}
	// 空指令在调用插件前就被拒绝。
	if response := console(record.ID, `{"command":"   "}`, true); response.Code != http.StatusBadRequest {
		t.Fatalf("empty command returned %d: %s", response.Code, response.Body.String())
	}
	// 该测试实例没有 Bridge 运行时，必须明确返回 503 而不是假装成功。
	if response := console(record.ID, `{"command":"list"}`, true); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("console without bridge runtime returned %d: %s", response.Code, response.Body.String())
	}
	if response := console("missing", `{"command":"list"}`, true); response.Code != http.StatusNotFound {
		t.Fatalf("missing server returned %d: %s", response.Code, response.Body.String())
	}
}
