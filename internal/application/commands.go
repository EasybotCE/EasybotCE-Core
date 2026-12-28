package application

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"easybot/internal/adapter/types"
	"easybot/internal/model"
	"easybot/internal/plugin"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type CommandAction struct {
	Command           string `json:"command,omitempty"`
	Executor          string `json:"executor,omitempty"`
	Type              string `json:"type"`
	PAPIPlayer        string `json:"papiPlayer,omitempty"`
	TemplateID        string `json:"templateId,omitempty"`
	ItemKey           string `json:"itemKey,omitempty"`
	TextFallback      string `json:"textFallback,omitempty"`
	FallbackOnFailure bool   `json:"fallbackOnFailure,omitempty"`
}
type CommandPeer struct {
	AdapterID string `json:"adapterId"`
	PeerID    string `json:"peerId"`
	PeerType  string `json:"peerType"`
}
type TextCommand struct {
	Conversations  []CommandPeer  `json:"conversations,omitempty"`
	Action         *CommandAction `json:"action,omitempty"`
	RequireBinding bool           `json:"requireBinding,omitempty"`
	Keyword        string         `json:"keyword"`
	Aliases        []string       `json:"aliases"`
	Prefix         string         `json:"prefix"`
	Match          string         `json:"match"`
	Reply          string         `json:"reply"`
	Permission     string         `json:"permission"`
	IdentityID     string         `json:"identityId"`
	AdapterIDs     []string       `json:"adapterIds"`
	PeerTypes      []string       `json:"peerTypes"`
	PeerIDs        []string       `json:"peerIds"`
	UserIDs        []string       `json:"userIds"`
	MinArgs        int            `json:"minArgs"`
	MaxArgs        int            `json:"maxArgs"`
	UserCooldown   int            `json:"userCooldown"`
	PeerCooldown   int            `json:"peerCooldown"`
	PerMinute      int            `json:"perMinute"`
}
type CommandMember struct {
	AdapterID string `json:"adapterId"`
	Platform  string `json:"platform"`
	UserID    string `json:"userId"`
	Role      string `json:"role"`
}
type CommandIdentity struct {
	Members []CommandMember      `json:"members,omitempty"`
	Rule    *CommandIdentityRule `json:"rule,omitempty"`
}
type CommandDecision struct {
	papiPlayer string
	ServerID   string   `json:"serverId,omitempty"`
	CommandID  string   `json:"commandId,omitempty"`
	Matched    bool     `json:"matched"`
	Allowed    bool     `json:"allowed"`
	Reason     string   `json:"reason"`
	Args       []string `json:"args"`
	Reply      string   `json:"reply,omitempty"`
}
type CommandAudit = model.CommandAudit
type CommandRepository interface {
	RecordRepository
	SocialGroup(context.Context, string, string, string) (model.SocialGroup, error)
	ReserveCommand(context.Context, CommandAudit) (bool, error)
	FinishCommand(context.Context, CommandAudit) error
	CommandAudits(context.Context) ([]CommandAudit, error)
}

// ScopedCommandRepository supplies server-owned candidates and conversation
// policies. Execution and diagnostics both require this scope-aware repository.
type ScopedCommandRepository interface {
	CommandRepository
	ListScoped(context.Context, string, string) ([]Record, error)
	ServerHasConversation(context.Context, string, string, string, string) (bool, error)
	ServerSocialGroup(context.Context, string, string, string, string) (model.ServerSocialGroup, error)
	ServerForConversation(context.Context, string, string, string) (string, error)
	ServerIDsForConversation(context.Context, string, string, string) ([]string, error)
	ServerConversationPolicy(context.Context, string, string, string) (bool, bool, error)
}
type CommandSender interface {
	SendReply(context.Context, string, string, string, string, string) (string, error)
}
type ImageTemplateExecutor interface {
	RenderCommandImage(context.Context, types.Event, string, string) ([]byte, error)
	SendCommandImage(context.Context, types.Event, []byte) error
}
type Commands struct {
	game         GameExecutor
	notify       func(string, string, string)
	repository   CommandRepository
	sender       CommandSender
	images       ImageTemplateExecutor
	placeholders PlaceholderResolver
	events       CommandEventPublisher
	plugins      PluginCommandSource
	logger       *slog.Logger
	mu           sync.Mutex
	cooldown     map[string]time.Time
	windows      map[string][]time.Time
	slots        chan struct{}
	now          func() time.Time
}

