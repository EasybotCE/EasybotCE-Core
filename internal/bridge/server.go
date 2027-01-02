package bridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	adaptertypes "easybot/internal/adapter/types"
	"easybot/internal/model"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// HeartbeatInterval is advertised to the plugin in HelloPacket and used to size
// the socket read deadline. The original default is 120 seconds.
const HeartbeatInterval = 120 * time.Second

// identifyTimeout bounds how long a socket may stay unauthenticated.
const identifyTimeout = 10 * time.Second

// Idle sockets are checked independently of heartbeats. A revocation is
// detected within one poll interval plus the database timeout (5s + 3s).
const authInterval = 5 * time.Second
const authGrace = 15 * time.Second

type handshakeWindow struct {
	active, failed int
	until          time.Time
}
type socialEvent struct {
	session *session
	run     func()
}

var (
	ErrServerOffline = errors.New("minecraft server is not connected")
	ErrUnknownServer = errors.New("minecraft server not found")

	// errRevisionConflict means a local server write landed while authorization
	// was being read. It is retried on the next poll instead of being treated as
	// a storage failure, because batch edits otherwise suspend healthy sessions.
	errRevisionConflict = errors.New("server configuration changed during authorization")
)

// Chat, enter/exit and death callbacks run in one bounded FIFO per server.
// Request callbacks run on the socket reader and should return promptly.
type Callbacks struct {
	OnChat func(serverID string, packet SyncMessagePacket)
	// OnStartBind and OnGetSocialAccount implement binding calls from the official game plugins.
	OnStartBind        func(serverID, playerName string) (model.BindingChallenge, error)
	OnGetSocialAccount func(serverID, playerName string) (model.Binding, error)
	// OnPlayerJoin runs binding admission and challenge creation before the plugin receives its join callback.
	OnPlayerJoin   func(serverID string, packet SyncMessagePacket, requireBinding bool, kickMessage string) (model.BindingJoinResult, error)
	OnReportPlayer func(serverID string, player PlayerInfo)
	OnEnterExit    func(serverID string, packet SyncEnterExitMessagePacket)
	OnDeath        func(serverID string, packet SyncDeathMessagePacket)
	OnState        func(serverID string, online bool)
}

// Status is the observed connection state of one Minecraft server. It is never
// derived from the stored configuration.
type Status struct {
	ServerID          string     `json:"serverId"`
	ServerName        string     `json:"serverName"`
	State             string     `json:"state"`
	PluginVersion     string     `json:"pluginVersion,omitempty"`
	ServerDescription string     `json:"serverDescription,omitempty"`
	ProtocolVersion   int        `json:"protocolVersion"`
	ConnectionID      string     `json:"connectionId,omitempty"`
	Capabilities      []string   `json:"capabilities,omitempty"`
	RemoteAddr        string     `json:"remoteAddr,omitempty"`
	ConnectedAt       *time.Time `json:"connectedAt,omitempty"`
	LastSeenAt        *time.Time `json:"lastSeenAt,omitempty"`
	OnlinePlayers     int        `json:"onlinePlayers"`
	PlayersKnown      bool       `json:"playersKnown"`
	DroppedEvents     uint64     `json:"droppedEvents"`
	LastError         string     `json:"lastError,omitempty"`
}

// Manager owns every live plugin connection and exposes the host side of the
// Bridge protocol as an http.Handler mounted on /bridge.
type Manager struct {
	db      Repository
	logger  *slog.Logger
	call    Callbacks
	upgrade websocket.Upgrader

	mu             sync.RWMutex
	sessions       map[string]*session
	statuses       map[string]Status
	closed         bool
	queues         map[string][]socialEvent
	pending        map[string]*handshakeWindow
	connections    map[*websocket.Conn]struct{}
	drained        chan struct{}
	ctx            context.Context
	cancel         context.CancelFunc
	closeOnce      sync.Once
	drainedOnce    sync.Once
	handshakes     chan struct{}
	maxConnections int
}

func NewManager(db Repository, logger *slog.Logger, callbacks Callbacks) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		ctx: ctx, cancel: cancel, drained: make(chan struct{}),
		db: db, logger: logger, call: callbacks, sessions: make(map[string]*session), statuses: make(map[string]Status),
		upgrade: websocket.Upgrader{HandshakeTimeout: 5 * time.Second, CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" }},
		queues:  make(map[string][]socialEvent), pending: make(map[string]*handshakeWindow),
		connections: make(map[*websocket.Conn]struct{}), handshakes: make(chan struct{}, 64),
	}
}

// SetMaxConnections sets the optional active-server limit. Zero is unlimited.
func (m *Manager) SetMaxConnections(limit int) {
	m.mu.Lock()
	m.maxConnections = limit
	m.mu.Unlock()
}

