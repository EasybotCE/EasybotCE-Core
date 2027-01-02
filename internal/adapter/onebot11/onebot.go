package onebot11

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	adaptertypes "easybot/internal/adapter/types"
	logruntime "easybot/internal/runtime"
	"github.com/gorilla/websocket"
)

type Config struct {
	WsURL             string `json:"WsUrl"`
	AccessToken       string `json:"AccessToken"`
	UseHeartBeat      bool   `json:"UseHeartBeat"`
	HeartBeatInterval int    `json:"HeartBeatInterval"`
}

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

var Capabilities = []string{"group_message_receive", "private_message_receive", "group_message_send", "private_message_send", "group_list", "heartbeat", "group_members", "group_kick"}

func ParseConfig(raw json.RawMessage) (Config, error) {
	config := Config{}
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "{}" {
		return Config{WsURL: "ws://localhost:3001/", UseHeartBeat: true, HeartBeatInterval: 15000}, nil
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return Config{}, &APIError{Code: "adapter_config_invalid", Message: "OneBot 11 配置不是有效 JSON", Retryable: false}
	}
	var aliases map[string]json.RawMessage
	if err := json.Unmarshal(raw, &aliases); err == nil {
		if config.WsURL == "" {
			_ = json.Unmarshal(aliases["url"], &config.WsURL)
		}
		if config.AccessToken == "" {
			_ = json.Unmarshal(aliases["accessToken"], &config.AccessToken)
		}
		if _, present := aliases["UseHeartBeat"]; !present {
			if _, present = aliases["useHeartBeat"]; !present {
				config.UseHeartBeat = true
			}
		}
	}
	if config.WsURL == "" {
		config.WsURL = "ws://localhost:3001/"
	}
	if config.HeartBeatInterval == 0 {
		config.HeartBeatInterval = 15000
	}
	if err := config.Validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

func (c Config) Validate() error {
	parsed, err := url.ParseRequestURI(strings.TrimSpace(c.WsURL))
	if err != nil || (parsed.Scheme != "ws" && parsed.Scheme != "wss") || parsed.Host == "" || parsed.User != nil {
		return &APIError{Code: "adapter_config_invalid", Message: "WsUrl 必须是有效的 ws:// 或 wss:// 地址", Retryable: false}
	}
	if len(c.AccessToken) > 4096 {
		return &APIError{Code: "adapter_config_invalid", Message: "AccessToken 长度超出限制", Retryable: false}
	}
	if c.HeartBeatInterval < 1000 || c.HeartBeatInterval > 300000 {
		return &APIError{Code: "adapter_config_invalid", Message: "HeartBeatInterval 必须在 1000 到 300000 毫秒之间", Retryable: false}
	}
	return nil
}

type Runtime struct {
	id      string
	config  Config
	onEvent func(Event)

	mu                sync.RWMutex
	status            Status
	conn              *websocket.Conn
	writeMu           sync.Mutex
	pending           map[string]chan response
	ctx               context.Context
	cancel            context.CancelFunc
	done              chan struct{}
	started           bool
	sequence          atomic.Uint64
	heartbeatInterval atomic.Int64
}

type response struct {
	packet map[string]any
	err    error
}

func NewRuntime(id string, config Config, onEvent func(Event)) *Runtime {
	if config.HeartBeatInterval == 0 {
		config.HeartBeatInterval = 15000
	}
	runtime := &Runtime{id: id, config: config, onEvent: onEvent, status: Status{State: StateStopped}, pending: make(map[string]chan response)}
	runtime.heartbeatInterval.Store(int64(config.HeartBeatInterval))
	return runtime
}

func TestConnection(ctx context.Context, config Config) (map[string]any, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	conn, responseHeader, err := dial(ctx, config)
	if err != nil {
		return nil, classifyDialError(err, responseHeader)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	echo := newEcho()
	request, _ := json.Marshal(map[string]any{"action": "get_login_info", "params": map[string]any{}, "echo": echo})
	if err := conn.WriteMessage(websocket.TextMessage, request); err != nil {
		return nil, &APIError{Code: "adapter_network_error", Message: "OneBot 已连接，但无法发送身份查询", Retryable: true}
	}
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return nil, classifyReadError(err)
		}
		var packet map[string]any
		if json.Unmarshal(raw, &packet) != nil || fmt.Sprint(packet["echo"]) != echo {
			continue
		}
		if fmt.Sprint(packet["status"]) == "failed" {
			return nil, classifyAPIResponse(packet)
		}
		if retcode, ok := packet["retcode"].(float64); ok && retcode != 0 {
			return nil, classifyAPIResponse(packet)
		}
		data, _ := packet["data"].(map[string]any)
		if dataString(data, "user_id") == "" {
			return nil, &APIError{Code: "adapter_protocol_error", Message: "OneBot 身份响应缺少 user_id", Retryable: false}
		}
		return map[string]any{"connected": true, "authenticated": true, "selfId": dataString(data, "user_id"), "nickname": dataString(data, "nickname"), "capabilities": Capabilities}, nil
	}
}

