package onebot11

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"easybot/internal/adapter/qqbot"
	"easybot/internal/model"
)

var ErrAdapterNotFound = errors.New("adapter not found")

// ConfigurationRepository supplies adapter configuration without coupling
// platform connection management to SQL or the concrete Store.
type ConfigurationRepository interface {
	List(context.Context, string) ([]model.Record, error)
}

type Manager struct {
	logger      *slog.Logger
	processor   func(string, Event) error
	inbox       SocialInbox
	wake        chan struct{}
	queueErrors map[string]string
	events      chan queuedEvent
	dropped     map[string]uint64
	store       ConfigurationRepository
	ctx         context.Context
	cancel      context.CancelFunc
	onEvent     func(string, Event)
	opMu        sync.Mutex
	mu          sync.RWMutex
	items       map[string]runtimeAdapter
	failures    map[string]Status
}

// SetProcessor installs an error-aware consumer before any adapters start.
func (m *Manager) SetProcessor(process func(string, Event) error) { m.processor = process }

// SetLogger installs runtime diagnostics before adapters start.
func (m *Manager) SetLogger(logger *slog.Logger) { m.logger = logger }

type SocialInbox interface {
	EnqueueSocial(context.Context, string, Event) error
	PendingSocial(context.Context, ...string) ([]model.InboxEvent, error)
	FinishSocial(context.Context, string) error
}

type queuedEvent struct {
	id    string
	event Event
}

func NewManager(parent context.Context, db ConfigurationRepository, onEvent func(string, Event)) *Manager {
	ctx, cancel := context.WithCancel(parent)
	m := &Manager{store: db, ctx: ctx, cancel: cancel, onEvent: onEvent, items: make(map[string]runtimeAdapter), failures: make(map[string]Status), events: make(chan queuedEvent, 256), dropped: map[string]uint64{}}
	m.inbox, _ = db.(SocialInbox)
	m.wake = make(chan struct{}, 1)
	m.queueErrors = map[string]string{}
	if m.inbox != nil {
		return m
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case item := <-m.events:
				if m.onEvent != nil {
					m.onEvent(item.id, item.event)
				}
			}
		}
	}()
	return m
}

// Never execute business callbacks on the WebSocket reader: a callback may
// send a reply and wait for the very same reader to receive its API response.
func (m *Manager) emit(id string, event Event) {
	_ = m.enqueue(id, event)
}

// acceptedSocialEvent 决定哪些平台事件进入持久化收件箱与业务处理：消息事件，
// QQ 官方群通知与入群申请，以及 OneBot 11 的群/私聊通知与请求事件。
func acceptedSocialEvent(event Event) bool {
	if event.Type == "message" {
		return true
	}
	if event.Platform == "qqbot" && event.MessageType == "group" {
		return event.Type == "notice" || (event.Type == "request" &&
			event.NoticeType == "group_join_request" && event.PeerID != "" && event.SenderID != "")
	}
	return (event.Type == "notice" || event.Type == "request") && event.Platform == "qq" &&
		(event.MessageType == "group" || event.MessageType == "private") && event.PeerID != "" && event.SenderID != ""
}

func (m *Manager) enqueue(id string, event Event) error {
	if !acceptedSocialEvent(event) {
		return nil
	}
	if m.onEvent == nil || m.ctx.Err() != nil {
		return m.ctx.Err()
	}
	if m.inbox != nil {
		ctx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
		defer cancel()
		err := m.inbox.EnqueueSocial(ctx, id, event)
		m.mu.Lock()
		if err != nil {
			m.queueErrors[id] = "事件持久化失败，检查数据库与磁盘；平台可能需要重新投递"
		} else {
			delete(m.queueErrors, id)
		}
		m.mu.Unlock()
		if err == nil {
			select {
			case m.wake <- struct{}{}:
			default:
			}
		}
		return err
	}
	select {
	case m.events <- queuedEvent{id, event}:
	default:
		m.mu.Lock()
		m.dropped[id]++
		m.mu.Unlock()
		return &APIError{Code: "adapter_queue_full", Message: "事件队列已满", Retryable: true}
	}
	return nil
}

