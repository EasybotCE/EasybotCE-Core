package qqbot

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	adaptertypes "easybot/internal/adapter/types"
	"easybot/internal/security"
	"github.com/gorilla/websocket"
)

type State = adaptertypes.State

const (
	StateStopped      = adaptertypes.StateStopped
	StateStarting     = adaptertypes.StateStarting
	StateConnected    = adaptertypes.StateConnected
	StateReconnecting = adaptertypes.StateReconnecting
	StateStopping     = adaptertypes.StateStopping
	StateFailed       = adaptertypes.StateFailed
)

type Status = adaptertypes.Status
type Event = adaptertypes.Event
type APIError = adaptertypes.APIError

const (
	// 2026-08-10 起 QQ 机器人开放平台统一接口域名；保留配置覆盖以兼容本地模拟器。
	qqAPIBase     = "https://api.bot.qq.com"
	qqTokenURL    = "https://api.bot.qq.com/app/getAppAccessToken"
	qqGatewayPath = "/gateway"
	// 1<<24 GROUP_MEMBER_EVENT（群成员/入群申请）；1<<25 GROUP_AND_C2C_EVENT；
	// 1<<30 为原有默认事件订阅，保留以兼容既有配置。
	qqDefaultIntents = (1 << 0) | (1 << 24) | (1 << 25) | (1 << 30)
	// QQ 官方 Bot 只通过 Gateway WebSocket 长连接接收事件。
	qqTransport = "gateway"
	// 仅 50000000-59999999 服务端内部错误按官方建议做有限次指数退避重试。
	qqMaxServerRetries = 2
)

// QQConfig is the official QQ Bot credential and Gateway configuration.
// Legacy "Mode" keys from configurations saved before Webhook removal are ignored.
type QQConfig struct {
	AppID      string `json:"AppID"`
	BotOpenID  string `json:"BotOpenID"`
	AppSecret  string `json:"AppSecret"`
	Intents    int    `json:"Intents"`
	APIBase    string `json:"APIBase"`
	GatewayURL string `json:"GatewayURL"`
	TokenURL   string `json:"TokenURL"`
	Heartbeat  int    `json:"HeartbeatInterval"`
}

func ParseQQConfig(raw json.RawMessage) (QQConfig, error) {
	c := QQConfig{APIBase: qqAPIBase, TokenURL: qqTokenURL, Heartbeat: 30000, Intents: qqDefaultIntents}
	if len(raw) != 0 && string(raw) != "null" && string(raw) != "{}" {
		if err := json.Unmarshal(raw, &c); err != nil {
			return QQConfig{}, &APIError{Code: "adapter_config_invalid", Message: "QQ Bot 配置不是有效 JSON"}
		}
	}
	if c.APIBase == "" {
		c.APIBase = qqAPIBase
	}
	if c.TokenURL == "" {
		c.TokenURL = qqTokenURL
	}
	if c.Intents == 0 {
		c.Intents = qqDefaultIntents
	}
	if c.AppID == "" || c.AppSecret == "" {
		var aliases struct {
			AppID     string `json:"appId"`
			AppSecret string `json:"appSecret"`
		}
		_ = json.Unmarshal(raw, &aliases)
		if c.AppID == "" {
			c.AppID = aliases.AppID
		}
		if c.AppSecret == "" {
			c.AppSecret = aliases.AppSecret
		}
	}
	if c.Heartbeat < 1000 || c.Heartbeat > 300000 {
		c.Heartbeat = 30000
	}
	if strings.TrimSpace(c.AppID) == "" || strings.TrimSpace(c.AppSecret) == "" {
		return QQConfig{}, &APIError{Code: "adapter_config_invalid", Message: "QQ Bot 必须配置 AppID 和 AppSecret"}
	}
	if c.BotOpenID != "" && !regexp.MustCompile(`^[0-9A-Za-z]{1,128}$`).MatchString(c.BotOpenID) {
		return QQConfig{}, &APIError{Code: "adapter_config_invalid", Message: "机器人群 OpenID 必须为 1-128 位字母或数字"}
	}
	for _, value := range []string{c.APIBase, c.TokenURL} {
		u, err := url.ParseRequestURI(value)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))) {
			return QQConfig{}, &APIError{Code: "adapter_config_invalid", Message: "API/Token 地址必须为 HTTPS（本地模拟器允许 HTTP）"}
		}
	}
	if c.GatewayURL != "" {
		u, err := url.ParseRequestURI(c.GatewayURL)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "ws" && u.Scheme != "wss") {
			return QQConfig{}, &APIError{Code: "adapter_config_invalid", Message: "Gateway 地址必须为 ws:// 或 wss://"}
		}
	}
	return c, nil
}