func (r *Runtime) Start(parent context.Context) error {
	r.mu.Lock()
	if r.started {
		state := r.status.State
		r.mu.Unlock()
		if state == StateConnected || state == StateStarting || state == StateReconnecting {
			return nil
		}
		return errors.New("adapter is stopping")
	}
	r.ctx, r.cancel = context.WithCancel(parent)
	r.done = make(chan struct{})
	r.started = true
	r.status = Status{State: StateStarting, ConnectionID: newEcho()}
	r.mu.Unlock()
	go r.run()
	return nil
}

func (r *Runtime) Stop(ctx context.Context) error {
	r.mu.Lock()
	if !r.started {
		r.mu.Unlock()
		return nil
	}
	r.status.State = StateStopping
	cancel, conn, done := r.cancel, r.conn, r.done
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		_ = conn.Close()
	}
	select {
	case <-done:
		r.mu.Lock()
		r.started = false
		r.conn = nil
		r.status.State = StateStopped
		r.mu.Unlock()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runtime) Status() Status {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.status
}

func (r *Runtime) Send(ctx context.Context, messageType, peerID, message string) (string, error) {
	return r.sendMessage(ctx, messageType, peerID, message)
}

// SendMessage accepts a OneBot text or segment array. The segment payload is
// intentionally typed as any at this boundary to avoid leaking adapter JSON
// contracts into application services.
func (r *Runtime) SendMessage(ctx context.Context, messageType, peerID string, message any) (string, error) {
	return r.sendMessage(ctx, messageType, peerID, message)
}

func (r *Runtime) sendMessage(ctx context.Context, messageType, peerID string, message any) (string, error) {
	params := map[string]any{"message": message}
	// Standard QQ IDs are numbers. Preserve opaque IDs from compatible adapters.
	var target any = peerID
	if n, err := numberID(peerID); err == nil {
		target = n
	}
	if _, text := message.(string); text {
		params["auto_escape"] = true
	}
	var action string
	switch messageType {
	case "group":
		action = "send_group_msg"
		params["group_id"] = target
	case "private":
		action = "send_private_msg"
		params["user_id"] = target
	default:
		return "", &APIError{Code: "adapter_invalid_target", Message: "消息目标类型必须是 group 或 private"}
	}
	packet, err := r.call(ctx, action, params)
	if err != nil {
		return "", err
	}
	data, _ := packet["data"].(map[string]any)
	r.mu.Lock()
	r.status.Sent++
	r.mu.Unlock()
	return dataString(data, "message_id"), nil
}

func (r *Runtime) Groups(ctx context.Context) ([]map[string]any, error) {
	packet, err := r.call(ctx, "get_group_list", map[string]any{})
	if err != nil {
		return nil, err
	}
	data, _ := packet["data"].([]any)
	groups := make([]map[string]any, 0, len(data))
	for _, value := range data {
		if group, ok := value.(map[string]any); ok {
			groups = append(groups, group)
		}
	}
	return groups, nil
}

