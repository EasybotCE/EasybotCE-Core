package onebot11

import (
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"easybot/internal/adapter/qqbot"
)

// allowedOneBotActions 是插件宿主可调用的 OneBot 11 动作白名单。只开放常用查询与
// 消息/群管理动作，其余动作必须通过管理 API 或适配器自身流程调用。
var allowedOneBotActions = map[string]bool{
	"get_login_info":         true,
	"get_status":             true,
	"get_version_info":       true,
	"get_group_list":         true,
	"get_group_info":         true,
	"get_group_member_list":  true,
	"get_group_member_info":  true,
	"get_friend_list":        true,
	"get_stranger_info":      true,
	"send_group_msg":         true,
	"send_private_msg":       true,
	"send_msg":               true,
	"delete_msg":             true,
	"set_group_ban":          true,
	"set_group_kick":         true,
	"set_friend_add_request": true,
	"set_group_add_request":  true,
}

func actionContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 10*time.Second)
}

// 以下是插件宿主与适配器管理可使用的扩展动作。每个方法都要求对应适配器已启动，
// 并保留原有错误分类（离线、超时、限流、鉴权、协议等）。

func (r *Runtime) Action(ctx context.Context, action string, params map[string]any) (map[string]any, error) {
	if params == nil {
		params = map[string]any{}
	}
	return r.call(ctx, action, params)
}

func (r *Runtime) dataArray(ctx context.Context, action string, params map[string]any) ([]map[string]any, error) {
	packet, err := r.call(ctx, action, params)
	if err != nil {
		return nil, err
	}
	raw, _ := packet["data"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

func (r *Runtime) Friends(ctx context.Context) ([]map[string]any, error) {
	return r.dataArray(ctx, "get_friend_list", map[string]any{})
}

func (r *Runtime) GroupInfo(ctx context.Context, group string) (map[string]any, error) {
	gid, err := numberID(group)
	if err != nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "群号必须是数字", Retryable: false}
	}
	packet, err := r.call(ctx, "get_group_info", map[string]any{"group_id": gid, "no_cache": true})
	if err != nil {
		return nil, err
	}
	if data, ok := packet["data"].(map[string]any); ok {
		return data, nil
	}
	return map[string]any{}, nil
}

func (r *Runtime) StrangerInfo(ctx context.Context, user string) (map[string]any, error) {
	uid, err := numberID(user)
	if err != nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "用户 QQ 号必须是数字", Retryable: false}
	}
	packet, err := r.call(ctx, "get_stranger_info", map[string]any{"user_id": uid, "no_cache": true})
	if err != nil {
		return nil, err
	}
	if data, ok := packet["data"].(map[string]any); ok {
		return data, nil
	}
	return map[string]any{}, nil
}

func (r *Runtime) DeleteMessage(ctx context.Context, messageID string) error {
	id, err := numberID(messageID)
	if err != nil {
		return &APIError{Code: "adapter_invalid_target", Message: "消息 ID 必须是数字", Retryable: false}
	}
	_, err = r.call(ctx, "delete_msg", map[string]any{"message_id": id})
	return err
}

func (r *Runtime) SetGroupBan(ctx context.Context, group, user string, duration int) error {
	gid, err := numberID(group)
	if err != nil {
		return &APIError{Code: "adapter_invalid_target", Message: "群号必须是数字", Retryable: false}
	}
	uid, err := numberID(user)
	if err != nil {
		return &APIError{Code: "adapter_invalid_target", Message: "用户 QQ 号必须是数字", Retryable: false}
	}
	if duration < 0 || duration > 30*24*3600 {
		return &APIError{Code: "adapter_invalid_target", Message: "禁言时长必须在 0 到 2592000 秒之间", Retryable: false}
	}
	_, err = r.call(ctx, "set_group_ban", map[string]any{"group_id": gid, "user_id": uid, "duration": duration})
	return err
}

