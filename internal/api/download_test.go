package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"easybot/internal/application"
	"easybot/internal/rendering"
	"easybot/internal/runtime"
	"easybot/internal/store"
)

type downloadProbeStub struct{ status rendering.RuntimeStatus }

func (p downloadProbeStub) Probe(context.Context) rendering.RuntimeStatus { return p.status }
func (downloadProbeStub) Render(context.Context, rendering.RenderRequest) (rendering.RenderResult, error) {
	return rendering.RenderResult{}, nil
}

func TestDownloadSession(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "session.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	d := rendering.NewDownload(t.Context(), t.TempDir(), nil)
	defer d.Close()
	h := NewForListenerWithManagers(db, slog.Default(), runtime.NewLogs(10, nil), nil, nil, "", "", "", application.NewBridgeListener("", false), ManagerOptions{Download: d})
	for _, method := range []string{"GET", "POST", "DELETE"} {
		req := httptest.NewRequest(method, "/api/v1/templates/runtime/download", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s: %d", method, w.Code)
		}
		if method == "POST" {
			continue
		}
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body)
		}
	}
}

func TestBrowserDownloadRepairRejectsConfiguredSystemAndHealthyBrowsers(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "session.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	for _, status := range []rendering.RuntimeStatus{
		{Source: "configured", Executable: "custom-browser", Available: false},
		{Source: "system", Executable: "system-browser", Available: false},
		{Source: "managed", Executable: "managed-browser", Available: true},
	} {
		t.Run(status.Source+"/available="+map[bool]string{true: "yes", false: "no"}[status.Available], func(t *testing.T) {
			d := rendering.NewDownload(t.Context(), t.TempDir(), nil)
			defer d.Close()
			h := NewForListenerWithManagers(db, slog.Default(), runtime.NewLogs(10, nil), nil, nil, "", "", "", application.NewBridgeListener("", false), ManagerOptions{Download: d, Renderer: downloadProbeStub{status}})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/templates/runtime/download", bytes.NewBufferString(`{"repair":true}`))
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "repair is allowed only") {
				t.Fatalf("repair was not safely rejected: %d %s", w.Code, w.Body)
			}
		})
	}
}
