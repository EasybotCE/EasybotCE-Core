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

	"easybot/internal/adapter/types"
	"easybot/internal/application"
	"easybot/internal/bridge"
	"easybot/internal/model"
	"easybot/internal/runtime"
	"easybot/internal/store"
)

func TestServerScopeAPIContract(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(t.TempDir() + "/server-api.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bridges := bridge.NewManager(db, logger, bridge.Callbacks{})
	handler := NewForListenerWithRuntimes(db, logger, runtime.NewLogs(100, nil), nil, bridges, "", "", "")
	invoke := func(method, path string, body any, want int, auth bool) *httptest.ResponseRecorder {
		t.Helper()
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, path, strings.NewReader(string(encoded)))
		r.Header.Set("Content-Type", "application/json")
		if auth {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	records := application.NewRecords(db)
	saveServer := func(name string) model.Record {
		t.Helper()
		item, err := records.Create(ctx, model.Record{Kind: "servers", Name: name, Detail: `{}`, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	one, two := saveServer("one"), saveServer("two")
	adapter, err := db.Save(ctx, model.Record{Kind: "adapters", Name: "adapter", Detail: `{}`, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: adapter.ID, PeerType: "group", PeerID: "shared", Name: "共享群"}); err != nil {
		t.Fatal(err)
	}
	base1, base2 := "/api/v1/servers/"+one.ID, "/api/v1/servers/"+two.ID

	invoke("GET", base1, nil, 401, false)
	t.Run("legacy command migration", func(t *testing.T) {
		path := "/api/v1/commands/unassigned"
		legacy, err := db.Save(ctx, model.Record{Kind: "commands", Name: "ping", Detail: `{"keyword":"ping","reply":"pong"}`, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		assign := path + "/" + legacy.ID + "/assign"
		body := map[string]string{"serverId": one.ID}
		invoke("POST", assign, body, 401, false)
		invoke("POST", assign, body, 400, true)
		if !strings.Contains(invoke("GET", path+"?serverId="+one.ID+"&limit=10", nil, 200, true).Body.String(), "reason") {
			t.Fatal("missing migration reason")
		}
		body["detail"] = `{"keyword":"ping","reply":"pong","match":"exact","permission":"admin","perMinute":30}`
		invoke("POST", assign, map[string]string{"serverId": "missing"}, 404, true)
		var got model.Record
		if err = json.Unmarshal(invoke("POST", assign, body, 200, true).Body.Bytes(), &got); err != nil || got.Enabled || got.ServerID != one.ID || got.Detail != body["detail"] || got.ID != legacy.ID {
			t.Fatal(got, err)
		}
		invoke("DELETE", path+"/"+legacy.ID, map[string]bool{"confirm": true}, 404, true)
		if err = db.Delete(ctx, "commands", legacy.ID); err != nil {
			t.Fatal(err)
		}
		for _, discard := range []bool{true, false} {
			item, err := db.Save(ctx, model.Record{Kind: "commands", Name: "ping", Detail: body["detail"]})
			if err != nil {
				t.Fatal(err)
			}
			if discard {
				invoke("DELETE", path+"/"+item.ID, map[string]bool{}, 400, true)
				invoke("DELETE", path+"/"+item.ID, map[string]bool{"confirm": true}, 204, true)
				log, err := db.History(ctx, "legacy-command", "", item.ID)
				if err != nil || len(log) != 1 {
					t.Fatal(log, err)
				}
			} else {
				invoke("POST", path+"/"+item.ID+"/assign", map[string]string{"serverId": one.ID}, 200, true)
				if err = db.Delete(ctx, "commands", item.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
		if rows, err := db.ListUnassignedCommands(ctx); err != nil || len(rows) != 0 {
			t.Fatal(rows, err)
		}
	})
	t.Run("preview checks identity ownership and target links", func(t *testing.T) {
		identity, err := db.Save(ctx, model.Record{Kind: "command-identities", ServerID: one.ID, Name: "ops", Detail: "{}"})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Delete(ctx, identity.Kind, identity.ID)
		detail := `{"keyword":"status","reply":"ok","match":"exact","permission":"custom","perMinute":1,"identityId":"` + identity.ID + `","conversations":[{"adapterId":"` + adapter.ID + `","peerType":"private","peerId":"x"}]}`
		for range 2 {
			cmd, err := db.Save(ctx, model.Record{Kind: "commands", Name: "old", Detail: detail})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Delete(ctx, cmd.Kind, cmd.ID)
		}
		check := func(sid, want string) {
			t.Helper()
			path := "/api/v1/commands/unassigned?serverId=" + sid + "&limit=21"
			var rows []struct {
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal(invoke("GET", path, nil, 200, true).Body.Bytes(), &rows); err != nil || len(rows) != 2 {
				t.Fatal(rows, err)
			}
			for _, row := range rows {
				if row.Reason != want {
					t.Fatal(row.Reason, want)
				}
			}
		}
		for _, sid := range []string{one.ID, two.ID} {
			check(sid, "请重新选择当前服务器已关联的会话")
			if err := db.SetServerPrivateAccount(ctx, sid, adapter.ID, "x", true); err != nil {
				t.Fatal(err)
			}
			defer db.SetServerSocialGroup(ctx, sid, model.ServerSocialGroup{AdapterID: adapter.ID, PeerType: "private", PeerID: "x"})
		}
		check(one.ID, "")
		check(two.ID, "命令身份不属于当前服务器")
	})
	t.Run("preview matches validation across a full page of repeated commands", func(t *testing.T) {
		details := []string{
			`{"keyword":"hi.*","reply":"ok","match":"regex","permission":"admin","perMinute":1}`,
			`{"keyword":"[","reply":"ok","match":"regex","permission":"admin","perMinute":1}`,
			`{"schemaVersion":1}`,
			`{`,
		}
		for i := range 21 {
			cmd, err := db.Save(ctx, model.Record{Kind: "commands", Name: "old", Detail: details[i%len(details)]})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Delete(ctx, cmd.Kind, cmd.ID)
		}
		var rows []struct {
			Detail string `json:"detail"`
			Reason string `json:"reason"`
		}
		path := "/api/v1/commands/unassigned?serverId=" + one.ID + "&limit=21"
		if err := json.Unmarshal(invoke("GET", path, nil, 200, true).Body.Bytes(), &rows); err != nil || len(rows) != 21 {
			t.Fatal(len(rows), err)
		}
		for _, row := range rows {
			want := ""
			if err := records.ValidateServerCommand(ctx, one.ID, row.Detail); err != nil {
				want = err.Error()
			}
			if row.Reason != want {
				t.Fatalf("%s: got %q, want %q", row.Detail, row.Reason, want)
			}
		}
	})
	var views []serverView
	w := invoke("GET", "/api/v1/servers", nil, 200, true)
	if err = json.Unmarshal(w.Body.Bytes(), &views); err != nil || len(views) != 2 {
		t.Fatal(views, err)
	}
	for _, view := range views {
		if view.Bridge.ServerID != view.ID || view.Bridge.State != "offline" {
			t.Fatal(view)
		}
	}
	invoke("PUT", base1, map[string]any{"id": two.ID, "name": "renamed", "detail": `{}`, "enabled": true}, 200, true)
	if other, err := db.Get(ctx, "servers", two.ID); err != nil || other.Name != "two" {
		t.Fatal(other, err)
	}

	command := model.Record{Name: "hi", Kind: "commands", ServerID: two.ID, Detail: `{"keyword":"hi","prefix":"/","match":"exact","permission":"all","reply":"hello","perMinute":30}`, Enabled: true}
	w = invoke("POST", base1+"/commands", command, 201, true)
	var c1 model.Record
	if err = json.Unmarshal(w.Body.Bytes(), &c1); err != nil || c1.ServerID != one.ID {
		t.Fatal(c1, err)
	}
	w = invoke("POST", base2+"/commands", command, 201, true)
	var c2 model.Record
	if err = json.Unmarshal(w.Body.Bytes(), &c2); err != nil {
		t.Fatal(err)
	}
	// A POST carrying an existing ID must create a fresh record, never steal it.
	forged := command
	forged.ID, forged.Name = c1.ID, "fresh-only"
	w = invoke("POST", base2+"/commands", forged, 201, true)
	var fresh model.Record
	if err = json.Unmarshal(w.Body.Bytes(), &fresh); err != nil || fresh.ID == c1.ID || fresh.ServerID != two.ID {
		t.Fatal(fresh, err)
	}
	if original, err := db.Get(ctx, "commands", c1.ID); err != nil || original.ServerID != one.ID || original.Name != c1.Name {
		t.Fatal("POST changed another server's command", original, err)
	}
	invoke("DELETE", base2+"/commands/"+fresh.ID, nil, 204, true)
	for _, base := range []string{base1, base2} {
		var list []model.Record
		w = invoke("GET", base+"/commands", nil, 200, true)
		if err = json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
	}
	invoke("GET", base2+"/commands/"+c1.ID, nil, 404, true)
	invoke("PUT", base2+"/commands/"+c1.ID, command, 400, true)
	invoke("DELETE", base2+"/commands/"+c1.ID, nil, 404, true)

	identity := model.Record{Name: "identity", Detail: `{"members":[{"adapterId":"` + adapter.ID + `","platform":"qq","userId":"u"}]}`, Enabled: true}
	w = invoke("POST", base1+"/records/command-identities", identity, 201, true)
	var role model.Record
	if err = json.Unmarshal(w.Body.Bytes(), &role); err != nil || role.ServerID != one.ID {
		t.Fatal(role, err)
	}
	invoke("GET", base1+"/records/command-identities/"+role.ID, nil, 200, true)
	invoke("GET", base2+"/records/command-identities/"+role.ID, nil, 404, true)
	invoke("DELETE", base2+"/records/command-identities/"+role.ID, nil, 404, true)
	invoke("DELETE", base1+"/records/command-identities/"+role.ID, nil, 204, true)
	invoke("GET", base1+"/records/command-identities/"+role.ID, nil, 404, true)

	treeIdentity := model.Record{Name: "组合身份", Detail: `{"rule":{"type":"all","children":[{"type":"member","adapterId":"` + adapter.ID + `","platform":"qq","userId":"u"},{"type":"bound"}]}}`, Enabled: true}
	w = invoke("POST", base1+"/records/command-identities", treeIdentity, 201, true)
	var treeRole model.Record
	if err = json.Unmarshal(w.Body.Bytes(), &treeRole); err != nil || treeRole.ServerID != one.ID || treeRole.Detail != treeIdentity.Detail {
		t.Fatal(treeRole, err)
	}
	invoke("GET", base1+"/records/command-identities/"+treeRole.ID, nil, 200, true)
	invoke("GET", base2+"/records/command-identities/"+treeRole.ID, nil, 404, true)
	invoke("DELETE", base2+"/records/command-identities/"+treeRole.ID, nil, 404, true)
	invalidTree := model.Record{Name: "空逻辑组", Detail: `{"rule":{"type":"none","children":[]}}`, Enabled: true}
	invoke("POST", base1+"/records/command-identities", invalidTree, 400, true)
	invoke("DELETE", base1+"/records/command-identities/"+treeRole.ID, nil, 204, true)

	groupPath := "/groups/" + adapter.ID + "/group/shared"
	link := model.ServerSocialGroup{Linked: true, Enabled: true, CommandsEnabled: true, AllowedCommands: []string{c1.ID}}
	invoke("PUT", base1+groupPath, link, 200, true)
	link.AllowedCommands = []string{c2.ID}
	invoke("PUT", base2+groupPath, link, 200, true)
	link.CommandsEnabled = false
	invoke("PUT", base2+groupPath, link, 200, true)
	link.AllowedCommands = []string{c1.ID}
	invoke("PUT", base2+groupPath, link, 400, true)
	peer, err := db.ServerSocialGroup(ctx, two.ID, adapter.ID, "group", "shared")
	if err != nil || len(peer.AllowedCommands) != 1 || peer.AllowedCommands[0] != c2.ID || peer.CommandsEnabled {
		t.Fatal(peer, err)
	}
	var linkedViews []serverView
	if err = json.Unmarshal(invoke("GET", "/api/v1/servers", nil, 200, true).Body.Bytes(), &linkedViews); err != nil {
		t.Fatal(err)
	}
	for _, view := range linkedViews {
		if (view.ID == one.ID || view.ID == two.ID) && view.GroupCount != 1 {
			t.Fatalf("server group count: %#v", view)
		}
	}

	event := types.Event{ServerID: two.ID, AdapterID: adapter.ID, Platform: "qq", Type: "message", MessageType: "group", PeerID: "shared", SenderID: "u", Content: "/hi"}
	w = invoke("POST", base1+"/commands/"+c1.ID+"/simulate", event, 200, true)
	var decision application.CommandDecision
	if err = json.Unmarshal(w.Body.Bytes(), &decision); err != nil || !decision.Allowed {
		t.Fatal(decision, err)
	}
	invoke("POST", base2+"/commands/"+c1.ID+"/simulate", event, 400, true)
	invoke("POST", base2+"/commands/diagnose", map[string]any{"event": event}, 200, true)
	invoke("POST", base1+"/commands/validate", map[string]any{"detail": command.Detail}, 200, true)

	privatePath := "/private-accounts/" + adapter.ID + "/private-u"
	invoke("PUT", base1+privatePath, map[string]bool{"enabled": true}, 200, true)
	invoke("PUT", base2+privatePath, map[string]bool{"enabled": true}, 200, true)
	w = invoke("GET", base1+"/groups", nil, 200, true)
	if !strings.Contains(w.Body.String(), "private-u") {
		t.Fatal(w.Body.String())
	}

	invoke("PUT", base1+"/bindings/settings", map[string]int{"maxPlayersPerAccount": 1}, 200, true)
	w = invoke("GET", base2+"/bindings/settings", nil, 200, true)
	if !strings.Contains(w.Body.String(), `"maxPlayersPerAccount":2`) {
		t.Fatal(w.Body.String())
	}
	var challenges [2]model.BindingChallenge
	for i, base := range []string{base1, base2} {
		w = invoke("POST", base+"/bindings/challenges", map[string]string{"playerUuid": "shared-player"}, 201, true)
		if err = json.Unmarshal(w.Body.Bytes(), &challenges[i]); err != nil {
			t.Fatal(err)
		}
	}
	confirm := map[string]string{"code": challenges[0].Code, "platformType": "qq", "accountId": "account"}
	invoke("POST", base2+"/bindings/confirm", confirm, 400, true)
	w = invoke("POST", base1+"/bindings/confirm", confirm, 201, true)
	var b1 model.Binding
	if err = json.Unmarshal(w.Body.Bytes(), &b1); err != nil || b1.ServerID != one.ID {
		t.Fatal(b1, err)
	}
	confirm["code"] = challenges[1].Code
	invoke("POST", base2+"/bindings/confirm", confirm, 201, true)
	invoke("DELETE", base2+"/bindings/"+b1.ID, nil, 404, true)
	invoke("DELETE", base1+"/bindings/"+b1.ID, nil, 204, true)
	for _, base := range []string{base1, base2} {
		var rows []map[string]any
		w = invoke("GET", base+"/bindings/audit", nil, 200, true)
		if err = json.Unmarshal(w.Body.Bytes(), &rows); err != nil || len(rows) == 0 {
			t.Fatal(rows, err)
		}
		for _, row := range rows {
			if row["serverId"] != strings.TrimPrefix(base, "/api/v1/servers/") {
				t.Fatal(row)
			}
		}
	}
}

func TestServerScopeMissingAndLegacyRoutes(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/missing.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestSession(t, db)
	handler := New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), runtime.NewLogs(10, nil))
	for _, path := range []string{"", "/commands", "/records/command-identities", "/groups", "/bindings", "/bindings/audit", "/bindings/settings", "/commands/audit"} {
		r := httptest.NewRequest("GET", "/api/v1/servers/missing"+path, nil)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 404 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	for _, entry := range []struct{ method, path string }{
		{"GET", "/api/v1/records?kind=commands"}, {"GET", "/api/v1/records?kind=command-identities"},
		{"GET", "/api/v1/commands/audit"}, {"POST", "/api/v1/commands/old/simulate"},
		{"GET", "/api/v1/bindings"}, {"GET", "/api/v1/bindings/audit"},
		{"GET", "/api/v1/bindings/settings"}, {"PUT", "/api/v1/bindings/settings"},
	} {
		r := httptest.NewRequest(entry.method, entry.path, strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 410 {
			t.Fatalf("%s %s: %d %s", entry.method, entry.path, w.Code, w.Body.String())
		}
	}
}
