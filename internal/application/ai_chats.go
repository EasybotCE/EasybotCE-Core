package application

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	aiChatKind  = "ai-chats"
	aiSkillKind = "ai-skills"
)

const (
	aiPromptOverride = "override"
	aiPromptAppend   = "append"

	// 未配置时默认保留最近 10 轮上下文；0 表示每次对话都是新对话，-1 表示无上限。
	defaultAIContextRounds = 10
	maxAIContextRounds     = 100
)

// aiChatConfig 是 ai-chats 记录 detail 的规范结构：每个群聊一条独立配置。
// 采样参数缺失时表示继承所选模型配置；非空表示仅对该群覆盖。
type aiChatConfig struct {
	AdapterID        string   `json:"adapterId"`
	PeerType         string   `json:"peerType"`
	PeerID           string   `json:"peerId"`
	ModelID          string   `json:"modelId"`
	SystemPrompt     string   `json:"systemPrompt"`
	SystemPromptMode string   `json:"systemPromptMode"`
	Skills           []string `json:"skills"`
	MessagePrefix    string   `json:"messagePrefix"`
	MaxContextRounds *int     `json:"maxContextRounds"`
	Temperature      *float64 `json:"temperature,omitempty"`
	TopP             *float64 `json:"topP,omitempty"`
	TopK             *float64 `json:"topK,omitempty"`
	PresencePenalty  *float64 `json:"presencePenalty,omitempty"`
	FrequencyPenalty *float64 `json:"frequencyPenalty,omitempty"`
}

// applyAIChat 校验并规范化 ai-chats 记录。
// existing 非空表示更新：配置所属群聊不可变更；模型与 Skill 引用必须存在，同一群聊只能有一条配置。
func (s *Records) applyAIChat(ctx context.Context, item Record, existing *Record) (Record, error) {
	cfg, name, err := validateAIChat(item)
	if err != nil {
		return Record{}, err
	}
	if existing != nil {
		var previous aiChatConfig
		if json.Unmarshal([]byte(existing.Detail), &previous) != nil {
			return Record{}, &ValidationError{Message: "AI 对话配置格式无效"}
		}
		if !strings.EqualFold(previous.AdapterID, cfg.AdapterID) || previous.PeerType != cfg.PeerType || previous.PeerID != cfg.PeerID {
			return Record{}, &ValidationError{Message: "不能修改配置所属的群聊"}
		}
	}
	adapter, err := s.repository.Get(ctx, "adapters", cfg.AdapterID)
	if err != nil {
		return Record{}, &ValidationError{Message: "所选适配器不存在"}
	}
	cfg.AdapterID = adapter.ID
	model, err := s.repository.Get(ctx, aiModelKind, cfg.ModelID)
	if err != nil {
		return Record{}, &ValidationError{Message: "所选模型不存在"}
	}
	cfg.ModelID = model.ID
	seenSkills := make(map[string]bool, len(cfg.Skills))
	skills := make([]string, 0, len(cfg.Skills))
	for _, skillID := range cfg.Skills {
		skill, err := s.repository.Get(ctx, aiSkillKind, skillID)
		if err != nil {
			return Record{}, &ValidationError{Message: "所选 Skill 不存在"}
		}
		if !seenSkills[skill.ID] {
			seenSkills[skill.ID] = true
			skills = append(skills, skill.ID)
		}
	}
	cfg.Skills = skills
	chats, err := s.repository.List(ctx, aiChatKind)
	if err != nil {
		return Record{}, err
	}
	for _, other := range chats {
		if existing != nil && other.ID == existing.ID {
			continue
		}
		var otherCfg aiChatConfig
		if json.Unmarshal([]byte(other.Detail), &otherCfg) != nil {
			continue
		}
		if strings.EqualFold(otherCfg.AdapterID, cfg.AdapterID) && otherCfg.PeerType == cfg.PeerType && otherCfg.PeerID == cfg.PeerID {
			return Record{}, &ValidationError{Message: "该群聊已存在 AI 对话配置"}
		}
	}
	if cfg.Skills == nil {
		cfg.Skills = []string{}
	}
	detail, err := json.Marshal(cfg)
	if err != nil {
		return Record{}, &ValidationError{Message: "AI 对话配置格式无效"}
	}
	item.Name = name
	item.Detail = string(detail)
	return item, nil
}