func (m *Manager) consumeInbox(id string, source runtimeAdapter) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for m.ctx.Err() == nil {
		if m.get(id) != source {
			return
		}
		if source.Status().State != StateConnected {
			select {
			case <-m.ctx.Done():
				return
			case <-ticker.C:
			}
			continue
		}
		items, err := m.inbox.PendingSocial(m.ctx, id)
		if err != nil {
			m.mu.Lock()
			m.queueErrors[id] = "读取事件收件箱失败，等待数据库恢复后重试"
			m.mu.Unlock()
		}
		if err == nil {
			for _, item := range items {
				if m.get(id) != source {
					return
				}
				if m.ctx.Err() != nil {
					return
				}
				if time.Since(item.CreatedAt) > 15*time.Minute {
					_ = m.inbox.FinishSocial(m.ctx, item.Key)
					continue
				}
				// Do not replay an old message into a stopped/deleted adapter.
				r := m.get(item.AdapterID)
				if r == nil {
					continue
				}
				if r.Status().State != StateConnected {
					continue
				}
				ok := func() (ok bool) {
					defer func() {
						if recover() != nil {
							ok = false
						}
					}()
					if m.processor != nil {
						return m.processor(item.AdapterID, item.Event) == nil
					}
					m.onEvent(item.AdapterID, item.Event)
					return true
				}()
				if ok {
					err = m.inbox.FinishSocial(m.ctx, item.Key)
				}
				m.mu.Lock()
				if !ok || err != nil {
					m.queueErrors[id] = "事件消费或确认失败，将重新处理；命令执行使用持久化去重"
				} else {
					delete(m.queueErrors, id)
				}
				m.mu.Unlock()
			}
		}
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-ticker.C:
		}
	}
}

type runtimeAdapter interface {
	Start(context.Context) error
	Stop(context.Context) error
	Status() Status
	Send(context.Context, string, string, string) (string, error)
	Groups(context.Context) ([]map[string]any, error)
}

func (m *Manager) StartEnabled(ctx context.Context) error {
	items, err := m.store.List(ctx, "adapters")
	if err != nil {
		return err
	}
	for _, item := range items {
		adapterType, _, err := parseRecord(item)
		if err != nil {
			if item.Enabled {
				m.mu.Lock()
				m.failures[item.ID] = Status{State: StateFailed, LastError: safeMessage(err), LastErrorCode: errorCode(err)}
				m.mu.Unlock()
			}
			continue
		}
		if (adapterType != "Onebot11" && adapterType != "QQBot") || !item.Enabled {
			continue
		}
		if err := m.Start(ctx, item.ID); err != nil {
			continue
		}
	}
	return nil
}

func (m *Manager) Test(ctx context.Context, id string) (map[string]any, error) {
	adapterType, raw, err := m.loadRawConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if adapterType == "QQBot" {
		config, parseErr := qqbot.ParseQQConfig(raw)
		if parseErr != nil {
			return nil, parseErr
		}
		return qqbot.TestQQConnection(ctx, config)
	}
	config, parseErr := ParseConfig(raw)
	if parseErr != nil {
		return nil, parseErr
	}
	return TestConnection(ctx, config)
}

