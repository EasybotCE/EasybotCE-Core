package application

import (
	"context"
	"easybot/internal/model"
	"fmt"
)

type SocialRepository interface {
	SocialGroups(context.Context, string) ([]model.SocialGroup, error)
	SocialGroup(context.Context, string, string, string) (model.SocialGroup, error)
	ObserveSocialGroup(context.Context, model.SocialGroup) error
}

type SocialGroups struct {
	records    RecordRepository
	repository SocialRepository
	adapters   *Adapters
}
type SocialDirectory struct {
	Items          []model.SocialGroup `json:"items"`
	DiscoveryError string              `json:"discoveryError,omitempty"`
	Notice         string              `json:"notice,omitempty"`
}

func NewSocialGroups(records RecordRepository, repository SocialRepository, adapters *Adapters) *SocialGroups {
	return &SocialGroups{records, repository, adapters}
}
func (s *SocialGroups) List(ctx context.Context, id string) (SocialDirectory, error) {
	result := SocialDirectory{Items: []model.SocialGroup{}}
	if _, err := s.records.Get(ctx, "adapters", id); err != nil {
		return result, err
	}
	groups, err := s.adapters.Groups(ctx, id)
	if err != nil {
		result.DiscoveryError = "平台发现失败，显示已保存或已观测的会话；请检查连接和平台权限。"
	} else {
		for _, raw := range groups {
			kind := socialString(raw, "peerType")
			if kind == "" {
				kind = "group"
			}
			peer := socialString(raw, "peerId")
			if peer == "" {
				peer = socialString(raw, "group_id")
			}
			name := socialString(raw, "name")
			if name == "" {
				name = socialString(raw, "group_name")
			}
			if name == "" {
				name = peer
			}
			if peer == "" || (kind != "group" && kind != "channel") {
				continue
			}
			if err := s.repository.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: id, PeerType: kind, PeerID: peer, Name: name}); err != nil {
				return result, err
			}
		}
	}
	result.Items, err = s.repository.SocialGroups(ctx, id)
	result.Notice = "此处仅列出适配器发现的群和频道，用于在服务器详情中建立关联；启用、群命令开关与命令范围全部保存在服务器关联上。QQ 普通群仅在收到消息后观测，不提供普通群完整列表。"
	return result, err
}
func socialString(raw map[string]any, key string) string {
	if raw[key] == nil {
		return ""
	}
	if n, ok := raw[key].(float64); ok {
		return fmt.Sprintf("%.f", n)
	}
	return fmt.Sprint(raw[key])
}