func (r *Runtime) run() {
	defer func() {
		r.mu.Lock()
		r.started = false
		conn := r.conn
		r.conn = nil
		if r.status.State != StateFailed {
			r.status.State = StateStopped
		}
		for echo, pending := range r.pending {
			delete(r.pending, echo)
			select {
			case pending <- response{err: &APIError{Code: "adapter_disconnected", Message: "OneBot 连接已关闭", Retryable: true}}:
			default:
			}
		}
		r.mu.Unlock()
		if conn != nil {
			_ = conn.Close()
		}
		close(r.done)
	}()
	backoff := time.Second
	for {
		if r.ctx.Err() != nil {
			return
		}
		conn, responseHeader, err := dial(r.ctx, r.config)
		if err == nil {
			r.mu.Lock()
			r.conn = conn
			r.mu.Unlock()
			readErr := make(chan error, 1)
			go r.readLoop(conn, readErr)
			requestCtx, cancel := context.WithTimeout(r.ctx, 8*time.Second)
			packet, callErr := r.call(requestCtx, "get_login_info", map[string]any{})
			cancel()
			if callErr == nil {
				data, _ := packet["data"].(map[string]any)
				if dataString(data, "user_id") == "" {
					callErr = &APIError{Code: "adapter_protocol_error", Message: "OneBot 身份响应缺少 user_id", Retryable: false}
				}
			}
			if callErr == nil {
				data, _ := packet["data"].(map[string]any)
				r.mu.Lock()
				now := time.Now().UTC()
				r.status.State = StateConnected
				r.status.ConnectedAt = &now
				r.status.LastError = ""
				r.status.LastErrorCode = ""
				r.status.SelfID = dataString(data, "user_id")
				r.status.Nickname = dataString(data, "nickname")
				r.mu.Unlock()
				backoff = time.Second
				select {
				case <-r.ctx.Done():
					return
				case err = <-readErr:
				}
				_ = conn.Close()
			} else {
				err = callErr
				_ = conn.Close()
			}
		} else {
			err = classifyDialError(err, responseHeader)
		}
		if r.ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		r.conn = nil
		r.status.State = StateReconnecting
		r.status.ReconnectCount++
		r.status.LastError = safeMessage(err)
		r.status.LastErrorCode = errorCode(err)
		var apiErr *APIError
		fatal := errors.As(err, &apiErr) && !apiErr.Retryable
		if fatal {
			r.status.State = StateFailed
		}
		r.mu.Unlock()
		if fatal {
			return
		}
		select {
		case <-r.ctx.Done():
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

func (r *Runtime) readLoop(conn *websocket.Conn, result chan<- error) {
	if r.config.UseHeartBeat {
		conn.SetPongHandler(func(string) error {
			return conn.SetReadDeadline(r.heartbeatDeadline())
		})
	}
	for {
		if r.config.UseHeartBeat {
			_ = conn.SetReadDeadline(r.heartbeatDeadline())
		}
		_, raw, err := conn.ReadMessage()
		if err != nil {
			select {
			case result <- err:
			default:
			}
			return
		}
		var packet map[string]any
		if json.Unmarshal(raw, &packet) != nil {
			continue
		}
		if echo, ok := packet["echo"].(string); ok {
			r.mu.RLock()
			pending := r.pending[echo]
			r.mu.RUnlock()
			if pending != nil {
				if isFailedAPIResponse(packet) {
					select {
					case pending <- response{err: classifyAPIResponse(packet)}:
					default:
					}
				} else {
					select {
					case pending <- response{packet: packet}:
					default:
					}
				}
			}
			continue
		}
		r.handleEvent(raw, packet)
	}
}

func (r *Runtime) handleEvent(raw []byte, packet map[string]any) {
	if r.config.UseHeartBeat && dataString(packet, "meta_event_type") == "heartbeat" {
		if interval, ok := packet["interval"].(float64); ok && interval >= 1000 && interval <= 300000 {
			r.heartbeatInterval.Store(int64(interval))
		}
	}
	r.mu.Lock()
	now := time.Now().UTC()
	r.status.Received++
	r.status.LastReceivedAt = &now
	r.mu.Unlock()
	postType, _ := packet["post_type"].(string)
	event := Event{
		ID:            firstString(packet, "message_id", "event_id"),
		Type:          postType,
		SubType:       firstString(packet, "sub_type", "request_type"),
		MetaEventType: dataString(packet, "meta_event_type"),
		NoticeType:    dataString(packet, "notice_type"),
		MessageID:     dataString(packet, "message_id"),
		OccurredAt:    eventTime(packet, now),
		Raw:           append(json.RawMessage(nil), raw...),
		SelfID:        dataString(packet, "self_id"),
	}
	if event.ID == "" {
		event.ID = newEcho()
	}
	if postType == "message" {
		event.MessageType = dataString(packet, "message_type")
		if event.MessageType == "group" {
			event.PeerID = dataString(packet, "group_id")
		} else {
			event.PeerID = dataString(packet, "user_id")
		}
		event.SenderID = dataString(packet, "user_id")
		sender, _ := packet["sender"].(map[string]any)
		event.SenderName = firstString(sender, "card", "nickname")
		event.SenderRole = dataString(sender, "role")
		if event.SenderRole != "owner" && event.SenderRole != "admin" && event.SenderRole != "member" {
			event.SenderRole = "unknown"
		}
		event.IsBot = event.SelfID != "" && event.SenderID == event.SelfID
		event.Segments, event.Content = parseMessageSegments(packet["message"], dataString(packet, "raw_message"))
	}
	// notice/request 事件也解析群号、用户号和请求备注，供插件事件消费；事件类型和
	// 原始负载保持完整，未映射的业务字段仍可从 Raw 读取。
	if postType == "notice" || postType == "request" {
		if group := dataString(packet, "group_id"); group != "" {
			event.MessageType = "group"
			event.PeerID = group
			event.SenderID = firstString(packet, "user_id", "operator_id")
		} else if user := firstString(packet, "user_id", "operator_id"); user != "" {
			event.MessageType = "private"
			event.PeerID = user
			event.SenderID = user
		}
		event.OperatorID = dataString(packet, "operator_id")
		event.TargetID = dataString(packet, "target_id")
		event.Comment = dataString(packet, "comment")
		event.Flag = dataString(packet, "flag")
		if duration, ok := packet["duration"].(float64); ok && duration >= 0 {
			event.Duration = int(duration)
		}
		if file, ok := packet["file"].(map[string]any); ok {
			event.FileName = dataString(file, "name")
			if size, ok := file["size"].(float64); ok {
				event.FileSize = int64(size)
			}
		}
		if postType == "request" && event.Content == "" {
			event.Content = event.Comment
		}
	}
	if r.onEvent != nil {
		r.onEvent(event)
	}
}

func parseMessageSegments(value any, fallback string) ([]adaptertypes.Segment, string) {
	if text, ok := value.(string); ok {
		if segments, content := parseCQMessage(text); len(segments) > 0 {
			return segments, content
		}
		return []adaptertypes.Segment{{Type: "text", Data: map[string]string{"text": text}}}, text
	}
	items, ok := value.([]any)
	if !ok {
		if fallback == "" {
			return nil, ""
		}
		if segments, content := parseCQMessage(fallback); len(segments) > 0 {
			return segments, content
		}
		return []adaptertypes.Segment{{Type: "text", Data: map[string]string{"text": fallback}}}, fallback
	}
	segments := make([]adaptertypes.Segment, 0, len(items))
	var content strings.Builder
	for _, item := range items {
		part, ok := item.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := part["type"].(string)
		data, _ := part["data"].(map[string]any)
		out := adaptertypes.Segment{Type: typ, Data: map[string]string{}}
		for _, key := range []string{"text", "url", "file", "summary", "name", "id", "qq"} {
			if v := dataString(data, key); v != "" {
				out.Data[key] = v
			}
		}
		if typ == "image" && out.Data["url"] == "" {
			out.Data["url"] = out.Data["file"]
		}
		if typ == "image" && out.Data["summary"] == "" {
			out.Data["summary"] = "[图片]"
		}
		if typ == "text" {
			content.WriteString(out.Data["text"])
		} else if typ == "image" {
			content.WriteString(out.Data["summary"])
		}
		if typ != "" {
			segments = append(segments, out)
		}
	}
	if len(segments) == 0 {
		return nil, fallback
	}
	return segments, content.String()
}

var cqImage = regexp.MustCompile(`\[CQ:image,([^\]]+)\]`)

func parseCQMessage(value string) ([]adaptertypes.Segment, string) {
	if !cqImage.MatchString(value) {
		return nil, value
	}
	segments := make([]adaptertypes.Segment, 0)
	content := ""
	last := 0
	for _, match := range cqImage.FindAllStringSubmatchIndex(value, -1) {
		if match[0] > last {
			text := value[last:match[0]]
			segments = append(segments, adaptertypes.Segment{Type: "text", Data: map[string]string{"text": text}})
			content += text
		}
		data := map[string]string{"summary": "[图片]"}
		for _, pair := range strings.Split(value[match[2]:match[3]], ",") {
			key, val, ok := strings.Cut(pair, "=")
			if ok && (key == "url" || key == "file") {
				data[key] = val
			}
		}
		if data["url"] == "" {
			data["url"] = data["file"]
		}
		segments = append(segments, adaptertypes.Segment{Type: "image", Data: data})
		content += "[图片]"
		last = match[1]
	}
	if last < len(value) {
		text := value[last:]
		segments = append(segments, adaptertypes.Segment{Type: "text", Data: map[string]string{"text": text}})
		content += text
	}
	return segments, content
}

func (r *Runtime) heartbeatDeadline() time.Time {
	interval := r.heartbeatInterval.Load()
	if interval < 1000 {
		interval = 15000
	}
	return time.Now().Add(time.Duration(interval+5000) * time.Millisecond)
}

func firstString(data map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := dataString(data, key); value != "" {
			return value
		}
	}
	return ""
}

func eventTime(packet map[string]any, fallback time.Time) time.Time {
	value, ok := packet["time"].(float64)
	if !ok || value <= 0 {
		return fallback
	}
	return time.Unix(int64(value), 0).UTC()
}

func (r *Runtime) call(ctx context.Context, action string, params map[string]any) (map[string]any, error) {
	r.mu.RLock()
	conn := r.conn
	r.mu.RUnlock()
	if conn == nil {
		return nil, &APIError{Code: "adapter_offline", Message: "OneBot 11 连接未建立", Retryable: true}
	}
	echo := fmt.Sprintf("%s-%d", r.id, r.sequence.Add(1))
	result := make(chan response, 1)
	r.mu.Lock()
	r.pending[echo] = result
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.pending, echo)
		r.mu.Unlock()
	}()
	data, err := json.Marshal(map[string]any{"action": action, "params": params, "echo": echo})
	if err != nil {
		return nil, err
	}
	r.writeMu.Lock()
	err = func() error {
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteMessage(websocket.TextMessage, data)
	}()
	r.writeMu.Unlock()
	if err != nil {
		return nil, &APIError{Code: "adapter_network_error", Message: "OneBot 请求发送失败", Retryable: true}
	}
	select {
	case <-ctx.Done():
		return nil, &APIError{Code: "adapter_request_timeout", Message: "OneBot API 请求超时", Retryable: true}
	case response := <-result:
		return response.packet, response.err
	}
}

