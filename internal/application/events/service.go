// Package events handles adapter and bridge events through application use cases.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"easybot/internal/adapter/onebot11"
	adaptertypes "easybot/internal/adapter/types"
	"easybot/internal/bridge"
	"easybot/internal/model"
	"easybot/internal/plugin"
)

type AdapterRecords interface {
	Get(context.Context, string, string) (model.Record, error)
}

type BindingConfirmer interface {
	Confirm(context.Context, string, string, string, string, string) (model.Binding, error)
}

type BindingJoiner interface {
	PlayerJoin(context.Context, model.BindingPlayerJoin) (model.BindingJoinResult, error)
}

type BindingStarter interface {
	StartBind(context.Context, string, string, string) (model.BindingChallenge, error)
}

type SocialAccountLookup interface {
	GetSocialAccount(context.Context, string) (model.Binding, error)
}

type MessageSender interface {
	Send(context.Context, string, string, string, string) (string, error)
}

type Router interface {
	OnSocialEvent(eventID, adapterID, groupID, senderName, content string)
	OnMinecraftChat(string, bridge.SyncMessagePacket)
}

type SegmentRouter interface {
	OnSocialEventSegments(eventID, adapterID, groupID, senderName, content string, segments []adaptertypes.Segment)
}

// Service connects runtime callbacks to existing application use cases.
type ExtensionEventPublisher interface {
	Publish(context.Context, plugin.EventEnvelope) (plugin.PublishResult, error)
}
type Service struct {
	extensions      ExtensionEventPublisher
	socialProcessor func(onebot11.Event) error
	socialPipeline  *SocialPipeline
	socialConsumer  func(onebot11.Event)
	ctx             context.Context
	records         AdapterRecords
	bindings        BindingConfirmer
	sender          MessageSender
	router          Router
	adapterLogger   *slog.Logger
	bridgeLogger    *slog.Logger
}

// New creates a handler without starting any event producer.
func New(ctx context.Context, records AdapterRecords, bindings BindingConfirmer, adapterLogger, bridgeLogger *slog.Logger) *Service {
	return &Service{ctx: ctx, records: records, bindings: bindings, adapterLogger: adapterLogger, bridgeLogger: bridgeLogger}
}

// Connect injects the runtimes after construction. Call once before starting any
// adapters or listeners; callbacks must not run concurrently with Connect.
func (h *Service) Connect(sender MessageSender, router Router) {
	h.sender = sender
	h.router = router
}

func (h *Service) SetExtensionPublisher(publisher ExtensionEventPublisher) { h.extensions = publisher }

