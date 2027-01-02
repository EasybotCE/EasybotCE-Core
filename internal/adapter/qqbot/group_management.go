package qqbot

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// groupPageQuery 校验并构造群管理分页查询参数。limit 为 0 时使用默认值，
// 超过平台上限时在本地拒绝，避免把无效参数发送到平台。
func groupPageQuery(cursor string, limit, defaultLimit, maxLimit int) (string, error) {
	if limit == 0 {
		limit = defaultLimit
	}
	if limit < 1 || limit > maxLimit {
		return "", &APIError{Code: "adapter_invalid_target", Message: "limit 必须在 1 到 " + strconv.Itoa(maxLimit) + " 之间"}
	}
	values := url.Values{}
	if cursor != "" {
		values.Set("cursor", cursor)
	}
	values.Set("limit", strconv.Itoa(limit))
	return values.Encode(), nil
}

// GroupBotState 获取机器人在指定群内的状态（角色、主动消息开关、接收范围与
// 管理员权限项）。需要机器人已连接 Gateway。
func (r *QQRuntime) GroupBotState(ctx context.Context, group string) (map[string]any, error) {
	out := map[string]any{}
	if err := r.groupRequest(ctx, group, "bot_state", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GroupAnnounces 分页查询群公告与入群须知。limit 缺省 10，最大 50。
func (r *QQRuntime) GroupAnnounces(ctx context.Context, group, cursor string, limit int) (map[string]any, error) {
	query, err := groupPageQuery(cursor, limit, 10, 50)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.groupRequest(ctx, group, "announces?"+query, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GroupJoinRequests 分页拉取入群申请列表。limit 缺省 20，最大 50。
func (r *QQRuntime) GroupJoinRequests(ctx context.Context, group, cursor string, limit int) (map[string]any, error) {
	query, err := groupPageQuery(cursor, limit, 20, 50)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.groupRequest(ctx, group, "join_request_list?"+query, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func validGroupMemberID(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && value != "." && value != ".." && !strings.ContainsAny(value, `/\`)
}

// ApproveGroupJoinRequest 审批入群申请。op 为 approve 或 decline；拒绝时可附带
// 理由与是否同时加入群黑名单。机器人需要群管理员身份。
func (r *QQRuntime) ApproveGroupJoinRequest(ctx context.Context, group, memberOpenID, op, joinRequestID, rejectReason string, addToBlacklist bool) error {
	if !validGroupMemberID(memberOpenID) {
		return &APIError{Code: "adapter_invalid_target", Message: "memberOpenid 无效"}
	}
	op = strings.ToLower(strings.TrimSpace(op))
	if op != "approve" && op != "decline" {
		return &APIError{Code: "adapter_invalid_target", Message: "op 必须为 approve 或 decline"}
	}
	body := map[string]any{"op": op}
	if value := strings.TrimSpace(joinRequestID); value != "" {
		body["join_request_id"] = value
	}
	if op == "decline" {
		if value := strings.TrimSpace(rejectReason); value != "" {
			body["reject_reason"] = value
		}
		if addToBlacklist {
			body["add_to_member_blacklist"] = true
		}
	}
	return r.groupRequest(ctx, group, "approval_join_request/"+url.PathEscape(strings.TrimSpace(memberOpenID)), body, nil)
}

// GroupBlacklist 分页查询群黑名单。limit 缺省 20，最大 100。该能力当前为平台
// 内邀能力，接口不可用时由平台错误码返回。
func (r *QQRuntime) GroupBlacklist(ctx context.Context, group, cursor string, limit int) (map[string]any, error) {
	query, err := groupPageQuery(cursor, limit, 20, 100)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.groupRequest(ctx, group, "member_blacklist?"+query, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ModifyGroupBlacklist 将成员加入或移出群黑名单（op 为 add 或 del）。单次最多
// 20 个 OpenID；目标成员在群中时平台可能拒绝加入黑名单并返回在 failOpenids。
func (r *QQRuntime) ModifyGroupBlacklist(ctx context.Context, group, op string, memberOpenIDs []string) (map[string]any, error) {
	op = strings.ToLower(strings.TrimSpace(op))
	if op != "add" && op != "del" {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "op 必须为 add 或 del"}
	}
	seen := make(map[string]bool, len(memberOpenIDs))
	ids := make([]string, 0, len(memberOpenIDs))
	for _, raw := range memberOpenIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, &APIError{Code: "adapter_invalid_target", Message: "memberOpenids 不能包含空值"}
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 || len(ids) > 20 {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "memberOpenids 数量必须为 1 到 20 个"}
	}
	var out struct {
		FailOpenIDs []string `json:"fail_openids"`
	}
	if err := r.groupRequest(ctx, group, "member_blacklist", map[string]any{"op": op, "member_openids": ids}, &out); err != nil {
		return nil, err
	}
	return map[string]any{"failOpenids": out.FailOpenIDs}, nil
}

// GroupRestrictChatSetting 查询群禁言状态（全员禁言规则与当前被禁言成员）。
func (r *QQRuntime) GroupRestrictChatSetting(ctx context.Context, group string) (map[string]any, error) {
	out := map[string]any{}
	if err := r.groupRequest(ctx, group, "restrict_chat_setting", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

type groupMuteChange struct {
	Op           string `json:"op"`
	MemberOpenID string `json:"member_openid"`
	MuteExpireAt string `json:"mute_expire_at,omitempty"`
}

func groupMemberValue(raw map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := raw[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// SetGroupRestrictChatSetting 设置群成员级禁言。members 每项支持 op
// （add/update/del）、memberOpenId（或 member_openid）与 muteExpireAt
// （RFC3339，add/update 必填）；单次最多 20 人，最大禁言时长由平台限制为 30 天。
func (r *QQRuntime) SetGroupRestrictChatSetting(ctx context.Context, group string, members []map[string]any) error {
	if len(members) == 0 || len(members) > 20 {
		return &APIError{Code: "adapter_invalid_target", Message: "members 数量必须为 1 到 20 个"}
	}
	body := make([]groupMuteChange, 0, len(members))
	for _, raw := range members {
		op := strings.ToLower(groupMemberValue(raw, "op"))
		if op != "add" && op != "update" && op != "del" {
			return &APIError{Code: "adapter_invalid_target", Message: "禁言操作 op 必须为 add、update 或 del"}
		}
		member := groupMemberValue(raw, "memberOpenId", "member_openid")
		if !validGroupMemberID(member) {
			return &APIError{Code: "adapter_invalid_target", Message: "memberOpenId 无效"}
		}
		expire := groupMemberValue(raw, "muteExpireAt", "mute_expire_at")
		if op == "add" || op == "update" {
			if expire == "" {
				return &APIError{Code: "adapter_invalid_target", Message: "muteExpireAt 不能为空"}
			}
		}
		if expire != "" {
			if _, err := time.Parse(time.RFC3339, expire); err != nil {
				return &APIError{Code: "adapter_invalid_target", Message: "muteExpireAt 必须为 RFC3339 时间"}
			}
		}
		body = append(body, groupMuteChange{Op: op, MemberOpenID: member, MuteExpireAt: expire})
	}
	return r.groupRequest(ctx, group, "restrict_chat_setting", map[string]any{"members": body}, nil)
}
