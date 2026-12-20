package application

import (
	"context"
	"errors"
	"fmt"

	"easybot/internal/adapter/types"
)

// CommandIdentityRule keeps logical groups and leaf conditions explicit. Missing
// data and failed binding lookups propagate an error, including inside negation.
type CommandIdentityRule struct {
	Type      string                 `json:"type"`
	Children  []*CommandIdentityRule `json:"children,omitempty"`
	AdapterID string                 `json:"adapterId,omitempty"`
	Platform  string                 `json:"platform,omitempty"`
	UserID    string                 `json:"userId,omitempty"`
	Role      string                 `json:"role,omitempty"`
	PeerType  string                 `json:"peerType,omitempty"`
	PeerID    string                 `json:"peerId,omitempty"`
}

func validateCommandMember(m CommandMember) error {
	if len(m.AdapterID) > 36 || len(m.UserID) > 128 {
		return errors.New("身份中的适配器或用户 ID 过长")
	}
	if m.AdapterID == "" || (m.Platform != "qq" && m.Platform != "qqbot") || (m.UserID == "" && m.Role == "") || (m.Role != "" && m.Role != "admin" && m.Role != "owner") {
		return errors.New("身份规则必须指定适配器、平台，以及用户 ID 或可信管理角色")
	}
	return nil
}

func validateIdentityRule(rule *CommandIdentityRule, depth int, count *int) error {
	if rule == nil || depth > 5 {
		return errors.New("身份规则最多嵌套 5 层，且不能包含空节点")
	}
	(*count)++
	if *count > 1000 {
		return errors.New("身份规则最多包含 1000 个节点")
	}
	group := rule.Type == "all" || rule.Type == "any" || rule.Type == "none"
	if group {
		if len(rule.Children) == 0 {
			return errors.New("逻辑组至少需要一条子规则")
		}
		if rule.AdapterID != "" || rule.Platform != "" || rule.UserID != "" || rule.Role != "" || rule.PeerType != "" || rule.PeerID != "" {
			return errors.New("逻辑组不能包含叶节点条件")
		}
		for _, child := range rule.Children {
			if err := validateIdentityRule(child, depth+1, count); err != nil {
				return err
			}
		}
		return nil
	}
	if len(rule.Children) != 0 {
		return errors.New("条件节点不能包含子规则")
	}
	switch rule.Type {
	case "member":
		if rule.PeerType != "" || rule.PeerID != "" {
			return errors.New("成员条件不能包含会话条件")
		}
		return validateCommandMember(CommandMember{AdapterID: rule.AdapterID, Platform: rule.Platform, UserID: rule.UserID, Role: rule.Role})
	case "conversation":
		if rule.AdapterID == "" || len(rule.AdapterID) > 36 || rule.PeerID == "" || len(rule.PeerID) > 128 || (rule.PeerType != "group" && rule.PeerType != "channel" && rule.PeerType != "private") || rule.Platform != "" || rule.UserID != "" || rule.Role != "" {
			return errors.New("会话条件必须指定适配器、会话类型与会话 ID")
		}
	case "bound":
		if rule.AdapterID != "" || rule.Platform != "" || rule.UserID != "" || rule.Role != "" || rule.PeerType != "" || rule.PeerID != "" {
			return errors.New("绑定条件仅检查当前服务器的绑定关系")
		}
	default:
		return fmt.Errorf("未知身份规则类型 %q", rule.Type)
	}
	return nil
}

func (s *Commands) matchIdentityRule(ctx context.Context, rule *CommandIdentityRule, e types.Event) (bool, error) {
	switch rule.Type {
	case "all", "any", "none":
		all, any := true, false
		// Evaluate every child so a failed lookup cannot become an authorization
		// success through a sibling or a surrounding negative group.
		for _, child := range rule.Children {
			matched, err := s.matchIdentityRule(ctx, child, e)
			if err != nil {
				return false, err
			}
			all, any = all && matched, any || matched
		}
		if rule.Type == "all" {
			return all, nil
		}
		if rule.Type == "none" {
			return !any, nil
		}
		return any, nil
	case "member":
		return rule.AdapterID == e.AdapterID && rule.Platform == e.Platform && (rule.UserID == "" || rule.UserID == e.SenderID) && (rule.Role == "" || rule.Role == e.SenderRole), nil
	case "conversation":
		return rule.AdapterID == e.AdapterID && rule.PeerType == e.MessageType && rule.PeerID == e.PeerID, nil
	case "bound":
		bound, reason := s.requireBound(ctx, e.ServerID, e)
		if reason != "" && reason != "binding_required" {
			return false, errors.New(reason)
		}
		return bound, nil
	}
	return false, errors.New("invalid identity rule")
}