func (h *Service) OnSocialEvent(id string, event onebot11.Event) {
	_ = h.ProcessSocialEvent(id, event)
}
func (h *Service) ProcessSocialEvent(id string, event onebot11.Event) error {
	event.AdapterID, event.ServerID = id, ""
	h.adapterLogger.Debug("处理社交事件", "adapter", id, "event", event.SubType, "peerType", event.MessageType, "group", event.PeerID)
	admission := Admission{Admitted: true, ServerLinked: true, ServerEnabled: true}
	if h.socialPipeline != nil {
		var err error
		admission, err = h.socialPipeline.Admit(h.ctx, id, event)
		if err != nil {
			h.adapterLogger.Warn("社交事件基础过滤失败", "adapter", id)
			return err
		}
		if !admission.Admitted {
			h.adapterLogger.Debug("社交事件未通过基础过滤（自身消息、无效类型或重复事件）", "adapter", id, "group", event.PeerID)
			return nil
		}
	}
	// 基础功能（AI 对话、身份观察、绑定命令等）不依赖会话的服务器关联；
	// 服务器绑定只约束命令、转发、插件与运维等服务器功能。
	if event.Type == "message" && !event.IsBot && event.SenderID != event.SelfID {
		h.observe(model.Observation{AdapterID: id, PeerID: event.PeerID, PeerType: event.MessageType, Platform: model.Platform(event.Platform), Identity: event.SenderID, Name: event.SenderName})
	}
	if h.handleBindingCommand(id, event) {
		return nil
	}
	// OneBot 11 与 QQ 官方 Bot 群的通知/请求事件只投递为插件事件，不进入命令、
	// 转发或 AI 对话。
	if event.Type == "notice" || event.Type == "request" {
		if h.extensions != nil && admission.ServerEnabled {
			if scoped, ok := h.records.(interface {
				ServerIDsForConversation(context.Context, string, string, string) ([]string, error)
			}); ok {
				serverIDs, scopeErr := scoped.ServerIDsForConversation(h.ctx, id, event.MessageType, event.PeerID)
				if scopeErr == nil {
					payload, _ := json.Marshal(event)
					eventType := "adapter." + event.Type + ".received"
					for _, serverID := range serverIDs {
						envelope := plugin.EventEnvelope{ID: event.ID, Type: eventType, ServerID: serverID, OccurredAt: event.OccurredAt, Source: id, Actor: event.SenderID, Payload: payload, RequestID: event.ID}
						_, _ = h.extensions.Publish(h.ctx, envelope)
					}
				}
			}
		}
		return nil
	}
	if !admission.ServerEnabled {
		if h.socialConsumer != nil {
			h.socialConsumer(event)
		}
		h.adapterLogger.Debug("会话未关联启用服务器，跳过服务器功能", "adapter", id, "group", event.PeerID)
		return nil
	}
	// 以下服务器/运维功能仅在会话关联了至少一个启用中的服务器时执行。
	if h.extensions != nil && event.Type == "message" {
		if scoped, ok := h.records.(interface {
			ServerIDsForConversation(context.Context, string, string, string) ([]string, error)
		}); ok {
			serverIDs, scopeErr := scoped.ServerIDsForConversation(h.ctx, id, event.MessageType, event.PeerID)
			if scopeErr == nil {
				payload, _ := json.Marshal(event)
				for _, serverID := range serverIDs {
					envelope := plugin.EventEnvelope{ID: event.ID, Type: "adapter.message.received", ServerID: serverID, OccurredAt: event.OccurredAt, Source: id, Actor: event.SenderID, Payload: payload, RequestID: event.ID}
					_, _ = h.extensions.Publish(h.ctx, envelope)
				}
			}
		}
	}
	if h.socialProcessor != nil {
		if err := h.socialProcessor(event); err != nil {
			if h.socialPipeline != nil {
				h.socialPipeline.Forget(id, event)
			}
			return err
		}
	}
	// 基础消费者在服务器功能成功（或无需服务器功能）后执行一次；
	// 处理器失败重试时不会重复触发基础功能。
	if h.socialConsumer != nil {
		h.socialConsumer(event)
	}
	h.adapterLogger.Debug("适配器事件", "event", event.Type, "adapter", id)
	if event.Type != "message" || event.MessageType != "group" {
		return nil
	}
	if event.SelfID != "" && event.SenderID == event.SelfID {
		return nil
	}
	if h.router != nil && !event.IsBot {
		content := event.Content
		if event.OriginalContent != "" {
			content = event.OriginalContent
		}
		if segmented, ok := h.router.(SegmentRouter); ok {
			segments := event.Segments
			if content != event.Content && len(segments) > 0 {
				segments = []adaptertypes.Segment{{Type: "text", Data: map[string]string{"text": content}}}
			}
			segmented.OnSocialEventSegments(event.ID, id, event.PeerID, event.SenderName, content, segments)
		} else {
			h.router.OnSocialEvent(event.ID, id, event.PeerID, event.SenderName, content)
		}
	}
	return nil
}

