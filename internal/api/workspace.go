package api

import (
	"context"
	"easybot/internal/application"
	"easybot/internal/bridge"
	"easybot/internal/model"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

func (s *server) workspaceRoutes(m *http.ServeMux) {
	for _, method := range []string{"GET", "PUT"} {
		m.HandleFunc(method+" /api/v1/servers/{serverId}/access", s.withServerScope(s.accessPolicy))
	}
	for _, path := range []string{"GET /routes", "POST /routes", "PUT /routes/{id}", "DELETE /routes/{id}"} {
		m.HandleFunc(strings.Replace(path, " /", " /api/v1/", 1), s.routeRules)
	}
	s.registerTopology(m)
	m.HandleFunc("GET /api/v1/directory/{kind}", s.directory)
	m.HandleFunc("GET /api/v1/chats", s.chatIndex)
	for _, op := range []string{"GET policy", "PUT policy", "GET members", "GET audit", "POST preview", "POST execute"} {
		method, name, _ := strings.Cut(op, " ")
		m.HandleFunc(method+" /api/v1/chats/{adapter}/{peer}/"+name, func(w http.ResponseWriter, r *http.Request) { s.chat(w, r, name) })
	}
}
func problem(w http.ResponseWriter, msg string) { writeJSON(w, 400, map[string]string{"message": msg}) }
func (s *server) saveAccess(ctx context.Context, id string, a model.Access) (model.Access, error) {
	// Serialize the read/write pair only. Never hold the lock while waiting for the plugin.
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	var previous model.Access
	if err := s.store.State(ctx, "access", id, "policy", &previous); err != nil {
		return model.Access{}, err
	}
	added := a.NewBans(previous, time.Now())
	return added, s.store.WriteState(ctx, "access", id, "policy", a, true)
}

func (s *server) accessPolicy(w http.ResponseWriter, r *http.Request) {
	id, ctx := r.PathValue("serverId"), r.Context()
	var a model.Access
	result := bridge.BanResult{State: "unchanged"}
	if r.Method == "PUT" {
		if !decode(w, r, &a) {
			return
		}
		seen := map[string]bool{}
		for i, v := range a.Entries {
			k := strings.ToLower(strings.TrimSpace(v.Identity))
			if k == "" || k == "name:" || len(k) > 128 || seen[k] || len(v.Reason) > 512 {
				problem(w, "身份不能为空、重复或过长")
				return
			}
			seen[k] = true
			a.Entries[i].Identity = k
		}
		added, e := s.saveAccess(ctx, id, a)
		if e != nil {
			writeStoreError(w, e)
			return
		}
		if len(added.Entries) > 0 {
			if s.bridgeManager == nil {
				result.State = "offline"
			} else {
				// Complete enforcement even if the browser navigates away after the write.
				deadline, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				result = s.bridgeManager.EnforceBans(deadline, id, added)
			}
		}
	} else if e := s.store.State(ctx, "access", id, "policy", &a); e != nil {
		writeStoreError(w, e)
		return
	}
	history, e := s.store.History(ctx, "access", id, "policy")
	if e != nil {
		writeStoreError(w, e)
		return
	}
	response := map[string]any{"policy": a, "audit": history}
	if r.Method == "PUT" {
		response["enforcement"] = result
		if s.managers.Router != nil {
			s.managers.Router.Notify(id, "", "admin", "")
		}
	}
	writeJSON(w, 200, response)
}
func (s *server) chat(w http.ResponseWriter, r *http.Request, op string) {
	ctx, a, g := r.Context(), r.PathValue("adapter"), r.PathValue("peer")
	if _, e := s.store.SocialGroup(ctx, a, "group", g); e != nil {
		writeStoreError(w, e)
		return
	}
	if op != "audit" {
		adapter, e := s.store.Get(ctx, "adapters", a)
		var config struct {
			AdapterType string `json:"adapterType"`
		}
		if e != nil || json.Unmarshal([]byte(adapter.Detail), &config) != nil || (!strings.EqualFold(config.AdapterType, "onebot11") && !strings.EqualFold(config.AdapterType, "qqbot")) {
			problem(w, "此平台不支持成员管理")
			return
		}
		if !adapter.Enabled && op != "policy" {
			problem(w, "该账号已停用")
			return
		}
	}
	var out any
	var err error
	switch op {
	case "audit":
		out, err = s.store.History(ctx, "cleanup", a, g)
	case "policy":
		var p application.CleanupPolicy
		if r.Method == "PUT" {
			if !decode(w, r, &p) {
				return
			}
			if err = s.cleanup.Save(ctx, a, g, p); err != nil {
				problem(w, err.Error())
				return
			}
		}
		err = s.store.State(ctx, "cleanup", a, g, &p)
		out = p
	default:
		if s.cleanup.Runtime == nil {
			problem(w, "适配器运行时不可用")
			return
		}
		switch op {
		case "members":
			out, _, err = s.cleanup.Runtime.GroupMembers(ctx, a, g)
		case "preview":
			out, err = s.cleanup.Preview(ctx, a, g)
		case "execute":
			var req struct {
				Token string   `json:"token"`
				IDs   []string `json:"ids"`
			}
			if !decode(w, r, &req) {
				return
			}
			out, err = s.cleanup.Execute(ctx, a, g, req.Token, req.IDs)
		}
	}
	if err != nil {
		problem(w, err.Error())
		return
	}
	writeJSON(w, 200, out)
}

func validDirection(d string) bool { return d == "both" || d == "mc2social" || d == "social2mc" }

func (s *server) chatIndex(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, e := s.store.List(ctx, "adapters")
	if e != nil {
		writeStoreError(w, e)
		return
	}
	type chat struct {
		model.SocialGroup
		Account  string `json:"account"`
		Platform string `json:"platform"`
		Online   bool   `json:"online"`
	}
	out := []chat{}
	for _, a := range list {
		var config struct {
			AdapterType string `json:"adapterType"`
		}
		_ = json.Unmarshal([]byte(a.Detail), &config)
		status, _ := s.adapterService.Status(a.ID)
		rows, e := s.store.SocialGroups(ctx, a.ID)
		if e != nil {
			writeStoreError(w, e)
			return
		}
		for _, row := range rows {
			out = append(out, chat{row, a.Name, config.AdapterType, status.State == "connected"})
		}
	}
	writeJSON(w, 200, out)
}