func (m *Manager) enqueueSocial(s *session, work func()) {
	m.mu.Lock()
	id := s.serverID
	if m.closed || m.sessions[id] != s {
		m.mu.Unlock()
		return
	}
	queue, running := m.queues[id]
	if len(queue) >= 64 {
		status := m.statuses[id]
		status.DroppedEvents++
		status.LastError = "Bridge 消息队列已满"
		m.statuses[id] = status
		m.mu.Unlock()
		if m.logger != nil {
			m.logger.Warn("bridge callback queue full", "server_id", id, "dropped", status.DroppedEvents)
		}
		return
	}
	m.queues[id] = append(queue, socialEvent{s, work})
	if !running {
		go m.runSocial(id)
	}
	m.mu.Unlock()
}
func (m *Manager) runSocial(id string) {
	for {
		m.mu.Lock()
		queue := m.queues[id]
		if m.closed || len(queue) == 0 {
			delete(m.queues, id)
			m.signalDrainedLocked()
			m.mu.Unlock()
			return
		}
		event := queue[0]
		queue[0] = socialEvent{}
		m.queues[id] = queue[1:]
		active := m.sessions[id] == event.session
		if active && event.session.suspended.Load() {
			status := m.statuses[id]
			status.DroppedEvents++
			status.LastError = "Bridge 授权暂停，已丢弃队列事件"
			m.statuses[id] = status
			active = false
		}
		m.mu.Unlock()
		if active {
			event.run()
		}
	}
}

// Count only pending and failed identifications. Successful clients behind
// the same NAT can keep their sockets without consuming handshake slots.
func (m *Manager) reserveHandshake(ip string) func(bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	now := time.Now()
	for key, w := range m.pending {
		if w.active == 0 && !now.Before(w.until) {
			delete(m.pending, key)
		}
	}
	w := m.pending[ip]
	if w == nil {
		if len(m.pending) >= 4096 {
			return nil
		}
		w = &handshakeWindow{}
		m.pending[ip] = w
	}
	if !now.Before(w.until) {
		w.failed = 0
		w.until = now.Add(identifyTimeout)
	}
	if w.active >= 8 || w.failed >= 16 {
		return nil
	}
	w.active++
	var once sync.Once
	return func(ok bool) {
		once.Do(func() {
			m.mu.Lock()
			w.active--
			if !ok {
				w.failed++
			}
			if w.failed == 0 && w.active == 0 {
				delete(m.pending, ip)
			}
			m.mu.Unlock()
			<-m.handshakes
		})
	}
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	select {
	case m.handshakes <- struct{}{}:
	default:
		w.Header().Set("Retry-After", "10")
		http.Error(w, "too many Bridge handshakes", http.StatusServiceUnavailable)
		return
	}
	release := m.reserveHandshake(ip)
	if release == nil {
		<-m.handshakes
		w.Header().Set("Retry-After", "10")
		http.Error(w, "Bridge handshake limit", http.StatusTooManyRequests)
		return
	}
	defer release(false)
	conn, err := m.upgrade.Upgrade(w, r, nil)
	if err != nil {
		m.logger.Warn("bridge upgrade failed", "remote", r.RemoteAddr, "error", err)
		return
	}
	defer conn.Close()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.connections[conn] = struct{}{}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.connections, conn)
		m.signalDrainedLocked()
		m.mu.Unlock()
	}()
	m.serve(conn, r.RemoteAddr, release)
}

