package events

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"easybot/internal/adapter/types"
	"easybot/internal/model"
)

type SocialPolicy interface {
	SocialGroup(context.Context, string, string, string) (model.SocialGroup, error)
	ObserveSocialGroup(context.Context, model.SocialGroup) error
}

// Admission 描述一条社交事件的基础准入结果与会话的服务器关联状态。
// Admitted 只表示通过基础过滤（非自身/非重复/合法会话），AI 对话等基础功能
// 只依赖 Admitted；命令、群消息转发、插件事件与 AI 运维等服务器功能还要求
// ServerEnabled（会话关联了至少一个启用中的服务器）。
type Admission struct {
	Admitted      bool
	ServerLinked  bool
	ServerEnabled bool
}

// SocialPipeline filters messages before consumers and records discovery of
// conversations. Server association only gates server-scoped features; a group
// or channel message without an enabled server link still passes the basic
// filter so AI chat and other non-server features keep working, while the
// adapter side records discovery and never toggles features on its own. Replay
// keys include adapter, conversation and sender, and are bounded in time and
// size.
type SocialPipeline struct {
	policy SocialPolicy
	mu     sync.Mutex
	seen   map[string]time.Time
	now    func() time.Time
}

func NewSocialPipeline(policy SocialPolicy) *SocialPipeline {
	return &SocialPipeline{policy: policy, seen: map[string]time.Time{}, now: time.Now}
}

// Admit applies only transport-level filtering. Discovery of unlinked
// conversations is recorded but never blocks the message: server association
// is reported through ServerLinked/ServerEnabled for server-scoped features.
func (p *SocialPipeline) Admit(ctx context.Context, adapterID string, e types.Event) (Admission, error) {
	// QQ 官方 Bot 的群通知/入群申请仍需记录群发现；随后按服务器关联决定是否
	// 投递为插件事件，不再在这里直接丢弃。
	if (e.Type == "notice" || e.Type == "request") && e.Platform == "qqbot" && e.MessageType == "group" && e.PeerID != "" && p.policy != nil {
		if err := p.observe(ctx, adapterID, e); err != nil {
			return Admission{}, err
		}
	}
	// OneBot 11 与 QQ 官方 Bot 的群/私聊通知与请求事件只作为服务器作用域的
	// 插件事件来源；它们不进入消息命令与 AI 对话等消息消费者。
	noticeLike := (e.Type == "notice" || e.Type == "request") && (e.Platform == "qq" || e.Platform == "qqbot")
	if (e.Type != "message" && !noticeLike) || e.IsBot || (e.SelfID != "" && e.SelfID == e.SenderID) || e.SenderID == "" || e.PeerID == "" {
		return Admission{}, nil
	}
	if e.MessageType != "group" && e.MessageType != "channel" && e.MessageType != "private" {
		return Admission{}, nil
	}
	// 私聊不参与群/频道的服务器关联判断，保持原有行为：是否命中服务器由
	// 命令与插件等服务器功能各自按会话关联查询决定。
	admission := Admission{ServerLinked: true, ServerEnabled: true}
	if e.MessageType != "private" && p.policy != nil {
		scoped, ok := p.policy.(interface {
			ServerConversationPolicy(context.Context, string, string, string) (bool, bool, error)
		})
		if !ok {
			return Admission{}, errors.New("server conversation policy unavailable")
		}
		linked, serverEnabled, err := scoped.ServerConversationPolicy(ctx, adapterID, e.MessageType, e.PeerID)
		if err != nil {
			return Admission{}, err
		}
		admission.ServerLinked, admission.ServerEnabled = linked, serverEnabled
		if !linked {
			if err := p.observe(ctx, adapterID, e); err != nil {
				return Admission{}, err
			}
		}
	}
	key := socialEventKey(adapterID, e)
	if key == "" {
		admission.Admitted = true
		return admission, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for k, t := range p.seen {
		if now.Sub(t) >= 10*time.Minute {
			delete(p.seen, k)
		}
	}
	if _, ok := p.seen[key]; ok {
		return Admission{}, nil
	}
	if len(p.seen) >= 10000 {
		var oldest string
		var at time.Time
		for k, t := range p.seen {
			if oldest == "" || t.Before(at) {
				oldest, at = k, t
			}
		}
		delete(p.seen, oldest)
	}
	p.seen[key] = now
	admission.Admitted = true
	return admission, nil
}

// observe records a newly discovered conversation so the console can link it to
// a server later. Discovered conversations carry no enablement state.
func (p *SocialPipeline) observe(ctx context.Context, adapterID string, e types.Event) error {
	_, err := p.policy.SocialGroup(ctx, adapterID, e.MessageType, e.PeerID)
	if errors.Is(err, sql.ErrNoRows) {
		return p.policy.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: adapterID, PeerType: e.MessageType, PeerID: e.PeerID, Name: e.PeerID})
	}
	return err
}

// SetSocialPipeline is called during startup before producers are started.
// consumer 接收所有通过基础过滤的合法消息（AI 对话等基础功能），不依赖会话的
// 服务器关联；服务器/运维功能仍由 Service 在 ServerEnabled 时执行。
func (h *Service) SetSocialPipeline(p *SocialPipeline, consumer func(types.Event)) {
	h.socialPipeline = p
	h.socialConsumer = consumer
}

// A failed consumer may retry a persisted event. Successful business effects
// must provide their own durable idempotency key (commands do).
func (p *SocialPipeline) Forget(adapterID string, e types.Event) {
	key := socialEventKey(adapterID, e)
	if key == "" {
		return
	}
	p.mu.Lock()
	delete(p.seen, key)
	p.mu.Unlock()
}
func (h *Service) SetSocialProcessor(process func(types.Event) error) { h.socialProcessor = process }

// A recall notice and its original message share message_id in OneBot.
// Match the identity fields used by the durable inbox.
func socialEventKey(adapterID string, e types.Event) string {
	id := e.ID
	if id == "" {
		id = e.MessageID
	}
	if id == "" {
		return ""
	}
	return adapterID + "\x00" + e.Type + "\x00" + e.MessageType + "\x00" + e.PeerID + "\x00" + e.SenderID + "\x00" + id
}
