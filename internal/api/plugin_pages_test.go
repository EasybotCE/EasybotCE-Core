package api

import (
	"context"
	"easybot/internal/model"
	"easybot/internal/plugin"
	"easybot/internal/store"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

type pageManager struct {
	ScopedPluginManager
	registry *plugin.UIRegistry
}

func (p pageManager) PageRegistry() *plugin.UIRegistry { return p.registry }
func (p pageManager) AuthorizePage(pluginID, pageID, serverID string) bool {
	_, err := p.registry.GetForServer(pluginID, pageID, serverID)
	return err == nil
}

func TestSamePluginPageAcrossServers(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := pageManager{registry: plugin.NewUIRegistry()}
	h := http.NewServeMux()
	s := server{plugins: m, store: db}
	s.registerExtensionRoutes(h)
	var ids []string
	for _, name := range []string{"east", "west"} {
		row, err := db.Save(t.Context(), model.Record{Kind: "servers", Name: name, Detail: "{}", Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, row.ID)
		err = m.registry.RegisterPage(plugin.Page{ID: "panel", PluginID: "example", Title: name, ServerID: row.ID, Schema: json.RawMessage("{}"),
			Load:    func(context.Context, plugin.PageRequest) (any, error) { return row.ID, nil },
			Actions: map[string]plugin.PageAction{"apply": func(context.Context, plugin.ActionRequest) (any, error) { return row.ID, nil }}})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, sid := range ids {
		for _, path := range []string{"plugin-pages", "plugins/example/pages/panel", "plugins/example/pages/panel/actions/apply"} {
			method := "GET"
			if strings.Contains(path, "actions") {
				method = "POST"
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/"+path+"?serverId="+sid, strings.NewReader("{}")))
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body)
			}
			if path == "plugin-pages" {
				var pages []plugin.Page
				if json.Unmarshal(w.Body.Bytes(), &pages) != nil || len(pages) != 1 || pages[0].ServerID != sid {
					t.Fatal(w.Body)
				}
			} else {
				var v struct{ Data, Result string }
				if json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Data+v.Result != sid {
					t.Fatal(w.Body)
				}
			}
		}
	}
}