func (m *Manager) serve(conn *websocket.Conn, remoteAddr string, release func(bool)) {
	conn.SetReadLimit(maxFrameSize)
	s := &session{id: uuid.NewString(), conn: conn, remoteAddr: remoteAddr, pending: make(map[string]chan []byte)}

	if err := s.writeJSON(HelloPacket{
		Op:        OpHello,
		Version:   "EasybotCE",
		System:    "Go",
		Dotnet:    "",
		SessionID: s.id,
		Token:     uuid.NewString(),
		Interval:  int(HeartbeatInterval.Seconds()),
	}); err != nil {
		m.logger.Warn("bridge hello failed", "remote", remoteAddr, "error", err)
		return
	}

	_ = conn.SetReadDeadline(time.Now().Add(identifyTimeout))
	kind, raw, err := conn.ReadMessage()
	if err != nil {
		m.logger.Info("bridge client disconnected before identify", "remote", remoteAddr, "error", err)
		return
	}
	header, err := decodeHeader(raw)
	var identify IdentifyPacket
	if kind != websocket.TextMessage || err != nil || header.Op != OpIdentify || json.Unmarshal(raw, &identify) != nil {
		s.writeClose(websocket.CloseProtocolError, "首包必须是 EasyBot Identify")
		return
	}

	record, err := m.authenticateIdentify(identify.Token)
	if err != nil {
		m.logger.Warn("bridge authentication rejected", "remote", remoteAddr, "error", err)
		s.writeClose(websocket.ClosePolicyViolation, "鉴权失败，请检查服务器是否启用且令牌正确、唯一")
		return
	}

	s.serverID = record.ID
	s.serverName = record.Name
	s.pluginVersion = identify.PluginVersion
	s.token = identify.Token
	s.description = identify.ServerDescription

	// Publish the session before acknowledging it, but never let a concurrent
	// status query or command reach the client before IdentifySuccess.
	s.writeMu.Lock()
	if !m.register(s) {
		s.writeMu.Unlock()
		s.writeClose(websocket.CloseTryAgainLater, "Bridge 暂停接入或已达连接上限")
		return
	}
	defer m.unregister(s)
	if !m.authorized(s) {
		s.writeMu.Unlock()
		s.writeClose(websocket.ClosePolicyViolation, "服务器授权已失效或暂时不可用")
		return
	}
	release(true)
	err = s.writeJSONLocked(IdentifySuccessPacket{Op: OpIdentifySuccess, ServerName: record.Name, SupportGetPluginList: false})
	s.writeMu.Unlock()
	if err != nil {
		return
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(authInterval)
		defer ticker.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-stop:
				return
			case <-ticker.C:
				m.sessionAuthorized(s)
			}
		}
	}()
	defer func() { close(stop); <-done }()
	m.logger.Info("minecraft bridge connected",
		"server", record.Name, "server_id", record.ID, "plugin", identify.PluginVersion,
		"description", identify.ServerDescription, "remote", remoteAddr)
	if m.call.OnState != nil {
		m.call.OnState(record.ID, true)
	}
	defer func() {
		m.logger.Info("minecraft bridge disconnected", "server", record.Name, "server_id", record.ID)
	}()

	for {
		_ = conn.SetReadDeadline(time.Now().Add(2*HeartbeatInterval + 30*time.Second))
		kind, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if s.suspended.Load() {
			continue
		}
		if kind != websocket.TextMessage || !m.handleFrame(s, raw) {
			m.markError(s, "无效的 Bridge 消息或重复鉴权")
			s.writeClose(websocket.CloseProtocolError, "无效的 Bridge 消息或重复鉴权")
			return
		}
	}
}

func (m *Manager) handleFrame(s *session, raw []byte) bool {
	header, err := decodeHeader(raw)
	if err != nil || header.Op == OpIdentify || header.Op == OpIdentifySuccess {
		return false
	}
	if !m.touch(s) {
		return false
	}
	m.dispatch(s, header, raw)
	return true
}

