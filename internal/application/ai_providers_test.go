package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func aiProviderRecord(name string, cfg aiProviderConfig) Record {
	detail, _ := json.Marshal(cfg)
	return Record{Kind: "ai-providers", Name: name, Detail: string(detail), Enabled: true}
}

func decodeAIProviderDetail(t *testing.T, detail string) aiProviderConfig {
	t.Helper()
	var cfg aiProviderConfig
	if err := json.Unmarshal([]byte(detail), &cfg); err != nil {
		t.Fatalf("detail %q is not valid JSON: %v", detail, err)
	}
	return cfg
}

func validAIProviderConfig() aiProviderConfig {
	return aiProviderConfig{
		Provider: "openai",
		BaseURL:  "https://api.openai.com/v1",
		APIKey:   "sk-secret-value",
	}
}

func TestAIProviderCreateRedactsKeyAndNormalizesDetail(t *testing.T) {
	repo := newRecordRepositoryFake()
	service := NewRecords(repo)
	ctx := context.Background()
	cfg := validAIProviderConfig()
	cfg.BaseURL = "https://api.openai.com/v1/"
	item, err := service.Create(ctx, aiProviderRecord(" 供应商 A ", cfg))
	if err != nil {
		t.Fatal(err)
	}
	if item.Name != "供应商 A" {
		t.Fatalf("name = %q, want trimmed name", item.Name)
	}
	public := decodeAIProviderDetail(t, item.Detail)
	if public.APIKey != "" || !public.APIKeyConfigured {
		t.Fatalf("public detail leaked key or omitted configured flag: %s", item.Detail)
	}
	if public.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("baseUrl = %q, want normalized without trailing slash", public.BaseURL)
	}
	stored := decodeAIProviderDetail(t, repo.items[item.ID].Detail)
	if stored.APIKey != "sk-secret-value" {
		t.Fatalf("stored key = %q, want saved key", stored.APIKey)
	}
	if stored.APIKeyConfigured || stored.ClearAPIKey {
		t.Fatalf("read-only flags persisted: %s", repo.items[item.ID].Detail)
	}
	items, err := service.List(ctx, "ai-providers")
	if err != nil || len(items) != 1 {
		t.Fatalf("list = %v, %v", items, err)
	}
	if strings.Contains(items[0].Detail, "sk-secret-value") {
		t.Fatalf("list leaked API key: %s", items[0].Detail)
	}
}

func TestAIProviderUpdateKeepsOrClearsStoredKey(t *testing.T) {
	repo := newRecordRepositoryFake()
	service := NewRecords(repo)
	ctx := context.Background()
	created, err := service.Create(ctx, aiProviderRecord("供应商", validAIProviderConfig()))
	if err != nil {
		t.Fatal(err)
	}
	update := func(mutate func(*aiProviderConfig)) Record {
		t.Helper()
		cfg := validAIProviderConfig()
		cfg.APIKey = ""
		mutate(&cfg)
		record := aiProviderRecord("供应商", cfg)
		record.ID = created.ID
		saved, err := service.Update(ctx, record)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	kept := update(func(*aiProviderConfig) {})
	if decodeAIProviderDetail(t, repo.items[created.ID].Detail).APIKey != "sk-secret-value" {
		t.Fatal("blank apiKey on update cleared the stored key")
	}
	if decodeAIProviderDetail(t, kept.Detail).APIKeyConfigured != true {
		t.Fatalf("update response should report configured key: %s", kept.Detail)
	}
	replaced := update(func(cfg *aiProviderConfig) { cfg.APIKey = "sk-new-value" })
	if decodeAIProviderDetail(t, repo.items[created.ID].Detail).APIKey != "sk-new-value" {
		t.Fatal("new apiKey was not stored")
	}
	if decodeAIProviderDetail(t, replaced.Detail).APIKey != "" {
		t.Fatalf("update response leaked new key: %s", replaced.Detail)
	}
	update(func(cfg *aiProviderConfig) { cfg.ClearAPIKey = true })
	stored := decodeAIProviderDetail(t, repo.items[created.ID].Detail)
	if stored.APIKey != "" || stored.ClearAPIKey {
		t.Fatalf("clearApiKey did not remove stored key: %s", repo.items[created.ID].Detail)
	}
}

func TestAIProviderValidation(t *testing.T) {
	cases := []struct {
		name    string
		record  Record
		message string
	}{
		{"missing name", aiProviderRecord("", validAIProviderConfig()), "请填写供应商名称"},
		{"long name", aiProviderRecord(strings.Repeat("供", 81), validAIProviderConfig()), "供应商名称不能超过 80 个字符"},
		{"invalid detail", Record{Kind: "ai-providers", Name: "供应商", Detail: "{"}, "供应商配置格式无效"},
		{"missing provider", aiProviderRecord("供应商", func() aiProviderConfig {
			cfg := validAIProviderConfig()
			cfg.Provider = "  "
			return cfg
		}()), "请选择提供商类型"},
		{"invalid provider id", aiProviderRecord("供应商", func() aiProviderConfig {
			cfg := validAIProviderConfig()
			cfg.Provider = "Open AI"
			return cfg
		}()), "提供商类型无效"},
		{"missing base url", aiProviderRecord("供应商", func() aiProviderConfig {
			cfg := validAIProviderConfig()
			cfg.BaseURL = ""
			return cfg
		}()), "请填写 API 地址"},
		{"custom base url without v1", aiProviderRecord("供应商", func() aiProviderConfig {
			cfg := validAIProviderConfig()
			cfg.Provider = "custom"
			cfg.BaseURL = "https://api.openai.com"
			return cfg
		}()), "API 地址仅支持 OpenAI 兼容接口的基础路径（以 /v1 结尾）"},
		{"custom base url includes endpoint", aiProviderRecord("供应商", func() aiProviderConfig {
			cfg := validAIProviderConfig()
			cfg.Provider = "custom"
			cfg.BaseURL = "https://api.openai.com/v1/chat/completions"
			return cfg
		}()), "API 地址仅支持 OpenAI 兼容接口的基础路径（以 /v1 结尾）"},
		{"custom base url query", aiProviderRecord("供应商", func() aiProviderConfig {
			cfg := validAIProviderConfig()
			cfg.Provider = "custom"
			cfg.BaseURL = "https://api.openai.com/v1?x=1"
			return cfg
		}()), "API 地址仅支持 OpenAI 兼容接口的基础路径（以 /v1 结尾）"},
		{"preset base url invalid scheme", aiProviderRecord("供应商", func() aiProviderConfig {
			cfg := validAIProviderConfig()
			cfg.Provider = "openrouter"
			cfg.BaseURL = "ftp://openrouter.ai/api/v1"
			return cfg
		}()), "API 地址格式无效"},
		{"preset base url query", aiProviderRecord("供应商", func() aiProviderConfig {
			cfg := validAIProviderConfig()
			cfg.Provider = "openrouter"
			cfg.BaseURL = "https://openrouter.ai/api/v1?x=1"
			return cfg
		}()), "API 地址格式无效"},
		{"api key too long", aiProviderRecord("供应商", func() aiProviderConfig {
			cfg := validAIProviderConfig()
			cfg.APIKey = strings.Repeat("k", 501)
			return cfg
		}()), "API 密钥不能超过 500 个字符"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRecordRepositoryFake()
			service := NewRecords(repo)
			_, err := service.Create(context.Background(), tc.record)
			requireValidation(t, err, tc.message)
			if repo.saves != 0 {
				t.Fatal("invalid provider reached persistence")
			}
		})
	}
}