func (r *Runtime) SetGroupKick(ctx context.Context, group, user string, rejectAddRequest bool) error {
	gid, err := numberID(group)
	if err != nil {
		return &APIError{Code: "adapter_invalid_target", Message: "群号必须是数字", Retryable: false}
	}
	uid, err := numberID(user)
	if err != nil {
		return &APIError{Code: "adapter_invalid_target", Message: "用户 QQ 号必须是数字", Retryable: false}
	}
	_, err = r.call(ctx, "set_group_kick", map[string]any{"group_id": gid, "user_id": uid, "reject_add_request": rejectAddRequest})
	return err
}

// onlineRuntime 返回已启动的运行时；未启动时给出与发送接口一致的离线错误。
func (m *Manager) onlineRuntime(id string) (runtimeAdapter, error) {
	runtime := m.get(id)
	if runtime == nil {
		return nil, &APIError{Code: "adapter_offline", Message: "适配器尚未启动", Retryable: true}
	}
	return runtime, nil
}

// Action 执行白名单内的 OneBot 11 动作，只对 OneBot 11 适配器开放。
func (m *Manager) Action(ctx context.Context, id, action string, params map[string]any) (map[string]any, error) {
	if !allowedOneBotActions[action] {
		return nil, &APIError{Code: "adapter_action_denied", Message: "该 OneBot 动作未开放", Retryable: false}
	}
	adapterType, _, err := m.loadRawConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if adapterType != "Onebot11" {
		return nil, &APIError{Code: "adapter_type_unsupported", Message: "该适配器不是 OneBot 11", Retryable: false}
	}
	runtime, err := m.onlineRuntime(id)
	if err != nil {
		return nil, err
	}
	actor, ok := runtime.(interface {
		Action(context.Context, string, map[string]any) (map[string]any, error)
	})
	if !ok {
		return nil, &APIError{Code: "adapter_unsupported", Message: "当前运行时不支持该动作", Retryable: false}
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return actor.Action(ctx, action, params)
}

func (m *Manager) Friends(ctx context.Context, id string) ([]map[string]any, error) {
	adapterType, _, err := m.loadRawConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if adapterType != "Onebot11" {
		return nil, &APIError{Code: "adapter_type_unsupported", Message: "该适配器不是 OneBot 11", Retryable: false}
	}
	runtime, err := m.onlineRuntime(id)
	if err != nil {
		return nil, err
	}
	friends, ok := runtime.(interface {
		Friends(context.Context) ([]map[string]any, error)
	})
	if !ok {
		return nil, &APIError{Code: "adapter_unsupported", Message: "当前运行时不支持好友列表", Retryable: false}
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return friends.Friends(ctx)
}

func (m *Manager) StrangerInfo(ctx context.Context, id, user string) (map[string]any, error) {
	adapterType, _, err := m.loadRawConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if adapterType != "Onebot11" {
		return nil, &APIError{Code: "adapter_type_unsupported", Message: "该适配器不是 OneBot 11", Retryable: false}
	}
	runtime, err := m.onlineRuntime(id)
	if err != nil {
		return nil, err
	}
	info, ok := runtime.(interface {
		StrangerInfo(context.Context, string) (map[string]any, error)
	})
	if !ok {
		return nil, &APIError{Code: "adapter_unsupported", Message: "当前运行时不支持陌生人信息", Retryable: false}
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return info.StrangerInfo(ctx, user)
}

// GroupInfo 按适配器类型查询群信息：OneBot 使用 get_group_info，QQ 官方 Bot
// 使用群 OpenID 的 v2 群信息接口。
func (m *Manager) GroupInfo(ctx context.Context, id, group string) (map[string]any, error) {
	adapterType, _, err := m.loadRawConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	runtime, err := m.onlineRuntime(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	if adapterType == "QQBot" {
		qq, ok := runtime.(*qqbot.QQRuntime)
		if !ok {
			return nil, &APIError{Code: "adapter_unsupported", Message: "当前运行时不支持群信息", Retryable: false}
		}
		return qq.GroupInfo(ctx, group)
	}
	if adapterType != "Onebot11" {
		return nil, &APIError{Code: "adapter_type_unsupported", Message: "当前运行时不支持该适配器", Retryable: false}
	}
	info, ok := runtime.(interface {
		GroupInfo(context.Context, string) (map[string]any, error)
	})
	if !ok {
		return nil, &APIError{Code: "adapter_unsupported", Message: "当前运行时不支持群信息", Retryable: false}
	}
	return info.GroupInfo(ctx, group)
}

func (m *Manager) GuildInfo(ctx context.Context, id, guild string) (map[string]any, error) {
	qq, err := m.qqRuntime(ctx, id, "频道信息")
	if err != nil {
		return nil, err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return qq.GuildInfo(ctx, guild)
}

func (m *Manager) GuildChannels(ctx context.Context, id, guild string) ([]map[string]any, error) {
	qq, err := m.qqRuntime(ctx, id, "子频道列表")
	if err != nil {
		return nil, err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return qq.GuildChannels(ctx, guild)
}

func (m *Manager) ChannelInfo(ctx context.Context, id, channel string) (map[string]any, error) {
	qq, err := m.qqRuntime(ctx, id, "子频道信息")
	if err != nil {
		return nil, err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return qq.ChannelInfo(ctx, channel)
}

// Info 按目标类型分派群、频道服务器或子频道信息查询。OneBot 11 仅支持群信息，
// QQ 官方 Bot 支持群、频道服务器与子频道。
func (m *Manager) Info(ctx context.Context, id, targetType, targetID string) (map[string]any, error) {
	switch targetType {
	case "group":
		return m.GroupInfo(ctx, id, targetID)
	case "guild":
		return m.GuildInfo(ctx, id, targetID)
	case "channel":
		return m.ChannelInfo(ctx, id, targetID)
	default:
		return nil, &APIError{Code: "adapter_invalid_target", Message: "目标类型必须是 group、guild 或 channel", Retryable: false}
	}
}

func (m *Manager) qqRuntime(ctx context.Context, id, feature string) (*qqbot.QQRuntime, error) {
	adapterType, _, err := m.loadRawConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if adapterType != "QQBot" {
		return nil, &APIError{Code: "adapter_type_unsupported", Message: "该适配器不是 QQ 官方 Bot，不支持" + feature, Retryable: false}
	}
	runtime, err := m.onlineRuntime(id)
	if err != nil {
		return nil, err
	}
	qq, ok := runtime.(*qqbot.QQRuntime)
	if !ok {
		return nil, &APIError{Code: "adapter_unsupported", Message: "当前运行时不支持" + feature, Retryable: false}
	}
	return qq, nil
}

// SendMarkdown 发送 QQ 官方 Bot Markdown 消息（群聊/单聊或频道）。
func (m *Manager) SendMarkdown(ctx context.Context, id, kind, peer, content, reference string) (string, error) {
	qq, err := m.qqRuntime(ctx, id, "Markdown 消息")
	if err != nil {
		return "", err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return qq.SendMarkdown(ctx, kind, peer, content, reference)
}

// SendMedia 使用已上传的 file_info 发送 QQ 官方 Bot 富媒体消息。
func (m *Manager) SendMedia(ctx context.Context, id, kind, peer, fileInfo, reference string) (string, error) {
	qq, err := m.qqRuntime(ctx, id, "富媒体消息")
	if err != nil {
		return "", err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return qq.SendMedia(ctx, kind, peer, fileInfo, reference)
}

// SendCard 发送 QQ 官方 Bot 图文卡片消息（仅群聊/单聊）。
func (m *Manager) SendCard(ctx context.Context, id, kind, peer string, card map[string]any, reference string) (string, error) {
	qq, err := m.qqRuntime(ctx, id, "图文卡片消息")
	if err != nil {
		return "", err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return qq.SendCard(ctx, kind, peer, card, reference)
}

// UploadMedia 通过 URL 上传 QQ 官方 Bot 媒体文件并返回 file_info。
func (m *Manager) UploadMedia(ctx context.Context, id, kind, peer string, fileType int, fileURL string) (map[string]any, error) {
	qq, err := m.qqRuntime(ctx, id, "媒体上传")
	if err != nil {
		return nil, err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return qq.UploadMedia(ctx, kind, peer, fileType, fileURL)
}

// UploadMediaBinaryData 直传 ≤5 MiB 的媒体文件内容。
func (m *Manager) UploadMediaBinaryData(ctx context.Context, id, kind, peer string, fileType int, fileName string, data []byte) (map[string]any, error) {
	qq, err := m.qqRuntime(ctx, id, "媒体上传")
	if err != nil {
		return nil, err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return qq.UploadMediaBinary(ctx, kind, peer, fileType, fileName, data)
}

// UploadMediaChunkedData 通过官方分片上传流程上传媒体文件并合并。
func (m *Manager) UploadMediaChunkedData(ctx context.Context, id, kind, peer string, fileType int, fileName string, data []byte) (map[string]any, error) {
	qq, err := m.qqRuntime(ctx, id, "媒体上传")
	if err != nil {
		return nil, err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return qq.UploadMediaChunked(ctx, kind, peer, fileType, fileName, data)
}

// UploadMarkdownImageData 上传 Markdown 素材图片并返回 qqbot-media:// 引用。
func (m *Manager) UploadMarkdownImageData(ctx context.Context, id, fileName string, data []byte) (map[string]any, error) {
	qq, err := m.qqRuntime(ctx, id, "Markdown 素材上传")
	if err != nil {
		return nil, err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return qq.UploadMarkdownImage(ctx, fileName, data)
}

func qqActionString(params map[string]any, key string) string {
	value, _ := params[key].(string)
	return strings.TrimSpace(value)
}

func qqActionInt(params map[string]any, key string) int {
	switch value := params[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(value))
		return n
	}
	return 0
}

func qqActionBool(params map[string]any, key string) bool {
	switch value := params[key].(type) {
	case bool:
		return value
	case string:
		parsed, _ := strconv.ParseBool(strings.TrimSpace(value))
		return parsed
	}
	return false
}

func qqActionMap(params map[string]any, key string) (map[string]any, error) {
	value, ok := params[key].(map[string]any)
	if !ok || len(value) == 0 {
		return nil, &APIError{Code: "adapter_invalid_target", Message: key + " 必须是非空对象"}
	}
	return value, nil
}

func qqActionStrings(params map[string]any, keys ...string) []string {
	for _, key := range keys {
		switch value := params[key].(type) {
		case []string:
			return value
		case []any:
			out := make([]string, 0, len(value))
			for _, item := range value {
				if text, ok := item.(string); ok {
					out = append(out, text)
				}
			}
			return out
		}
	}
	return nil
}

func qqActionMaps(params map[string]any, key string) ([]map[string]any, error) {
	value, ok := params[key]
	if !ok || value == nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: key + " 必须是非空对象数组"}
	}
	switch typed := value.(type) {
	case []map[string]any:
		return typed, nil
	case []any:
		out := make([]map[string]any, 0, len(typed))
		for _, item := range typed {
			row, ok := item.(map[string]any)
			if !ok {
				return nil, &APIError{Code: "adapter_invalid_target", Message: key + " 必须是非空对象数组"}
			}
			out = append(out, row)
		}
		return out, nil
	default:
		return nil, &APIError{Code: "adapter_invalid_target", Message: key + " 必须是非空对象数组"}
	}
}

// QQAction 是 QQ 官方 Bot 高级管理动作的统一分发入口，供管理 HTTP API 与插件
// 宿主使用；仅对 QQBot 适配器开放，动作白名单可在实现中集中维护。
func (m *Manager) QQAction(ctx context.Context, id, action string, params map[string]any) (any, error) {
	qq, err := m.qqRuntime(ctx, id, "QQ 管理动作")
	if err != nil {
		return nil, err
	}
	if params == nil {
		params = map[string]any{}
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	switch action {
	case "groupBotState":
		return qq.GroupBotState(ctx, qqActionString(params, "groupId"))
	case "groupAnnounces":
		return qq.GroupAnnounces(ctx, qqActionString(params, "groupId"), qqActionString(params, "cursor"), qqActionInt(params, "limit"))
	case "groupJoinRequests":
		return qq.GroupJoinRequests(ctx, qqActionString(params, "groupId"), qqActionString(params, "cursor"), qqActionInt(params, "limit"))
	case "approveGroupJoinRequest":
		op := qqActionString(params, "op")
		member := qqActionString(params, "memberOpenid")
		if member == "" {
			member = qqActionString(params, "memberOpenId")
		}
		if err := qq.ApproveGroupJoinRequest(ctx, qqActionString(params, "groupId"), member, op, qqActionString(params, "joinRequestId"), qqActionString(params, "rejectReason"), qqActionBool(params, "addToMemberBlacklist")); err != nil {
			return nil, err
		}
		return map[string]any{"op": strings.ToLower(op), "approved": strings.EqualFold(op, "approve")}, nil
	case "groupBlacklist":
		return qq.GroupBlacklist(ctx, qqActionString(params, "groupId"), qqActionString(params, "cursor"), qqActionInt(params, "limit"))
	case "modifyGroupBlacklist":
		return qq.ModifyGroupBlacklist(ctx, qqActionString(params, "groupId"), qqActionString(params, "op"), qqActionStrings(params, "memberOpenids", "member_openids"))
	case "getGroupRestrictChatSetting":
		return qq.GroupRestrictChatSetting(ctx, qqActionString(params, "groupId"))
	case "setGroupRestrictChatSetting":
		members, err := qqActionMaps(params, "members")
		if err != nil {
			return nil, err
		}
		if err := qq.SetGroupRestrictChatSetting(ctx, qqActionString(params, "groupId"), members); err != nil {
			return nil, err
		}
		return map[string]any{"updated": true}, nil
	case "joinApprovalStrategies":
		return qq.JoinApprovalStrategies(ctx, qqActionString(params, "cursor"), qqActionInt(params, "limit"))
	case "createJoinApprovalStrategy":
		return qq.CreateJoinApprovalStrategy(ctx, params)
	case "updateJoinApprovalStrategy":
		strategyID := qqActionString(params, "strategyId")
		options := make(map[string]any, len(params))
		for key, value := range params {
			if key != "strategyId" {
				options[key] = value
			}
		}
		return qq.UpdateJoinApprovalStrategy(ctx, strategyID, options)
	case "deleteJoinApprovalStrategy":
		if err := qq.DeleteJoinApprovalStrategy(ctx, qqActionString(params, "strategyId")); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true}, nil
	case "executeJoinApprovalStrategy":
		if err := qq.ExecuteJoinApprovalStrategy(ctx, qqActionString(params, "strategyId")); err != nil {
			return nil, err
		}
		return map[string]any{"accepted": true}, nil
	case "updateJoinApprovalWhitelist":
		users := qqActionStrings(params, "whitelistUsers", "whitelist_users")
		return qq.UpdateJoinApprovalWhitelist(ctx, qqActionString(params, "strategyId"), qqActionString(params, "op"), users)
	case "uploadMarkdownImage":
		data, err := base64.StdEncoding.DecodeString(qqActionString(params, "dataBase64"))
		if err != nil || len(data) == 0 {
			return nil, &APIError{Code: "adapter_invalid_target", Message: "dataBase64 必须是有效的 Base64 图片内容"}
		}
		return qq.UploadMarkdownImage(ctx, qqActionString(params, "fileName"), data)
	case "markdownImages":
		return qq.MarkdownImages(ctx, qqActionString(params, "cursor"))
	case "deleteMarkdownImage":
		if err := qq.DeleteMarkdownImage(ctx, qqActionString(params, "imageId")); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true}, nil
	case "guildMembers":
		return qq.GuildMembers(ctx, qqActionString(params, "guildId"), qqActionInt(params, "limit"))
	case "guildMember":
		return qq.GuildMember(ctx, qqActionString(params, "guildId"), qqActionString(params, "userId"))
	case "getChannelPermissions":
		return qq.ChannelPermissions(ctx, qqActionString(params, "channelId"), qqActionString(params, "targetType"), qqActionString(params, "targetId"))
	case "setChannelPermissions":
		if err := qq.SetChannelPermissions(ctx, qqActionString(params, "channelId"), qqActionString(params, "targetType"), qqActionString(params, "targetId"), qqActionString(params, "add"), qqActionString(params, "remove")); err != nil {
			return nil, err
		}
		return map[string]any{"updated": true}, nil
	case "addReaction":
		if err := qq.AddReaction(ctx, qqActionString(params, "channelId"), qqActionString(params, "messageId"), qqActionInt(params, "emojiType"), qqActionString(params, "emojiId")); err != nil {
			return nil, err
		}
		return map[string]any{"added": true}, nil
	case "removeReaction":
		if err := qq.RemoveReaction(ctx, qqActionString(params, "channelId"), qqActionString(params, "messageId"), qqActionInt(params, "emojiType"), qqActionString(params, "emojiId")); err != nil {
			return nil, err
		}
		return map[string]any{"removed": true}, nil
	case "reactionUsers":
		return qq.ReactionUsers(ctx, qqActionString(params, "channelId"), qqActionString(params, "messageId"), qqActionInt(params, "emojiType"), qqActionString(params, "emojiId"), qqActionString(params, "cookie"), qqActionInt(params, "limit"))
	case "createDM":
		return qq.CreateDM(ctx, qqActionString(params, "recipientId"), qqActionString(params, "sourceGuildId"))
	case "sendDM":
		if markdown := qqActionString(params, "markdown"); markdown != "" {
			return qq.SendDMMarkdown(ctx, qqActionString(params, "guildId"), markdown, qqActionString(params, "reference"))
		}
		return qq.SendDM(ctx, qqActionString(params, "guildId"), qqActionString(params, "content"), qqActionString(params, "reference"))
	case "deleteDM":
		if err := qq.DeleteDM(ctx, qqActionString(params, "guildId"), qqActionString(params, "messageId"), qqActionBool(params, "hideTip")); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": true}, nil
	case "sendEmbed":
		embed, err := qqActionMap(params, "embed")
		if err != nil {
			return nil, err
		}
		return qq.SendEmbed(ctx, qqActionString(params, "channelId"), embed, qqActionString(params, "reference"))
	case "sendArk":
		ark, err := qqActionMap(params, "ark")
		if err != nil {
			return nil, err
		}
		return qq.SendArk(ctx, qqActionString(params, "channelId"), ark, qqActionString(params, "reference"))
	case "sendMediaUrl":
		return qq.SendMediaURL(ctx, qqActionString(params, "peerType"), qqActionString(params, "peerId"), qqActionInt(params, "fileType"), qqActionString(params, "url"), qqActionString(params, "reference"))
	case "uploadMediaUrl":
		return qq.UploadMedia(ctx, qqActionString(params, "peerType"), qqActionString(params, "peerId"), qqActionInt(params, "fileType"), qqActionString(params, "url"))
	case "uploadMediaBinary", "uploadMediaChunked":
		data, err := base64.StdEncoding.DecodeString(qqActionString(params, "dataBase64"))
		if err != nil || len(data) == 0 {
			return nil, &APIError{Code: "adapter_invalid_target", Message: "dataBase64 必须是有效的 Base64 文件内容"}
		}
		if action == "uploadMediaBinary" {
			return qq.UploadMediaBinary(ctx, qqActionString(params, "peerType"), qqActionString(params, "peerId"), qqActionInt(params, "fileType"), qqActionString(params, "fileName"), data)
		}
		return qq.UploadMediaChunked(ctx, qqActionString(params, "peerType"), qqActionString(params, "peerId"), qqActionInt(params, "fileType"), qqActionString(params, "fileName"), data)
	default:
		return nil, &APIError{Code: "adapter_action_denied", Message: "该 QQ 管理动作未开放", Retryable: false}
	}
}

// Recall 撤回消息。OneBot 11 通过 delete_msg 撤回，QQ 官方 Bot 按会话类型调用
// v2 撤回接口。频道的 OneBot 侧没有通用撤回语义，只允许 QQ 官方 Bot。
func (m *Manager) Recall(ctx context.Context, id, kind, peer, messageID string) error {
	adapterType, _, err := m.loadRawConfig(ctx, id)
	if err != nil {
		return err
	}
	runtime, err := m.onlineRuntime(id)
	if err != nil {
		return err
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	switch adapterType {
	case "QQBot":
		qq, ok := runtime.(*qqbot.QQRuntime)
		if !ok {
			return &APIError{Code: "adapter_unsupported", Message: "当前运行时不支持消息撤回", Retryable: false}
		}
		return qq.Recall(ctx, kind, peer, messageID)
	case "Onebot11":
		if kind == "channel" {
			return &APIError{Code: "adapter_unsupported", Message: "OneBot 11 不支持频道消息撤回", Retryable: false}
		}
		deleter, ok := runtime.(interface {
			DeleteMessage(context.Context, string) error
		})
		if !ok {
			return &APIError{Code: "adapter_unsupported", Message: "当前运行时不支持消息撤回", Retryable: false}
		}
		return deleter.DeleteMessage(ctx, messageID)
	default:
		return &APIError{Code: "adapter_type_unsupported", Message: "当前运行时不支持该适配器", Retryable: false}
	}
}

func (m *Manager) SetGroupBan(ctx context.Context, id, group, user string, duration int) error {
	adapterType, _, err := m.loadRawConfig(ctx, id)
	if err != nil {
		return err
	}
	if adapterType != "Onebot11" {
		return &APIError{Code: "adapter_type_unsupported", Message: "只有 OneBot 11 支持群禁言动作", Retryable: false}
	}
	runtime, err := m.onlineRuntime(id)
	if err != nil {
		return err
	}
	ban, ok := runtime.(interface {
		SetGroupBan(context.Context, string, string, int) error
	})
	if !ok {
		return &APIError{Code: "adapter_unsupported", Message: "当前运行时不支持群禁言", Retryable: false}
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return ban.SetGroupBan(ctx, group, user, duration)
}

func (m *Manager) SetGroupKick(ctx context.Context, id, group, user string, rejectAddRequest bool) error {
	adapterType, _, err := m.loadRawConfig(ctx, id)
	if err != nil {
		return err
	}
	if adapterType != "Onebot11" {
		return &APIError{Code: "adapter_type_unsupported", Message: "只有 OneBot 11 支持群踢人动作", Retryable: false}
	}
	runtime, err := m.onlineRuntime(id)
	if err != nil {
		return err
	}
	kick, ok := runtime.(interface {
		SetGroupKick(context.Context, string, string, bool) error
	})
	if !ok {
		return &APIError{Code: "adapter_unsupported", Message: "当前运行时不支持群踢人", Retryable: false}
	}
	ctx, cancel := actionContext(ctx)
	defer cancel()
	return kick.SetGroupKick(ctx, group, user, rejectAddRequest)
}