func (m *Manager) Start(ctx context.Context, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.start(ctx, id)
}
func (m *Manager) start(ctx context.Context, id string) (result error) {
	defer func() {
		if result != nil {
			m.mu.Lock()
			m.failures[id] = Status{State: StateFailed, LastError: safeMessage(result), LastErrorCode: errorCode(result)}
			m.mu.Unlock()
		}
	}()

	item, adapterType, raw, err := m.loadRawRecord(ctx, id)
	if err != nil {
		m.mu.Lock()
		m.failures[id] = Status{State: StateFailed, LastError: safeMessage(err), LastErrorCode: errorCode(err)}
		m.mu.Unlock()
		return err
	}
	if !item.Enabled {
		return &APIError{Code: "adapter_config_invalid", Message: "该适配器已停用，请先启用启动配置"}
	}
	var runtime runtimeAdapter
	if adapterType == "QQBot" {
		config, parseErr := qqbot.ParseQQConfig(raw)
		if parseErr != nil {
			return parseErr
		}
		qr := qqbot.NewQQRuntime(id, config, nil)
		qr.SetLogger(m.logger)
		qr.SetReceiver(func(event Event) error { event.AdapterID = id; event.Platform = "qqbot"; return m.enqueue(id, event) })
		runtime = qr
	} else {
		config, parseErr := ParseConfig(raw)
		if parseErr != nil {
			return parseErr
		}
		runtime = NewRuntime(id, config, func(event Event) {
			if m.onEvent != nil {
				event.AdapterID = id
				event.Platform = "qq"
				m.emit(id, event)
			}
		})
	}
	m.mu.Lock()
	if existing := m.items[id]; existing != nil {
		state := existing.Status().State
		if state == StateConnected || state == StateStarting || state == StateReconnecting {
			m.mu.Unlock()
			return nil
		}
	}
	m.items[id] = runtime
	delete(m.failures, id)
	m.mu.Unlock()
	err = runtime.Start(m.ctx)
	if err == nil && m.inbox != nil {
		go m.consumeInbox(id, runtime)
	}
	return err
}

func (m *Manager) Stop(ctx context.Context, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.stop(ctx, id)
}
func (m *Manager) stop(ctx context.Context, id string) error {
	runtime := m.get(id)
	if runtime == nil {
		m.mu.Lock()
		delete(m.failures, id)
		m.mu.Unlock()
		return nil
	}
	if err := runtime.Stop(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.items, id)
	delete(m.failures, id)
	m.mu.Unlock()
	return nil
}

func (m *Manager) Restart(ctx context.Context, id string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if err := m.stop(ctx, id); err != nil {
		return err
	}
	return m.start(ctx, id)
}

func (m *Manager) Status(id string) (Status, error) {
	if _, err := m.getRecord(context.Background(), id); err != nil {
		return Status{}, err
	}
	m.mu.RLock()
	failure, failed := m.failures[id]
	m.mu.RUnlock()
	if failed {
		return failure, nil
	}
	if runtime := m.get(id); runtime != nil {
		status := runtime.Status()
		m.mu.RLock()
		status.DroppedEvents = m.dropped[id]
		status.QueueError = m.queueErrors[id]
		m.mu.RUnlock()
		return status, nil
	}
	return Status{State: StateStopped}, nil
}

func (m *Manager) Capabilities(ctx context.Context, id string) ([]string, error) {
	adapterType, _, err := m.loadRawConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if adapterType == "QQBot" {
		return []string{"group_message_receive", "private_message_receive", "group_message_send", "private_message_send", "channel_message_receive", "channel_message_send", "guild_channel_list", "gateway", "heartbeat", "durable_inbox"}, nil
	}
	return append([]string(nil), Capabilities...), nil
}

func (m *Manager) Send(ctx context.Context, id, messageType, peerID, message string) (string, error) {
	return m.send(ctx, id, messageType, peerID, message)
}

// SendMessage sends a OneBot message segment or text. It is intentionally
// exposed as a narrow capability for image-template replies; callers must
// provide an already authenticated adapter and conversation target.
func (m *Manager) SendMessage(ctx context.Context, id, messageType, peerID string, message any) (string, error) {
	runtime := m.get(id)
	if runtime == nil {
		return "", &APIError{Code: "adapter_offline", Message: "适配器尚未启动", Retryable: true}
	}
	if sender, ok := runtime.(interface {
		SendMessage(context.Context, string, string, any) (string, error)
	}); ok {
		return sender.SendMessage(ctx, messageType, peerID, message)
	}
	return "", &APIError{Code: "adapter_unsupported", Message: "适配器不支持结构化消息", Retryable: false}
}

