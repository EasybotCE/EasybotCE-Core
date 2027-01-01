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
	qqAPIBase        = "https://api.sgroup.qq.com"
	qqTokenURL       = "https://bots.qq.com/app/getAppAccessToken"
	qqGatewayPath    = "/gateway"
	qqDefaultIntents = (1 << 0) | (1 << 25) | (1 << 30)
	// QQ 官方 Bot 只通过 Gateway WebSocket 长连接接收事件。
	qqTransport = "gateway"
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
	Code        int         `json:"code"`
	Message     string      `json:"message"`
	AccessToken string      `json:"access_token"`
	ExpiresIn   json.Number `json:"expires_in"`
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
}

func NewQQRuntime(id string, config QQConfig, onEvent func(Event)) *QQRuntime {
	return &QQRuntime{id: id, runtimeID: newEcho(), config: config, onEvent: onEvent, status: Status{State: StateStopped}, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), replySeq: map[string]int{}, replySeqAt: map[string]time.Time{}}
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
		ChannelID   string `json:"channel_id"`
		GuildID     string `json:"guild_id"`
		GroupOpenID string `json:"group_openid"`
		Timestamp   string `json:"timestamp"`
		Author      struct {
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
	e := Event{ID: d.ID, Type: "message", SubType: kind, Platform: "qqbot", SenderRole: "unknown", IsBot: d.Author.Bot, MessageID: d.ID, OccurredAt: now, Content: strings.TrimSpace(d.Content), Raw: append(json.RawMessage(nil), raw...)}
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
	if timestamp, err := time.Parse(time.RFC3339Nano, d.Timestamp); err == nil {
		e.OccurredAt = timestamp.UTC()
	}
	switch kind {
	case "GROUP_ADD_ROBOT", "GROUP_MSG_RECEIVE", "GROUP_DEL_ROBOT", "GROUP_MSG_REJECT":
		e.Type = "notice"
		e.MessageType = "group"
		e.PeerID = d.GroupOpenID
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

func (r *QQRuntime) Send(ctx context.Context, kind, peer, message string) (string, error) {
	return r.SendReply(ctx, kind, peer, message, "")
}
func (r *QQRuntime) SendReply(ctx context.Context, kind, peer, message, reference string) (string, error) {
	if r.Status().State != StateConnected {
		return "", &APIError{Code: "adapter_offline", Message: "QQ Gateway 未连接", Retryable: true}
	}
	if _, err := r.accessToken(ctx); err != nil {
		return "", err
	}
	path := r.config.APIBase
	body := map[string]any{"content": message, "msg_type": 0}
	if reference != "" {
		body["msg_id"] = reference
		body["msg_seq"] = r.nextReplySeq(kind, peer, reference)
	}
	if kind == "group" {
		path += "/v2/groups/" + url.PathEscape(peer) + "/messages"
	} else if kind == "private" {
		path += "/v2/users/" + url.PathEscape(peer) + "/messages"
	} else if kind == "channel" {
		path += "/channels/" + url.PathEscape(peer) + "/messages"
		delete(body, "msg_type")
		delete(body, "msg_seq")
	} else {
		return "", &APIError{Code: "adapter_invalid_target", Message: "消息目标类型必须是 group、private 或 channel"}
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := r.request(ctx, http.MethodPost, path, body, &out, ""); err != nil {
		return "", err
	}
	r.mu.Lock()
	r.status.Sent++
	r.mu.Unlock()
	return out.ID, nil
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
	if out.ExpiresIn != "" {
		if n, e := strconv.ParseInt(string(out.ExpiresIn), 10, 64); e == nil && n > 0 {
			seconds = n
		}
	}
	r.mu.Lock()
	r.token = out.AccessToken
	r.tokenExpiry = time.Now().Add(time.Duration(seconds-60) * time.Second)
	r.mu.Unlock()
	return out.AccessToken, nil
}
func (r *QQRuntime) request(ctx context.Context, method, url string, body any, out any, token string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r.mu.RLock()
	retryAt := r.retryAt
	r.mu.RUnlock()
	if delay := time.Until(retryAt); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token == "" {
		r.mu.RLock()
		token = r.token
		r.mu.RUnlock()
	}
	if token != "" {
		req.Header.Set("Authorization", "QQBot "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return &APIError{Code: "adapter_network_error", Message: "QQ Bot API 请求失败", Retryable: true}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := fmt.Sprintf("QQ Bot API 返回 HTTP %d", resp.StatusCode)
		message += r.responseErrorDetail(data, resp.Header.Get("X-Tps-Trace-Id"))
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return &APIError{Code: "adapter_auth_failed", Message: "QQ Bot 鉴权失败，请检查 AppID 与 AppSecret；" + message, Retryable: false}
		case http.StatusForbidden:
			return &APIError{Code: "adapter_permission_denied", Message: "QQ Bot 权限不足，请检查机器人权限与事件订阅；" + message, Retryable: false}
		case http.StatusTooManyRequests:
			delay := retryAfter(resp.Header.Get("Retry-After"), time.Now())
			r.mu.Lock()
			if until := time.Now().Add(delay); until.After(r.retryAt) {
				r.retryAt = until
			}
			r.mu.Unlock()
			return &APIError{Code: "adapter_rate_limited", Message: "QQ Bot API 请求频率受限；" + message, Retryable: true}
		default:
			retryable := resp.StatusCode >= http.StatusInternalServerError
			return &APIError{Code: "adapter_api_failed", Message: message, Retryable: retryable}
		}
	}
	if out != nil && len(data) > 0 && json.Unmarshal(data, out) != nil {
		return &APIError{Code: "adapter_protocol_error", Message: "QQ Bot API 响应无效"}
	}
	return nil
}

// Only expose documented diagnostic fields, never the complete response body.
func (r *QQRuntime) responseErrorDetail(data []byte, trace string) string {
	var body struct {
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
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
		var code any
		if json.Unmarshal(body.Code, &code) == nil {
			switch code.(type) {
			case string, float64:
				detail += "；QQ 错误码：" + clean(string(body.Code), 64)
			}
		}
		if message := clean(body.Message, 500); message != "" {
			detail += "；平台说明：" + message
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
