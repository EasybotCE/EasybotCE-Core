package api

import (
	"context"
	"database/sql"
	"easybot/internal/bridge"
	"easybot/internal/gateway"
	"easybot/internal/model"
	"easybot/internal/plugin"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"net/http"
	"os"
	"strings"
	"time"
)

type connection struct {
	bridge.Route
	gateway.Target
	Key     string            `json:"id"`
	Enabled bool              `json:"enabled"`
	Link    bool              `json:"link,omitempty"`
	Linked  bool              `json:"linked,omitempty"`
	Active  bool              `json:"active,omitempty"`
	State   string            `json:"state,omitempty"`
	Recent  []bridge.Delivery `json:"recent,omitempty"`
}
type routeOptions struct {
	Layout map[string]map[string]float64 `json:"layout"`
	Policy gateway.Policy                `json:"policy"`
}
type topology struct {
	routeOptions
	Revision int64        `json:"revision"`
	Routes   []connection `json:"routes"`
}

func (s *server) loadTopology(ctx context.Context) (topology, error) {
	t := topology{Routes: []connection{}, routeOptions: routeOptions{Policy: gateway.Defaults()}}
	rev, e := s.store.RouteConfig(ctx, &t.routeOptions)
	if e != nil {
		return t, e
	}
	t.Revision = rev
	rows, e := s.store.List(ctx, "routes")
	if e != nil {
		return t, e
	}
	for _, r := range rows {
		var c connection
		if e = json.Unmarshal([]byte(r.Detail), &c); e != nil {
			return t, e
		}
		c.Enabled, c.Key = r.Enabled, r.ID
		if c.Kind == "" {
			c.Kind = "message"
		}
		t.Routes = append(t.Routes, c)
	}
	return t, nil
}
func (t topology) players() []gateway.Route {
	var out []gateway.Route
	for _, c := range t.Routes {
		if c.Kind == "player" && c.Enabled {
			out = append(out, gateway.Route{Target: c.Target, ID: c.Key, Server: c.ServerID})
		}
	}
	return out
}
func (s *server) present(ctx context.Context, t *topology) {
	for i := range t.Routes {
		c := &t.Routes[i]
		c.Secret = ""
		c.State = "offline"
		if !c.Enabled {
			c.State = "paused"
			continue
		}
		if c.Kind == "player" {
			c.State = "configured"
			continue
		}
		if s.managers.Router != nil {
			c.Recent = s.managers.Router.Recent(c.Key)
		}
		source, e := s.store.Get(ctx, "servers", c.ServerID)
		if e != nil {
			c.State = "invalid"
			continue
		}
		online := source.Enabled && s.bridgeManager != nil && s.bridgeManager.Online(c.ServerID)
		if c.Route.Target != "" {
			target, e := s.store.Get(ctx, "servers", c.Route.Target)
			if e != nil {
				c.State = "invalid"
			} else if online && target.Enabled && s.bridgeManager.Online(c.Route.Target) {
				c.State = "ready"
			}
			continue
		}
		link, e := s.store.ServerSocialGroup(ctx, c.ServerID, c.AdapterID, "group", c.GroupID)
		c.Linked = e == nil
		c.Active = c.Linked && link.Enabled
		a, e := s.store.Get(ctx, "adapters", c.AdapterID)
		if !c.Active || e != nil {
			c.State = "invalid"
		} else if online && a.Enabled && s.adapterManager != nil {
			if status, _ := s.adapterManager.Status(c.AdapterID); status.State == "connected" {
				c.State = "ready"
			}
		}
	}
}
func (s *server) registerTopology(m *http.ServeMux) {
	for _, path := range []string{"GET /api/v1/routes/topology", "POST /api/v1/routes/validate", "POST /api/v1/routes/apply"} {
		m.HandleFunc(path, s.routeRules)
	}
	m.HandleFunc("GET /api/v1/routes/events", s.routeEvents)
	m.HandleFunc("GET /api/v1/gateway/captures", func(w http.ResponseWriter, r *http.Request) {
		if g := s.managers.Gateway; g != nil {
			writeJSON(w, 200, g.Captures())
			return
		}
		problem(w, "网关未运行")
	})
	m.HandleFunc("GET /api/v1/gateway/captures/{id}", func(w http.ResponseWriter, r *http.Request) {
		if g := s.managers.Gateway; g != nil {
			id := r.PathValue("id")
			f, e := g.OpenCapture(id)
			if e == nil {
				defer f.Close()
				w.Header().Set("Content-Type", "application/x-ndjson")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Content-Disposition", "attachment; filename="+id+".ndjson")
				http.ServeContent(w, r, id, time.Time{}, f)
				return
			}
		}
		http.NotFound(w, r)
	})
	m.HandleFunc("GET /api/v1/gateway/versions", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, gateway.Versions()) })
	m.HandleFunc("GET /api/v1/gateway/history", func(w http.ResponseWriter, r *http.Request) {
		h, e := s.store.GatewayHistory(r.Context())
		if e != nil {
			writeStoreError(w, e)
			return
		}
		writeJSON(w, 200, h)
	})
	m.HandleFunc("GET /api/v1/gateway/sessions", func(w http.ResponseWriter, r *http.Request) {
		if g := s.managers.Gateway; g != nil {
			writeJSON(w, 200, g.Snapshot())
			return
		}
		problem(w, "网关未运行")
	})
	m.HandleFunc("DELETE /api/v1/gateway/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("confirm") == "true" && s.managers.Gateway != nil && s.managers.Gateway.Disconnect(r.PathValue("id")) {
			writeJSON(w, 200, true)
			return
		}
		problem(w, "请确认断开且会话仍在线")
	})
	if g := s.managers.Gateway; g != nil {
		ctx := context.Background()
		if t, e := s.loadTopology(ctx); e == nil {
			var valid []gateway.Route
			for _, route := range t.players() {
				if _, err := s.store.Get(ctx, "servers", route.Server); err != nil {
					s.logger.Warn("跳过无法确认所属服务器的网关路由", "route", route.ID, "error", err)
					continue
				}
				valid = append(valid, route)
			}
			if e = g.Apply(valid, t.Policy, true, nil); e != nil {
				s.logger.Error("网关恢复失败", "error", e)
			}
		} else {
			s.logger.Error("读取路由失败", "error", e)
		}
	}
}
func (s *server) routeRules(w http.ResponseWriter, r *http.Request) {
	s.routeMu.Lock()
	defer s.routeMu.Unlock()
	ctx := r.Context()
	old, e := s.loadTopology(ctx)
	if e != nil {
		writeStoreError(w, e)
		return
	}
	if r.Method == "GET" {
		s.present(ctx, &old)
		if strings.HasSuffix(r.URL.Path, "/topology") {
			writeJSON(w, 200, old)
		} else {
			writeJSON(w, 200, old.Routes)
		}
		return
	}
	next := old
	bulk := r.URL.Path == "/api/v1/routes/apply" || r.URL.Path == "/api/v1/routes/validate"
	if bulk {
		next = topology{Revision: -1, routeOptions: routeOptions{Policy: gateway.Defaults()}}
		if !decode(w, r, &next) {
			return
		}
		if next.Revision != old.Revision {
			writeJSON(w, 409, map[string]string{"message": "路由已变化，请刷新后重新编辑"})
			return
		}
		if next.Routes == nil {
			problem(w, "缺少连接列表")
			return
		}
	} else {
		var c connection
		if r.Method != "DELETE" && !decode(w, r, &c) {
			return
		}
		id := r.PathValue("id")
		next.Routes = nil
		found := false
		for _, v := range old.Routes {
			if v.Key == id {
				found = true
				continue
			}
			next.Routes = append(next.Routes, v)
		}
		if id != "" && !found {
			writeStoreError(w, sql.ErrNoRows)
			return
		}
		if r.Method != "DELETE" {
			c.Key = id
			next.Routes = append(next.Routes, c)
		}
	}
	rows, links, e := s.checkTopology(ctx, old, &next)
	if e != nil {
		problem(w, e.Error())
		return
	}
	if r.URL.Path == "/api/v1/routes/validate" {
		writeJSON(w, 200, map[string]any{"connections": len(rows), "links": len(links), "before": len(old.Routes), "revision": old.Revision})
		return
	}
	commit := func() error { return s.store.ApplyRoutes(ctx, old.Revision, next.routeOptions, rows, links) }
	if g := s.managers.Gateway; g != nil {
		e = g.Apply(next.players(), next.Policy, false, commit)
	} else if len(next.players()) != 0 {
		e = errors.New("网关未运行")
	} else {
		e = commit()
	}
	if e != nil {
		problem(w, e.Error())
		return
	}
	next.Revision++
	s.present(ctx, &next)
	s.publishRouteApplied(ctx, &old, &next)
	if bulk {
		writeJSON(w, 200, next)
	} else if r.Method == "DELETE" {
		writeJSON(w, 200, true)
	} else {
		writeJSON(w, 200, next.Routes[len(next.Routes)-1])
	}
}