type qqToken struct {
	Code        int             `json:"code"`
	Message     string          `json:"message"`
	AccessToken string          `json:"access_token"`
	ExpiresIn   json.RawMessage `json:"expires_in"`
}
type qqGateway struct {
	URL string `json:"url"`
}

var leadingMentionTarget = regexp.MustCompile(`^<@!?([0-9A-Za-z]+)>\s*`)

var leadingBotMention = regexp.MustCompile(`^(?:<@!?[0-9A-Za-z]+>\s*)+`)

type QQRuntime struct {
	runtimeID   string
	logger      *slog.Logger
	receive     func(Event) error
	id          string
	config      QQConfig
	onEvent     func(Event)
	mu          sync.RWMutex
	status      Status
	conn        *websocket.Conn
	cancel      context.CancelFunc
	done        chan struct{}
	writeMu     sync.Mutex
	seq         int64
	heartbeat   int
	token       string
	tokenExpiry time.Time
	retryAt     time.Time
	// replySeq 按“会话类型+目标+被引用消息 ID”记录回复序号，QQ 官方 Bot 要求
	// 对同一条 msg_id 的多条回复使用递增的 msg_seq。
	replySeq   map[string]int
	replySeqAt map[string]time.Time
	// retryBaseDelay 是服务端内部错误重试的基础退避时间，测试可改为更短值。
	retryBaseDelay time.Duration
	// mediaCache 缓存按 URL 上传得到的 file_info 及其 TTL，过期前自动复用。
	mediaCache map[string]mediaCacheEntry
}

func NewQQRuntime(id string, config QQConfig, onEvent func(Event)) *QQRuntime {
	return &QQRuntime{id: id, runtimeID: newEcho(), config: config, onEvent: onEvent, status: Status{State: StateStopped}, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), replySeq: map[string]int{}, replySeqAt: map[string]time.Time{}, retryBaseDelay: time.Second, mediaCache: map[string]mediaCacheEntry{}}
}

// SetLogger must be called before Start begins.
func (r *QQRuntime) SetLogger(logger *slog.Logger) {
	if logger != nil {
		r.logger = logger.With("adapter", r.id)
	}
}

func (r *QQRuntime) Status() Status { r.mu.RLock(); defer r.mu.RUnlock(); return r.status }

func (r *QQRuntime) SetReceiver(receiver func(Event) error) { r.receive = receiver }