func dial(ctx context.Context, config Config) (*websocket.Conn, *http.Response, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	requestHeader := http.Header{}
	if config.AccessToken != "" {
		requestHeader.Set("Authorization", "Bearer "+config.AccessToken)
	}
	conn, response, err := dialer.DialContext(ctx, config.WsURL, requestHeader)
	if conn != nil {
		conn.SetReadLimit(1 << 20)
	}
	return conn, response, err
}

func classifyDialError(err error, response *http.Response) error {
	if response != nil && (response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden) {
		return &APIError{Code: "adapter_auth_failed", Message: "OneBot 鉴权失败，请检查 AccessToken", Retryable: false}
	}
	if response != nil {
		return &APIError{Code: "adapter_handshake_failed", Message: fmt.Sprintf("OneBot WebSocket 握手失败：HTTP %d %s", response.StatusCode, http.StatusText(response.StatusCode)), Retryable: response.StatusCode >= 500}
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr
	}
	return &APIError{Code: "adapter_network_error", Message: "无法连接 OneBot WebSocket 服务：" + logruntime.Redact(err.Error()), Retryable: true}
}

func classifyReadError(err error) error {
	if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
		return &APIError{Code: "adapter_request_timeout", Message: "OneBot WebSocket 请求超时", Retryable: true}
	}
	return &APIError{Code: "adapter_protocol_error", Message: "OneBot 未返回有效的身份查询响应", Retryable: true}
}