func (m *Manager) send(ctx context.Context, id, messageType, peerID, message string) (string, error) {
	runtime := m.get(id)
	if runtime == nil {
		return "", &APIError{Code: "adapter_offline", Message: "OneBot 适配器尚未启动", Retryable: true}
	}
	return runtime.Send(ctx, messageType, peerID, message)
}

func (m *Manager) SendReply(ctx context.Context, id, kind, peer, message, reference string) (string, error) {
	runtime := m.get(id)
	if runtime == nil {
		return "", &APIError{Code: "adapter_offline", Message: "适配器尚未启动", Retryable: true}
	}
	if reply, ok := runtime.(interface {
		SendReply(context.Context, string, string, string, string) (string, error)
	}); ok {
		return reply.SendReply(ctx, kind, peer, message, reference)
	}
	return runtime.Send(ctx, kind, peer, message)
}

func (m *Manager) Groups(ctx context.Context, id string) ([]map[string]any, error) {
	runtime := m.get(id)
	if runtime == nil {
		return nil, &APIError{Code: "adapter_offline", Message: "OneBot 适配器尚未启动", Retryable: true}
	}
	return runtime.Groups(ctx)
}

func (m *Manager) Shutdown(ctx context.Context) {
	m.cancel()
	m.mu.RLock()
	runtimes := make([]runtimeAdapter, 0, len(m.items))
	for _, runtime := range m.items {
		runtimes = append(runtimes, runtime)
	}
	m.mu.RUnlock()
	for _, runtime := range runtimes {
		_ = runtime.Stop(ctx)
	}
}

func (m *Manager) RuntimeCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.items)
}

func (m *Manager) get(id string) runtimeAdapter {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.items[id]
}

func (m *Manager) loadConfig(ctx context.Context, id string) (model.Record, Config, error) {
	item, adapterType, raw, err := m.loadRawRecord(ctx, id)
	if err != nil {
		return model.Record{}, Config{}, err
	}
	if adapterType != "Onebot11" {
		return model.Record{}, Config{}, &APIError{Code: "adapter_type_unsupported", Message: "该适配器不是 OneBot 11", Retryable: false}
	}
	config, err := ParseConfig(raw)
	return item, config, err
}

func (m *Manager) loadRawConfig(ctx context.Context, id string) (string, json.RawMessage, error) {
	_, adapterType, raw, err := m.loadRawRecord(ctx, id)
	return adapterType, raw, err
}

func (m *Manager) loadRawRecord(ctx context.Context, id string) (model.Record, string, json.RawMessage, error) {
	item, err := m.getRecord(ctx, id)
	if err != nil {
		return model.Record{}, "", nil, err
	}
	adapterType, raw, err := parseRecord(item)
	if err != nil {
		return model.Record{}, "", nil, err
	}
	if adapterType != "Onebot11" && adapterType != "QQBot" {
		return model.Record{}, "", nil, &APIError{Code: "adapter_type_unsupported", Message: "当前运行时不支持该适配器", Retryable: false}
	}
	return item, adapterType, raw, nil
}

func (m *Manager) getRecord(ctx context.Context, id string) (model.Record, error) {
	items, err := m.store.List(ctx, "adapters")
	if err != nil {
		return model.Record{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return model.Record{}, ErrAdapterNotFound
}

func parseRecord(item model.Record) (string, json.RawMessage, error) {
	var detail struct {
		AdapterType string          `json:"adapterType"`
		Config      json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal([]byte(item.Detail), &detail); err != nil {
		return "", nil, &APIError{Code: "adapter_config_invalid", Message: "适配器配置格式无效", Retryable: false}
	}
	if detail.Config == nil {
		detail.Config = json.RawMessage(item.Detail)
	}
	return detail.AdapterType, detail.Config, nil
}

func (m *Manager) WaitForState(ctx context.Context, id string, state State) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if status, err := m.Status(id); err == nil && status.State == state {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
