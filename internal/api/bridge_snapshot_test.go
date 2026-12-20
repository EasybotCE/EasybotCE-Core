package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"easybot/internal/application"
	"easybot/internal/bridge"
	"easybot/internal/model"
	"easybot/internal/runtime"
	"easybot/internal/store"
)

func TestBridgeSnapshotHTTPContract(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/snapshot-api.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	item, err := application.NewRecords(db).Create(context.Background(), model.Record{Kind: "servers", Name: "one", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := NewForListenerWithBridge(db, logger, runtime.NewLogs(100, nil), nil, bridge.NewManager(db, logger, bridge.Callbacks{}), "", "", "", application.NewBridgeListener("127.0.0.1:31234", false))
	for _, test := range []struct {
		id   string
		auth bool
		want int
	}{{item.ID, false, 401}, {"missing", true, 404}, {item.ID, true, 200}} {
		request := httptest.NewRequest("GET", "/api/v1/servers/"+test.id+"/bridge?refresh=1", nil)
		request.Host = "untrusted.example:9999"
		if test.auth {
			request.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.want {
			t.Fatalf("%+v: %d %s", test, response.Code, response.Body.String())
		}
		if test.want != 200 {
			continue
		}
		var snapshot application.BridgeSnapshot
		if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		if snapshot.Connection.State != "offline" || snapshot.Players.Summary.Online != nil || !snapshot.Refresh || snapshot.Listener.ListenAddress != "127.0.0.1:31234" || strings.Contains(response.Body.String(), "untrusted.example") {
			t.Fatal(snapshot)
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("snapshot response must not be cached by browser")
		}
	}
}
