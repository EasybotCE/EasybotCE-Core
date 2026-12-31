package application

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const aiModelKind = "ai-models"

// aiModelConfig 是 ai-models（模型细配置）记录 detail 的规范结构，必须归属一条 ai-providers 供应商记录。
// 五项采样参数逐项可选：值为 null 表示未启用，不随请求发送，使用提供商默认参数。
type aiModelConfig struct {
	ProviderID         string   `json:"providerId"`
	Model              string   `json:"model"`
	SystemPrompt       string   `json:"systemPrompt"`
	Temperature        *float64 `json:"temperature"`
	TopP               *float64 `json:"topP"`
	TopK               *float64 `json:"topK"`
	PresencePenalty    *float64 `json:"presencePenalty"`
	FrequencyPenalty   *float64 `json:"frequencyPenalty"`
	Stream             bool     `json:"stream"`
	TimeoutSeconds     int      `json:"timeoutSeconds"`
	MaxRetries         int      `json:"maxRetries"`
	NoRetryStatusCodes []int    `json:"noRetryStatusCodes"`
	MaxTokens          int      `json:"maxTokens"`
}

// applyAIModel 校验并规范化 ai-models（模型）记录。
// existing 非空表示更新：模型所属供应商不可变更；所属供应商记录必须存在。
func (s *Records) applyAIModel(ctx context.Context, item Record, existing *Record) (Record, error) {
	cfg, name, err := validateAIModel(item)
	if err != nil {
		return Record{}, err
	}
	if existing != nil {
		var previous aiModelConfig
		if json.Unmarshal([]byte(existing.Detail), &previous) != nil {
			return Record{}, &ValidationError{Message: "模型配置格式无效"}
		}
		if !strings.EqualFold(previous.ProviderID, cfg.ProviderID) {
			return Record{}, &ValidationError{Message: "不能修改模型所属的供应商"}
		}
	}
	provider, err := s.repository.Get(ctx, aiProviderKind, cfg.ProviderID)
	if err != nil {
		return Record{}, &ValidationError{Message: "所选供应商不存在"}
	}
	cfg.ProviderID = provider.ID
	if cfg.NoRetryStatusCodes == nil {
		cfg.NoRetryStatusCodes = []int{}
	}
	detail, err := json.Marshal(cfg)
	if err != nil {
		return Record{}, &ValidationError{Message: "模型配置格式无效"}
	}
	item.Name = name
	item.Detail = string(detail)
	return item, nil
}

func validateAIModel(item Record) (aiModelConfig, string, error) {
	var cfg aiModelConfig
	name := strings.TrimSpace(item.Name)
	if name == "" {
		return cfg, "", &ValidationError{Message: "请填写显示名称"}
	}
	if utf8.RuneCountInString(name) > 80 {
		return cfg, "", &ValidationError{Message: "显示名称不能超过 80 个字符"}
	}
	if strings.TrimSpace(item.Detail) == "" || json.Unmarshal([]byte(item.Detail), &cfg) != nil {
		return cfg, "", &ValidationError{Message: "模型配置格式无效"}
	}
	cfg.ProviderID = strings.TrimSpace(cfg.ProviderID)
	if cfg.ProviderID == "" {
		return cfg, "", &ValidationError{Message: "请选择所属供应商"}
	}
	if utf8.RuneCountInString(cfg.ProviderID) > 120 || strings.IndexFunc(cfg.ProviderID, unicode.IsControl) >= 0 {
		return cfg, "", &ValidationError{Message: "供应商标识无效"}
	}
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.Model == "" {
		return cfg, "", &ValidationError{Message: "请填写模型名称"}
	}
	if utf8.RuneCountInString(cfg.Model) > 120 {
		return cfg, "", &ValidationError{Message: "模型名称不能超过 120 个字符"}
	}
	if utf8.RuneCountInString(cfg.SystemPrompt) > 32000 {
		return cfg, "", &ValidationError{Message: "系统提示词不能超过 32000 个字符"}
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
	if cfg.TimeoutSeconds < 1 || cfg.TimeoutSeconds > 600 {
		return cfg, "", &ValidationError{Message: "最大等待时间需在 1 到 600 秒之间"}
	}
	if cfg.MaxRetries < 0 || cfg.MaxRetries > 10 {
		return cfg, "", &ValidationError{Message: "最大重试次数需在 0 到 10 之间"}
	}
	seen := make(map[int]bool, len(cfg.NoRetryStatusCodes))
	codes := make([]int, 0, len(cfg.NoRetryStatusCodes))
	for _, code := range cfg.NoRetryStatusCodes {
		if code < 100 || code > 599 {
			return cfg, "", &ValidationError{Message: "禁止重试的状态码需为 100 到 599 之间的整数"}
		}
		if !seen[code] {
			seen[code] = true
			codes = append(codes, code)
		}
	}
	if len(codes) > 50 {
		return cfg, "", &ValidationError{Message: "禁止重试的状态码不能超过 50 个"}
	}
	if cfg.MaxRetries == 0 {
		cfg.NoRetryStatusCodes = []int{}
	} else {
		sort.Ints(codes)
		cfg.NoRetryStatusCodes = codes
	}
	if cfg.MaxTokens < 1 || cfg.MaxTokens > 1000000 {
		return cfg, "", &ValidationError{Message: "最大输出长度需在 1 到 1000000 之间"}
	}
	return cfg, name, nil
}
