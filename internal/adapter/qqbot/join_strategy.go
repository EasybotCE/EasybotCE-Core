package qqbot

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func validStrategyID(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && value != "." && value != ".." && !strings.ContainsAny(value, `/\`)
}

func strategyValue(options map[string]any, keys ...string) (any, bool) {
	for _, key := range keys {
		if value, ok := options[key]; ok {
			return value, true
		}
	}
	return nil, false
}

func strategyString(options map[string]any, keys ...string) (string, bool, error) {
	value, ok := strategyValue(options, keys...)
	if !ok || value == nil {
		return "", false, nil
	}
	text, ok := value.(string)
	if !ok {
		return "", true, errors.New(keys[0] + " 必须是字符串")
	}
	return strings.TrimSpace(text), true, nil
}

func strategyStringList(options map[string]any, keys ...string) ([]string, bool, error) {
	value, ok := strategyValue(options, keys...)
	if !ok || value == nil {
		return nil, false, nil
	}
	var raw []string
	switch typed := value.(type) {
	case []string:
		raw = typed
	case []any:
		raw = make([]string, 0, len(typed))
		for _, item := range typed {
			text, ok := item.(string)
			if !ok {
				return nil, true, errors.New(keys[0] + " 必须是字符串数组")
			}
			raw = append(raw, text)
		}
	default:
		return nil, true, errors.New(keys[0] + " 必须是字符串数组")
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		text := strings.TrimSpace(item)
		if text == "" {
			return nil, true, errors.New(keys[0] + " 不能包含空值")
		}
		if seen[text] {
			continue
		}
		seen[text] = true
		out = append(out, text)
	}
	if len(out) > 100 {
		return nil, true, errors.New(keys[0] + " 最多包含 100 个群")
	}
	return out, true, nil
}

func strategyGroupID(value any) (uint64, error) {
	switch typed := value.(type) {
	case string:
		return strconv.ParseUint(strings.TrimSpace(typed), 10, 64)
	case json.Number:
		return strconv.ParseUint(typed.String(), 10, 64)
	case int:
		if typed <= 0 {
			return 0, errors.New("群号必须为正整数")
		}
		return uint64(typed), nil
	case int64:
		if typed <= 0 {
			return 0, errors.New("群号必须为正整数")
		}
		return uint64(typed), nil
	case float64:
		if typed <= 0 || math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed || typed > float64(1<<63-1) {
			return 0, errors.New("群号必须为正整数")
		}
		return uint64(typed), nil
	default:
		return 0, errors.New("群号必须为正整数")
	}
}

func strategyGroupIDs(options map[string]any, keys ...string) ([]uint64, bool, error) {
	value, ok := strategyValue(options, keys...)
	if !ok || value == nil {
		return nil, false, nil
	}
	var raw []any
	switch typed := value.(type) {
	case []any:
		raw = typed
	case []string:
		raw = make([]any, 0, len(typed))
		for _, item := range typed {
			raw = append(raw, item)
		}
	case []uint64:
		raw = make([]any, 0, len(typed))
		for _, item := range typed {
			raw = append(raw, item)
		}
	default:
		return nil, true, errors.New(keys[0] + " 必须是群号数组")
	}
	seen := make(map[uint64]bool, len(raw))
	out := make([]uint64, 0, len(raw))
	for _, item := range raw {
		id, err := strategyGroupID(item)
		if err != nil || id == 0 {
			return nil, true, errors.New(keys[0] + " 必须是正整数群号")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 || len(out) > 100 {
		return nil, true, errors.New(keys[0] + " 数量必须为 1 到 100 个")
	}
	return out, true, nil
}

func validateStrategyEnable(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value != "on" && value != "off" {
		return "", errors.New("isEnable 必须为 on 或 off")
	}
	return value, nil
}

func validateStrategyExpire(value string) error {
	if value == "" {
		return nil
	}
	if _, err := time.Parse(time.RFC3339, value); err != nil {
		return errors.New("expireAt 必须为 RFC3339 时间")
	}
	return nil
}

func validateStrategyRemark(value string) error {
	if utf8.RuneCountInString(value) > 255 {
		return errors.New("remark 最多 255 个字符")
	}
	return nil
}

// JoinApprovalStrategies 分页查询入群自动审批策略列表。limit 缺省 20，最大 50。
func (r *QQRuntime) JoinApprovalStrategies(ctx context.Context, cursor string, limit int) (map[string]any, error) {
	query, err := groupPageQuery(cursor, limit, 20, 50)
	if err != nil {
		return nil, err
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.request(ctx, http.MethodGet, r.config.APIBase+"/v2/groups/join_approval_strategy?"+query, nil, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}

func strategyGroupSelection(options map[string]any, openKeys, idKeys []string) (map[string]any, error) {
	openIDs, hasOpenIDs, err := strategyStringList(options, openKeys...)
	if err != nil {
		return nil, err
	}
	groupIDs, hasGroupIDs, err := strategyGroupIDs(options, idKeys...)
	if err != nil {
		return nil, err
	}
	if hasOpenIDs == hasGroupIDs || (len(openIDs) == 0 && len(groupIDs) == 0) {
		return nil, errors.New("groupOpenids 与 groupIds 必须二选一且非空")
	}
	if hasOpenIDs {
		return map[string]any{"group_openids": openIDs}, nil
	}
	return map[string]any{"group_ids": groupIDs}, nil
}

// CreateJoinApprovalStrategy 创建入群自动审批策略。groupOpenids 与 groupIds
// 二选一，最多 100 个群；isEnable 缺省为 on；expireAt 为可选 RFC3339。
func (r *QQRuntime) CreateJoinApprovalStrategy(ctx context.Context, options map[string]any) (map[string]any, error) {
	selection, err := strategyGroupSelection(options, []string{"groupOpenids", "group_openids"}, []string{"groupIds", "group_ids"})
	if err != nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
	}
	body := map[string]any{}
	for key, value := range selection {
		body[key] = value
	}
	if value, present, err := strategyString(options, "isEnable", "is_enable"); err != nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
	} else if present {
		normalized, err := validateStrategyEnable(value)
		if err != nil {
			return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
		}
		body["is_enable"] = normalized
	}
	if value, present, err := strategyString(options, "expireAt", "expire_at"); err != nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
	} else if present && value != "" {
		if err := validateStrategyExpire(value); err != nil {
			return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
		}
		body["expire_at"] = value
	}
	if value, present, err := strategyString(options, "remark"); err != nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
	} else if present {
		if err := validateStrategyRemark(value); err != nil {
			return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
		}
		body["remark"] = value
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.request(ctx, http.MethodPost, r.config.APIBase+"/v2/groups/join_approval_strategy", body, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateJoinApprovalStrategy 修改策略启用状态、过期时间、备注或通过 groupAction
// 增删关联群。至少提供一个可更新字段。
func (r *QQRuntime) UpdateJoinApprovalStrategy(ctx context.Context, strategyID string, options map[string]any) (map[string]any, error) {
	if !validStrategyID(strategyID) {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "strategyId 无效"}
	}
	body := map[string]any{}
	if value, present, err := strategyString(options, "isEnable", "is_enable"); err != nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
	} else if present {
		normalized, err := validateStrategyEnable(value)
		if err != nil {
			return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
		}
		body["is_enable"] = normalized
	}
	if value, present, err := strategyString(options, "expireAt", "expire_at"); err != nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
	} else if present && value != "" {
		if err := validateStrategyExpire(value); err != nil {
			return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
		}
		body["expire_at"] = value
	}
	if value, present, err := strategyString(options, "remark"); err != nil {
		return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
	} else if present {
		if err := validateStrategyRemark(value); err != nil {
			return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
		}
		body["remark"] = value
	}
	if raw, ok := strategyValue(options, "groupAction", "group_action"); ok && raw != nil {
		action, ok := raw.(map[string]any)
		if !ok {
			return nil, &APIError{Code: "adapter_invalid_target", Message: "groupAction 必须是对象"}
		}
		op, present, err := strategyString(action, "op")
		if err != nil || !present {
			return nil, &APIError{Code: "adapter_invalid_target", Message: "groupAction.op 必须为 add 或 del"}
		}
		op = strings.ToLower(op)
		if op != "add" && op != "del" {
			return nil, &APIError{Code: "adapter_invalid_target", Message: "groupAction.op 必须为 add 或 del"}
		}
		selection, err := strategyGroupSelection(action, []string{"groupOpenids", "group_openids"}, []string{"groupIds", "group_ids"})
		if err != nil {
			return nil, &APIError{Code: "adapter_invalid_target", Message: err.Error()}
		}
		groupAction := map[string]any{"op": op}
		for key, value := range selection {
			groupAction[key] = value
		}
		body["group_action"] = groupAction
	}
	if len(body) == 0 {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "至少提供一个可更新字段"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.request(ctx, http.MethodPatch, r.config.APIBase+"/v2/groups/join_approval_strategy/"+url.PathEscape(strings.TrimSpace(strategyID)), body, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteJoinApprovalStrategy 删除指定入群自动审批策略。
func (r *QQRuntime) DeleteJoinApprovalStrategy(ctx context.Context, strategyID string) error {
	if !validStrategyID(strategyID) {
		return &APIError{Code: "adapter_invalid_target", Message: "strategyId 无效"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return err
	}
	return r.request(ctx, http.MethodDelete, r.config.APIBase+"/v2/groups/join_approval_strategy/"+url.PathEscape(strings.TrimSpace(strategyID)), nil, nil, "")
}

// ExecuteJoinApprovalStrategy 对策略关联的全部群发起全量扫描；平台异步执行，
// 通常需要约 10 分钟，本方法仅返回受理结果。
func (r *QQRuntime) ExecuteJoinApprovalStrategy(ctx context.Context, strategyID string) error {
	if !validStrategyID(strategyID) {
		return &APIError{Code: "adapter_invalid_target", Message: "strategyId 无效"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return err
	}
	return r.request(ctx, http.MethodPost, r.config.APIBase+"/v2/groups/join_approval_strategy/"+url.PathEscape(strings.TrimSpace(strategyID))+"/execute", map[string]any{}, nil, "")
}

func validWhitelistUser(value string) bool {
	if value == "" || len(value) > 20 {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// UpdateJoinApprovalWhitelist 批量新增或删除策略白名单 QQ 号码，单次 1 到
// 10000 个，号码使用字符串传递以避免 JS 精度问题。
func (r *QQRuntime) UpdateJoinApprovalWhitelist(ctx context.Context, strategyID, op string, users []string) (map[string]any, error) {
	if !validStrategyID(strategyID) {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "strategyId 无效"}
	}
	op = strings.ToLower(strings.TrimSpace(op))
	if op != "add" && op != "del" {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "op 必须为 add 或 del"}
	}
	seen := make(map[string]bool, len(users))
	outUsers := make([]string, 0, len(users))
	for _, raw := range users {
		value := strings.TrimSpace(raw)
		if !validWhitelistUser(value) {
			return nil, &APIError{Code: "adapter_invalid_target", Message: "whitelistUsers 必须为数字 QQ 号码字符串"}
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		outUsers = append(outUsers, value)
	}
	if len(outUsers) == 0 || len(outUsers) > 10000 {
		return nil, &APIError{Code: "adapter_invalid_target", Message: "whitelistUsers 数量必须为 1 到 10000 个"}
	}
	if err := r.ensureConnected(ctx); err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := r.request(ctx, http.MethodPost, r.config.APIBase+"/v2/groups/join_approval_strategy/"+url.PathEscape(strings.TrimSpace(strategyID))+"/whitelist_users", map[string]any{"op": op, "whitelist_users": outUsers}, &out, ""); err != nil {
		return nil, err
	}
	return out, nil
}
