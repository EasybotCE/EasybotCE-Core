package api

import (
	"context"
	"easybot/internal/model"
	"easybot/internal/runtime"
	"easybot/internal/store"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestSocialDirectoryIsDiscoveryOnly(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	adapter, err := db.Save(context.Background(), model.Record{Kind: "adapters", Name: "a", Detail: `{"adapterType":"Onebot11","config":{}}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ObserveSocialGroup(context.Background(), model.SocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "g", Name: "群"}); err != nil {
		t.Fatal(err)
	}
	handler := New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), runtime.NewLogs(10, nil))
	request := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if auth {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	// Conversation-level preferences are gone; discovery remains readable and is
	// the source the console links into each server.
	path := "/api/v1/social/groups/" + adapter.ID + "/group/g"
	if w := request("PUT", path, `{"enabled":true,"commandsEnabled":true}`, true); w.Code != 404 {
		t.Fatalf("legacy conversation preference route still exists: %d %s", w.Code, w.Body)
	}
	w := request("GET", "/api/v1/social/groups?adapterId="+adapter.ID, "", true)
	var result struct {
		Items []model.SocialGroup `json:"items"`
		Error string              `json:"discoveryError"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Items) != 1 || result.Items[0].Name != "群" || result.Items[0].PeerType != "group" || result.Error == "" {
		t.Fatalf("saved discovery lost on unavailable runtime: %s", w.Body)
	}
	if w := request("PUT", "/api/v1/adapter/"+adapter.ID+"/enabled", `{"enabled":false}`, true); w.Code != 200 {
		t.Fatal(w.Body)
	}
	a, err := db.Get(context.Background(), "adapters", adapter.ID)
	if err != nil || a.Enabled {
		t.Fatal("startup setting not persisted")
	}
	if w := request("PUT", "/api/v1/records/adapters/"+adapter.ID, `{"name":"bypass","detail":"{}"}`, true); w.Code != 400 {
		t.Fatal("generic config bypass")
	}
	if w := request("DELETE", "/api/v1/adapter/"+adapter.ID, "", true); w.Code != 204 {
		t.Fatal(w.Body)
	}
}
