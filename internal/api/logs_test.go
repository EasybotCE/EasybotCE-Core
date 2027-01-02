package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"easybot/internal/runtime"
	"easybot/internal/store"
)

func newLogTestHandler(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	createTestSession(t, db)
	now := time.Now().UTC()
	entries := []runtime.LogEntry{
		{ID: "log-info", Time: now.Add(-3 * time.Minute), Level: "info", Source: "bridge", Message: "info entry", RequestID: "r1"},
		{ID: "log-warn", Time: now.Add(-2 * time.Minute), Level: "warn", Source: "api", Message: "warn entry", RequestID: "r2"},
		{ID: "log-error", Time: now.Add(-1 * time.Minute), Level: "error", Source: "bridge", Message: "error entry, with \"quotes\"", RequestID: "r3"},
	}
	for _, entry := range entries {
		if err := db.WriteLog(context.Background(), entry); err != nil {
			t.Fatal(err)
		}
	}
	handler := New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), runtime.NewLogs(20, nil))
	return handler, db
}

func logRequest(t *testing.T, handler http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestLogsMultiLevelFilter(t *testing.T) {
	handler, _ := newLogTestHandler(t)
	w := logRequest(t, handler, "/api/v1/logs?level=warn,error")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var page struct {
		Items  []runtime.LogEntry `json:"items"`
		Total  int                `json:"total"`
		Limit  int                `json:"limit"`
		Offset int                `json:"offset"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("multi-level page = %+v", page)
	}
	if page.Items[0].Level != "error" || page.Items[1].Level != "warn" {
		t.Fatalf("multi-level items = %+v", page.Items)
	}
	// 单个 level 继续兼容。
	w = logRequest(t, handler, "/api/v1/logs?level=info")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":"log-info"`) || strings.Contains(w.Body.String(), `"id":"log-warn"`) {
		t.Fatalf("single level: %d %s", w.Code, w.Body.String())
	}
	// 非法级别返回 400。
	w = logRequest(t, handler, "/api/v1/logs?level=warn,bogus")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "level must be") {
		t.Fatalf("invalid level: %d %s", w.Code, w.Body.String())
	}
}

// TestLogsStreamSSE 验证实时日志 SSE 仅推送匹配筛选条件的新增条目。
func TestLogsStreamSSE(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "logs-stream.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	logs := runtime.NewLogs(100, nil)
	handler := New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), logs)
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/logs/stream?level=warn", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(w, req)
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	logs.New("bridge").Log(context.Background(), slog.LevelWarn, "stream event", "server_id", "srv1")
	logs.New("bridge").Log(context.Background(), slog.LevelInfo, "filtered info event")
	time.Sleep(2200 * time.Millisecond)
	cancel()
	<-done
	body := w.Body.String()
	if !strings.Contains(body, "stream event") || !strings.Contains(body, `"level":"warn"`) {
		t.Fatalf("SSE body missing warn event: %q", body)
	}
	if strings.Count(body, "id: ") != 1 || strings.Count(body, "data: ") != 1 {
		t.Fatalf("expected one resumable event, got %q", body)
	}
	if strings.Contains(body, "filtered info event") {
		t.Fatalf("SSE body leaked filtered event: %q", body)
	}
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("content type = %q", w.Header().Get("Content-Type"))
	}
}

func TestLogsExportCSV(t *testing.T) {
	handler, _ := newLogTestHandler(t)
	w := logRequest(t, handler, "/api/v1/logs/export?level=warn,error")
	if w.Code != http.StatusOK {
		t.Fatalf("export status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("content type = %q", w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), ".csv") {
		t.Fatalf("content disposition = %q", w.Header().Get("Content-Disposition"))
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "\ufeff") {
		t.Fatal("CSV missing UTF-8 BOM")
	}
	lines := strings.Split(strings.TrimSpace(strings.TrimPrefix(body, "\ufeff")), "\n")
	if len(lines) != 3 {
		t.Fatalf("csv lines = %d: %q", len(lines), body)
	}
	if lines[0] != "time,level,source,requestId,message" {
		t.Fatalf("csv header = %q", lines[0])
	}
	if !strings.Contains(lines[1], `"error entry, with ""quotes"""`) || !strings.Contains(lines[1], ",error,bridge,r3,") {
		t.Fatalf("csv first row = %q", lines[1])
	}
	if !strings.Contains(lines[2], ",warn,api,r2,") {
		t.Fatalf("csv second row = %q", lines[2])
	}
	// 非法级别导出返回 400 且不返回 CSV。
	w = logRequest(t, handler, "/api/v1/logs/export?level=nope")
	if w.Code != http.StatusBadRequest || strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("invalid export = %d %q", w.Code, w.Header().Get("Content-Type"))
	}
}

func TestLogCursorHandlesReconnectAndLongSessions(t *testing.T) {
	entries := make([]runtime.LogEntry, 0, 500)
	last := ""
	for i := 1; i <= 4500; i++ {
		entries = append(entries, runtime.LogEntry{})
		copy(entries[1:], entries)
		entries[0] = runtime.LogEntry{ID: strconv.Itoa(i)}
		if len(entries) > 500 {
			entries = entries[:500]
		}
		fresh := newerLogEntries(entries, last)
		if len(fresh) != 1 || fresh[0].ID != entries[0].ID {
			t.Fatalf("replay at %d: %d", i, len(fresh))
		}
		last = entries[0].ID
	}
	if got := newerLogEntries(entries, "4498"); len(got) != 2 || got[1].ID != "4499" {
		t.Fatalf("resume: %v", got)
	}
	if got := newerLogEntries(entries, last); len(got) != 0 {
		t.Fatal("idle poll repeated a frame")
	}
	if got := newerLogEntries(entries, "expired"); len(got) != 500 {
		t.Fatal("expired cursor did not replay the available window")
	}
}
