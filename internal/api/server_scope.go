package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"easybot/internal/adapter/types"
	"easybot/internal/application"
	"easybot/internal/bridge"
	"easybot/internal/model"
)

func (s *server) withServerScope(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.store.Get(r.Context(), "servers", r.PathValue("serverId")); err != nil {
			writeStoreError(w, err)
			return
		}
		next(w, r)
	}
}

type serverView struct {
	model.Record
	Bridge     bridge.Status `json:"bridge"`
	GroupCount int           `json:"groupCount"`
}

func (s *server) viewServer(ctx context.Context, item model.Record) (serverView, error) {
	// 详情与列表不回显令牌；需要令牌时使用 GET /api/v1/servers/{serverId}/token。
	detail, err := application.RedactServerToken(item.Detail)
	if err != nil {
		return serverView{}, &application.ValidationError{Message: "server config must be valid JSON"}
	}
	item.Detail = detail
	view := serverView{Record: item, Bridge: bridge.Status{ServerID: item.ID, ServerName: item.Name, State: "unavailable"}}
	storage, err := s.scoped()
	if err != nil {
		return view, err
	}
	groups, err := storage.ServerGroupDirectory(ctx, item.ID)
	if err != nil {
		return view, err
	}
	for _, group := range groups {
		if group.Linked {
			view.GroupCount++
		}
	}
	if s.serverService.Available() {
		status, err := s.serverService.Status(item.ID)
		if err != nil {
			return view, err
		}
		view.Bridge = status
	}
	return view, nil
}

func (s *server) listServers(w http.ResponseWriter, r *http.Request) {
	items, err := s.recordService.List(r.Context(), "servers")
	if err != nil {
		writeStoreError(w, err)
		return
	}
	views := make([]serverView, 0, len(items))
	for _, item := range items {
		view, err := s.viewServer(r.Context(), item)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		views = append(views, view)
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *server) getServer(w http.ResponseWriter, r *http.Request) {
	item, err := s.store.Get(r.Context(), "servers", r.PathValue("serverId"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	view, err := s.viewServer(r.Context(), item)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *server) updateServer(w http.ResponseWriter, r *http.Request) {
	var item application.Record
	if !decode(w, r, &item) {
		return
	}
	item.Kind, item.ID, item.ServerID = "servers", r.PathValue("serverId"), ""
	saved, err := s.recordService.Update(r.Context(), item)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *server) serverRecords(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if kind != "commands" && kind != "command-identities" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "服务器详情仅支持命令和命令身份记录"})
		return
	}
	items, err := s.store.ListScoped(r.Context(), kind, r.PathValue("serverId"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *server) getServerCommand(w http.ResponseWriter, r *http.Request) {
	s.getServerRecordByKind(w, r, "commands")
}
func (s *server) getServerRecord(w http.ResponseWriter, r *http.Request) {
	s.getServerRecordByKind(w, r, r.PathValue("kind"))
}
func (s *server) getServerRecordByKind(w http.ResponseWriter, r *http.Request, kind string) {
	if kind != "commands" && kind != "command-identities" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "服务器详情仅支持命令和命令身份记录"})
		return
	}
	item, err := s.store.Get(r.Context(), kind, r.PathValue("id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if item.ServerID != r.PathValue("serverId") {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "记录不存在"})
		return
	}
	writeJSON(w, http.StatusOK, item)
}

type scopedStore interface {
	ServerForConversation(context.Context, string, string, string) (string, error)
	SetServerPrivateAccount(context.Context, string, string, string, bool) error
	ListScoped(context.Context, string, string) ([]model.Record, error)
	ServerGroupDirectory(context.Context, string) ([]model.ServerSocialGroup, error)
	SetServerSocialGroup(context.Context, string, model.ServerSocialGroup) error
	CommandAuditsForServer(context.Context, string) ([]model.CommandAudit, error)
	BindingAuditForServer(context.Context, string, int) ([]map[string]any, error)
	ListBindingsForServer(context.Context, string) ([]model.Binding, error)
	ServerBindingSettings(context.Context, string) (int, error)
	SetServerBindingSettings(context.Context, string, int) (int, error)
}

func (s *server) scoped() (scopedStore, error) {
	store, ok := any(s.store).(scopedStore)
	if !ok {
		return nil, errors.New("server scoped storage unavailable")
	}
	return store, nil
}

func (s *server) setServerPrivateAccount(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &body) {
		return
	}
	storage, err := s.scoped()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if err = storage.SetServerPrivateAccount(r.Context(), r.PathValue("serverId"), r.PathValue("adapterId"), r.PathValue("accountId"), body.Enabled); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": body.Enabled})
}