func (r *QQRuntime) Start(parent context.Context) error {
	r.mu.Lock()
	if r.cancel != nil {
		r.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	r.cancel = cancel
	r.done = make(chan struct{})
	r.status = Status{State: StateStarting, ConnectionID: newEcho(), Transport: qqTransport}
	r.mu.Unlock()
	go r.run(ctx)
	return nil
}

func (r *QQRuntime) Stop(ctx context.Context) error {
	r.mu.RLock()
	cancel, conn, done := r.cancel, r.conn, r.done
	r.mu.RUnlock()
	if cancel == nil {
		return nil
	}
	cancel()
	if conn != nil {
		_ = conn.Close()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *QQRuntime) run(ctx context.Context) {
	defer func() {
		r.mu.Lock()
		r.cancel = nil
		r.conn = nil
		if r.status.State != StateFailed {
			r.status.State = StateStopped
		}
		r.mu.Unlock()
		close(r.done)
	}()
	backoff := time.Second
	for ctx.Err() == nil {
		if err := r.connect(ctx); err != nil {
			r.fail(err)
			var apiErr *APIError
			if errors.As(err, &apiErr) && !apiErr.Retryable {
				r.mu.Lock()
				r.status.State = StateFailed
				r.mu.Unlock()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
			continue
		}
		backoff = time.Second
		err := r.readGateway(ctx)
		if ctx.Err() != nil {
			return
		}
		r.fail(err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (r *QQRuntime) connect(ctx context.Context) error {
	token, err := r.accessToken(ctx)
	if err != nil {
		return err
	}
	url := r.config.GatewayURL
	if url == "" {
		var g qqGateway
		if err := r.request(ctx, http.MethodGet, r.config.APIBase+qqGatewayPath, nil, &g, token); err != nil {
			return err
		}
		url = g.URL
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, url, nil)
	if err != nil {
		return &APIError{Code: "adapter_network_error", Message: "无法连接 QQ Bot Gateway", Retryable: true}
	}
	r.mu.Lock()
	r.conn = conn
	r.status.State = StateStarting
	r.mu.Unlock()
	conn.SetReadLimit(1 << 20)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		conn.Close()
		return &APIError{Code: "adapter_protocol_error", Message: "QQ Gateway Hello 读取失败", Retryable: true}
	}
	var hello struct {
		Op int `json:"op"`
		D  struct {
			HeartbeatInterval int `json:"heartbeat_interval"`
		} `json:"d"`
	}
	if json.Unmarshal(raw, &hello) != nil || hello.Op != 10 {
		conn.Close()
		return &APIError{Code: "adapter_protocol_error", Message: "QQ Gateway Hello 无效", Retryable: true}
	}
	interval := hello.D.HeartbeatInterval
	if interval < 1000 || interval > 300000 {
		interval = r.config.Heartbeat
	}
	r.mu.Lock()
	r.heartbeat = interval
	r.mu.Unlock()
	r.writeMu.Lock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	r.mu.RLock()
	session, seq := r.status.ConnectionID, r.seq
	r.mu.RUnlock()
	if seq > 0 && session != "" {
		err = conn.WriteJSON(map[string]any{"op": 6, "d": map[string]any{"token": "QQBot " + token, "session_id": session, "seq": seq}})
	} else {
		err = conn.WriteJSON(map[string]any{"op": 2, "d": map[string]any{"token": "QQBot " + token, "intents": r.config.Intents, "shard": []int{0, 1}, "properties": map[string]string{"$os": "EasybotCE", "$browser": "EasybotCE", "$device": "EasybotCE"}}})
	}
	r.writeMu.Unlock()
	if err != nil {
		conn.Close()
		return err
	}
	r.mu.Lock()
	r.status.LastError = ""
	r.status.LastErrorCode = ""
	r.mu.Unlock()
	return nil
}

func (r *QQRuntime) readGateway(ctx context.Context) error {
	r.mu.RLock()
	conn := r.conn
	r.mu.RUnlock()
	defer conn.Close()
	r.mu.RLock()
	interval := r.heartbeat
	r.mu.RUnlock()
	if interval < 1000 {
		interval = r.config.Heartbeat
	}
	ticker := time.NewTicker(time.Duration(interval) * time.Millisecond)
	defer ticker.Stop()
	result := make(chan error, 1)
	go func() {
		for {
			_ = conn.SetReadDeadline(time.Now().Add(time.Duration(interval*2+5000) * time.Millisecond))
			_, raw, err := conn.ReadMessage()
			if err != nil {
				result <- err
				return
			}
			var p struct {
				Op int             `json:"op"`
				S  int64           `json:"s"`
				T  string          `json:"t"`
				D  json.RawMessage `json:"d"`
			}
			if json.Unmarshal(raw, &p) != nil {
				continue
			}
			switch p.Op {
			case 0:
				// RESUMED carries an empty or omitted d payload. Handle this
				// control event before dispatch decodes message data.
				if p.T == "RESUMED" {
					r.mu.Lock()
					r.status.State = StateConnected
					r.mu.Unlock()
				} else if err := r.dispatch(p.T, p.D); err != nil {
					result <- err
					return
				}
			case 7:
				result <- fmt.Errorf("QQ Gateway 要求重连")
				return
			case 9:
				r.mu.Lock()
				r.seq = 0
				r.status.ConnectionID = ""
				r.mu.Unlock()
				result <- fmt.Errorf("QQ Gateway 会话无效")
				return
			}
			if p.S > 0 {
				r.mu.Lock()
				r.seq = p.S
				r.mu.Unlock()
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-result:
			return &APIError{Code: "adapter_network_error", Message: "QQ Gateway 连接已断开", Retryable: true}
		case <-ticker.C:
			r.mu.RLock()
			seq := r.seq
			r.mu.RUnlock()
			r.writeMu.Lock()
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			err := conn.WriteJSON(map[string]any{"op": 1, "d": seq})
			r.writeMu.Unlock()
			if err != nil {
				return &APIError{Code: "adapter_network_error", Message: "QQ Bot 心跳发送失败", Retryable: true}
			}
		}
	}
}

func (r *QQRuntime) dispatch(kind string, raw json.RawMessage) error {
	r.logger.Debug("收到 QQ 平台事件", "event", kind, "transport", qqTransport)
	var d struct {
		ID          string `json:"id"`
		Content     string `json:"content"`
		Attachments []struct {
			URL         string `json:"url"`
			Filename    string `json:"filename"`
			ContentType string `json:"content_type"`
		} `json:"attachments"`
		Mentions []struct {
			ID string `json:"id"`
		} `json:"mentions"`
		ChannelID      string          `json:"channel_id"`
		GuildID        string          `json:"guild_id"`
		GroupOpenID    string          `json:"group_openid"`
		MemberOpenID   string          `json:"member_openid"`
		UnionOpenID    string          `json:"union_openid"`
		OpMemberOpenID string          `json:"op_member_openid"`
		BotOpenID      string          `json:"bot_openid"`
		Username       string          `json:"username"`
		MemberRole     string          `json:"member_role"`
		PreviousRole   string          `json:"previous_member_role"`
		JoinRequestID  string          `json:"join_request_id"`
		RiskTips       string          `json:"risk_tips"`
		ApplyAt        string          `json:"apply_at"`
		ApplySource    string          `json:"apply_source"`
		InvitedBy      string          `json:"invited_by"`
		Bot            bool            `json:"bot"`
		Timestamp      json.RawMessage `json:"timestamp"`
		VerifyInfo     struct {
			Method        string `json:"method"`
			VerifyMessage string `json:"verify_message"`
			ReviewQAList  []struct {
				Question string `json:"question"`
				Answer   string `json:"answer"`
			} `json:"review_qa_list"`
		} `json:"verify_info"`
		AutoApproved *struct {
			StrategyID string `json:"strategy_id"`
		} `json:"auto_approved"`
		Author struct {
			ID           string `json:"id"`
			Username     string `json:"username"`
			MemberOpenID string `json:"member_openid"`
			UserOpenID   string `json:"user_openid"`
			Bot          bool   `json:"bot"`
		} `json:"author"`
		OpenID string `json:"author_id"`
	}
	if json.Unmarshal(raw, &d) != nil {
		return &APIError{Code: "adapter_protocol_error", Message: "QQ 事件数据格式无效"}
	}
	now := time.Now().UTC()
	occurred := now
	if parsed, ok := parseQQEventTimestamp(d.Timestamp); ok {
		occurred = parsed
	}
	if d.ApplyAt != "" {
		if parsed, err := time.Parse(time.RFC3339, d.ApplyAt); err == nil {
			occurred = parsed.UTC()
		}
	}
	e := Event{ID: d.ID, Type: "message", SubType: kind, Platform: "qqbot", SenderRole: "unknown", IsBot: d.Author.Bot, MessageID: d.ID, OccurredAt: occurred, Content: strings.TrimSpace(d.Content), Raw: append(json.RawMessage(nil), raw...)}
	if len(d.Attachments) > 0 {
		if e.Content != "" {
			e.Segments = append(e.Segments, adaptertypes.Segment{Type: "text", Data: map[string]string{"text": e.Content}})
		}
		for _, attachment := range d.Attachments {
			if attachment.URL == "" {
				continue
			}
			e.Segments = append(e.Segments, adaptertypes.Segment{Type: "image", Data: map[string]string{"url": attachment.URL, "summary": "[图片]", "name": attachment.Filename}})
			e.Content += " [图片]"
		}
	}
	switch kind {
	case "GROUP_ADD_ROBOT", "GROUP_DEL_ROBOT", "GROUP_MSG_RECEIVE", "GROUP_MSG_REJECT",
		"GROUP_BOT_RECV_SCOPE_CHANGE", "GROUP_BOT_PROACTIVE_MSG_CHANGE", "GROUP_MEMBER_ROLE_CHANGE", "GROUP_BOT_PERMISSION_CHANGE",
		"GROUP_JOIN_REQUEST", "GROUP_MEMBER_ADD", "GROUP_MEMBER_REMOVE":
		e.MessageType = "group"
		e.PeerID = d.GroupOpenID
		e.SenderName = firstNonEmpty(d.Username, d.Author.Username)
		e.SubType = kind
		e.NoticeType = strings.ToLower(kind)
		switch kind {
		case "GROUP_JOIN_REQUEST":
			e.Type = "request"
			e.SubType = "group"
			e.SenderID = d.MemberOpenID
			e.IsBot = d.Bot
			verifyText := firstNonEmpty(d.VerifyInfo.VerifyMessage, d.RiskTips)
			e.Content = verifyText
			e.Comment = verifyText
			e.Flag = d.JoinRequestID
			e.ID = firstNonEmpty(d.JoinRequestID, d.ID)
			if e.ID == "" {
				e.ID = kind + ":" + d.GroupOpenID + ":" + d.MemberOpenID + ":" + firstNonEmpty(d.ApplyAt, string(d.Timestamp))
			}
		case "GROUP_MEMBER_ADD", "GROUP_MEMBER_REMOVE":
			e.Type = "notice"
			e.SenderID = d.MemberOpenID
			e.TargetID = d.MemberOpenID
		case "GROUP_MEMBER_ROLE_CHANGE":
			e.Type = "notice"
			e.SenderID = firstNonEmpty(d.OpMemberOpenID, d.MemberOpenID)
			e.OperatorID = d.OpMemberOpenID
			e.TargetID = d.MemberOpenID
			e.SenderRole = d.MemberRole
			if e.SenderRole == "" {
				e.SenderRole = "unknown"
			}
		default:
			e.Type = "notice"
			e.SenderID = firstNonEmpty(d.OpMemberOpenID, d.MemberOpenID, d.Author.ID, d.OpenID)
			e.OperatorID = d.OpMemberOpenID
			e.TargetID = d.MemberOpenID
		}
	case "READY":
		var ready struct {
			SessionID string                        `json:"session_id"`
			User      struct{ ID, Username string } `json:"user"`
		}
		_ = json.Unmarshal(raw, &ready)
		r.mu.Lock()
		r.status.State = StateConnected
		r.status.ConnectedAt = &now
		r.status.SelfID = ready.User.ID
		r.status.Nickname = ready.User.Username
		r.status.ConnectionID = ready.SessionID
		r.mu.Unlock()
		return nil
	case "GROUP_AT_MESSAGE_CREATE", "GROUP_MESSAGE_CREATE":
		if len(e.Segments) == 0 {
			e.OriginalContent = d.Content
		}
		self := r.Status().SelfID
		isSelfMention := func(id string) bool {
			return id != "" && (id == self || id == r.config.AppID || id == r.config.BotOpenID)
		}
		e.Mentioned = kind == "GROUP_AT_MESSAGE_CREATE"
		for _, mention := range d.Mentions {
			if isSelfMention(mention.ID) {
				e.Mentioned = true
			}
		}
		// Only remove leading mentions of this bot. The AT event itself proves
		// its leading target; general events require an explicit known identity.
		for {
			match := leadingMentionTarget.FindStringSubmatch(e.Content)
			if len(match) == 0 {
				break
			}
			if !isSelfMention(match[1]) && kind != "GROUP_AT_MESSAGE_CREATE" {
				break
			}
			e.Mentioned = true
			e.Content = strings.TrimSpace(strings.TrimPrefix(e.Content, match[0]))
			// A second unknown target may be a command argument, not this bot.
			if !isSelfMention(match[1]) {
				break
			}
		}
		e.MessageType = "group"
		e.PeerID = d.GroupOpenID
		e.SenderID = d.Author.MemberOpenID
		if e.SenderID == "" {
			e.SenderID = d.OpenID
		}
		if e.SenderID == "" {
			e.SenderID = d.Author.ID
		}
		e.SenderName = d.Author.Username
	case "C2C_MESSAGE_CREATE":
		e.MessageType = "private"
		e.PeerID = d.Author.UserOpenID
		if e.PeerID == "" {
			e.PeerID = d.OpenID
		}
		e.SenderID = e.PeerID
		e.SenderName = d.Author.Username
	case "AT_MESSAGE_CREATE", "MESSAGE_CREATE":
		e.MessageType = "channel"
		e.PeerID = d.ChannelID
		e.SenderID = d.Author.ID
		e.SenderName = d.Author.Username
		if kind == "AT_MESSAGE_CREATE" {
			e.Content = leadingBotMention.ReplaceAllString(e.Content, "")
		}
	default:
		r.logger.Debug("QQ 事件类型尚未处理", "event", kind)
		return nil
	}
	if e.ID == "" {
		e.ID = kind + ":" + e.PeerID + ":" + e.SenderID + ":" + e.OccurredAt.UTC().Format(time.RFC3339Nano)
	}
	r.mu.Lock()
	e.SelfID = r.status.SelfID
	r.status.Received++
	r.status.LastReceivedAt = &now
	r.mu.Unlock()
	if r.receive != nil {
		return r.receive(e)
	}
	if r.onEvent != nil {
		r.onEvent(e)
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// parseQQEventTimestamp 兼容官方事件的 Unix 秒时间戳与 RFC3339 字符串。
func parseQQEventTimestamp(raw json.RawMessage) (time.Time, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}, false
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
			if parsed, err := time.Parse(layout, strings.TrimSpace(text)); err == nil {
				return parsed.UTC(), true
			}
		}
		return time.Time{}, false
	}
	var number int64
	if json.Unmarshal(raw, &number) == nil && number > 0 {
		// 官方群事件使用秒；兼容部分网关以毫秒返回的情况。
		if number > 1_000_000_000_000 {
			number /= 1000
		}
		return time.Unix(number, 0).UTC(), true
	}
	return time.Time{}, false
}

func (r *QQRuntime) Send(ctx context.Context, kind, peer, message string) (string, error) {
	return r.SendReply(ctx, kind, peer, message, "")
}
func (r *QQRuntime) SendReply(ctx context.Context, kind, peer, message, reference string) (string, error) {
	return r.sendMessage(ctx, kind, peer, map[string]any{"content": message, "msg_type": 0}, reference)
}
func (r *QQRuntime) Groups(ctx context.Context) ([]map[string]any, error) {
	if r.Status().State != StateConnected {
		return nil, &APIError{Code: "adapter_offline", Message: "QQ Gateway 未连接", Retryable: true}
	}
	if _, err := r.accessToken(ctx); err != nil {
		return nil, err
	}
	var out []map[string]any
	after := ""
	for page := 0; page < 100; page++ {
		var guilds []map[string]any
		path := r.config.APIBase + "/users/@me/guilds?limit=100"
		if after != "" {
			path += "&after=" + url.QueryEscape(after)
		}
		if err := r.request(ctx, http.MethodGet, path, nil, &guilds, ""); err != nil {
			return nil, err
		}
		out = append(out, guilds...)
		if len(guilds) < 100 {
			break
		}
		next, _ := guilds[len(guilds)-1]["id"].(string)
		if next == "" || next == after {
			return nil, &APIError{Code: "adapter_protocol_error", Message: "频道目录分页游标未前进"}
		}
		after = next
		if page == 99 {
			return nil, &APIError{Code: "adapter_directory_limit", Message: "频道目录超过本次发现上限"}
		}
	}
	groups := []map[string]any{}
	for _, guild := range out {
		id, ok := guild["id"].(string)
		if !ok || id == "" {
			continue
		}
		var channels []map[string]any
		if err := r.request(ctx, http.MethodGet, r.config.APIBase+"/guilds/"+url.PathEscape(id)+"/channels", nil, &channels, ""); err != nil {
			return nil, err
		}
		for _, ch := range channels {
			if typ, ok := ch["type"].(float64); ok && typ != 0 {
				continue
			}
			ch["peerType"] = "channel"
			ch["peerId"] = ch["id"]
			groups = append(groups, ch)
		}
	}
	return groups, nil
}

func (r *QQRuntime) accessToken(ctx context.Context) (string, error) {
	r.mu.RLock()
	if r.token != "" && time.Now().Before(r.tokenExpiry) {
		t := r.token
		r.mu.RUnlock()
		return t, nil
	}
	r.mu.RUnlock()
	var out qqToken
	if err := r.request(ctx, http.MethodPost, r.config.TokenURL, map[string]string{"appId": r.config.AppID, "clientSecret": r.config.AppSecret}, &out, ""); err != nil {
		return "", err
	}
	if out.Code != 0 {
		return "", &APIError{Code: "adapter_auth_failed", Message: "QQ Bot token 获取失败: " + out.Message}
	}
	if out.AccessToken == "" {
		return "", &APIError{Code: "adapter_auth_failed", Message: "QQ Bot token 获取失败"}
	}
	seconds := int64(3600)
	if raw := strings.Trim(strings.TrimSpace(string(out.ExpiresIn)), `"`); raw != "" && raw != "null" {
		if n, e := strconv.ParseInt(raw, 10, 64); e == nil && n > 0 {
			seconds = n
		}
	}
	r.mu.Lock()
	r.token = out.AccessToken
	r.tokenExpiry = time.Now().Add(time.Duration(seconds-60) * time.Second)
	r.mu.Unlock()
	return out.AccessToken, nil
}

type qqErrorEnvelope struct {
	ErrCode json.RawMessage `json:"err_code"`
	Code    json.RawMessage `json:"code"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

func qqErrorCode(raw json.RawMessage) int {
	if len(raw) == 0 || string(raw) == "null" {
		return 0
	}
	var number int
	if json.Unmarshal(raw, &number) == nil {
		return number
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		number, _ = strconv.Atoi(strings.TrimSpace(text))
		return number
	}
	return 0
}

func parseQQErrorEnvelope(data []byte) (qqErrorEnvelope, bool) {
	var envelope qqErrorEnvelope
	if len(data) == 0 || json.Unmarshal(data, &envelope) != nil {
		return envelope, false
	}
	return envelope, true
}

func sleepWithContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (r *QQRuntime) retryDelay(attempt int) time.Duration {
	base := r.retryBaseDelay
	if base <= 0 {
		base = time.Second
	}
	// 指数退避 + 0..base/2 的抖动，限制总重试次数由调用方控制。
	jitter := time.Duration(time.Now().UnixNano() % int64(base/2+1))
	return base<<uint(attempt) + jitter
}

func (r *QQRuntime) waitRetryWindow(ctx context.Context) error {
	r.mu.RLock()
	retryAt := r.retryAt
	r.mu.RUnlock()
	if delay := time.Until(retryAt); delay > 0 {
		return sleepWithContext(ctx, delay)
	}
	return nil
}

func (r *QQRuntime) request(ctx context.Context, method, url string, body any, out any, token string) error {
	var payload []byte
	contentType := ""
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
		contentType = "application/json"
	}
	return r.requestRaw(ctx, method, url, payload, contentType, out, token)
}

// requestRaw 是带 token 刷新与有限重试的原始请求入口，供 JSON 与 multipart 共用。
func (r *QQRuntime) requestRaw(ctx context.Context, method, url string, payload []byte, contentType string, out any, token string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := r.waitRetryWindow(ctx); err != nil {
		return err
	}
	refreshed := false
	for attempt := 0; ; attempt++ {
		var reader io.Reader
		if payload != nil {
			reader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, url, reader)
		if err != nil {
			return err
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		tokenValue := token
		if tokenValue == "" {
			r.mu.RLock()
			tokenValue = r.token
			r.mu.RUnlock()
		}
		if tokenValue != "" {
			req.Header.Set("Authorization", "QQBot "+tokenValue)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return &APIError{Code: "adapter_network_error", Message: "QQ Bot API 请求失败", Retryable: true}
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		trace := resp.Header.Get("X-Tps-Trace-Id")
		envelope, parsed := parseQQErrorEnvelope(data)
		if parsed && envelope.TraceID != "" && trace == "" {
			trace = envelope.TraceID
		}
		// 官方文档：成功响应直接返回业务数据，失败响应通过 err_code 判定；HTTP 200
		// 也可能携带 err_code，因此不能只看 HTTP 状态码。
		errCode := qqErrorCode(envelope.ErrCode)
		failed := resp.StatusCode < 200 || resp.StatusCode >= 300
		if !failed && errCode != 0 {
			failed = true
		}
		if failed {
			apiErr := r.failureError(resp.StatusCode, errCode, data, trace)
			if apiErr.Code == "adapter_rate_limited" {
				delay := retryAfter(resp.Header.Get("Retry-After"), time.Now())
				r.mu.Lock()
				if until := time.Now().Add(delay); until.After(r.retryAt) {
					r.retryAt = until
				}
				r.mu.Unlock()
			}
			// 40011027：AccessToken 无效或过期。清空缓存后重新获取一次凭证并重试。
			if errCode == 40011027 && !refreshed && url != r.config.TokenURL {
				refreshed = true
				r.mu.Lock()
				r.token = ""
				r.tokenExpiry = time.Time{}
				r.mu.Unlock()
				if _, tokenErr := r.accessToken(ctx); tokenErr != nil {
					return tokenErr
				}
				continue
			}
			// 仅服务端内部错误（50000000-59999999）按文档做有限次指数退避重试；
			// 发送请求体（含 msg_id/msg_seq）在重试间保持不变，平台按组合去重。
			if errCode >= 50000000 && errCode <= 59999999 && attempt < qqMaxServerRetries {
				if delayErr := sleepWithContext(ctx, r.retryDelay(attempt)); delayErr != nil {
					return delayErr
				}
				continue
			}
			return apiErr
		}
		if out != nil && len(data) > 0 && json.Unmarshal(data, out) != nil {
			return &APIError{Code: "adapter_protocol_error", Message: "QQ Bot API 响应无效"}
		}
		return nil
	}
}

func (r *QQRuntime) failureError(status, errCode int, data []byte, trace string) *APIError {
	message := "QQ Bot API 返回错误"
	if status < 200 || status >= 400 {
		message = fmt.Sprintf("QQ Bot API 返回 HTTP %d", status)
	}
	message += r.responseErrorDetail(data, trace)
	switch {
	case status == http.StatusUnauthorized || errCode == 40011027 || errCode == 40011005 || errCode == 40011035 || errCode == 11241 || errCode == 11243:
		return &APIError{Code: "adapter_auth_failed", Message: "QQ Bot 鉴权失败，请检查 AppID 与 AppSecret；" + message, Retryable: false}
	case status == http.StatusForbidden || errCode == 11253 || errCode == 11254 || errCode == 11264 || errCode == 40012009 || errCode == 40012010 || errCode == 40012011 || errCode == 40011030:
		return &APIError{Code: "adapter_permission_denied", Message: "QQ Bot 权限不足，请检查机器人权限与事件订阅；" + message, Retryable: false}
	case status == http.StatusTooManyRequests || errCode == 40023001 || errCode == 40011003 || errCode == 40034133:
		return &APIError{Code: "adapter_rate_limited", Message: "QQ Bot API 请求频率受限；" + message, Retryable: true}
	case status >= http.StatusInternalServerError || (errCode >= 50000000 && errCode <= 59999999):
		return &APIError{Code: "adapter_api_failed", Message: message, Retryable: true}
	default:
		return &APIError{Code: "adapter_api_failed", Message: message, Retryable: false}
	}
}

// Only expose documented diagnostic fields, never the complete response body.
func (r *QQRuntime) responseErrorDetail(data []byte, trace string) string {
	var body struct {
		ErrCode json.RawMessage `json:"err_code"`
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
		TraceID string          `json:"trace_id"`
	}
	clean := func(value string, limit int) string {
		r.mu.RLock()
		token := r.token
		r.mu.RUnlock()
		for _, secret := range []string{r.config.AppSecret, token} {
			if secret != "" {
				value = strings.ReplaceAll(value, secret, "[REDACTED]")
			}
		}
		value = strings.Join(strings.Fields(security.Redact(value)), " ")
		runes := []rune(value)
		if len(runes) > limit {
			value = string(runes[:limit]) + "…"
		}
		return value
	}
	detail := ""
	if json.Unmarshal(data, &body) == nil {
		errorCode := ""
		if raw := strings.TrimSpace(string(body.ErrCode)); raw != "" && raw != "null" && raw != "0" {
			errorCode = strings.Trim(raw, `"`)
		}
		if errorCode == "" {
			if raw := strings.TrimSpace(string(body.Code)); raw != "" && raw != "null" && raw != "0" {
				errorCode = strings.Trim(raw, `"`)
			}
		}
		if errorCode != "" {
			detail += "；QQ 错误码：" + clean(errorCode, 64)
		}
		if message := clean(body.Message, 500); message != "" {
			detail += "；平台说明：" + message
		}
		if body.TraceID != "" && trace == "" {
			trace = body.TraceID
		}
	}
	if trace = clean(trace, 128); trace != "" {
		detail += "；QQ trace：" + trace
	}
	return detail
}
func (r *QQRuntime) fail(err error) {
	r.mu.Lock()
	r.status.State = StateReconnecting
	r.status.ReconnectCount++
	r.status.LastError = safeMessage(err)
	r.status.LastErrorCode = errorCode(err)
	r.mu.Unlock()
}

func TestQQConnection(ctx context.Context, config QQConfig) (map[string]any, error) {
	r := NewQQRuntime("test", config, nil)
	token, err := r.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	var g qqGateway
	if config.GatewayURL != "" {
		g.URL = config.GatewayURL
	} else if err := r.request(ctx, http.MethodGet, config.APIBase+qqGatewayPath, nil, &g, token); err != nil {
		return nil, err
	}
	u, err := url.ParseRequestURI(g.URL)
	if err != nil || u.Host == "" || (u.Scheme != "ws" && u.Scheme != "wss") {
		return nil, &APIError{Code: "adapter_protocol_error", Message: "QQ Gateway 查询未返回有效的 WebSocket 地址"}
	}
	return map[string]any{"connected": false, "authenticated": true, "testScope": "token_gateway", "gateway": g.URL, "intents": config.Intents}, nil
}

// Do not retry a possibly delivered message automatically. Subsequent requests
// respect the platform's cooldown and remain cancellable by the caller.
func retryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil && seconds >= 0 {
		if seconds > 300 {
			seconds = 300
		}
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		delay := date.Sub(now)
		if delay < 0 {
			return 0
		}
		if delay > 5*time.Minute {
			return 5 * time.Minute
		}
		return delay
	}
	return time.Second
}

func safeMessage(err error) string {
	if err == nil {
		return "QQ Bot 连接已断开"
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Message
	}
	return "QQ Bot 连接已断开"
}

func errorCode(err error) string {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	return "adapter_network_error"
}

func newEcho() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(value[:])
}