func (m *Manager) dispatch(s *session, header PacketHeader, raw []byte) {
	switch header.Op {
	case OpHeartBeat:
		return
	case OpCallBack:
		s.resolve(header.CallbackID, raw)
		return
	case OpPacket:
	default:
		return
	}

	switch header.ExecOp {
	case ExecNeedSyncSetting:
		// Core filters events in the router and does not charge players.
		s.writeJSON(map[string]any{"op": OpPacket, "exec_op": ExecSyncSettingsUpdated,
			"callback_id": uuid.NewString(), "sync_mode": 0, "sync_money": 0})
	case ExecStartBind:
		var request struct {
			PlayerName string `json:"player_name"`
		}
		if json.Unmarshal(raw, &request) != nil {
			return
		}
		result := map[string]any{"code": "", "time": ""}
		if m.call.OnStartBind != nil {
			if challenge, err := m.call.OnStartBind(s.serverID, request.PlayerName); err == nil {
				result["code"] = challenge.Code
				result["time"] = time.Until(challenge.ExpiresAt).Round(time.Second).String()
			}
		}
		s.reply(header, result)
	case ExecGetSocialAccount, ExecGetBindInfo, ExecQueryBindStatus:
		var request struct {
			PlayerName string `json:"player_name"`
		}
		if json.Unmarshal(raw, &request) != nil {
			return
		}
		m.replyBinding(s, header, strings.TrimSpace(request.PlayerName))
	case ExecReportPlayer:
		// ReportPlayer precedes login. It is not a successful join.
		var player PlayerInfo
		if m.call.OnReportPlayer != nil && json.Unmarshal(raw, &player) == nil && player.PlayerName != "" && player.PlayerUUID != "" {
			m.call.OnReportPlayer(s.serverID, player)
		}
	case ExecSyncMessage:
		var packet SyncMessagePacket
		if json.Unmarshal(raw, &packet) != nil {
			return
		}
		packet.Message = clampChatLine(packet.Message)
		if packet.Message == "" {
			return
		}
		if m.call.OnChat != nil {
			packet.Player.PlayerName = clampChatLine(packet.Player.PlayerName)
			m.enqueueSocial(s, func() { m.call.OnChat(s.serverID, packet) })
		}
	case ExecSyncEnterExitMessage:
		var packet SyncEnterExitMessagePacket
		if json.Unmarshal(raw, &packet) != nil {
			return
		}
		if packet.Players != "" {
			m.setPlayers(s.serverID, countPlayers(packet.Players))
		} else {
			delta := -1
			if packet.IsEnter {
				delta = 1
			}
			m.adjustPlayers(s.serverID, delta)
		}
		if m.call.OnEnterExit != nil {
			packet.Player.PlayerName = clampChatLine(packet.Player.PlayerName)
			packet.Players = clampChatLine(packet.Players)
			m.enqueueSocial(s, func() { m.call.OnEnterExit(s.serverID, packet) })
		}
	case ExecSyncDeathMessage:
		var packet SyncDeathMessagePacket
		if json.Unmarshal(raw, &packet) != nil {
			return
		}
		if m.call.OnDeath != nil {
			packet.Player.PlayerName = clampChatLine(packet.Player.PlayerName)
			packet.Raw = clampChatLine(packet.Raw)
			packet.Killer = clampChatLine(packet.Killer)
			m.enqueueSocial(s, func() { m.call.OnDeath(s.serverID, packet) })
		}
	case ExecServerStateChanged:
		var packet ServerStatePacket
		if json.Unmarshal(raw, &packet) != nil {
			return
		}
		m.setPlayers(s.serverID, countPlayers(packet.Players))
	case ExecPlayerJoin:
		var packet SyncMessagePacket
		if json.Unmarshal(raw, &packet) != nil || (packet.Player.PlayerUUID == "" && packet.Player.PlayerName == "") {
			s.reply(header, map[string]any{"kick": true, "kick_message": "缺少有效玩家身份。"})
			return
		}
		var config struct {
			RequireBinding bool   `json:"requireBinding"`
			KickMessage    string `json:"kickMessage"`
		}
		server, err := m.db.Get(m.ctx, "servers", s.serverID)
		if err != nil || !server.Enabled || json.Unmarshal([]byte(server.Detail), &config) != nil {
			s.reply(header, map[string]any{"kick": true, "kick_message": "服务器绑定配置暂时不可用，请稍后重试。"})
			return
		}
		if db, ok := m.db.(accessReader); ok {
			var a model.Access
			err := db.State(m.ctx, "access", s.serverID, "policy", &a)
			reason := a.Denied(packet.Player.PlayerUUID, packet.Player.PlayerName, time.Now())
			if err != nil {
				reason = "访问控制暂时不可用，请稍后重试。"
			}
			if reason != "" {
				s.reply(header, map[string]any{"kick": true, "kick_message": reason})
				return
			}
		}
		result := model.BindingJoinResult{}
		if m.call.OnPlayerJoin != nil {
			var err error
			result, err = m.call.OnPlayerJoin(s.serverID, packet, config.RequireBinding, config.KickMessage)
			if err != nil {
				result.Kick = config.RequireBinding
				result.KickMessage = "绑定校验暂时不可用，请稍后重试。"
			}
		} else if config.RequireBinding {
			bound, err := m.db.IsPlayerBoundForServer(m.ctx, s.serverID, packet.Player.PlayerUUID)
			if err != nil || !bound {
				result.Kick = true
				result.KickMessage = config.KickMessage
				if result.KickMessage == "" {
					result.KickMessage = "请先完成账号绑定后再进入服务器。"
				}
			}
		}
		s.reply(header, map[string]any{"kick": result.Kick, "kick_message": result.KickMessage})
	default:
		// Java waits for a callback on requests, but uses an empty ID for events.
		if header.CallbackID != "" {
			result := map[string]any{"error": true, "error_message": "Core 暂不支持该操作", "success": false, "message": "Core 暂不支持该操作"}
			switch header.ExecOp {
			case "CONFIRM_BIND":
				result["bound_platforms"] = ""
			case "INSTALLED_PLUGIN":
				result["plugins"] = map[string]any{}
			case "GET_PLAYER_SKIN":
				result["result"] = 0 // Unsupported
			}
			s.reply(header, result)
		}
	}
}

func (s *session) reply(header PacketHeader, fields map[string]any) {
	fields["op"] = OpCallBack
	fields["callback_id"] = header.CallbackID
	fields["exec_op"] = header.ExecOp
	s.writeJSON(fields)
}

func (m *Manager) replyBinding(s *session, header PacketHeader, name string) {
	var binding model.Binding
	if m.call.OnGetSocialAccount != nil && name != "" {
		if b, err := m.call.OnGetSocialAccount(s.serverID, name); err == nil && b.ServerID == s.serverID {
			binding = b
		}
	}
	account := map[string]string{"platform": binding.PlatformType, "name": binding.DisplayName, "uuid": binding.AccountID}
	bound := binding.AccountID != ""
	switch header.ExecOp {
	case ExecQueryBindStatus:
		accounts := []map[string]string{}
		if bound {
			accounts = append(accounts, account)
		}
		s.reply(header, map[string]any{"is_bound": bound, "social_accounts": accounts})
	case ExecGetBindInfo:
		var names []string
		if bound {
			ctx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
			defer cancel()
			var err error
			names, err = m.db.BoundPlayerNames(ctx, s.serverID, binding.PlatformType, binding.AccountID)
			if err != nil {
				s.reply(header, map[string]any{"error": true, "error_message": "绑定查询失败", "platform": "", "name": "", "id": "", "bind_names": ""})
				return
			}
		}
		s.reply(header, map[string]any{"platform": binding.PlatformType, "name": binding.DisplayName, "id": binding.AccountID, "bind_names": strings.Join(names, ",")})
	default:
		when := ""
		if bound {
			when = binding.BoundAt.Format(time.RFC3339)
		}
		s.reply(header, map[string]any{"time": when, "platform": binding.PlatformType, "name": binding.DisplayName, "uuid": binding.AccountID})
	}
}

