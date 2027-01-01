package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedServerFilesAPI(t *testing.T) {
	handler, serverID, root := newManagedModulesHandler(t)
	serverDir := filepath.Join(root, "servers", "srv")
	if err := os.MkdirAll(filepath.Join(serverDir, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverDir, "server.properties"), []byte("motd=hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverDir, "config", "plugins.yml"), []byte("enabled: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	base := "managed-servers/" + serverID + "/files"
	// 列出根目录。
	w := moduleCall(t, handler, http.MethodGet, base, "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"path":"config"`) || !strings.Contains(w.Body.String(), `"path":"server.properties"`) {
		t.Fatalf("list files: %d %s", w.Code, w.Body.String())
	}
	// 列出子目录并读取文本配置。
	w = moduleCall(t, handler, http.MethodGet, base+"?path=config", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"path":"config/plugins.yml"`) {
		t.Fatalf("list config: %d %s", w.Code, w.Body.String())
	}
	w = moduleCall(t, handler, http.MethodGet, base+"/content?path=config/plugins.yml", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "enabled: true") {
		t.Fatalf("read file: %d %s", w.Code, w.Body.String())
	}
	// 写入并回读。
	w = moduleCall(t, handler, http.MethodPut, base+"/content", "application/json", strings.NewReader(`{"path":"server.properties","content":"motd=updated\n"}`))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "motd=updated") {
		t.Fatalf("write file: %d %s", w.Code, w.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(serverDir, "server.properties")); err != nil || string(data) != "motd=updated\n" {
		t.Fatalf("persisted file = %q err=%v", data, err)
	}
	// 路径穿越、符号链接/非法扩展名与远程服务器都拒绝。
	w = moduleCall(t, handler, http.MethodGet, base+"/content?path=../outside.txt", "", nil)
	if w.Code == http.StatusOK {
		t.Fatalf("traversal read succeeded: %s", w.Body.String())
	}
	w = moduleCall(t, handler, http.MethodPut, base+"/content", "application/json", strings.NewReader(`{"path":"../outside.yml","content":"x"}`))
	if w.Code == http.StatusOK {
		t.Fatal("traversal write succeeded")
	}
	w = moduleCall(t, handler, http.MethodGet, base+"/content?path=server.jar", "", nil)
	if w.Code == http.StatusOK {
		t.Fatal("binary extension read succeeded")
	}
	// 未登录同样拒绝。
	r := httptest.NewRequest(http.MethodGet, "/api/v1/"+base, nil)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list: %d", w.Code)
	}
}
