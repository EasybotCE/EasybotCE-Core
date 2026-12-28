package bridge

import (
	"context"
	adaptertypes "easybot/internal/adapter/types"
	"encoding/json"
	"github.com/google/uuid"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

// SocialSender is the subset of the OneBot 11 manager the router needs. It is
// declared here so the bridge package does not depend on a concrete adapter.
type SocialSender interface {
	Send(ctx context.Context, adapterID, messageType, peerID, message string) (string, error)
}

// Route is one "Minecraft server <-> social group" message route, stored in the
// records table with kind "routes" and this shape in detail:
//
//	{"serverId":"...","adapterId":"...","groupId":"...","direction":"both",
//	 "mcFormat":"[{server}] {player}: {content}","socialFormat":"[{group}] {sender}: {content}"}
type Route struct {
	Target          string   `json:"targetServerId,omitempty"`
	Events          []string `json:"events,omitempty"`
	Kind            string   `json:"type,omitempty"`
	ID              string   `json:"-"`
	serverName      string
	ServerID        string   `json:"serverId"`
	AdapterID       string   `json:"adapterId"`
	GroupID         string   `json:"groupId"`
	Direction       string   `json:"direction"`
	MinecraftFmt    string   `json:"mcFormat"`
	SocialFmt       string   `json:"socialFormat"`
	ExcludePrefixes []string `json:"excludePrefixes,omitempty"`
}

const (
	DirectionBoth     = "both"
	DirectionMCToChat = "mc2social"
	DirectionChatToMC = "social2mc"
	defaultMinecraft  = "[{server}] {player}: {content}"
	defaultSocial     = "[{group}] {sender}: {content}"
	echoWindow        = 5 * time.Second
	maxSeenEvents     = 10000
	// routeCacheTTL keeps a burst of chat lines from re-reading every rule and
	// server for each message, and bounds staleness for direct database changes
	// made by other processes (local Store writes invalidate immediately).
	routeCacheTTL = 2 * time.Second
)

// Router moves chat between connected Minecraft servers and OneBot 11 groups.
// It also suppresses the echo a two-way rule would otherwise create.
type Router struct {
	db     Repository
	bridge *Manager
	social SocialSender
	logger *slog.Logger

	mu      sync.Mutex
	recent  map[string]time.Time
	seen    map[string]time.Time
	counts  map[string][2]uint64
	results map[string][]Delivery
	cache   []Route
	expires time.Time
	rev     uint64
}

func NewRouter(db Repository, bridgeManager *Manager, social SocialSender, logger *slog.Logger) *Router {
	return &Router{results: map[string][]Delivery{}, db: db, bridge: bridgeManager, social: social, logger: logger, recent: make(map[string]time.Time), seen: make(map[string]time.Time)}
}

// OnMinecraftChat forwards a plugin chat line to every matching social group.
func (r *Router) OnMinecraftChat(serverID string, packet SyncMessagePacket) {
	content := strings.TrimSpace(packet.Message)
	// The Minecraft plugin marks parsed chat commands explicitly; do not leak
	// command bodies into linked social groups.
	if packet.UseCommand || filteredChat(content) {
		return
	}
	if r.consumeEcho(serverID, content) {
		return
	}
	id := packet.CallbackID
	if id == "" {
		id = uuid.NewString()
	} else if !r.firstEvent("bridge:"+serverID+":chat", id) {
		return
	}
	r.publish(serverID, id, "chat", packet.Player.PlayerName, content)
}

var labels = map[string]string{"join": "玩家加入", "leave": "玩家离开", "death": "玩家死亡", "status": "连接状态变化", "binding": "绑定状态更新", "command": "命令已处理", "admin": "管理操作已处理", "player": "玩家资料更新"}

func ValidEvent(k string) bool                       { return k == "chat" || labels[k] != "" }
func (v Route) accepts(k string) bool                { return v.Events == nil || slices.Contains(v.Events, k) }
func (r *Router) CommandEvent(sid, id, state string) { r.Notify(sid, id, "command", "") }
func (r *Router) Notify(sid, id, kind, player string) {
	if labels[kind] == "" || sid == "" {
		return
	}
	if id == "" {
		id = uuid.NewString()
	} else if !r.firstEvent("bridge:"+sid+":"+kind, id) {
		return
	}
	if kind == "command" || kind == "binding" || kind == "admin" {
		player = ""
	}
	r.publish(sid, id, kind, player, labels[kind])
}
func (r *Router) publish(sid, id, kind, player, content string) {
	for _, route := range r.routes() {
		if route.ServerID != sid || !route.allowsMCToSocial() || !route.accepts(kind) || route.excludes(content) {
			continue
		}
		line := render(route.MinecraftFmt, defaultMinecraft, map[string]string{"server": route.serverName, "player": player, "content": content})
		var err error
		dest := route.Target
		if dest != "" {
			r.markEcho(dest, line)
			err = r.bridge.SendToChat(dest, line)
		} else {
			dest = route.AdapterID + "/" + route.GroupID
			ctx, cancel := context.WithTimeout(r.bridge.ctx, 10*time.Second)
			_, err = r.social.Send(ctx, route.AdapterID, "group", route.GroupID, line)
			cancel()
		}
		r.report(route.ID, DirectionMCToChat, err, Delivery{EventID: id, Category: kind, Path: []string{sid, dest}})
	}
}

// OnSocialMessage forwards a group message from OneBot 11 into the matching
// Minecraft servers.
func (r *Router) OnSocialMessage(adapterID, groupID, senderName, content string) {
	r.onSocialMessage("", adapterID, groupID, senderName, content, nil)
}

// OnSocialEvent preserves the adapter event identity so reconnect/replay of the
// same platform event cannot duplicate deliveries to Minecraft.
func (r *Router) OnSocialEvent(eventID, adapterID, groupID, senderName, content string) {
	r.onSocialMessage(eventID, adapterID, groupID, senderName, content, nil)
}

func (r *Router) OnSocialEventSegments(eventID, adapterID, groupID, senderName, content string, segments []adaptertypes.Segment) {
	r.onSocialMessage(eventID, adapterID, groupID, senderName, content, segments)
}

func filteredChat(content string) bool {
	fields := strings.Fields(content)
	return content == "" || strings.HasPrefix(content, "/") || len(fields) >= 2 && (strings.EqualFold(fields[0], "bind") || fields[0] == "绑定")
}

func (r *Router) onSocialMessage(eventID, adapterID, groupID, senderName, content string, segments []adaptertypes.Segment) {
	content = strings.TrimSpace(content)
	if filteredChat(content) || (eventID != "" && !r.firstEvent(adapterID, eventID)) {
		return
	}
	for _, route := range r.routes() {
		if route.Target != "" || !route.accepts("chat") || route.AdapterID != adapterID || route.GroupID != groupID || !route.allowsSocialToMC() || route.excludes(content) {
			continue
		}
		values := map[string]string{
			"group":   groupID,
			"sender":  senderName,
			"content": segmentText(segments, content),
		}
		text, payload := renderSocialSegments(route.SocialFmt, values, segments)
		r.markEcho(route.ServerID, text)
		var err error
		if len(payload) == 0 {
			err = r.bridge.SendToChat(route.ServerID, text)
		} else {
			err = r.bridge.SendToChatSegments(route.ServerID, text, payload)
		}
		r.report(route.ID, DirectionChatToMC, err, Delivery{EventID: eventID, Category: "chat", Path: []string{adapterID + "/" + groupID, route.ServerID}})
		if err != nil {
			r.logger.Warn("forward social message to minecraft failed",
				"server_id", route.ServerID, "adapter_id", adapterID, "error", err)
		}
	}
}

// renderSocialSegments inserts the formatted template prefix and suffix at the
// content placeholder while preserving the adapter's original segment order.
func renderSocialSegments(template string, values map[string]string, segments []adaptertypes.Segment) (string, []adaptertypes.Segment) {
	content := values["content"]
	marker := "\x00easybotce-content\x00"
	for {
		collision := strings.Contains(template, marker)
		for _, value := range values {
			collision = collision || strings.Contains(value, marker)
		}
		if !collision {
			break
		}
		marker += "\x00"
	}
	markedValues := make(map[string]string, len(values))
	for key, value := range values {
		markedValues[key] = value
	}
	markedValues["content"] = marker
	marked := render(template, defaultSocial, markedValues)
	formatted := render(template, defaultSocial, values)
	prefix, rest, hasContent := strings.Cut(marked, marker)
	if !hasContent {
		return formatted, formattedSegments(segments, formatted, "", false)
	}
	return formatted, formattedSegments(segments, prefix, strings.ReplaceAll(rest, marker, content), true)
}

// formattedSegments decorates the first and last text segments directly. When
// a template omits {content}, its rendered text replaces the original text
// segments while images and other supported segments retain their position.
func formattedSegments(segments []adaptertypes.Segment, prefix, suffix string, includeContent bool) []adaptertypes.Segment {
	if len(segments) == 0 {
		return nil
	}
	hasNonText := false
	firstText := -1
	for i, segment := range segments {
		if segment.Type == "text" {
			if firstText < 0 {
				firstText = i
			}
		} else {
			hasNonText = true
		}
	}
	if !hasNonText {
		return nil
	}
	result := make([]adaptertypes.Segment, len(segments))
	for i, segment := range segments {
		data := make(map[string]string, len(segment.Data))
		for key, value := range segment.Data {
			data[key] = value
		}
		result[i] = adaptertypes.Segment{Type: segment.Type, Data: data}
	}
	if includeContent {
		if prefix != "" {
			if result[0].Type == "text" {
				result[0].Data["text"] = prefix + result[0].Data["text"]
			} else {
				result = append([]adaptertypes.Segment{{Type: "text", Data: map[string]string{"text": prefix}}}, result...)
			}
		}
		last := len(result) - 1
		if suffix != "" {
			if result[last].Type == "text" {
				result[last].Data["text"] += suffix
			} else {
				result = append(result, adaptertypes.Segment{Type: "text", Data: map[string]string{"text": suffix}})
			}
		}
		return result
	}
	if firstText < 0 {
		if prefix == "" {
			return result
		}
		return append([]adaptertypes.Segment{{Type: "text", Data: map[string]string{"text": prefix}}}, result...)
	}
	for i := range result {
		if result[i].Type == "text" {
			result[i].Data["text"] = ""
			if i == firstText {
				result[i].Data["text"] = prefix
			}
		}
	}
	return result
}

func segmentText(segments []adaptertypes.Segment, fallback string) string {
	if len(segments) == 0 {
		return fallback
	}
	var text strings.Builder
	for _, segment := range segments {
		if segment.Type == "text" {
			text.WriteString(segment.Data["text"])
		}
	}
	return text.String()
}

// routes loads enabled message routes. Configuration errors are skipped instead of
// guessing a target.
func (r *Router) routes() []Route {
	revision := r.configRevision()
	r.mu.Lock()
	if r.cache != nil && time.Now().Before(r.expires) && revision == r.rev {
		cached := r.cache
		r.mu.Unlock()
		return cached
	}
	r.mu.Unlock()
	records, err := r.db.List(r.bridge.ctx, "routes")
	if err != nil {
		if r.bridge.ctx.Err() != nil {
			return nil
		}
		r.logger.Warn("routes unavailable", "error", err)
		return nil
	}
	routes := make([]Route, 0, len(records))
	for _, record := range records {
		if !record.Enabled {
			continue
		}
		var route Route
		if json.Unmarshal([]byte(record.Detail), &route) != nil {
			continue
		}
		if route.ServerID == "" || route.Kind == "player" || (route.Target == "" && (route.AdapterID == "" || route.GroupID == "")) {
			continue
		}
		server, err := r.db.Get(r.bridge.ctx, "servers", route.ServerID)
		if err != nil || !server.Enabled {
			continue
		}
		if route.Target != "" {
			target, e := r.db.Get(r.bridge.ctx, "servers", route.Target)
			if e != nil || !target.Enabled || target.ID == server.ID {
				continue
			}
			route.ID = record.ID
			if route.allowsMCToSocial() {
				forward := route
				forward.serverName = server.Name
				routes = append(routes, forward)
			}
			if route.allowsSocialToMC() {
				route.ServerID, route.Target, route.serverName, route.Direction, route.MinecraftFmt = route.Target, route.ServerID, target.Name, DirectionMCToChat, route.SocialFmt
				routes = append(routes, route)
			}
			continue
		}
		group, err := r.db.ServerSocialGroup(r.bridge.ctx, route.ServerID, route.AdapterID, "group", route.GroupID)
		if err != nil || !group.Enabled {
			continue
		}
		if route.Direction == "" {
			route.Direction = DirectionBoth
		}
		route.ID = record.ID
		route.serverName = server.Name
		if route.serverName == "" {
			route.serverName = "Minecraft"
		}
		routes = append(routes, route)
	}
	r.mu.Lock()
	r.cache, r.expires, r.rev = routes, time.Now().Add(routeCacheTTL), revision
	r.mu.Unlock()
	return routes
}

type configRevisionSource interface{ ConfigRevision() uint64 }

func (r *Router) configRevision() uint64 {
	if source, ok := r.db.(configRevisionSource); ok {
		return source.ConfigRevision()
	}
	return 0
}

func (route Route) excludes(content string) bool {
	for _, prefix := range route.ExcludePrefixes {
		if prefix != "" && strings.HasPrefix(content, prefix) {
			return true
		}
	}
	return false
}

func (route Route) allowsMCToSocial() bool {
	return route.Direction == DirectionBoth || route.Direction == DirectionMCToChat
}

func (route Route) allowsSocialToMC() bool {
	return route.Direction == DirectionBoth || route.Direction == DirectionChatToMC
}

// firstEvent bounds duplicate suppression to a short replay window and scopes
// IDs to their source adapter to avoid collisions between platforms.
func (r *Router) firstEvent(source, eventID string) bool {
	now := time.Now()
	key := source + "\x00" + eventID
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, at := range r.seen {
		if now.Sub(at) > 10*time.Minute {
			delete(r.seen, id)
		}
	}
	if _, exists := r.seen[key]; exists {
		return false
	}
	if len(r.seen) >= maxSeenEvents {
		var oldestID string
		var oldest time.Time
		for id, at := range r.seen {
			if oldestID == "" || at.Before(oldest) {
				oldestID, oldest = id, at
			}
		}
		delete(r.seen, oldestID)
	}
	r.seen[key] = now
	return true
}

// markEcho remembers a line the host just pushed into Minecraft, so a plugin
// that reports it back as a chat event does not bounce it into the group.
func (r *Router) markEcho(serverID, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	for key, at := range r.recent {
		if now.Sub(at) > echoWindow {
			delete(r.recent, key)
		}
	}
	r.recent[serverID+"\x00"+text] = now
}

func (r *Router) consumeEcho(serverID, text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := serverID + "\x00" + text
	at, ok := r.recent[key]
	if !ok {
		return false
	}
	delete(r.recent, key)
	return time.Since(at) <= echoWindow
}

// render substitutes the supported variables and leaves unknown braces alone so
// a malformed template cannot inject content or panic.
func render(template, fallback string, values map[string]string) string {
	if strings.TrimSpace(template) == "" {
		template = fallback
	}
	replacements := make([]string, 0, len(values)*2)
	for key, value := range values {
		replacements = append(replacements, "{"+key+"}", value)
	}
	return strings.TrimSpace(strings.NewReplacer(replacements...).Replace(template))
}

type Delivery struct {
	EventID   string    `json:"eventId"`
	Category  string    `json:"category"`
	Path      []string  `json:"path"`
	At        time.Time `json:"at"`
	Direction string    `json:"direction"`
	Error     string    `json:"error,omitempty"`
}

func (r *Router) report(id, d string, e error, v Delivery) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v.At, v.Direction = time.Now().UTC(), d
	if e != nil {
		v.Error = "投递失败"
	}
	if r.results == nil {
		r.results = map[string][]Delivery{}
	}
	if r.counts == nil {
		r.counts = map[string][2]uint64{}
	}
	c := r.counts[id]
	if e != nil {
		c[1]++
	} else {
		c[0]++
	}
	r.counts[id] = c
	a := append([]Delivery{v}, r.results[id]...)
	r.results[id] = a[:min(20, len(a))]
}
func (r *Router) Recent(id string) []Delivery { r.mu.Lock(); defer r.mu.Unlock(); return r.results[id] }

func (r *Router) Deliveries() map[string][]Delivery {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string][]Delivery{}
	for k, v := range r.results {
		out[k] = v
	}
	return out
}
func (r *Router) Metrics() map[string][2]uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string][2]uint64{}
	for k, v := range r.counts {
		out[k] = v
	}
	return out
}