// ServerToken extracts the bridge token from a server record's detail JSON.
func ServerToken(record model.Record) string {
	var detail map[string]json.RawMessage
	if json.Unmarshal([]byte(record.Detail), &detail) != nil {
		return ""
	}
	for _, key := range []string{"token", "Token", "serverToken"} {
		if raw, ok := detail[key]; ok {
			var value string
			if json.Unmarshal(raw, &value) == nil && value != "" {
				return value
			}
		}
	}
	return ""
}

func (m *Manager) register(s *session) bool {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return false
	}
	previous := m.sessions[s.serverID]
	if previous == nil && m.maxConnections > 0 && len(m.sessions) >= m.maxConnections {
		m.mu.Unlock()
		return false
	}
	m.sessions[s.serverID] = s
	now := time.Now().UTC()
	m.statuses[s.serverID] = Status{
		ServerID: s.serverID, ServerName: s.serverName, State: "online",
		PluginVersion: s.pluginVersion, ServerDescription: s.description,
		ProtocolVersion: ProtocolVersion, ConnectionID: s.id,
		RemoteAddr: s.remoteAddr, ConnectedAt: &now, LastSeenAt: &now,
	}
	m.mu.Unlock()
	if previous != nil && previous != s {
		m.closeWith(previous, "该服务器已从其他地方连接")
	}
	return true
}

func (m *Manager) unregister(s *session) {
	s.closePending()
	m.mu.Lock()
	if current := m.sessions[s.serverID]; current != s {
		m.mu.Unlock()
		return
	}
	delete(m.sessions, s.serverID)
	status := m.statuses[s.serverID]
	status.State = "offline"
	status.OnlinePlayers = 0
	status.ConnectedAt = nil
	m.statuses[s.serverID] = status
	m.mu.Unlock()
	if m.call.OnState != nil {
		m.call.OnState(s.serverID, false)
	}
}

func (m *Manager) markError(s *session, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions[s.serverID] != s {
		return
	}
	status := m.statuses[s.serverID]
	status.LastError = message
	m.statuses[s.serverID] = status
}

// Close closes hijacked WebSockets, which http.Server.Shutdown does not close.
func (m *Manager) Close() {
	m.closeOnce.Do(func() { m.shutdown(2 * time.Second) })
}

// Each connection and per-server queue owns one worker. Once closed, no new
// workers can start. The final worker signals shutdown without a waiter goroutine.
func (m *Manager) signalDrainedLocked() {
	if m.closed && len(m.connections) == 0 && len(m.queues) == 0 {
		m.drainedOnce.Do(func() { close(m.drained) })
	}
}

func (m *Manager) shutdown(timeout time.Duration) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.signalDrainedLocked()
	connections := make([]*websocket.Conn, 0, len(m.connections))
	for conn := range m.connections {
		connections = append(connections, conn)
	}
	m.mu.Unlock()
	m.cancel()
	for _, conn := range connections {
		_ = conn.Close()
	}
	select {
	case <-m.drained:
	case <-time.After(timeout):
		m.mu.RLock()
		active, queues := len(m.connections), len(m.queues)
		m.mu.RUnlock()
		m.logger.Warn("Bridge 关闭等待超时，仍有回调未退出", "connections", active, "social_workers", queues)
	}
}

func (m *Manager) touch(s *session) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.sessions[s.serverID] != s {
		return false
	}
	status := m.statuses[s.serverID]
	now := time.Now().UTC()
	status.LastSeenAt = &now
	status.State = "online"
	m.statuses[s.serverID] = status
	return true
}

func (m *Manager) adjustPlayers(serverID string, delta int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := m.statuses[serverID]
	status.OnlinePlayers += delta
	if status.OnlinePlayers < 0 {
		status.OnlinePlayers = 0
	}
	m.statuses[serverID] = status
}

func (m *Manager) setPlayers(serverID string, players int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := m.statuses[serverID]
	status.OnlinePlayers = players
	status.PlayersKnown = true
	m.statuses[serverID] = status
}

// Statuses reports every configured server, using the observed state when a
// plugin is connected and "offline" otherwise.
func (m *Manager) Statuses() (map[string]Status, error) {
	records, err := m.db.List(context.Background(), "servers")
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make(map[string]Status, len(records))
	for _, record := range records {
		status, ok := m.statuses[record.ID]
		if !ok {
			status = Status{ServerID: record.ID, ServerName: record.Name, State: "offline"}
		}
		if status.ServerName == "" {
			status.ServerName = record.Name
		}
		result[record.ID] = status
	}
	return result, nil
}