func (s *server) serverGroups(w http.ResponseWriter, r *http.Request) {
	storage, err := s.scoped()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	groups, err := storage.ServerGroupDirectory(r.Context(), r.PathValue("serverId"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	type groupView struct {
		model.ServerSocialGroup
		RelayIDs []string `json:"relayIds,omitempty"`
		Cleanup  bool     `json:"cleanupReferenced,omitempty"`
	}
	sid := r.PathValue("serverId")
	rules, err := s.store.List(r.Context(), "sync-rules")
	if err != nil {
		writeStoreError(w, err)
		return
	}
	relays := map[[2]string][]string{}
	for _, row := range rules {
		var route bridge.Route
		if json.Unmarshal([]byte(row.Detail), &route) == nil && route.ServerID == sid {
			key := [2]string{route.AdapterID, route.GroupID}
			relays[key] = append(relays[key], row.ID)
		}
	}
	out := make([]groupView, 0, len(groups))
	for _, g := range groups {
		v := groupView{ServerSocialGroup: g}
		if g.Linked && g.PeerType == "group" {
			v.RelayIDs = relays[[2]string{g.AdapterID, g.PeerID}]
			var policy application.CleanupPolicy
			if err = s.store.State(r.Context(), "cleanup", g.AdapterID, g.PeerID, &policy); err != nil {
				writeStoreError(w, err)
				return
			}
			ids := map[string]bool{}
			if policy.Version != "" {
				_ = policy.Rule.Validate(ids, 1)
				v.Cleanup = ids[sid]
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) saveServerGroup(w http.ResponseWriter, r *http.Request) {
	var group model.ServerSocialGroup
	if !decode(w, r, &group) {
		return
	}
	group.AdapterID, group.PeerType, group.PeerID = r.PathValue("adapterId"), r.PathValue("peerType"), r.PathValue("peerId")
	storage, err := s.scoped()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if err = storage.SetServerSocialGroup(r.Context(), r.PathValue("serverId"), group); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, group)
}

func (s *server) serverCommands(w http.ResponseWriter, r *http.Request) {
	storage, err := s.scoped()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	items, err := storage.ListScoped(r.Context(), "commands", r.PathValue("serverId"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *server) saveServerCommand(w http.ResponseWriter, r *http.Request, update bool) {
	s.saveServerRecord(w, r, update, "commands")
}

func (s *server) createServerRecord(w http.ResponseWriter, r *http.Request) {
	s.saveServerRecord(w, r, false, r.PathValue("kind"))
}
func (s *server) updateServerRecord(w http.ResponseWriter, r *http.Request) {
	s.saveServerRecord(w, r, true, r.PathValue("kind"))
}

func (s *server) saveServerRecord(w http.ResponseWriter, r *http.Request, update bool, kind string) {
	serverID := r.PathValue("serverId")
	if kind != "commands" && kind != "command-identities" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "服务器详情仅支持命令和命令身份记录"})
		return
	}
	var item application.Record
	if !decode(w, r, &item) {
		return
	}
	item.Kind, item.ServerID = kind, serverID
	if update {
		item.ID = r.PathValue("id")
	}
	var saved application.Record
	var err error
	if update {
		saved, err = s.recordService.Update(r.Context(), item)
	} else {
		saved, err = s.recordService.Create(r.Context(), item)
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	status := http.StatusOK
	if !update {
		status = http.StatusCreated
	}
	writeJSON(w, status, saved)
}

func (s *server) createServerCommand(w http.ResponseWriter, r *http.Request) {
	s.saveServerCommand(w, r, false)
}
func (s *server) updateServerCommand(w http.ResponseWriter, r *http.Request) {
	s.saveServerCommand(w, r, true)
}

func (s *server) deleteServerCommand(w http.ResponseWriter, r *http.Request) {
	s.deleteServerRecordByKind(w, r, "commands")
}
func (s *server) deleteServerRecord(w http.ResponseWriter, r *http.Request) {
	s.deleteServerRecordByKind(w, r, r.PathValue("kind"))
}
func (s *server) deleteServerRecordByKind(w http.ResponseWriter, r *http.Request, kind string) {
	if kind != "commands" && kind != "command-identities" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "服务器详情仅支持命令和命令身份记录"})
		return
	}
	serverID, id := r.PathValue("serverId"), r.PathValue("id")
	item, err := s.store.Get(r.Context(), kind, id)
	if err != nil || item.ServerID != serverID {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "命令不存在"})
		return
	}
	if err = s.recordService.Delete(r.Context(), kind, id); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) simulateServerCommand(w http.ResponseWriter, r *http.Request) {
	var event types.Event
	if !decode(w, r, &event) {
		return
	}
	event.ServerID = r.PathValue("serverId")
	result, err := s.commandService.SimulateForServer(r.Context(), r.PathValue("serverId"), r.PathValue("id"), event)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) serverCommandAudit(w http.ResponseWriter, r *http.Request) {
	storage, err := s.scoped()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	items, err := storage.CommandAuditsForServer(r.Context(), r.PathValue("serverId"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *server) listServerBindings(w http.ResponseWriter, r *http.Request) {
	storage, err := s.scoped()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	items, err := storage.ListBindingsForServer(r.Context(), r.PathValue("serverId"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}
func (s *server) serverBindingAudit(w http.ResponseWriter, r *http.Request) {
	storage, err := s.scoped()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	items, err := storage.BindingAuditForServer(r.Context(), r.PathValue("serverId"), 50)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}
func (s *server) serverBindingSettings(w http.ResponseWriter, r *http.Request) {
	p, e := s.store.BindingPolicy(r.Context(), r.PathValue("serverId"))
	if e != nil {
		writeStoreError(w, e)
		return
	}
	writeJSON(w, 200, p)
}
func (s *server) updateServerBindingSettings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("serverId")
	p, e := s.store.BindingPolicy(r.Context(), id)
	if e != nil {
		writeStoreError(w, e)
		return
	}
	if !decode(w, r, &p) {
		return
	}
	if p.Lifetime < 60 || p.Lifetime > 1800 || p.Attempts < 1 || p.Attempts > 10 || len(p.Kick)+len(p.Success)+len(p.Expired)+len(p.Conflict)+len(p.Limit) > 12000 {
		writeJSON(w, 400, map[string]string{"message": "绑定策略参数超出范围"})
		return
	}
	p.Min, p.Max = 1, 32
	if e = s.store.SaveBindingPolicy(r.Context(), id, p); e != nil {
		writeStoreError(w, e)
		return
	}
	s.serverBindingSettings(w, r)
}
