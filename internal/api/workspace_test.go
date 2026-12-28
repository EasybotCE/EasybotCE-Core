package api

import (
	"context"
	"easybot/internal/model"
	"easybot/internal/runtime"
	"easybot/internal/store"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkspaceThreeServers(t *testing.T) {
	ctx := context.Background()
	db, e := store.Open(t.TempDir() + "/workspace.db")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	createTestSession(t, db)
	api := New(db, slog.Default(), runtime.NewLogs(100, nil))
	call := func(method, path string, data any, status int) string {
		t.Helper()
		b, _ := json.Marshal(data)
		req := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(string(b)))
		req.Header.Set("Content-Type", "application/json")
		if status != 401 {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "test-session"})
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	for _, path := range []string{"routes/events", "gateway/captures", "gateway/sessions", "routes/topology", "directory/players", "chats", "routes", "servers/test/access", "chats/a/g/policy"} {
		call("GET", path, nil, 401)
	}
	call("GET", "sync", nil, 404)
	var topo topology
	if err := json.Unmarshal([]byte(call("GET", "routes/topology", nil, 200)), &topo); err != nil {
		t.Fatal(err)
	}
	call("POST", "routes/validate", topo, 200)
	call("POST", "routes/apply", topo, 200)
	call("POST", "routes/apply", topo, 409)
	save := func(kind string) string {
		v, e := db.Save(ctx, model.Record{Kind: kind, Name: kind, Detail: "{}", Enabled: true})
		if e != nil {
			t.Fatal(e)
		}
		return v.ID
	}
	a := save("adapters")
	for _, g := range []string{"main", "secondary"} {
		if e = db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: a, PeerType: "group", PeerID: g, Name: g}); e != nil {
			t.Fatal(e)
		}
	}
	servers := []string{save("servers"), save("servers"), save("servers")}
	path := "servers/" + servers[0] + "/access"
	ban := model.Access{Entries: []model.AccessEntry{{Identity: "name:Steve"}}}
	for _, state := range []string{"offline", "unchanged"} {
		if raw := call("PUT", path, ban, 200); !strings.Contains(raw, `"state":"`+state+`"`) || !strings.Contains(raw, `"identity":"name:steve"`) {
			t.Fatal(raw)
		}
	}
	for i, sid := range servers {
		base := "servers/" + sid + "/"
		call("PUT", base+"bindings/settings", map[string]any{"maxPlayersPerAccount": i + 1, "requireBinding": i == 0, "maxAttempts": i + 1, "lifetimeSeconds": 120 + i*60, "kickMessage": "#code"}, 200)
		call("PUT", base+"bindings/settings", map[string]int{"maxAttempts": 0}, 400)
		p, e := db.BindingPolicy(ctx, sid)
		if e != nil || p.Require != (i == 0) || p.Attempts != i+1 || p.Lifetime != 120+i*60 {
			t.Fatal(e, p)
		}
		var ch model.BindingChallenge
		if e = json.Unmarshal([]byte(call("POST", base+"bindings/challenges", map[string]string{"playerUuid": "name:alex"}, 201)), &ch); e != nil {
			t.Fatal(e)
		}
		call("POST", base+"bindings/confirm", map[string]string{"code": ch.Code, "accountId": "123", "platformType": "OneBot11"}, 201)
		if i < 2 {
			payload := map[string]any{"serverId": sid, "adapterId": a, "groupId": "main", "direction": []string{"both", "social2mc"}[i], "enabled": true}
			call("POST", "routes", payload, 400)
			payload["link"] = true
			call("POST", "routes", payload, 200)
			call("POST", "routes", payload, 400)
			link, e := db.ServerSocialGroup(ctx, sid, a, "group", "main")
			if e != nil || link.CommandsEnabled || !link.Enabled {
				t.Fatal(link, e)
			}
		} else {
			call("PUT", base+"groups/"+a+"/group/main", map[string]bool{"enabled": true, "linked": true, "commandsEnabled": true}, 200)
		}
		if e = db.Observe(ctx, model.Observation{ServerID: sid, Name: "Steve", Identity: "bc7d605d-904d-48c9-8c2a-d2b736234e26"}); e != nil {
			t.Fatal(e)
		}
	}
	for path, want := range map[string]int{"players": 4, "accounts": 1, "bindings": 3, "players?bound=false": 1, "players?q=alex": 3, "players?serverId=" + servers[1]: 2} {
		var page struct{ Total int }
		if e = json.Unmarshal([]byte(call("GET", "directory/"+path, nil, 200)), &page); e != nil || page.Total != want {
			t.Fatal(path, page, e)
		}
	}
	for i, uid := range []string{"47169270-bf59-4c93-9809-e547d68b3b49", "61288f88-412c-483f-a835-4c13bfcbbee3"} {
		if e = db.Observe(ctx, model.Observation{ServerID: servers[0], Name: "Alex", Identity: uid}); e != nil {
			t.Fatal(e)
		}
		var page struct{ Total int }
		if e = json.Unmarshal([]byte(call("GET", "directory/players?q=alex", nil, 200)), &page); e != nil || page.Total != []int{3, 5}[i] {
			t.Fatalf("ambiguous name merged: %v %v", page, e)
		}
	}
	base := "servers/" + servers[2] + "/"
	detail := map[string]any{"keyword": "hi", "match": "exact", "permission": "all", "reply": "hello", "perMinute": 30, "conversations": []map[string]string{{"adapterId": a, "peerType": "group", "peerId": "secondary"}}}
	b, _ := json.Marshal(detail)
	call("POST", base+"commands/validate", map[string]string{"detail": string(b)}, 400)
	b = []byte(strings.Replace(string(b), "secondary", "main", 1))
	call("POST", base+"commands/validate", map[string]string{"detail": string(b)}, 200)
	result := call("POST", base+"commands/simulate", map[string]any{"detail": string(b), "enabled": true, "event": map[string]string{"type": "message", "content": "hi", "senderId": "123", "adapterId": a, "messageType": "group", "peerId": "main", "platform": "qq"}}, 200)
	if !strings.Contains(result, "\"allowed\":true") {
		t.Fatal(result)
	}
	cmd, e := db.Save(ctx, model.Record{Kind: "commands", ServerID: servers[2], Name: "existing", Detail: string(b), Enabled: true})
	if e != nil {
		t.Fatal(e)
	}
	call("PUT", base+"groups/"+a+"/group/main", map[string]any{"enabled": true, "linked": true, "commandsEnabled": true, "allowedCommands": []string{cmd.ID}}, 200)
	draft := map[string]any{"draftId": cmd.ID, "detail": string(b), "enabled": true, "event": map[string]string{"type": "message", "content": "hi", "senderId": "123", "adapterId": a, "messageType": "group", "peerId": "main", "platform": "qq"}}
	if out := call("POST", base+"commands/simulate", draft, 200); !strings.Contains(out, `"allowed":true`) {
		t.Fatal(out)
	}
	call("POST", "servers/"+servers[1]+"/commands/simulate", draft, 400)
	if out := call("GET", "servers/"+servers[0]+"/groups", nil, 200); !strings.Contains(out, "relayIds") {
		t.Fatal(out)
	}
	call("PUT", "servers/"+servers[0]+"/groups/"+a+"/group/main", map[string]bool{"linked": false}, 200)
	if out := call("GET", "routes", nil, 200); strings.Count(out, "\"state\":\"invalid\"") != 1 {
		t.Fatal(out)
	}
	if out := call("GET", "directory/bindings", nil, 200); strings.Count(out, "\"platformType\":\"qq\"") != 3 {
		t.Fatal(out)
	}
}