// Status reports one server, returning ErrUnknownServer for unknown ids.
func (m *Manager) Status(serverID string) (Status, error) {
	all, err := m.Statuses()
	if err != nil {
		return Status{}, err
	}
	status, ok := all[serverID]
	if !ok {
		return Status{}, ErrUnknownServer
	}
	return status, nil
}

// SendToChat broadcasts a line to every player on the server.
func (m *Manager) SendToChat(serverID, text string) error {
	return m.SendToChatSegments(serverID, text, nil)
}

func (m *Manager) SendToChatSegments(serverID, text string, segments []adaptertypes.Segment) error {
	s := m.session(serverID)
	if s == nil || !m.canSend(s) {
		return ErrServerOffline
	}
	return s.writeJSON(SendToChatPacket{
		Op:         OpPacket,
		CallbackID: uuid.NewString(),
		ExecOp:     ExecSendToChat,
		Text:       clampChatLine(text),
		Extra:      bridgeSegments(segments),
	})
}

// RunCommand asks the plugin to run a command. An empty player name runs it
// from the console.
func (m *Manager) RunCommand(ctx context.Context, serverID, playerName, command string) ([]byte, error) {
	s := m.session(serverID)
	if s == nil || !m.canSend(s) {
		return nil, ErrServerOffline
	}
	return s.call(ctx, RunCommandPacket{
		Op:         OpPacket,
		ExecOp:     ExecRunCommand,
		PlayerName: playerName,
		Command:    command,
	})
}

// QueryPlaceholders uses the plugin's read-only query, never RUN_COMMAND.
func (m *Manager) QueryPlaceholders(ctx context.Context, serverID, player, query string) (string, error) {
	s := m.session(serverID)
	if s == nil || !m.canSend(s) {
		return "", ErrServerOffline
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	id := uuid.NewString()
	raw, err := s.callPacket(ctx, id, map[string]any{
		"op": OpPacket, "exec_op": ExecPlaceholderQuery, "callback_id": id,
		"player_name": player, "query_text": query,
	})
	if err != nil {
		return "", err
	}
	var reply struct {
		Success bool    `json:"success"`
		Text    *string `json:"text"`
		Error   bool    `json:"error"`
	}
	if json.Unmarshal(raw, &reply) != nil || !reply.Success || reply.Error || reply.Text == nil {
		return "", errors.New("plugin failed to resolve placeholders")
	}
	return *reply.Text, nil
}

// Online reports whether a server currently has an authenticated socket.
func (m *Manager) Online(serverID string) bool {
	return m.session(serverID) != nil
}

// DisconnectServer closes any live bridge session for the server and asks the
// plugin to reconnect. It is used after a token rotation so the old, still
// authenticated session cannot keep sending or receiving messages, and the
// plugin must re-authenticate with the new token on its next connect.
func (m *Manager) DisconnectServer(serverID string) {
	s := m.session(serverID)
	if s == nil {
		return
	}
	m.closeWith(s, "服务器配置或令牌已变更，请重新连接")
}

// Discard a stale read if a local server write completed during the query.
// Both reads share a deadline. Repeated concurrent changes fail closed.
func (m *Manager) authorizationRecord(id string) (model.Record, uint64, error) {
	ctx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
	defer cancel()
	for range 2 {
		revision := m.serverRevision()
		record, err := m.db.Get(ctx, "servers", id)
		if err != nil || revision == m.serverRevision() {
			return record, revision, err
		}
	}
	return model.Record{}, 0, errRevisionConflict
}

// Recheck persisted authorization so an in-flight handshake cannot restore a
// session revoked by a concurrent configuration update or deletion.
func (m *Manager) authorized(s *session) bool {
	record, revision, err := m.authorizationRecord(s.serverID)
	if err != nil || !record.Enabled || !tokensEqual(ServerToken(record), s.token) || m.session(s.serverID) != s {
		return false
	}
	s.rememberAuthorization(revision)
	return true
}

type authorization struct {
	revision uint64
}

type revisionSource interface{ ServerRevision() uint64 }

func (m *Manager) serverRevision() uint64 {
	if source, ok := m.db.(revisionSource); ok {
		return source.ServerRevision()
	}
	return 0
}

func (s *session) rememberAuthorization(revision uint64) {
	s.verified.Store(&authorization{revision})
}

// A single Core process owns the database. Local writes invalidate immediately.
// External changes (including unsupported multi-instance writes) wait up to
// one 5s poll interval before revalidation, plus the query time (up to 3s).
func (m *Manager) canSend(s *session) bool {
	if s.suspended.Load() || m.ctx.Err() != nil {
		return false
	}
	cached := s.verified.Load()
	if cached == nil {
		return false // Identify is still in progress.
	}
	if source, ok := m.db.(revisionSource); ok && cached.revision == source.ServerRevision() {
		// The 5-second ticker refreshes this state and suspends on storage
		// failures. Local Store writes change the revision immediately.
		return true
	}
	return m.sessionAuthorized(s)
}

func (m *Manager) sessionAuthorized(s *session) bool {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	record, revision, err := m.authorizationRecord(s.serverID)
	if m.ctx.Err() != nil {
		return false
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			m.closeWith(s, "服务器授权已失效或暂时不可用")
			return false
		}
		if errors.Is(err, errRevisionConflict) {
			// Configuration is being edited. Keep the session but make the next
			// send or poll revalidate; do not enter the storage-failure grace path.
			if m.logger != nil {
				m.logger.Debug("bridge authorization deferred by concurrent configuration change", "server_id", s.serverID)
			}
			return false
		}
		if m.logger != nil {
			m.logger.Warn("bridge authorization check unavailable", "server_id", s.serverID, "error", err)
		}
		s.suspended.Store(true)
		if s.unavailableSince.IsZero() {
			s.unavailableSince = time.Now()
		}
		if time.Since(s.unavailableSince) >= authGrace {
			m.closeWith(s, "服务器授权检查超时")
		}
		return false
	}
	if record.Enabled && tokensEqual(ServerToken(record), s.token) && m.session(s.serverID) == s {
		s.rememberAuthorization(revision)
		s.unavailableSince = time.Time{}
		s.suspended.Store(false)
		return true
	}
	m.closeWith(s, "服务器授权已失效或暂时不可用")
	return false
}