func classifyAPIResponse(packet map[string]any) error {
	message := fmt.Sprint(packet["message"])
	if message == "" || message == "<nil>" {
		message = "OneBot API 返回失败"
	}
	code, _ := packet["retcode"].(float64)
	switch int(code) {
	case 401, 403, 1403:
		return &APIError{Code: "adapter_auth_failed", Message: "OneBot 鉴权失败，请检查 AccessToken", Retryable: false}
	case 429:
		return &APIError{Code: "adapter_rate_limited", Message: "OneBot API 请求频率受限", Retryable: true}
	default:
		return &APIError{Code: "adapter_api_failed", Message: logruntime.Redact(message), Retryable: false}
	}
}

func isFailedAPIResponse(packet map[string]any) bool {
	if fmt.Sprint(packet["status"]) == "failed" {
		return true
	}
	retcode, ok := packet["retcode"].(float64)
	return ok && retcode != 0
}

func safeMessage(err error) string {
	if err == nil {
		return "OneBot 连接已断开"
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Message
	}
	return "OneBot 连接已断开"
}

func errorCode(err error) string {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	return "adapter_network_error"
}

func dataString(data map[string]any, key string) string {
	if data == nil || data[key] == nil {
		return ""
	}
	if n, ok := data[key].(float64); ok {
		return fmt.Sprintf("%.f", n)
	}
	return fmt.Sprint(data[key])
}

func newEcho() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(value[:])
}
