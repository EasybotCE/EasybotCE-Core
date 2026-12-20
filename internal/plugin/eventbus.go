package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

type EventEnvelope struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	ServerID   string    `json:"serverId,omitempty"`
	OccurredAt time.Time `json:"occurredAt"`
	Source     string    `json:"source,omitempty"`
	Actor      string    `json:"actor,omitempty"`
	Payload    any       `json:"payload,omitempty"`
	RequestID  string    `json:"requestId,omitempty"`
}
type EventResult struct {
	Cancel bool `json:"cancel,omitempty"`
	Value  any  `json:"value,omitempty"`
}
type EventHandler func(context.Context, EventEnvelope) (EventResult, error)

// Subscription carries internal dispatch state. Handlers are deliberately not
// serializable: API responses expose SubscriptionInfo instead.
type Subscription struct {
	ID       uint64
	PluginID string
	ServerID string
	Event    string
	Priority int
	Handler  EventHandler
}

type SubscriptionInfo struct {
	ID       uint64 `json:"id"`
	PluginID string `json:"pluginId"`
	ServerID string `json:"serverId,omitempty"`
	Event    string `json:"event"`
	Priority int    `json:"priority"`
	Created  string `json:"createdAt"`
}

func (s Subscription) Info() SubscriptionInfo {
	return SubscriptionInfo{ID: s.ID, PluginID: s.PluginID, ServerID: s.ServerID, Event: s.Event, Priority: s.Priority}
}

type PublishResult struct {
	Delivered int
	Cancelled bool
	Errors    []error
}

const (
	maxSubscriptionsPerScope = 128
	maxSubscriptionsTotal    = 4096
	maxEventPayloadBytes     = 1 << 20
)

type EventBus struct {
	mu        sync.RWMutex
	next      uint64
	created   map[uint64]time.Time
	subs      map[uint64]Subscription
	authorize func(pluginID, serverID string) bool
}

func NewEventBus() *EventBus {
	return &EventBus{subs: map[uint64]Subscription{}, created: map[uint64]time.Time{}}
}

func (b *EventBus) SetAuthorizer(fn func(pluginID, serverID string) bool) {
	b.mu.Lock()
	b.authorize = fn
	b.mu.Unlock()
}

func (b *EventBus) Subscribe(pluginID, event string, priority int, handler EventHandler) (Subscription, error) {
	return b.SubscribeScoped(pluginID, "", event, priority, handler)
}

func (b *EventBus) SubscribeScoped(pluginID, serverID, event string, priority int, handler EventHandler) (Subscription, error) {
	if pluginID == "" || event == "" || handler == nil {
		return Subscription{}, errors.New("plugin, event and handler are required")
	}
	if len(event) > 128 || priority < -100 || priority > 100 {
		return Subscription{}, errors.New("event name or priority is out of range")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.subs) >= maxSubscriptionsTotal {
		return Subscription{}, errors.New("event subscription limit reached")
	}
	scoped := 0
	for _, s := range b.subs {
		if s.PluginID == pluginID && s.ServerID == serverID {
			scoped++
		}
	}
	if scoped >= maxSubscriptionsPerScope {
		return Subscription{}, errors.New("plugin event subscription limit reached")
	}
	b.next++
	s := Subscription{ID: b.next, PluginID: pluginID, ServerID: serverID, Event: event, Priority: priority, Handler: handler}
	b.subs[s.ID] = s
	b.created[s.ID] = time.Now().UTC()
	return s, nil
}

func (b *EventBus) Unsubscribe(id uint64) {
	b.mu.Lock()
	delete(b.subs, id)
	delete(b.created, id)
	b.mu.Unlock()
}
func (b *EventBus) UnsubscribePlugin(pluginID string) { b.UnsubscribePluginServer(pluginID, "") }
func (b *EventBus) UnsubscribePluginServer(pluginID, serverID string) {
	b.mu.Lock()
	for id, s := range b.subs {
		if s.PluginID == pluginID && (serverID == "" || s.ServerID == serverID) {
			delete(b.subs, id)
			delete(b.created, id)
		}
	}
	b.mu.Unlock()
}

func (b *EventBus) Subscriptions() []Subscription {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]Subscription, 0, len(b.subs))
	for _, s := range b.subs {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority == out[j].Priority {
			return out[i].ID < out[j].ID
		}
		return out[i].Priority > out[j].Priority
	})
	return out
}

func (b *EventBus) SubscriptionInfos() []SubscriptionInfo {
	out := make([]SubscriptionInfo, 0)
	for _, s := range b.Subscriptions() {
		info := s.Info()
		b.mu.RLock()
		if created, ok := b.created[s.ID]; ok {
			info.Created = created.Format(time.RFC3339Nano)
		}
		b.mu.RUnlock()
		out = append(out, info)
	}
	return out
}

// Publish resolves authorization outside the registry lock. The authorizer reads
// manager lifecycle state, so calling it while holding b.mu would invert the
// manager/event-bus lock order during disable or callback shutdown.
func (b *EventBus) Publish(ctx context.Context, event EventEnvelope) (PublishResult, error) {
	if event.Type == "" {
		return PublishResult{}, errors.New("event type is required")
	}
	if data, err := serializeEvent(event); err != nil {
		return PublishResult{}, err
	} else if len(data) > maxEventPayloadBytes {
		return PublishResult{}, errors.New("event payload exceeds 1 MiB")
	}
	b.mu.RLock()
	candidates := make([]Subscription, 0, len(b.subs))
	auth := b.authorize
	for _, s := range b.subs {
		if s.Event == event.Type {
			candidates = append(candidates, s)
		}
	}
	b.mu.RUnlock()
	list := make([]Subscription, 0, len(candidates))
	for _, s := range candidates {
		if event.ServerID == "" && s.ServerID != "" {
			continue
		}
		if s.ServerID != "" && s.ServerID != event.ServerID {
			continue
		}
		// Every dispatch requires an explicit server scope. Global events never
		// reach plugins that are not running under an authorized server binding.
		if event.ServerID == "" {
			continue
		}
		if auth == nil || !auth(s.PluginID, event.ServerID) {
			continue
		}
		list = append(list, s)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Priority == list[j].Priority {
			return list[i].ID < list[j].ID
		}
		return list[i].Priority > list[j].Priority
	})
	var result PublishResult
	for _, s := range list {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		r, err := safeEventCall(ctx, s.Handler, event)
		result.Delivered++
		if err != nil {
			result.Errors = append(result.Errors, err)
			continue
		}
		if r.Cancel {
			result.Cancelled = true
			break
		}
	}
	return result, nil
}

func safeEventCall(ctx context.Context, h EventHandler, e EventEnvelope) (result EventResult, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = panicError(v)
		}
	}()
	return h(ctx, e)
}
func panicError(v any) error { return &EventPanicError{Value: v} }

func serializeEvent(event EventEnvelope) ([]byte, error) {
	data, err := json.Marshal(event)
	if err != nil {
		return nil, errors.New("event payload must be JSON serializable")
	}
	return data, nil
}

type EventPanicError struct{ Value any }

func (e *EventPanicError) Error() string { return "plugin event handler panic" }