func (m *Manager) session(serverID string) *session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return nil
	}
	return m.sessions[serverID]
}

func (m *Manager) closeWith(s *session, reason string) {
	s.suspended.Store(true)
	s.writeClose(websocket.CloseNormalClosure, reason)
	_ = s.conn.Close()
}

func countPlayers(value string) int {
	// Bukkit appends a comma after the last player too.
	count := 0
	for _, name := range strings.Split(value, ",") {
		if strings.TrimSpace(name) != "" {
			count++
		}
	}
	return count
}

// session is one authenticated plugin connection.
type session struct {
	id            string
	serverID      string
	serverName    string
	pluginVersion string
	token         string
	remoteAddr    string
	description   string
	conn          *websocket.Conn

	writeMu          sync.Mutex
	pendingMu        sync.Mutex
	pending          map[string]chan []byte
	authMu           sync.Mutex
	verified         atomic.Pointer[authorization]
	unavailableSince time.Time
	suspended        atomic.Bool
}

func (s *session) writeJSON(value any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.writeJSONLocked(value)
}

func (s *session) writeJSONLocked(value any) error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return s.conn.WriteJSON(value)
}

func (s *session) writeClose(code int, reason string) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = s.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason))
}

func (s *session) resolve(callbackID string, raw []byte) {
	if callbackID == "" {
		return
	}
	s.pendingMu.Lock()
	waiter := s.pending[callbackID]
	delete(s.pending, callbackID)
	s.pendingMu.Unlock()
	if waiter != nil {
		select {
		case waiter <- raw:
		default:
		}
	}
}

func (s *session) closePending() {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	for id, waiter := range s.pending {
		delete(s.pending, id)
		close(waiter)
	}
}

func (s *session) call(ctx context.Context, packet RunCommandPacket) ([]byte, error) {
	packet.CallbackID = uuid.NewString()
	return s.callPacket(ctx, packet.CallbackID, packet)
}

type accessReader interface {
	State(context.Context, string, string, string, any) error
}

type BanResult struct {
	State        string `json:"state"`
	Acknowledged int    `json:"acknowledged"`
	Failed       int    `json:"failed"`
}