// CommandEventPublisher forwards server-scoped command events to plugins.
type CommandEventPublisher interface {
	Publish(context.Context, plugin.EventEnvelope) (plugin.PublishResult, error)
}

// AccountBindingChecker resolves whether a social account is bound on a server.
type AccountBindingChecker interface {
	IsAccountBoundForServer(context.Context, string, string, string) (bool, error)
}

func NewCommands(repo CommandRepository, sender CommandSender, logger *slog.Logger) *Commands {
	return &Commands{repository: repo, sender: sender, logger: logger, cooldown: map[string]time.Time{}, windows: map[string][]time.Time{}, slots: make(chan struct{}, 4), now: time.Now}
}

func (s *Commands) SetImageExecutor(executor ImageTemplateExecutor)       { s.images = executor }
func (s *Commands) SetExtensionPublisher(publisher CommandEventPublisher) { s.events = publisher }

func (s *Commands) publish(ctx context.Context, eventType, serverID string, payload any) {
	if s.events == nil || serverID == "" {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = s.events.Publish(ctx, plugin.EventEnvelope{
		Type: eventType, ServerID: serverID, OccurredAt: time.Now().UTC(), Source: "command",
		Payload: json.RawMessage(raw),
	})
}

// requireBound enforces the optional per-command binding requirement. A missing
// binding checker fails closed: the command is rejected rather than executed
// as if the player were bound.
func (s *Commands) requireBound(ctx context.Context, serverID string, e types.Event) (bool, string) {
	checker, ok := s.repository.(AccountBindingChecker)
	if !ok {
		return false, "binding_check_unavailable"
	}
	platform := e.Platform
	if platform == "" {
		platform = "qq"
	}
	bound, err := checker.IsAccountBoundForServer(ctx, serverID, platform, e.SenderID)
	if err != nil {
		return false, "binding_check_failed"
	}
	if !bound {
		return false, "binding_required"
	}
	return true, ""
}
func ValidateCommandRecord(item Record) error {
	bad := func(message string) error { return &ValidationError{Message: message} }
	if item.Kind == "command-identities" {
		var identity CommandIdentity
		if json.Unmarshal([]byte(item.Detail), &identity) != nil {
			return bad("命令身份配置必须为有效 JSON")
		}
		if identity.Rule != nil {
			if len(identity.Members) != 0 {
				return bad("规则树和旧成员规则不能同时配置")
			}
			count := 0
			if err := validateIdentityRule(identity.Rule, 1, &count); err != nil {
				return bad(err.Error())
			}
			return nil
		}
		if len(identity.Members) == 0 || len(identity.Members) > 1000 {
			return bad("命令身份需要 1–1000 条成员规则")
		}
		for _, m := range identity.Members {
			if err := validateCommandMember(m); err != nil {
				return bad(err.Error())
			}
		}
		return nil
	}
	if item.Kind != "commands" {
		return nil
	}
	_, err := ParseCommandDefinition(item.Detail)
	return err
}

// ParseCommandDefinition validates the static definition. Server-scoped
// references must still be checked against the current repository.
func ParseCommandDefinition(detail string) (TextCommand, error) {
	if IsPreviewCommandConfig(detail) {
		return TextCommand{}, &ValidationError{Message: "旧版预览配置不参与运行，请按文本命令格式重新配置"}
	}
	var c TextCommand
	if json.Unmarshal([]byte(detail), &c) != nil {
		return TextCommand{}, &ValidationError{Message: "命令配置必须为 JSON"}
	}
	return c, validateTextCommand(c)
}

func validateTextCommand(c TextCommand) error {
	bad := func(message string) error { return &ValidationError{Message: message} }
	if c.Action != nil {
		if c.Action.Type != "text" && c.Action.Type != "image-template" && c.Action.Type != "papi" && c.Action.Type != "minecraft" {
			return bad("命令动作类型无效")
		}
		if c.Action.Type == "minecraft" && !validGame(c.Action) {
			return bad("需要单条预设游戏指令和有效执行身份，仅支持独立参数 {arg1} 至 {arg32}")
		}
		if c.Action.Type == "papi" {
			if p := c.Action.PAPIPlayer; p != "" && p != "auto" && p != "bound" && p != "server" {
				return bad("PAPI 玩家来源无效")
			}
			if n := len(papiTokens(c.Reply)); n == 0 || n > 32 {
				return bad("PAPI 回复需要 1–32 个不同的 %扩展_参数% 占位符")
			}
		}
		if c.Action.Type == "image-template" {
			if c.Action.TemplateID == "" || c.Action.ItemKey == "" {
				return bad("图片命令必须选择模板和子模板")
			}
			if c.Action.FallbackOnFailure && (strings.TrimSpace(c.Action.TextFallback) == "" || len(c.Action.TextFallback) > 4000) {
				return bad("启用图片失败降级时，文本回退内容必须为 1–4000 字节")
			}
		}
	}
	replyRequired := c.Action == nil || (c.Action.Type != "image-template" && c.Action.Type != "minecraft")
	if c.Keyword == "" || len(c.Keyword) > 256 || len(c.Prefix) > 32 || len(c.Aliases) > 32 || (replyRequired && len(c.Reply) == 0) || len(c.Reply) > 4000 {
		return bad("关键词、别名或回复长度无效（回复最多 4000 字节）")
	}
	if c.Match != "exact" && c.Match != "regex" {
		return bad("匹配方式必须为 exact 或 regex")
	}
	if c.Match == "regex" {
		if _, err := regexp.Compile("^(?:" + c.Keyword + ")$"); err != nil {
			return bad("正则表达式无效（使用 Go RE2 语法）")
		}
		if len(c.Aliases) > 0 {
			return bad("正则命令不支持别名")
		}
	}
	for _, alias := range append([]string{c.Keyword}, c.Aliases...) {
		if strings.TrimSpace(alias) == "" || len(alias) > 256 || (c.Match == "exact" && strings.ContainsAny(alias, " \t\r\n")) {
			return bad("精确匹配的关键词和别名必须为单个词")
		}
	}
	if c.Permission != "all" && c.Permission != "admin" && c.Permission != "owner" && c.Permission != "custom" {
		return bad("权限必须为 all/admin/owner/custom；游戏绑定权限本期不开放")
	}
	if c.Permission == "custom" && c.IdentityID == "" {
		return bad("请选择命令身份")
	}
	if c.MinArgs < 0 || c.MaxArgs < c.MinArgs || c.MaxArgs > 32 || c.UserCooldown < 0 || c.UserCooldown > 86400 || c.PeerCooldown < 0 || c.PeerCooldown > 86400 || c.PerMinute < 1 || c.PerMinute > 600 {
		return bad("参数数目、冷却或每分钟限额无效（限额 1–600）")
	}
	for _, peer := range c.Conversations {
		if peer.AdapterID == "" || peer.PeerID == "" || (peer.PeerType != "group" && peer.PeerType != "channel" && peer.PeerType != "private") {
			return bad("请选择有效的会话")
		}
	}
	for _, kind := range c.PeerTypes {
		if kind != "group" && kind != "private" && kind != "channel" {
			return bad("会话类型无效")
		}
	}
	for _, list := range [][]string{c.AdapterIDs, c.PeerTypes, c.PeerIDs, c.UserIDs} {
		if len(list) > 1000 {
			return bad("范围列表过长")
		}
		for _, v := range list {
			if v == "" || len(v) > 128 {
				return bad("范围 ID 无效")
			}
		}
	}
	return nil
}
func includes(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func inScope(values []string, value string) bool { return len(values) == 0 || includes(values, value) }

// scopeEvent resolves a social message to the server whose conversation has
// command consumption enabled. Platform payloads never supply this identity.
func (s *Commands) scopeEvent(ctx context.Context, expectedServerID string, e types.Event) (types.Event, error) {
	// Never trust a server ID supplied by a platform payload or simulation body.
	e.ServerID = ""
	if e.MessageType == "" || e.MessageType == "private" && e.PeerID == "" {
		return e, nil
	}
	repository, ok := s.repository.(ScopedCommandRepository)
	if !ok {
		return e, &ValidationError{Message: "服务器命令存储不可用"}
	}
	if expectedServerID != "" {
		linked, err := repository.ServerHasConversation(ctx, expectedServerID, e.AdapterID, e.MessageType, e.PeerID)
		if err != nil {
			return e, err
		}
		if !linked {
			return e, &ValidationError{Message: "会话未关联到当前服务器"}
		}
	}
	if expectedServerID != "" {
		e.ServerID = expectedServerID
		return e, nil
	}
	serverID, err := repository.ServerForConversation(ctx, e.AdapterID, e.MessageType, e.PeerID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return e, err
	}
	if err == nil {
		e.ServerID = serverID
	}
	return e, nil
}

func (s *Commands) candidates(ctx context.Context, e types.Event) ([]Record, types.Event, error) {
	return s.candidatesForServer(ctx, "", e)
}

func (s *Commands) candidatesForServer(ctx context.Context, expectedServerID string, e types.Event) ([]Record, types.Event, error) {
	e, err := s.scopeEvent(ctx, expectedServerID, e)
	if err != nil {
		return nil, e, err
	}
	repository, ok := s.repository.(ScopedCommandRepository)
	if !ok {
		return nil, e, &ValidationError{Message: "服务器命令存储不可用"}
	}
	if e.ServerID != "" {
		items, err := repository.ListScoped(ctx, "commands", e.ServerID)
		return items, e, err
	}
	if expectedServerID != "" {
		return nil, e, &ValidationError{Message: "会话未关联到当前服务器"}
	}
	// Commands are server-owned. A conversation without a unique active server
	// association must not execute a command from an arbitrary/global scope.
	return []Record{}, e, nil
}

func (s *Commands) inspect(ctx context.Context, item Record, e types.Event) (CommandDecision, TextCommand) {
	d := CommandDecision{ServerID: e.ServerID, CommandID: item.ID, Reason: "no_match", Args: []string{}}
	var c TextCommand
	if item.ServerID == "" || item.ServerID != e.ServerID {
		return d, c
	}
	if ValidateCommandRecord(item) != nil || json.Unmarshal([]byte(item.Detail), &c) != nil {
		d.Reason = "invalid_config"
		return d, c
	}
	if !item.Enabled {
		d.Reason = "disabled"
		return d, c
	}
	text := strings.TrimSpace(e.Content)
	if len(text) > 8192 || !strings.HasPrefix(text, c.Prefix) {
		return d, c
	}
	text = strings.TrimPrefix(text, c.Prefix)
	if c.Match == "regex" {
		re, _ := regexp.Compile("^(?:" + c.Keyword + ")$")
		matches := re.FindStringSubmatch(text)
		if matches == nil {
			return d, c
		}
		d.Args = matches[1:]
	} else {
		fields := strings.Fields(text)
		if len(fields) == 0 || (fields[0] != c.Keyword && !includes(c.Aliases, fields[0])) {
			return d, c
		}
		d.Args = fields[1:]
	}
	d.Matched = true
	d.Reason = "denied"
	if e.Type != "message" || e.IsBot || e.SenderID == "" || e.PeerID == "" || e.AdapterID == "" || (e.SelfID != "" && e.SelfID == e.SenderID) {
		d.Reason = "invalid_event"
		return d, c
	}
	if e.MessageType != "group" && e.MessageType != "channel" && e.MessageType != "private" {
		d.Reason = "invalid_event"
		return d, c
	}
	server, err := s.repository.Get(ctx, "servers", e.ServerID)
	if err != nil || !server.Enabled {
		d.Reason = "server_disabled"
		return d, c
	}
	repository, ok := s.repository.(ScopedCommandRepository)
	if !ok {
		d.Reason = "group_commands_disabled"
		return d, c
	}
	g, err := repository.ServerSocialGroup(ctx, e.ServerID, e.AdapterID, e.MessageType, e.PeerID)
	if err != nil || !g.Enabled || !g.CommandsEnabled {
		d.Reason = "group_commands_disabled"
		return d, c
	}
	if len(g.AllowedCommands) > 0 && !includes(g.AllowedCommands, item.ID) {
		d.Reason = "group_command_not_allowed"
		return d, c
	}
	matchedPeer := len(c.Conversations) == 0
	for _, p := range c.Conversations {
		if p.AdapterID == e.AdapterID && p.PeerType == e.MessageType && p.PeerID == e.PeerID {
			matchedPeer = true
			break
		}
	}
	if !matchedPeer || !inScope(c.AdapterIDs, e.AdapterID) || !inScope(c.PeerTypes, e.MessageType) || !inScope(c.PeerIDs, e.PeerID) || !inScope(c.UserIDs, e.SenderID) {
		d.Reason = "scope_denied"
		return d, c
	}
	allowed := c.Permission == "all" || (c.Permission == "admin" && (e.SenderRole == "admin" || e.SenderRole == "owner")) || (c.Permission == "owner" && e.SenderRole == "owner")
	if c.Permission == "custom" {
		record, err := s.repository.Get(ctx, "command-identities", c.IdentityID)
		var identity CommandIdentity
		if err == nil && record.ServerID == e.ServerID && record.Enabled && ValidateCommandRecord(record) == nil && json.Unmarshal([]byte(record.Detail), &identity) == nil {
			if identity.Rule != nil {
				matched, matchErr := s.matchIdentityRule(ctx, identity.Rule, e)
				allowed = matchErr == nil && matched
			} else {
				for _, m := range identity.Members {
					if m.AdapterID == e.AdapterID && m.Platform == e.Platform && (m.UserID == "" || m.UserID == e.SenderID) && (m.Role == "" || m.Role == e.SenderRole) {
						allowed = true
						break
					}
				}
			}
		}
	}
	if !allowed {
		d.Reason = "permission_denied"
		return d, c
	}
	if needsPAPIPlayer(c) || (c.Action != nil && c.Action.Type == "minecraft" && c.Action.Executor == "player") {
		d.papiPlayer, d.Reason = s.papiPlayer(ctx, e)
		if d.Reason != "" {
			return d, c
		}
	} else if c.RequireBinding {
		if bound, reason := s.requireBound(ctx, e.ServerID, e); !bound {
			d.Reason = reason
			return d, c
		}
	}
	if len(d.Args) < c.MinArgs || len(d.Args) > c.MaxArgs {
		d.Reason = "invalid_arguments"
		return d, c
	}
	d.Reply = commandReply(c.Reply, e, d.Args, nil)
	if c.Action != nil && c.Action.Type == "minecraft" {
		if e.MessageType != "group" || strings.ContainsAny(e.Content, "\r\n\x00") {
			d.Reason = "game_unsafe"
			return d, c
		}
		var ok bool
		d.Reply, ok = gameLine(c.Action.Command, d.Args)
		if !ok {
			d.Reason = "game_unsafe"
			return d, c
		}
	}
	if len(d.Reply) > 4000 {
		d.Reason = "reply_too_long"
		d.Reply = ""
		return d, c
	}
	d.Allowed = true
	d.Reason = "allowed"
	return d, c
}
func (s *Commands) Simulate(ctx context.Context, id string, e types.Event) (CommandDecision, error) {
	return s.simulateForServer(ctx, "", id, e)
}

func (s *Commands) SimulateForServer(ctx context.Context, serverID, id string, e types.Event) (CommandDecision, error) {
	return s.simulateForServer(ctx, serverID, id, e)
}

func (s *Commands) simulateForServer(ctx context.Context, serverID, id string, e types.Event) (CommandDecision, error) {
	if err := ValidateSimulationEvent(e); err != nil {
		return CommandDecision{}, err
	}
	item, err := s.repository.Get(ctx, "commands", id)
	if err != nil {
		return CommandDecision{}, err
	}
	e, err = s.scopeEvent(ctx, serverID, e)
	if err != nil {
		return CommandDecision{}, err
	}
	if item.ServerID != e.ServerID {
		return CommandDecision{}, &ValidationError{Message: "命令不属于当前服务器"}
	}
	d, _ := s.inspect(ctx, item, e)
	return d, nil
}
func (s *Commands) limits(id string, c TextCommand, e types.Event, consume bool) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for key, until := range s.cooldown {
		if !until.After(now) {
			delete(s.cooldown, key)
		}
	}
	for key, window := range s.windows {
		n := 0
		for _, at := range window {
			if now.Sub(at) < time.Minute {
				window[n] = at
				n++
			}
		}
		if n == 0 {
			delete(s.windows, key)
		} else {
			s.windows[key] = window[:n]
		}
	}
	base := e.ServerID + "\x00" + id + "\x00" + e.AdapterID
	peer := base + "\x00" + e.MessageType + "\x00" + e.PeerID
	user := peer + "\x00" + e.SenderID
	if s.cooldown[user].After(now) {
		return "user_cooldown"
	}
	if s.cooldown[peer].After(now) {
		return "peer_cooldown"
	}
	if len(s.windows[base]) >= c.PerMinute {
		return "rate_limited"
	}
	if len(s.cooldown) >= 10000 || len(s.windows) >= 10000 {
		return "capacity_limited"
	}
	if consume {
		if c.UserCooldown > 0 {
			s.cooldown[user] = now.Add(time.Duration(c.UserCooldown) * time.Second)
		}
		if c.PeerCooldown > 0 {
			s.cooldown[peer] = now.Add(time.Duration(c.PeerCooldown) * time.Second)
		}
		s.windows[base] = append(s.windows[base], now)
	}
	return ""
}
func (s *Commands) Handle(ctx context.Context, e types.Event) error {
	repository, ok := s.repository.(ScopedCommandRepository)
	if !ok {
		return &ValidationError{Message: "服务器命令存储不可用"}
	}
	serverIDs, err := repository.ServerIDsForConversation(ctx, e.AdapterID, e.MessageType, e.PeerID)
	if err != nil {
		s.logger.Error("命令会话服务器读取失败", "adapter", e.AdapterID, "peer", e.PeerID)
		return err
	}
	for _, serverID := range serverIDs {
		if err := s.handleForServer(ctx, serverID, e); err != nil {
			return err
		}
	}
	return nil
}

// PluginCommandSource supplies plugin-registered commands for one server and
// executes them. A nil source, or a source returning an empty list, leaves the
// database-owned command path unchanged.
type PluginCommandSource interface {
	PluginCommands(serverID string) []plugin.PluginCommandMeta
	InvokePluginCommand(ctx context.Context, pluginID, serverID, id string, args []string) (any, error)
}

func (s *Commands) SetPluginCommands(source PluginCommandSource) { s.plugins = source }

// matchPluginCommand applies the same prefix, match mode and keyword rules as
// database-owned commands, keeping plugin commands indistinguishable to users.
// The prefix is stripped before matching; a command without a prefix matches
// the whole message.
func matchPluginCommand(meta plugin.PluginCommandMeta, content string) ([]string, bool) {
	text := strings.TrimSpace(content)
	if len(text) > 8192 {
		return nil, false
	}
	if len(meta.Prefix) > 32 || !strings.HasPrefix(text, meta.Prefix) {
		return nil, false
	}
	text = strings.TrimPrefix(text, meta.Prefix)
	if meta.Match == "regex" {
		re, err := regexp.Compile("^(?:" + meta.Keyword + ")$")
		if err != nil {
			return nil, false
		}
		matches := re.FindStringSubmatch(text)
		if matches == nil {
			return nil, false
		}
		return matches[1:], true
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return nil, false
	}
	if fields[0] != meta.Keyword && !includes(meta.Aliases, fields[0]) {
		return nil, false
	}
	return fields[1:], true
}

// handlePluginCommands runs the first matching plugin command for a server. It
// reports whether a command matched so the database path can be skipped.
func (s *Commands) handlePluginCommands(ctx context.Context, serverID string, e types.Event) (bool, error) {
	if s.plugins == nil || serverID == "" {
		return false, nil
	}
	for _, meta := range s.plugins.PluginCommands(serverID) {
		args, matched := matchPluginCommand(meta, e.Content)
		if !matched {
			continue
		}
		if meta.Permission == "admin" && e.SenderRole != "admin" && e.SenderRole != "owner" {
			s.logger.Info("插件命令被拒绝", "plugin", meta.PluginID, "command", meta.ID, "reason", "permission_denied")
			return true, nil
		}
		if meta.Permission == "owner" && e.SenderRole != "owner" {
			s.logger.Info("插件命令被拒绝", "plugin", meta.PluginID, "command", meta.ID, "reason", "permission_denied")
			return true, nil
		}
		s.publish(ctx, "command.before_execute", serverID, map[string]any{
			"pluginId": meta.PluginID, "commandId": meta.ID, "args": args,
			"adapterId": e.AdapterID, "peerType": e.MessageType, "peerId": e.PeerID, "actor": e.SenderID,
		})
		result, err := s.plugins.InvokePluginCommand(ctx, meta.PluginID, serverID, meta.ID, args)
		state, reason := "accepted", "plugin_command_completed"
		if err != nil {
			state, reason = "failed", "plugin_command_failed"
			s.logger.Warn("插件命令执行失败", "plugin", meta.PluginID, "command", meta.ID, "error", err)
		}
		s.publish(ctx, "command.after_execute", serverID, map[string]any{
			"pluginId": meta.PluginID, "commandId": meta.ID, "state": state, "reason": reason, "result": result,
		})
		// Deliver a textual result when the plugin returns one; non-string
		// results are suppressed to avoid leaking structured data into chat.
		if text, ok := result.(string); ok && text != "" && s.sender != nil {
			sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if sendErr := s.sendReply(sendCtx, e, text); sendErr != nil {
				s.logger.Warn("插件命令回复发送失败", "plugin", meta.PluginID, "command", meta.ID, "error", sendErr)
			}
		}
		return true, nil
	}
	return false, nil
}

func (s *Commands) handleForServer(ctx context.Context, serverID string, e types.Event) error {
	items, scopedEvent, err := s.candidatesForServer(ctx, serverID, e)
	if err != nil {
		s.logger.Error("命令列表读取失败", "server_id", serverID)
		return err
	}
	e = scopedEvent
	if handled, err := s.handlePluginCommands(ctx, serverID, e); err != nil || handled {
		return err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	for _, item := range items {
		d, c := s.inspect(ctx, item, e)
		if !d.Matched {
			continue
		}
		if d.Allowed {
			if reason := s.limits(item.ID, c, e, false); reason != "" {
				d.Allowed = false
				d.Reason = reason
			}
		}

		started := time.Now()
		eventID := e.ID
		if eventID == "" {
			eventID = e.MessageID
		}
		if eventID == "" {
			eventID = fmt.Sprint(started.UnixNano())
		}
		sum := sha256.Sum256([]byte(e.ServerID + "\x00" + e.AdapterID + "\x00" + e.MessageType + "\x00" + e.PeerID + "\x00" + e.SenderID + "\x00" + eventID + "\x00" + item.ID))
		audit := CommandAudit{ID: hex.EncodeToString(sum[:]), ServerID: e.ServerID, CommandID: item.ID, AdapterID: e.AdapterID, PeerType: e.MessageType, PeerID: e.PeerID, SenderID: e.SenderID, EventID: eventID, State: "reserved", Reason: d.Reason}
		reserved, err := s.repository.ReserveCommand(ctx, audit)
		if err != nil {
			return err
		}
		if !reserved {
			return nil
		}
		if d.Allowed {
			if reason := s.limits(item.ID, c, e, true); reason != "" {
				d.Allowed = false
				d.Reason = reason
			}
		}
		if !d.Allowed {
			audit.State = "rejected"
			audit.Reason = d.Reason
		} else {
			s.publish(ctx, "command.before_execute", e.ServerID, map[string]any{
				"commandId": item.ID, "keyword": c.Keyword, "args": d.Args,
				"adapterId": e.AdapterID, "peerType": e.MessageType, "peerId": e.PeerID, "actor": e.SenderID,
				"eventId": eventID,
			})
			select {
			case s.slots <- struct{}{}:
				sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				imageFailure := ""
				papiFailure := ""
				if c.Action != nil && c.Action.Type == "image-template" {
					if s.images == nil {
						err = fmt.Errorf("template renderer unavailable")
						imageFailure = "template_renderer_unavailable"
					} else if png, renderErr := s.images.RenderCommandImage(sendCtx, e, c.Action.TemplateID, c.Action.ItemKey); renderErr != nil {
						err = fmt.Errorf("template render: %w", renderErr)
						imageFailure = "template_render_failed"
					} else if sendErr := s.images.SendCommandImage(sendCtx, e, png); sendErr != nil {
						err = fmt.Errorf("image delivery: %w", sendErr)
						imageFailure = "image_delivery_failed"
					}
					if err != nil && c.Action.FallbackOnFailure && c.Action.TextFallback != "" && s.sender != nil {
						fallbackErr := s.sendReply(sendCtx, e, c.Action.TextFallback)
						if fallbackErr == nil {
							err = nil
						} else {
							err = fmt.Errorf("%s; fallback: %w", err, fallbackErr)
						}
					}
				} else if c.Action != nil && c.Action.Type == "minecraft" {
					audit.State, audit.Reason = s.executeGame(sendCtx, e, d)
				} else if s.sender == nil {
					err = fmt.Errorf("sender unavailable")
				} else if c.Action != nil && c.Action.Type == "papi" {
					var reply string
					reply, papiFailure = s.resolvePAPI(sendCtx, e, c, d)
					if papiFailure == "" {
						err = s.sendReply(sendCtx, e, reply)
					} else {
						err = errors.New(papiFailure)
					}
				} else {
					err = s.sendReply(sendCtx, e, d.Reply)
				}
				cancel()
				<-s.slots
				if c.Action != nil && c.Action.Type == "minecraft" {
					break
				}
				audit.State = "accepted"
				audit.Reason = "platform_accepted"
				if c.Action != nil && c.Action.Type == "image-template" {
					if err == nil && imageFailure == "" {
						audit.Reason = "image_delivered"
					} else if imageFailure != "" {
						audit.Reason = imageFailure + "_fallback_sent"
					}
				}
				if err != nil {
					audit.State = "failed"
					audit.Reason = "send_failed_or_unconfirmed"
					if papiFailure != "" {
						audit.Reason = papiFailure
					}
					if c.Action != nil && c.Action.Type == "image-template" {
						audit.Reason = "image_delivery_failed"
					}
					if apiErr, ok := err.(*types.APIError); ok {
						audit.Reason = apiErr.Code
					}
				}
			default:
				audit.State = "rejected"
				audit.Reason = "concurrency_limited"
			}
		}
		audit.DurationMS = time.Since(started).Milliseconds()
		if s.notify != nil && audit.State != "rejected" {
			s.notify(serverID, audit.ID, audit.State)
		}
		if err = s.repository.FinishCommand(ctx, audit); err != nil {
			s.logger.Error("命令审计写入失败", "server_id", e.ServerID, "execution", audit.ID)
			return err
		}
		s.publish(ctx, "command.after_execute", e.ServerID, map[string]any{
			"commandId": item.ID, "state": audit.State, "reason": audit.Reason,
			"durationMs": audit.DurationMS, "eventId": eventID, "executionId": audit.ID,
			"image": c.Action != nil && c.Action.Type == "image-template",
		})
		s.logger.Info("命令处理", "server_id", e.ServerID, "command", item.ID, "adapter", e.AdapterID, "peer", e.PeerID, "event", eventID, "result", audit.State, "reason", audit.Reason, "duration_ms", audit.DurationMS)
		return nil // one matched command per event; stable ID order resolves collisions
	}
	return nil
}

func (s *Commands) sendReply(ctx context.Context, e types.Event, reply string) error {
	for attempt := 0; attempt < 3; attempt++ {
		_, err := s.sender.SendReply(ctx, e.AdapterID, e.MessageType, e.PeerID, reply, e.MessageID)
		if err == nil {
			return nil
		}
		apiErr, ok := err.(*types.APIError)
		// Only retry explicit non-acceptance. A network timeout may have delivered
		// the message and must remain unconfirmed rather than duplicate a reply.
		if !ok || !apiErr.Retryable || (apiErr.Code != "adapter_rate_limited" && apiErr.Code != "adapter_offline") || attempt == 2 {
			return err
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}