// Binding commands use the challenge's server, not the conversation's command
// consumer. Shared groups and links with commands disabled can still bind.
func (h *Service) handleBindingCommand(id string, event onebot11.Event) bool {
	if event.Type != "message" || event.MessageType != "group" || event.IsBot || (event.SelfID != "" && event.SenderID == event.SelfID) {
		return false
	}
	fields := strings.Fields(event.Content)
	if len(fields) != 2 || (fields[0] != "绑定" && !strings.EqualFold(fields[0], "bind")) {
		return false
	}
	platformType := "onebot11"
	if adapter, err := h.records.Get(h.ctx, "adapters", id); err == nil {
		var value struct {
			AdapterType string `json:"adapterType"`
		}
		if json.Unmarshal([]byte(adapter.Detail), &value) == nil && value.AdapterType != "" {
			platformType = value.AdapterType
		}
	}
	var bindErr error
	confirmer, ok := h.bindings.(interface {
		ConfirmFromConversation(context.Context, string, string, string, string, string, string, string) (model.Binding, error)
	})
	if !ok {
		bindErr = errors.New("conversation binding confirmation unavailable")
	} else {
		_, bindErr = confirmer.ConfirmFromConversation(h.ctx, fields[1], platformType, event.SenderID, event.SenderName, id, event.MessageType, event.PeerID)
	}
	message := "绑定失败：验证码无效、已过期或账号冲突。"
	if bindErr == nil {
		message = "绑定成功。"
	}
	if db, ok := h.records.(interface {
		ChallengeServer(context.Context, string) string
		BindingPolicy(context.Context, string) (model.BindingPolicy, error)
		ServerSocialGroup(context.Context, string, string, string, string) (model.ServerSocialGroup, error)
	}); ok {
		sid := db.ChallengeServer(h.ctx, strings.ToUpper(fields[1]))
		if link, e := db.ServerSocialGroup(h.ctx, sid, id, event.MessageType, event.PeerID); e == nil && link.Enabled {
			if p, e := db.BindingPolicy(h.ctx, sid); e == nil {
				if bindErr == nil {
					h.notify(sid, "binding", "")
				}
				custom := ""
				switch {
				case bindErr == nil:
					custom = p.Success
				case errors.Is(bindErr, model.ErrBindingConflict), errors.Is(bindErr, model.ErrCrossPlatformConfirmationRequired):
					custom = p.Conflict
				case errors.Is(bindErr, model.ErrBindingLimit):
					custom = p.Limit
				case errors.Is(bindErr, model.ErrChallengeInvalid):
					custom = p.Expired
				}
				if custom != "" {
					message = custom
				}
			}
		}
	}
	ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
	defer cancel()
	if h.sender != nil {
		_, _ = h.sender.Send(ctx, id, "group", event.PeerID, message)
	}
	return true
}

