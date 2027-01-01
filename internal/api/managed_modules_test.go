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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"easybot/internal/application"
	"easybot/internal/managedserver"
	"easybot/internal/model"
	"easybot/internal/runtime"
	"easybot/internal/store"
)

func newManagedModulesHandler(t *testing.T) (http.Handler, string, string) {
	t.Helper()
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "easybot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	createTestSession(t, db)
	manager, err := managedserver.New(filepath.Join(root, "servers"), db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server, err := db.Save(context.Background(), model.Record{Kind: "servers", Name: "托管服", Enabled: true,
		Detail: `{"mode":"managed","directory":"srv","core":"paper","minecraftVersion":"1.21.4","eulaAccepted":true}`})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "servers", "srv"), 0700); err != nil {
		t.Fatal(err)
	}
	handler := NewForListenerWithManagers(db, slog.New(slog.NewTextHandler(io.Discard, nil)), runtime.NewLogs(10, nil), nil, nil, "", "", "", application.NewBridgeListener("", false), ManagerOptions{ManagedServers: manager})
	return handler, server.ID, root
}

func moduleCall(t *testing.T, handler http.Handler, method, path, contentType string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1/"+path, body)
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func multipartFile(t *testing.T, filename string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, writer.FormDataContentType()
}

func TestManagedModulesUploadToggleDelete(t *testing.T) {
	handler, serverID, root := newManagedModulesHandler(t)
	base := "managed-servers/" + serverID + "/modules/plugins"

	// 空目录返回空数组。
	if w := moduleCall(t, handler, http.MethodGet, base, "", nil); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}
	// 上传普通插件。
	body, contentType := multipartFile(t, "Demo-1.0.jar", []byte("plugin-bytes"))
	if w := moduleCall(t, handler, http.MethodPost, base, contentType, body); w.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	} else {
		var file managedserver.ModuleFile
		if err := json.Unmarshal(w.Body.Bytes(), &file); err != nil || file.Name != "Demo-1.0.jar" || !file.Enabled || file.Size != int64(len("plugin-bytes")) {
			t.Fatalf("upload response = %s err=%v", w.Body.String(), err)
		}
	}
	// 列出文件。
	w := moduleCall(t, handler, http.MethodGet, base, "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Demo-1.0.jar") {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	// 禁用 -> .disabled。
	if w = moduleCall(t, handler, http.MethodPut, base+"/Demo-1.0.jar/enabled", "application/json", strings.NewReader(`{"enabled":false}`)); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Demo-1.0.jar.disabled") {
		t.Fatalf("disable: %d %s", w.Code, w.Body.String())
	}
	// 启用 -> 恢复原名。
	if w = moduleCall(t, handler, http.MethodPut, base+"/Demo-1.0.jar.disabled/enabled", "application/json", strings.NewReader(`{"enabled":true}`)); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"Demo-1.0.jar"`) {
		t.Fatalf("enable: %d %s", w.Code, w.Body.String())
	}
	// 删除。
	if w = moduleCall(t, handler, http.MethodDelete, base+"/Demo-1.0.jar", "", nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if w = moduleCall(t, handler, http.MethodGet, base, "", nil); !strings.Contains(w.Body.String(), "[]") {
		t.Fatalf("after delete: %s", w.Body.String())
	}
	// 上传的文件必须落在该服务器 plugins 目录内。
	if _, err := os.Stat(filepath.Join(root, "servers", "srv", "plugins", "Demo-1.0.jar")); err == nil {
		t.Fatal("deleted file still present")
	}
}

func TestManagedModulesUploadValidation(t *testing.T) {
	handler, serverID, root := newManagedModulesHandler(t)
	base := "managed-servers/" + serverID + "/modules/plugins"

	// 带路径的文件名只会保留基础名，不能穿越目录。
	body, contentType := multipartFile(t, "../../evil.jar", []byte("x"))
	if w := moduleCall(t, handler, http.MethodPost, base, contentType, body); w.Code != http.StatusCreated {
		t.Fatalf("basename upload: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "servers", "srv", "plugins", "evil.jar")); err != nil {
		t.Fatalf("sanitized upload missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "servers", "evil.jar")); err == nil {
		t.Fatal("traversal escaped plugins directory")
	}
	// 扩展名不受支持。
	body, contentType = multipartFile(t, "evil.txt", []byte("x"))
	if w := moduleCall(t, handler, http.MethodPost, base, contentType, body); w.Code != http.StatusConflict {
		t.Fatalf("bad extension: %d %s", w.Code, w.Body.String())
	}
	// 删除路径参数同样拒绝穿越与未知扩展名。
	if w := moduleCall(t, handler, http.MethodDelete, base+"/..%2Fevil.jar", "", nil); w.Code == http.StatusNoContent {
		t.Fatalf("delete traversal unexpectedly succeeded")
	}
	if w := moduleCall(t, handler, http.MethodDelete, base+"/evil.txt", "", nil); w.Code == http.StatusNoContent {
		t.Fatalf("delete unknown extension unexpectedly succeeded")
	}
	// 上传路由要求 multipart；JSON 请求被中间件拒绝。
	if w := moduleCall(t, handler, http.MethodPost, base, "application/json", strings.NewReader(`{}`)); w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("json upload: %d %s", w.Code, w.Body.String())
	}
	// 未知目录类型。
	if w := moduleCall(t, handler, http.MethodGet, "managed-servers/"+serverID+"/modules/other", "", nil); w.Code != http.StatusConflict {
		t.Fatalf("unknown kind: %d %s", w.Code, w.Body.String())
	}
}

func TestManagedModulesRequireSession(t *testing.T) {
	handler, serverID, _ := newManagedModulesHandler(t)
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		r := httptest.NewRequest(method, "/api/v1/managed-servers/"+serverID+"/modules/plugins", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s without session: %d %s", method, w.Code, w.Body.String())
		}
	}
}