func validateAIChat(item Record) (aiChatConfig, string, error) {
	var cfg aiChatConfig
	name := strings.TrimSpace(item.Name)
	if name == "" {
		return cfg, "", &ValidationError{Message: "请填写配置名称"}
	}
	if utf8.RuneCountInString(name) > 80 {
		return cfg, "", &ValidationError{Message: "配置名称不能超过 80 个字符"}
	}
	if strings.TrimSpace(item.Detail) == "" || json.Unmarshal([]byte(item.Detail), &cfg) != nil {
		return cfg, "", &ValidationError{Message: "AI 对话配置格式无效"}
	}
	cfg.AdapterID = strings.TrimSpace(cfg.AdapterID)
	cfg.PeerType = strings.TrimSpace(cfg.PeerType)
	cfg.PeerID = strings.TrimSpace(cfg.PeerID)
	if cfg.AdapterID == "" || strings.IndexFunc(cfg.AdapterID, unicode.IsControl) >= 0 || utf8.RuneCountInString(cfg.AdapterID) > 120 {
		return cfg, "", &ValidationError{Message: "适配器标识无效"}
	}
	if cfg.PeerType != "group" && cfg.PeerType != "channel" {
		return cfg, "", &ValidationError{Message: "会话类型无效"}
	}
	if cfg.PeerID == "" || strings.IndexFunc(cfg.PeerID, unicode.IsControl) >= 0 || len(cfg.PeerID) > 128 {
		return cfg, "", &ValidationError{Message: "群聊标识无效"}
	}
	cfg.ModelID = strings.TrimSpace(cfg.ModelID)
	if cfg.ModelID == "" {
		return cfg, "", &ValidationError{Message: "请选择模型"}
	}
	if utf8.RuneCountInString(cfg.ModelID) > 120 || strings.IndexFunc(cfg.ModelID, unicode.IsControl) >= 0 {
		return cfg, "", &ValidationError{Message: "模型标识无效"}
	}
	if utf8.RuneCountInString(cfg.SystemPrompt) > 32000 {
		return cfg, "", &ValidationError{Message: "系统提示词不能超过 32000 个字符"}
	}
	cfg.SystemPromptMode = strings.TrimSpace(cfg.SystemPromptMode)
	if cfg.SystemPromptMode == "" {
		cfg.SystemPromptMode = aiPromptAppend
	}
	if cfg.SystemPromptMode != aiPromptOverride && cfg.SystemPromptMode != aiPromptAppend {
		return cfg, "", &ValidationError{Message: "系统提示词模式无效"}
	}
	if len(cfg.Skills) > 50 {
		return cfg, "", &ValidationError{Message: "最多启用 50 个 Skill"}
	}
	seen := make(map[string]bool, len(cfg.Skills))
	skills := make([]string, 0, len(cfg.Skills))
	for _, raw := range cfg.Skills {
		skillID := strings.TrimSpace(raw)
		if skillID == "" || utf8.RuneCountInString(skillID) > 80 || strings.IndexFunc(skillID, unicode.IsSpace) >= 0 || strings.IndexFunc(skillID, unicode.IsControl) >= 0 {
			return cfg, "", &ValidationError{Message: "Skill 标识无效"}
		}
		if !seen[skillID] {
			seen[skillID] = true
			skills = append(skills, skillID)
		}
	}
	cfg.Skills = skills
	cfg.MessagePrefix = strings.TrimSpace(cfg.MessagePrefix)
	if utf8.RuneCountInString(cfg.MessagePrefix) > 30 {
		return cfg, "", &ValidationError{Message: "消息前缀不能超过 30 个字符"}
	}
	if strings.IndexFunc(cfg.MessagePrefix, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return cfg, "", &ValidationError{Message: "消息前缀不能包含空白或控制字符"}
	}
	if cfg.MaxContextRounds == nil {
		rounds := defaultAIContextRounds
		cfg.MaxContextRounds = &rounds
	}
	if rounds := *cfg.MaxContextRounds; rounds < -1 || rounds > maxAIContextRounds {
		return cfg, "", &ValidationError{Message: "最大上下文轮数需为 -1（无上限）或 0 到 100 之间的整数"}
	}
	if cfg.Temperature != nil && !(*cfg.Temperature >= 0 && *cfg.Temperature <= 2) {
		return cfg, "", &ValidationError{Message: "温度需在 0 到 2 之间"}
	}
	if cfg.TopP != nil && !(*cfg.TopP >= 0 && *cfg.TopP <= 1) {
		return cfg, "", &ValidationError{Message: "Top P 需在 0 到 1 之间"}
	}
	if cfg.TopK != nil && !(*cfg.TopK >= 0 && *cfg.TopK <= 200 && math.Trunc(*cfg.TopK) == *cfg.TopK) {
		return cfg, "", &ValidationError{Message: "Top K 需为 0 到 200 之间的整数"}
	}
	if cfg.PresencePenalty != nil && !(*cfg.PresencePenalty >= -2 && *cfg.PresencePenalty <= 2) {
		return cfg, "", &ValidationError{Message: "出现惩罚需在 -2 到 2 之间"}
	}
	if cfg.FrequencyPenalty != nil && !(*cfg.FrequencyPenalty >= -2 && *cfg.FrequencyPenalty <= 2) {
		return cfg, "", &ValidationError{Message: "频率惩罚需在 -2 到 2 之间"}
	}
	return cfg, name, nil
}

// rejectAIReference 防止删除仍被其他配置引用的供应商、模型或 Skill，避免出现悬空引用。
func (s *Records) rejectAIReference(ctx context.Context, kind, id string) error {
	switch kind {
	case aiProviderKind:
		models, err := s.repository.List(ctx, aiModelKind)
		if err != nil {
			return err
		}
		for _, item := range models {
			var cfg aiModelConfig
			if json.Unmarshal([]byte(item.Detail), &cfg) != nil {
				continue
			}
			if strings.EqualFold(cfg.ProviderID, id) {
				return &ValidationError{Message: "该供应商下仍有模型，请先删除对应模型"}
			}
		}
	case aiModelKind, aiSkillKind:
		chats, err := s.repository.List(ctx, aiChatKind)
		if err != nil {
			return err
		}
		for _, item := range chats {
			var cfg aiChatConfig
			if json.Unmarshal([]byte(item.Detail), &cfg) != nil {
				continue
			}
			if kind == aiModelKind && strings.EqualFold(cfg.ModelID, id) {
				return &ValidationError{Message: "该模型正被 AI 对话配置引用，请先在 AI 对话中更换模型"}
			}
			if kind == aiSkillKind {
				for _, skillID := range cfg.Skills {
					if strings.EqualFold(skillID, id) {
						return &ValidationError{Message: "该 Skill 正被 AI 对话配置启用，请先在 AI 对话中停用该 Skill"}
					}
				}
			}
		}
	}
	return nil
}