// publishRouteApplied 在拓扑成功应用后向受影响的服务器发布 route.applied 事件，
// 供插件刷新缓存或按需重新读取 route.list()。只发送修订号与连接数量，不包含密钥。
func (s *server) publishRouteApplied(ctx context.Context, previous, result *topology) {
	publisher, ok := s.plugins.(interface{ Events() *plugin.EventBus })
	if !ok || publisher.Events() == nil {
		return
	}
	// A removed endpoint must also invalidate its cached route list.
	servers := map[string]bool{}
	for _, version := range []*topology{previous, result} {
		for _, c := range version.Routes {
			if c.ServerID != "" {
				servers[c.ServerID] = true
			}
			if c.Route.Target != "" {
				servers[c.Route.Target] = true
			}
		}
	}
	payload, err := json.Marshal(map[string]any{"revision": result.Revision, "connections": len(result.Routes)})
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for serverID := range servers {
		_, _ = publisher.Events().Publish(context.WithoutCancel(ctx), plugin.EventEnvelope{
			ID:         fmt.Sprintf("route.applied-%d-%s", now.UnixNano(), serverID),
			Type:       "route.applied",
			ServerID:   serverID,
			OccurredAt: now,
			Source:     "core",
			Payload:    payload,
		})
	}
}

func (s *server) checkTopology(ctx context.Context, old topology, t *topology) (rows []model.Record, links [][3]string, err error) {
	bad := func(reason string) ([]model.Record, [][3]string, error) { return nil, nil, errors.New(reason) }
	if len(t.Routes) > 256 || len(t.Layout) > 2048 {
		return bad("路由或布局超出限制")
	}
	previous := map[string]connection{}
	for _, v := range old.Routes {
		previous[v.Key] = v
	}
	ids, seen := map[string]bool{}, map[string]bool{}
	for i := range t.Routes {
		c := &t.Routes[i]
		if c.Key == "" {
			c.Key = uuid.NewString()
		}
		if ids[c.Key] || uuid.Validate(c.Key) != nil || len(c.Key) != 36 {
			return bad("无效或重复路由 ID")
		}
		ids[c.Key] = true
		if _, e := s.store.Get(ctx, "servers", c.ServerID); e != nil {
			return bad("请选择有效的服务器")
		}
		if c.Kind == "" {
			c.Kind = "message"
		}
		switch c.Kind {
		case "player":
			if c.Route.Target != "" || c.AdapterID != "" || c.GroupID != "" || c.Events != nil || c.Direction != "" {
				return bad("玩家连接不能包含消息配置")
			}
			c.Host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(c.Host)), ".")
			if c.Mode == "direct" && (c.Convert || c.Protocol != 0 || c.Capture != nil || c.Bind != "" || c.Host != "" || c.Forward != "" || c.Auth != "" || c.Secret != "") {
				return bad("直连不需要网关参数")
			}
			if c.Forward == "velocity" && c.Secret == "" {
				v := previous[c.Key]
				if v.ServerID == c.ServerID && v.Address == c.Address {
					c.Secret = v.Secret
				}
			} else if c.Forward != "velocity" {
				c.Secret = ""
			}
			if e := gateway.Validate([]gateway.Route{{Target: c.Target, Server: c.ServerID}}, t.Policy); e != nil {
				return nil, nil, e
			}
		case "message":
			if c.Target != (gateway.Target{}) || !validDirection(c.Direction) || len(c.MinecraftFmt)+len(c.SocialFmt) > 4096 || len(c.ExcludePrefixes) > 32 {
				return bad("消息连接方向、格式或过滤条件无效")
			}
			for _, p := range c.ExcludePrefixes {
				if strings.TrimSpace(p) == "" || len(p) > 128 {
					return bad("无效过滤前缀")
				}
			}
			for _, k := range c.Events {
				if !bridge.ValidEvent(k) {
					return bad("无效事件类别")
				}
			}
			if c.Events != nil && len(c.Events) == 0 {
				return bad("至少选择一个事件类别")
			}
			if dest := c.Route.Target; dest != "" {
				if c.AdapterID != "" || c.GroupID != "" || dest == c.ServerID {
					return bad("禁止自连接或混用目标")
				}
				if _, e := s.store.Get(ctx, "servers", dest); e != nil {
					return bad("无效目标服务器")
				}
				if seen[dest+"/"+c.ServerID] || seen[c.ServerID+"/"+dest] {
					return bad("重复服务器连接")
				}
				seen[dest+"/"+c.ServerID] = true
			} else {
				key := c.ServerID + "/" + c.AdapterID + "/" + c.GroupID
				if seen[key] {
					return bad("重复群聊连接")
				}
				seen[key] = true
				if _, e := s.store.Get(ctx, "adapters", c.AdapterID); e != nil {
					return bad("适配器不存在")
				}
				if _, e := s.store.SocialGroup(ctx, c.AdapterID, "group", c.GroupID); e != nil {
					return bad("群聊不存在")
				}
				l, e := s.store.ServerSocialGroup(ctx, c.ServerID, c.AdapterID, "group", c.GroupID)
				if errors.Is(e, sql.ErrNoRows) && c.Link {
					links = append(links, [3]string{c.ServerID, c.AdapterID, c.GroupID})
				} else if e != nil || !l.Enabled {
					return bad("请先在服务器中启用该会话关联")
				}
			}
		default:
			return bad("无效连接类型")
		}
		c.Link = false
		c.Recent = nil
		c.Linked = false
		c.Active = false
		c.State = ""
		data, e := json.Marshal(c)
		if e != nil {
			return nil, nil, e
		}
		rows = append(rows, model.Record{ID: c.Key, Name: c.Kind, Detail: string(data), Enabled: c.Enabled})
	}
	return rows, links, gateway.Validate(t.players(), t.Policy)
}
func (s *server) routeEvents(w http.ResponseWriter, r *http.Request) {
	cookie, e := r.Cookie(sessionCookie)
	if e != nil || r.Header.Get("Origin") == "" || !validWriteOrigin(r, os.Getenv("EASYBOT_PUBLIC_ORIGIN")) {
		http.Error(w, "forbidden", 403)
		return
	}
	ws, e := (&websocket.Upgrader{CheckOrigin: func(req *http.Request) bool {
		return req.Header.Get("Origin") != "" && validWriteOrigin(req, os.Getenv("EASYBOT_PUBLIC_ORIGIN"))
	}}).Upgrade(w, r, nil)
	if e != nil {
		return
	}
	defer ws.Close()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for n := 0; ; n++ {
		if ok, e := s.auth.Authenticated(r.Context(), cookie.Value); e != nil || !ok {
			return
		}
		data := map[string]any{"sequence": n, "at": time.Now().UnixMilli(), "snapshot": n == 0}
		if g := s.managers.Gateway; g != nil {
			data["gateway"] = g.Snapshot()
		}
		if router := s.managers.Router; router != nil {
			data["messages"] = router.Metrics()
			data["deliveries"] = router.Deliveries()
		}
		ws.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if ws.WriteJSON(data) != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}