// EnforceBans uses a fresh roster and the same authenticated connection for
// both requests. The Java plugin acknowledges dispatch, not player departure.
func (m *Manager) EnforceBans(ctx context.Context, serverID string, added model.Access) BanResult {
	s := m.session(serverID)
	if s == nil || !m.sessionAuthorized(s) {
		return BanResult{State: "offline"}
	}
	db, ok := m.db.(accessReader)
	if !ok || ctx.Err() != nil {
		return BanResult{State: "failed"}
	}
	id := uuid.NewString()
	raw, err := s.callPacket(ctx, id, map[string]any{"op": OpPacket, "exec_op": "PLAYER_LIST", "callback_id": id})
	var roster struct {
		ExecOp string            `json:"exec_op"`
		List   []json.RawMessage `json:"list"`
		Error  bool              `json:"error"`
	}
	if err != nil || json.Unmarshal(raw, &roster) != nil || roster.Error || roster.ExecOp != "PLAYER_LIST" || roster.List == nil {
		return BanResult{State: "failed"}
	}
	result := BanResult{State: "no_match"}
	seen := map[string]bool{}
	for _, item := range roster.List {
		var p PlayerInfo
		if json.Unmarshal(item, &p) != nil {
			var name string
			if err := json.Unmarshal(item, &name); err != nil {
				result.Failed++
				continue
			}
			p = PlayerInfo{PlayerName: name}
		}
		if strings.TrimSpace(p.PlayerName) == "" {
			result.Failed++
			continue
		}
		key := strings.ToLower(p.PlayerName)
		if seen[key] || added.Denied(p.PlayerUUID, p.PlayerName, time.Now()) == "" {
			continue
		}
		seen[key] = true
		var latest model.Access
		if ctx.Err() != nil || !m.sessionAuthorized(s) || db.State(ctx, "access", serverID, "policy", &latest) != nil {
			result.Failed++
			continue
		}
		// An administrator may have removed the ban during PLAYER_LIST.
		latest.Whitelist = false
		reason := latest.Denied(p.PlayerUUID, p.PlayerName, time.Now())
		if reason == "" {
			continue
		}
		id := uuid.NewString()
		reply, err := s.callPacket(ctx, id, map[string]any{
			"op": OpPacket, "exec_op": "UN_BIND_NOTIFY", "callback_id": id,
			"player_name": p.PlayerName, "kick_message": reason,
		})
		var ack struct {
			ExecOp string `json:"exec_op"`
			Error  bool   `json:"error"`
		}
		if err != nil || json.Unmarshal(reply, &ack) != nil || ack.Error || ack.ExecOp != "UN_BIND_NOTIFY" {
			result.Failed++
			continue
		}
		result.Acknowledged++
	}
	if result.Failed > 0 {
		result.State = "failed"
	} else if result.Acknowledged > 0 {
		result.State = "acknowledged"
	}
	return result
}

// Query only permits observational RPCs. Server identity comes from the authenticated session.
func (m *Manager) Query(ctx context.Context, serverID, operation string) ([]byte, error) {
	switch operation {
	case "GET_SERVER_INFO", "GET_EXTENSIONS", "PLAYER_LIST":
	default:
		return nil, fmt.Errorf("unsupported observational operation: %s", operation)
	}
	s := m.session(serverID)
	if s == nil || !m.canSend(s) {
		return nil, ErrServerOffline
	}
	id := uuid.NewString()
	return s.callPacket(ctx, id, map[string]any{"op": OpPacket, "exec_op": operation, "callback_id": id})
}

func (s *session) callPacket(ctx context.Context, callbackID string, packet any) ([]byte, error) {
	waiter := make(chan []byte, 1)
	s.pendingMu.Lock()
	s.pending[callbackID] = waiter
	s.pendingMu.Unlock()
	defer func() {
		s.pendingMu.Lock()
		delete(s.pending, callbackID)
		s.pendingMu.Unlock()
	}()
	if err := s.writeJSON(packet); err != nil {
		return nil, err
	}
	select {
	case raw, ok := <-waiter:
		if !ok {
			return nil, ErrServerOffline
		}
		return raw, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

var ErrPlayerUnsupported = errors.New("no player executor")
var ErrPlayerOffline = errors.New("player offline")

// Legacy Bukkit uses player_name only as PAPI context. Require explicit support
// and keep capability, roster and command on one authenticated connection.
func (m *Manager) RunBoundCommand(ctx context.Context, sid, player, line string) ([]byte, error) {
	s := m.session(sid)
	if s == nil || !m.canSend(s) || player == "" {
		return nil, ErrServerOffline
	}
	query := func(op string, out any) bool {
		id := uuid.NewString()
		b, e := s.callPacket(ctx, id, map[string]any{"op": OpPacket, "callback_id": id, "exec_op": op})
		return e == nil && json.Unmarshal(b, out) == nil
	}
	var profile struct {
		Player bool `json:"supports_player_execution"`
		Error  bool
	}
	if !query("GET_SERVER_INFO", &profile) || profile.Error || !profile.Player {
		return nil, ErrPlayerUnsupported
	}
	var list struct {
		List  []json.RawMessage
		Error bool
	}
	if !query("PLAYER_LIST", &list) || list.Error {
		return nil, ErrPlayerOffline
	}
	name, ok := boundRosterName(list.List, player)
	if ok && m.canSend(s) && ctx.Err() == nil {
		id := uuid.NewString()
		return s.callPacket(ctx, id, map[string]any{"op": OpPacket, "callback_id": id, "exec_op": "RUN_PLAYER_COMMAND", "player_name": name, "command": line})
	}
	return nil, ErrPlayerOffline
}

// A name binding is stored in lowercase. Only use the live spelling if the
// roster contains a unique match, even when one spelling is an exact match.
func boundRosterName(list []json.RawMessage, player string) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(player))
	if key == "" {
		return "", false
	}
	var match string
	for _, raw := range list {
		var p PlayerInfo
		if json.Unmarshal(raw, &p) != nil {
			var name string
			if json.Unmarshal(raw, &name) != nil {
				continue
			}
			p.PlayerName = name
		}
		if strings.ToLower(p.PlayerName) != key {
			continue
		}
		if match != "" {
			return "", false
		}
		match = p.PlayerName
	}
	return match, match != ""
}
