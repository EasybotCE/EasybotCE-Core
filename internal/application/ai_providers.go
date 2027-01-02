package application

import (
	"encoding/json"
	"net/url"
	"strings"
	"unicode/utf8"
)

const aiProviderKind = "ai-providers"

// aiProviderConfig 是 ai-providers（AI 供应商）记录 detail 的规范结构。
// apiKey 只落库、不回显；apiKeyConfigured 与 clearApiKey 分别是输出与输入标记，不写入数据库。
type aiProviderConfig struct {
	Provider         string `json:"provider"`
	BaseURL          string `json:"baseUrl"`
	APIKey           string `json:"apiKey,omitempty"`
	APIKeyConfigured bool   `json:"apiKeyConfigured,omitempty"`
	ClearAPIKey      bool   `json:"clearApiKey,omitempty"`
}

// applyAIProvider 校验并规范化 ai-providers（供应商）记录。
// existingDetail 为更新前的 detail；新请求未填写 apiKey 且未要求清除时保留已保存的密钥。
func applyAIProvider(item Record, existingDetail string) (Record, error) {
	cfg, name, err := validateAIProvider(item)
	if err != nil {
		return Record{}, err
	}
	if cfg.ClearAPIKey {
		cfg.APIKey = ""
	} else if cfg.APIKey == "" && existingDetail != "" {
		var existing aiProviderConfig
		if json.Unmarshal([]byte(existingDetail), &existing) == nil {
			cfg.APIKey = existing.APIKey
		}
	}
	cfg.ClearAPIKey = false
	cfg.APIKeyConfigured = false
	detail, err := json.Marshal(cfg)
	if err != nil {
		return Record{}, &ValidationError{Message: "供应商配置格式无效"}
	}
	item.Name = name
	item.Detail = string(detail)
	return item, nil
}

func validateAIProvider(item Record) (aiProviderConfig, string, error) {
	var cfg aiProviderConfig
	name := strings.TrimSpace(item.Name)
	if name == "" {
		return cfg, "", &ValidationError{Message: "请填写供应商名称"}
	}
	if utf8.RuneCountInString(name) > 80 {
		return cfg, "", &ValidationError{Message: "供应商名称不能超过 80 个字符"}
	}
	if strings.TrimSpace(item.Detail) == "" || json.Unmarshal([]byte(item.Detail), &cfg) != nil {
		return cfg, "", &ValidationError{Message: "供应商配置格式无效"}
	}
	cfg.Provider = strings.TrimSpace(cfg.Provider)
	if cfg.Provider == "" {
		return cfg, "", &ValidationError{Message: "请选择提供商类型"}
	}
	if !validAIProviderID(cfg.Provider) {
		return cfg, "", &ValidationError{Message: "提供商类型无效"}
	}
	var baseURL string
	var ok bool
	if cfg.Provider == "custom" {
		baseURL, ok = normalizeCustomAIProviderURL(cfg.BaseURL)
	} else {
		baseURL, ok = normalizePresetAIProviderURL(cfg.BaseURL)
	}
	if !ok {
		if strings.TrimSpace(cfg.BaseURL) == "" {
			return cfg, "", &ValidationError{Message: "请填写 API 地址"}
		}
		if cfg.Provider == "custom" {
			return cfg, "", &ValidationError{Message: "API 地址仅支持 OpenAI 兼容接口的基础路径（以 /v1 结尾）"}
		}
		return cfg, "", &ValidationError{Message: "API 地址格式无效"}
	}
	cfg.BaseURL = baseURL
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	if utf8.RuneCountInString(cfg.APIKey) > 500 {
		return cfg, "", &ValidationError{Message: "API 密钥不能超过 500 个字符"}
	}
	return cfg, name, nil
}

func validAIProviderID(provider string) bool {
	if len(provider) > 40 {
		return false
	}
	for _, r := range provider {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// normalizeCustomAIProviderURL 用于自定义供应商：必须是 OpenAI 兼容接口基础路径，只接受以 /v1 结尾。
func normalizeCustomAIProviderURL(raw string) (string, bool) {
	u, ok := parseAIProviderBaseURL(raw)
	if !ok {
		return "", false
	}
	if !strings.HasSuffix(u.Path, "/v1") {
		return "", false
	}
	return u.String(), true
}

// normalizePresetAIProviderURL 用于预置供应商：各家兼容端点路径不同（如 /v1、/v4、/v1beta/openai、/v2、/v3 或无路径），
// 仅要求是合法的 http(s) 基础地址，不接受查询参数、片段或用户信息。
func normalizePresetAIProviderURL(raw string) (string, bool) {
	u, ok := parseAIProviderBaseURL(raw)
	if !ok {
		return "", false
	}
	return u.String(), true
}

func parseAIProviderBaseURL(raw string) (*url.URL, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, false
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u, true
}

// publicAIProviderRecord 隐去已保存的 API 密钥，只返回是否已配置。
func publicAIProviderRecord(item Record) Record {
	var cfg aiProviderConfig
	if json.Unmarshal([]byte(item.Detail), &cfg) != nil {
		item.Detail = `{}`
		return item
	}
	cfg.APIKeyConfigured = cfg.APIKey != ""
	cfg.APIKey = ""
	cfg.ClearAPIKey = false
	if detail, err := json.Marshal(cfg); err == nil {
		item.Detail = string(detail)
	}
	return item
}
