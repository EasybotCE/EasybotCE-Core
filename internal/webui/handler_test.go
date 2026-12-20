package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUIAndAPIServeHistoryRoutes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("frontend"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("script"), 0600); err != nil {
		t.Fatal(err)
	}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	handler := NewWithDirectory(api, dir)
	for _, test := range []struct {
		path, accept string
		status       int
		body         string
	}{
		{"/", "text/html", 200, "frontend"}, {"/servers/a/commands", "text/html", 200, "frontend"},
		{"/assets/app.js", "*/*", 200, "script"}, {"/missing.js", "*/*", 404, "404 page not found"},
		{"/api/v1/health", "text/html", 401, ""},
	} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest("GET", test.path, nil)
		request.Header.Set("Accept", test.accept)
		handler.ServeHTTP(response, request)
		if response.Code != test.status {
			t.Fatalf("%s = %d, want %d", test.path, response.Code, test.status)
		}
		if test.body != "" && !strings.Contains(response.Body.String(), test.body) {
			t.Fatalf("%s body = %q", test.path, response.Body.String())
		}
	}
}

func TestMissingAssetsDoNotServeWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("index.html", []byte("must not be served"), 0600); err != nil {
		t.Fatal(err)
	}
	handler := NewWithDirectory(http.NotFoundHandler(), "")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", "/", nil))
	if response.Code != 503 {
		t.Fatalf("status=%d", response.Code)
	}
}