func (h *Service) notify(sid, k, name string) {
	if n, ok := h.router.(interface {
		Notify(string, string, string, string)
	}); ok {
		n.Notify(sid, "", k, name)
	}
}
func (h *Service) BridgeCallbacks() bridge.Callbacks {
	return bridge.Callbacks{
		OnStartBind: func(serverID, playerName string) (model.BindingChallenge, error) {
			starter, ok := h.bindings.(BindingStarter)
			if !ok {
				return model.BindingChallenge{}, errors.New("binding start use case unavailable")
			}
			return starter.StartBind(h.ctx, "", playerName, serverID)
		},
		OnGetSocialAccount: func(serverID string, playerName string) (model.Binding, error) {
			lookup, ok := h.bindings.(interface {
				GetSocialAccountForServer(context.Context, string, string) (model.Binding, error)
			})
			if !ok {
				return model.Binding{}, errors.New("server social account lookup unavailable")
			}
			return lookup.GetSocialAccountForServer(h.ctx, serverID, playerName)
		},
		OnPlayerJoin: func(serverID string, packet bridge.SyncMessagePacket, requireBinding bool, kickMessage string) (model.BindingJoinResult, error) {
			joiner, ok := h.bindings.(BindingJoiner)
			if !ok {
				return model.BindingJoinResult{}, nil
			}
			return joiner.PlayerJoin(h.ctx, model.BindingPlayerJoin{PlayerUUID: packet.Player.PlayerUUID, PlayerName: packet.Player.PlayerName, ServerID: serverID, RequireBinding: requireBinding, KickMessage: kickMessage})
		},
		OnChat: func(serverID string, packet bridge.SyncMessagePacket) {
			h.bridgeLogger.Info("收到 Minecraft 聊天", "player", packet.Player.PlayerName, "server", serverID)
			h.publish(serverID, "server.chat", "bridge", packet.Player.PlayerUUID, map[string]any{
				"playerName": packet.Player.PlayerName, "playerUuid": packet.Player.PlayerUUID, "content": packet.Message,
			})
			if h.router != nil {
				h.router.OnMinecraftChat(serverID, packet)
			}
		},
		OnReportPlayer: func(serverID string, player bridge.PlayerInfo) {
			h.notify(serverID, "player", player.PlayerName)
			h.observe(model.Observation{ServerID: serverID, Identity: player.PlayerUUID, Name: player.PlayerName})
		},
		OnEnterExit: func(serverID string, packet bridge.SyncEnterExitMessagePacket) {
			state := "left"
			eventType := "server.player.leave"
			if packet.IsEnter {
				state = "joined"
				eventType = "server.player.join"
			}
			identity := packet.Player.PlayerUUID
			if identity == "" && packet.Player.PlayerName != "" {
				identity = "name:" + strings.ToLower(packet.Player.PlayerName)
			}
			h.observe(model.Observation{ServerID: serverID, Identity: identity, Name: packet.Player.PlayerName, Joined: packet.IsEnter})
			h.bridgeLogger.Info("玩家状态变化", "player", packet.Player.PlayerName, "state", state, "server", serverID)
			h.notify(serverID, strings.TrimPrefix(eventType, "server.player."), packet.Player.PlayerName)
			h.publish(serverID, eventType, "bridge", packet.Player.PlayerUUID, map[string]any{
				"playerName": packet.Player.PlayerName, "playerUuid": packet.Player.PlayerUUID,
			})
		},
		OnDeath: func(serverID string, packet bridge.SyncDeathMessagePacket) {
			h.notify(serverID, "death", packet.Player.PlayerName)
			h.bridgeLogger.Info("玩家死亡", "server", serverID, "detail", packet.Raw)
		},
		OnState: func(serverID string, online bool) {
			h.notify(serverID, "status", "")
			if online {
				h.bridgeLogger.Info("Minecraft 服务器已连接", "server", serverID)
				h.publish(serverID, "bridge.connected", "bridge", "", map[string]any{})
				return
			}
			h.bridgeLogger.Warn("Minecraft 服务器已断开", "server", serverID)
			h.publish(serverID, "bridge.disconnected", "bridge", "", map[string]any{})
		},
	}
}

// publish forwards one server-scoped event to the plugin bus. Events without a
// trusted server identity are dropped rather than broadcast globally.
func (h *Service) publish(serverID, eventType, source, actor string, payload any) {
	if h.extensions == nil || serverID == "" {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		h.bridgeLogger.Warn("插件事件负载序列化失败", "event", eventType, "server", serverID)
		return
	}
	result, err := h.extensions.Publish(h.ctx, plugin.EventEnvelope{
		ID:         fmt.Sprintf("%s-%d", eventType, time.Now().UnixNano()),
		Type:       eventType,
		ServerID:   serverID,
		OccurredAt: time.Now().UTC(),
		Source:     source,
		Actor:      actor,
		Payload:    json.RawMessage(raw),
	})
	if err != nil {
		h.bridgeLogger.Warn("插件事件投递失败", "event", eventType, "server", serverID, "error", err)
		return
	}
	if result.Delivered > 0 && len(result.Errors) > 0 {
		h.bridgeLogger.Warn("插件事件处理器失败", "event", eventType, "server", serverID, "errors", len(result.Errors))
	}
}

func (h *Service) observe(v model.Observation) {
	if db, ok := h.records.(interface {
		Observe(context.Context, model.Observation) error
	}); ok {
		if e := db.Observe(h.ctx, v); e != nil {
			h.adapterLogger.Warn("记录访问失败", "error", e)
		}
	}
}
