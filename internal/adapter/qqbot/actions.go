package qqbot

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// nextReplySeq 为同一被引用消息分配递增的 msg_seq。QQ 官方 Bot 对同一条 msg_id
// 的多条回复要求使用不同序号；状态只保留最近使用的键，过期或超量时清理。
func (r *QQRuntime) nextReplySeq(kind, peer, reference string) int {
	key := kind + "\x00" + peer + "\x00" + reference
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.replySeq == nil {
		r.replySeq = map[string]int{}
	}
	if r.replySeqAt == nil {
		r.replySeqAt = map[string]time.Time{}
	}
	for k, at := range r.replySeqAt {
		if now.Sub(at) > 10*time.Minute {
			delete(r.replySeq, k)
			delete(r.replySeqAt, k)
		}
	}
	if len(r.replySeq) >= 1024 {
		var oldest string
		var oldestAt time.Time
		for k, at := range r.replySeqAt {
			if oldest == "" || at.Before(oldestAt) {
				oldest, oldestAt = k, at
			}
		}
		if oldest != "" {
			delete(r.replySeq, oldest)
			delete(r.replySeqAt, oldest)
		}
	}
	r.replySeq[key]++
	r.replySeqAt[key] = now
	return r.replySeq[key]
}

// Recall 撤回一条已发送消息。群聊、私聊和频道分别使用对应的 v2 接口；平台
// 仅允许在限定时间内撤回自己的消息，超时或权限不足由平台返回错误。
func (r *QQRuntime) Recall(ctx context.Context, kind, peer, messageID string) error {
	if r.Status().State != StateConnected {
		return &APIError{Code: "adapter_offline", Message: "QQ Gateway 未连接", Retryable: true}
	}
	if strings.TrimSpace(peer) == "" || strings.TrimSpace(messageID) == "" || len(messageID) > 256 {
		return &APIError{Code: "adapter_invalid_target", Message: "撤回消息需要有效的会话标识和消息 ID"}
	}
	if _, err := r.accessToken(ctx); err != nil {
		return err
	}
	var path string
	switch kind {
	case "group":
		path = r.config.APIBase + "/v2/groups/" + url.PathEscape(peer) + "/messages/" + url.PathEscape(messageID)
	case "private":
		path = r.config.APIBase + "/v2/users/" + url.PathEscape(peer) + "/messages/" + url.PathEscape(messageID)
	case "channel":
		path = r.config.APIBase + "/channels/" + url.PathEscape(peer) + "/messages/" + url.PathEscape(messageID)
	default:
		return &APIError{Code: "adapter_invalid_target", Message: "消息目标类型必须是 group、private 或 channel"}
	}
	return r.request(ctx, http.MethodDelete, path, nil, nil, "")
}

// GroupInfo 查询 QQ 群基本信息；需要账号具备对应接口权限。
func (r *QQRuntime) GroupInfo(ctx context.Context, group string) (map[string]any, error) {
	if r.Status().State != StateConnected {
		return nil, &APIError{Code: "adapter_offline", Message: "QQ Gateway 未连接", Retryable: true}
	}
	if strings.TrimSpace(group) == "" {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "群 OpenID 不能为空"}
	}
	if _, err := r.accessToken(ctx); err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.request(ctx, http.MethodGet, r.config.APIBase+"/v2/groups/"+url.PathEscape(group)+"/info", nil, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}

// GuildInfo 查询频道服务器（guild）基本信息。
func (r *QQRuntime) GuildInfo(ctx context.Context, guild string) (map[string]any, error) {
	if r.Status().State != StateConnected {
		return nil, &APIError{Code: "adapter_offline", Message: "QQ Gateway 未连接", Retryable: true}
	}
	if strings.TrimSpace(guild) == "" {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "频道服务器 ID 不能为空"}
	}
	if _, err := r.accessToken(ctx); err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.request(ctx, http.MethodGet, r.config.APIBase+"/guilds/"+url.PathEscape(guild), nil, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}

// GuildChannels 列出频道服务器下的子频道。
func (r *QQRuntime) GuildChannels(ctx context.Context, guild string) ([]map[string]any, error) {
	if r.Status().State != StateConnected {
		return nil, &APIError{Code: "adapter_offline", Message: "QQ Gateway 未连接", Retryable: true}
	}
	if strings.TrimSpace(guild) == "" {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "频道服务器 ID 不能为空"}
	}
	if _, err := r.accessToken(ctx); err != nil {
		return nil, err
	}
	items := []map[string]any{}
	if err := r.request(ctx, http.MethodGet, r.config.APIBase+"/guilds/"+url.PathEscape(guild)+"/channels", nil, &items, ""); err != nil {
		return nil, err
	}
	for _, ch := range items {
		ch["peerType"] = "channel"
		if id, ok := ch["id"].(string); ok {
			ch["peerId"] = id
		}
	}
	return items, nil
}

// ChannelInfo 查询单个子频道详情。
func (r *QQRuntime) ChannelInfo(ctx context.Context, channel string) (map[string]any, error) {
	if r.Status().State != StateConnected {
		return nil, &APIError{Code: "adapter_offline", Message: "QQ Gateway 未连接", Retryable: true}
	}
	if strings.TrimSpace(channel) == "" {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "子频道 ID 不能为空"}
	}
	if _, err := r.accessToken(ctx); err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.request(ctx, http.MethodGet, r.config.APIBase+"/channels/"+url.PathEscape(channel), nil, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}
