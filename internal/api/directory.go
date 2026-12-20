package api

import (
	"easybot/internal/model"
	"fmt"
	"github.com/google/uuid"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type profile struct {
	Key      string              `json:"key"`
	Name     string              `json:"name"`
	Identity string              `json:"identity"`
	Platform string              `json:"platform"`
	Bindings []model.Binding     `json:"bindings"`
	Visits   []model.Observation `json:"visits"`
	Online   map[string]bool     `json:"online"`
	Servers  map[string]bool     `json:"servers"`
	History  []map[string]any    `json:"history"`
}

func playerKey(sid, identity string) string {
	if u, e := uuid.Parse(identity); e == nil && u != uuid.Nil {
		return u.String()
	}
	return sid + "/" + identity
}
func (s *server) directory(w http.ResponseWriter, r *http.Request) {
	ctx, q, kind := r.Context(), r.URL.Query(), r.PathValue("kind")
	if kind != "players" && kind != "accounts" && kind != "bindings" {
		http.NotFound(w, r)
		return
	}
	filter := q.Get("serverId")
	all := map[string]*profile{}
	get := func(key, name, identity, platform string) *profile {
		p := all[key]
		if p == nil {
			p = &profile{Key: key, Identity: identity, Platform: platform, Servers: map[string]bool{}, Online: map[string]bool{}}
			all[key] = p
		}
		if p.Name == "" {
			p.Name = name
		}
		return p
	}
	accountKey := func(platform, id, scope string) string {
		platform = model.Platform(platform)
		if platform != "qq" && platform != "qqbot" {
			return "unknown/" + scope + "/" + id
		}
		return platform + "/" + id
	}
	var obs []model.Observation
	var e error
	if kind != "bindings" {
		obs, e = s.store.Observations(ctx)
	}
	if e != nil {
		writeStoreError(w, e)
		return
	}
	sort.Slice(obs, func(i, j int) bool { return obs[i].Seen.After(obs[j].Seen) })
	servers, e := s.store.List(ctx, "servers")
	if e != nil {
		writeStoreError(w, e)
		return
	}
	type conversation struct{ adapter, kind, peer string }
	conversations := map[conversation][]string{}
	type author struct {
		conversation
		sender string
	}
	authors := map[author]*profile{}
	known := map[string]bool{}
	// A name-only record may describe one UUID on this server. Never infer a
	// cross-server identity from a name, or choose between conflicting UUIDs.
	aliases := map[string]string{}
	remember := func(sid, name, identity string) {
		u, err := uuid.Parse(identity)
		if err != nil || u == uuid.Nil || name == "" {
			return
		}
		alias := playerKey(sid, "name:"+strings.ToLower(name))
		if prev, ok := aliases[alias]; ok && prev != u.String() {
			aliases[alias] = ""
		} else {
			aliases[alias] = u.String()
		}
	}
	for _, v := range obs {
		if kind == "players" && v.ServerID != "" && (filter == "" || filter == v.ServerID) {
			remember(v.ServerID, v.Name, v.Identity)
			p := get(playerKey(v.ServerID, v.Identity), v.Name, v.Identity, "")
			p.Servers[v.ServerID] = true
			p.Visits = append(p.Visits, v)
		}
		if kind == "accounts" && v.AdapterID != "" {
			k := conversation{v.AdapterID, v.PeerType, v.PeerID}
			links, ok := conversations[k]
			if !ok {
				links, e = s.store.LinkedServers(ctx, k.adapter, k.kind, k.peer)
				if e != nil {
					writeStoreError(w, e)
					return
				}
				conversations[k] = links
			}
			if filter != "" {
				linked := false
				for _, sid := range links {
					if sid == filter {
						linked = true
						break
					}
				}
				if !linked {
					continue
				}
				links = []string{filter}
			}
			p := get(accountKey(v.Platform, v.Identity, v.AdapterID), v.Name, v.Identity, v.Platform)
			authors[author{k, v.Identity}] = p
			for _, sid := range links {
				p.Servers[sid] = true
			}
			p.Visits = append(p.Visits, v)
		}
	}
	for _, server := range servers {
		sid := server.ID
		if filter != "" && filter != sid {
			continue
		}
		if kind == "players" && server.Enabled && s.bridgeManager != nil {
			status, _ := s.bridgeManager.Status(sid)
			if status.State == "online" {
				snap, e := s.snapshotService.Read(ctx, sid, false)
				if e == nil && snap.Connection.ConnectionID == status.ConnectionID && snap.Players.Summary.ListKnown {
					for _, v := range snap.Players.Items {
						name, _ := v.(string)
						uid := ""
						if obj, ok := v.(map[string]any); ok {
							for _, key := range []string{"player_name", "playerName", "PlayerName", "name", "Name"} {
								if name, _ = obj[key].(string); name != "" {
									break
								}
							}
							for _, key := range []string{"player_uuid", "playerUuid", "playerUUID", "uuid", "UUID"} {
								if uid, _ = obj[key].(string); uid != "" {
									break
								}
							}
						}
						if uid == "" && name != "" {
							uid = "name:" + strings.ToLower(name)
						}
						if uid != "" {
							remember(sid, name, uid)
							p := get(playerKey(sid, uid), name, uid, "")
							p.Name = name
							p.Servers[sid] = true
							p.Online[sid] = true
						}
					}
					known[sid] = true
				}
			}
		}
		rows, e := s.store.ListBindingsForServer(ctx, sid)
		if e != nil {
			writeStoreError(w, e)
			return
		}
		for _, b := range rows {
			key, name, identity, platform := playerKey(sid, b.PlayerUUID), b.PlayerName, b.PlayerUUID, ""
			if kind != "players" {
				platform = model.Platform(b.PlatformType)
				identity = b.AccountID
				name = b.DisplayName
				key = accountKey(platform, identity, sid)
			}
			if kind == "bindings" {
				key = b.ID
			}
			p := get(key, name, identity, platform)
			p.Servers[sid] = true
			p.Bindings = append(p.Bindings, b)
		}
		if kind == "bindings" {
			continue
		}
		history, e := s.store.BindingAuditForServer(ctx, sid, 200)
		if e != nil {
			writeStoreError(w, e)
			return
		}
		for _, v := range history {
			key := playerKey(sid, fmt.Sprint(v["playerUuid"]))
			if kind == "accounts" {
				key = accountKey(fmt.Sprint(v["platformType"]), fmt.Sprint(v["accountId"]), sid)
			}
			if p := all[key]; p != nil {
				p.History = append(p.History, v)
			}
		}
		if kind == "accounts" {
			audit, e := s.store.CommandAuditsForServer(ctx, sid)
			if e != nil {
				writeStoreError(w, e)
				return
			}
			for _, a := range audit {
				if p := authors[author{conversation{a.AdapterID, a.PeerType, a.PeerID}, a.SenderID}]; p != nil {
					p.History = append(p.History, map[string]any{"action": a.State, "serverId": sid, "occurredAt": a.UpdatedAt, "detail": a.Reason})
				}
			}
		}
	}
	if kind == "players" {
		for alias, key := range aliases {
			src, dst := all[alias], all[key]
			if src == nil || dst == nil {
				continue
			}
			dst.Bindings = append(dst.Bindings, src.Bindings...)
			dst.Visits = append(dst.Visits, src.Visits...)
			dst.History = append(dst.History, src.History...)
			for sid := range src.Online {
				dst.Online[sid] = true
			}
			delete(all, alias)
		}
	}
	items := []*profile{}
	for _, p := range all {
		if filter != "" && !p.Servers[filter] {
			continue
		}
		if b := q.Get("bound"); b != "" && b != strconv.FormatBool(len(p.Bindings) > 0) {
			continue
		}
		for sid := range p.Servers {
			if known[sid] && !p.Online[sid] {
				p.Online[sid] = false
			}
		}
		if o := q.Get("online"); o != "" {
			active := false
			for _, online := range p.Online {
				active = active || online
			}
			if o != strconv.FormatBool(active) || !active && len(p.Online) != len(p.Servers) {
				continue
			}
		}
		if term := strings.ToLower(strings.TrimSpace(q.Get("q"))); term != "" {
			match := func(text string) bool { return strings.Contains(strings.ToLower(text), term) }
			hit := match(p.Name) || match(p.Identity)
			for _, v := range p.Visits {
				hit = hit || match(v.Name) || match(v.Identity)
			}
			for _, b := range p.Bindings {
				hit = hit || match(b.AccountID) || match(b.DisplayName) || match(b.PlayerUUID) || match(b.PlayerName)
			}
			if !hit {
				continue
			}
		}
		sort.Slice(p.Visits, func(i, j int) bool { return p.Visits[i].Seen.After(p.Visits[j].Seen) })
		sort.Slice(p.History, func(i, j int) bool {
			return p.History[i]["occurredAt"].(time.Time).After(p.History[j]["occurredAt"].(time.Time))
		})
		items = append(items, p)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })
	page, _ := strconv.Atoi(q.Get("page"))
	page = max(1, min(page, len(items)+1))
	start := min(len(items), (page-1)*20)
	writeJSON(w, 200, map[string]any{"items": items[start:min(start+20, len(items))], "total": len(items)})
}