func TestAIProviderAllowsGLMBaseURL(t *testing.T) {
	repo := newRecordRepositoryFake()
	service := NewRecords(repo)
	ctx := context.Background()
	cfg := validAIProviderConfig()
	cfg.Provider = "glm"
	cfg.BaseURL = "https://open.bigmodel.cn/api/paas/v4/"
	item, err := service.Create(ctx, aiProviderRecord("智谱", cfg))
	if err != nil {
		t.Fatalf("glm base url should be accepted: %v", err)
	}
	stored := decodeAIProviderDetail(t, repo.items[item.ID].Detail)
	if stored.BaseURL != "https://open.bigmodel.cn/api/paas/v4" {
		t.Fatalf("base url = %q, want normalized without trailing slash", stored.BaseURL)
	}
}

func TestAIProviderAllowsPresetProviderBasePaths(t *testing.T) {
	cases := []struct {
		provider string
		baseURL  string
		want     string
	}{
		{"openrouter", "https://openrouter.ai/api/v1/", "https://openrouter.ai/api/v1"},
		{"gemini", "https://generativelanguage.googleapis.com/v1beta/openai", "https://generativelanguage.googleapis.com/v1beta/openai"},
		{"volcengine", "https://ark.cn-beijing.volces.com/api/v3", "https://ark.cn-beijing.volces.com/api/v3"},
		{"qianfan", "https://qianfan.baidubce.com/v2", "https://qianfan.baidubce.com/v2"},
		{"perplexity", "https://api.perplexity.ai", "https://api.perplexity.ai"},
		{"deepinfra", "https://api.deepinfra.com/v1/openai", "https://api.deepinfra.com/v1/openai"},
		{"cloudflare", "https://api.cloudflare.com/client/v4/accounts/{ACCOUNT_ID}/ai/v1", "https://api.cloudflare.com/client/v4/accounts/%7BACCOUNT_ID%7D/ai/v1"},
	}
	for _, tc := range cases {
		t.Run(tc.provider, func(t *testing.T) {
			repo := newRecordRepositoryFake()
			service := NewRecords(repo)
			cfg := validAIProviderConfig()
			cfg.Provider = tc.provider
			cfg.BaseURL = tc.baseURL
			item, err := service.Create(context.Background(), aiProviderRecord(tc.provider, cfg))
			if err != nil {
				t.Fatalf("%s base url should be accepted: %v", tc.provider, err)
			}
			stored := decodeAIProviderDetail(t, repo.items[item.ID].Detail)
			if stored.BaseURL != tc.want {
				t.Fatalf("base url = %q, want %q", stored.BaseURL, tc.want)
			}
		})
	}
}
