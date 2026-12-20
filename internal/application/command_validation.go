package application

import (
	"context"
	"encoding/json"
)

func (s *Records) validateCommandIdentity(ctx context.Context, item Record) error {
	if item.Kind == "commands" {
		var c TextCommand
		_ = json.Unmarshal([]byte(item.Detail), &c)
		return s.ValidateCommandReferences(ctx, item.ServerID, c)
	}
	return nil
}

// ValidateCommandReferences checks a parsed command against a known server.
func (s *Records) ValidateCommandReferences(ctx context.Context, serverID string, c TextCommand) error {
	for _, peer := range c.Conversations {
		scoped, ok := s.repository.(interface {
			ServerHasConversation(context.Context, string, string, string, string) (bool, error)
		})
		if !ok {
			return &ValidationError{Message: "会话关联不可用"}
		}
		if linked, e := scoped.ServerHasConversation(ctx, serverID, peer.AdapterID, peer.PeerType, peer.PeerID); e != nil || !linked {
			return &ValidationError{Message: "请重新选择当前服务器已关联的会话"}
		}
	}
	if c.Permission == "custom" {
		identity, err := s.repository.Get(ctx, "command-identities", c.IdentityID)
		if err != nil {
			return &ValidationError{Message: "命令身份不存在"}
		}
		if serverID != identity.ServerID {
			return &ValidationError{Message: "命令身份不属于当前服务器"}
		}
	}
	return nil
}
