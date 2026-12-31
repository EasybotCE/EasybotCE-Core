package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func aiModelRecord(name string, cfg aiModelConfig) Record {
	detail, _ := json.Marshal(cfg)
	return Record{Kind: "ai-models", Name: name, Detail: string(detail), Enabled: true}
}

func decodeAIModelDetail(t *testing.T, detail string) aiModelConfig {
	t.Helper()
	var cfg aiModelConfig
	if err := json.Unmarshal([]byte(detail), &cfg); err != nil {
		t.Fatalf("detail %q is not valid JSON: %v", detail, err)
	}
	return cfg
}

func validAIModelConfig() aiModelConfig {
	temperature, topP, topK, presence, frequency := 0.7, 1.0, 40.0, 0.1, -0.1
	return aiModelConfig{
		ProviderID:         "provider-1",
		Model:              "gpt-4o-mini",
		SystemPrompt:       "You are an operations assistant.",
		Temperature:        &temperature,
		TopP:               &topP,
		TopK:               &topK,
		PresencePenalty:    &presence,
		FrequencyPenalty:   &frequency,
		Stream:             true,
		TimeoutSeconds:     60,
		MaxRetries:         2,
		NoRetryStatusCodes: []int{422, 400, 401, 400},
		MaxTokens:          4096,
	}
}

func TestAIModelCreateNormalizesAndUpdate(t *testing.T) {
	repo := newRecordRepositoryFake()
	repo.items["provider-1"] = Record{ID: "provider-1", Kind: "ai-providers", Name: "供应商", Detail: `{}`, Enabled: true}
	service := NewRecords(repo)
	ctx := context.Background()
	cfg := validAIModelConfig()
	cfg.Model = "  gpt-4o-mini  "
	created, err := service.Create(ctx, aiModelRecord(" 运维模型 ", cfg))
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "运维模型" {
		t.Fatalf("name = %q, want trimmed name", created.Name)
	}
	stored := decodeAIModelDetail(t, repo.items[created.ID].Detail)
	if stored.ProviderID != "provider-1" || stored.Model != "gpt-4o-mini" {
		t.Fatalf("stored model detail = %s", repo.items[created.ID].Detail)
	}
	if len(stored.NoRetryStatusCodes) != 3 || stored.NoRetryStatusCodes[0] != 400 || stored.NoRetryStatusCodes[2] != 422 {
		t.Fatalf("codes = %v, want sorted unique [400 401 422]", stored.NoRetryStatusCodes)
	}
	if stored.Temperature == nil || *stored.Temperature != 0.7 {
		t.Fatalf("parameters = %s", repo.items[created.ID].Detail)
	}

	// 逐项管理：更新时仅保留启用的参数，未启用项保存为 null。
	update := validAIModelConfig()
	update.Temperature = nil
	update.TopK = nil
	update.SystemPrompt = "新的提示词"
	updateRecord := aiModelRecord("运维模型", update)
	updateRecord.ID = created.ID
	if _, err := service.Update(ctx, updateRecord); err != nil {
		t.Fatal(err)
	}
	saved := decodeAIModelDetail(t, repo.items[created.ID].Detail)
	if saved.Temperature != nil || saved.TopK != nil {
		t.Fatalf("disabled parameters persisted values: %s", repo.items[created.ID].Detail)
	}
	if saved.TopP == nil || *saved.TopP != 1 || saved.PresencePenalty == nil || saved.FrequencyPenalty == nil {
		t.Fatalf("enabled parameters missing: %s", repo.items[created.ID].Detail)
	}
	if saved.SystemPrompt != "新的提示词" {
		t.Fatalf("systemPrompt = %q", saved.SystemPrompt)
	}

	moved := validAIModelConfig()
	moved.ProviderID = "provider-2"
	movedRecord := aiModelRecord("运维模型", moved)
	movedRecord.ID = created.ID
	_, err = service.Update(ctx, movedRecord)
	requireValidation(t, err, "不能修改模型所属的供应商")
}

func TestAIModelValidation(t *testing.T) {
	mutate := func(fn func(*aiModelConfig)) Record {
		cfg := validAIModelConfig()
		fn(&cfg)
		return aiModelRecord("运维模型", cfg)
	}
	manyCodes := make([]int, 51)
	for i := range manyCodes {
		manyCodes[i] = 100 + i
	}
	cases := []struct {
		name    string
		record  Record
		message string
	}{
		{"missing name", aiModelRecord("", validAIModelConfig()), "请填写显示名称"},
		{"long name", aiModelRecord(strings.Repeat("模", 81), validAIModelConfig()), "显示名称不能超过 80 个字符"},
		{"invalid detail", Record{Kind: "ai-models", Name: "运维模型", Detail: "{"}, "模型配置格式无效"},
		{"missing provider", mutate(func(c *aiModelConfig) { c.ProviderID = "  " }), "请选择所属供应商"},
		{"long provider", mutate(func(c *aiModelConfig) { c.ProviderID = strings.Repeat("p", 121) }), "供应商标识无效"},
		{"missing model", mutate(func(c *aiModelConfig) { c.Model = "  " }), "请填写模型名称"},
		{"long model", mutate(func(c *aiModelConfig) { c.Model = strings.Repeat("m", 121) }), "模型名称不能超过 120 个字符"},
		{"long system prompt", mutate(func(c *aiModelConfig) { c.SystemPrompt = strings.Repeat("a", 32001) }), "系统提示词不能超过 32000 个字符"},
		{"temperature too high", mutate(func(c *aiModelConfig) { v := 2.5; c.Temperature = &v }), "温度需在 0 到 2 之间"},
		{"top p too high", mutate(func(c *aiModelConfig) { v := 1.5; c.TopP = &v }), "Top P 需在 0 到 1 之间"},
		{"top k fractional", mutate(func(c *aiModelConfig) { v := 1.5; c.TopK = &v }), "Top K 需为 0 到 200 之间的整数"},
		{"presence out of range", mutate(func(c *aiModelConfig) { v := -3.0; c.PresencePenalty = &v }), "出现惩罚需在 -2 到 2 之间"},
		{"frequency out of range", mutate(func(c *aiModelConfig) { v := 2.1; c.FrequencyPenalty = &v }), "频率惩罚需在 -2 到 2 之间"},
		{"timeout out of range", mutate(func(c *aiModelConfig) { c.TimeoutSeconds = 0 }), "最大等待时间需在 1 到 600 秒之间"},
		{"retries out of range", mutate(func(c *aiModelConfig) { c.MaxRetries = 11 }), "最大重试次数需在 0 到 10 之间"},
		{"retry status code invalid", mutate(func(c *aiModelConfig) { c.NoRetryStatusCodes = []int{200, 600} }), "禁止重试的状态码需为 100 到 599 之间的整数"},
		{"too many retry codes", mutate(func(c *aiModelConfig) { c.NoRetryStatusCodes = manyCodes }), "禁止重试的状态码不能超过 50 个"},
		{"max tokens out of range", mutate(func(c *aiModelConfig) { c.MaxTokens = 0 }), "最大输出长度需在 1 到 1000000 之间"},
		{"unknown provider", mutate(func(c *aiModelConfig) { c.ProviderID = "missing" }), "所选供应商不存在"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRecordRepositoryFake()
			repo.items["provider-1"] = Record{ID: "provider-1", Kind: "ai-providers", Name: "供应商", Detail: `{}`, Enabled: true}
			service := NewRecords(repo)
			_, err := service.Create(context.Background(), tc.record)
			requireValidation(t, err, tc.message)
			if repo.saves != 0 {
				t.Fatal("invalid model reached persistence")
			}
		})
	}
}

func TestAIModelCanonicalizesProviderAndClearsCodesWithoutRetries(t *testing.T) {
	repo := newRecordRepositoryFake()
	repo.items["provider-1"] = Record{ID: "provider-1", Kind: "ai-providers", Name: "供应商", Detail: `{}`, Enabled: true}
	service := NewRecords(caseInsensitiveRecordRepo{repo})
	cfg := validAIModelConfig()
	cfg.ProviderID = "PROVIDER-1"
	cfg.MaxRetries = 0
	cfg.NoRetryStatusCodes = []int{400, 500}
	created, err := service.Create(context.Background(), aiModelRecord("无重试模型", cfg))
	if err != nil {
		t.Fatal(err)
	}
	stored := decodeAIModelDetail(t, repo.items[created.ID].Detail)
	if stored.ProviderID != "provider-1" {
		t.Fatalf("provider ID was not canonicalized: %s", repo.items[created.ID].Detail)
	}
	if len(stored.NoRetryStatusCodes) != 0 {
		t.Fatalf("noRetryStatusCodes = %v, want empty when maxRetries is 0", stored.NoRetryStatusCodes)
	}
	requireValidation(t, service.Delete(context.Background(), "ai-providers", "PROVIDER-1"), "该供应商下仍有模型，请先删除对应模型")
}

func TestAIModelIgnoresLegacyParametersEnabledFlag(t *testing.T) {
	repo := newRecordRepositoryFake()
	repo.items["provider-1"] = Record{ID: "provider-1", Kind: "ai-providers", Name: "供应商", Detail: `{}`, Enabled: true}
	service := NewRecords(repo)
	record := Record{
		Kind:    "ai-models",
		Name:    "旧模型",
		Detail:  `{"providerId":"provider-1","model":"gpt-4o-mini","systemPrompt":"","parametersEnabled":true,"temperature":0.5,"topP":null,"topK":null,"presencePenalty":null,"frequencyPenalty":null,"stream":true,"timeoutSeconds":60,"maxRetries":2,"noRetryStatusCodes":[],"maxTokens":2048}`,
		Enabled: true,
	}
	created, err := service.Create(context.Background(), record)
	if err != nil {
		t.Fatal(err)
	}
	stored := repo.items[created.ID].Detail
	if strings.Contains(stored, "parametersEnabled") {
		t.Fatalf("legacy flag persisted: %s", stored)
	}
	cfg := decodeAIModelDetail(t, stored)
	if cfg.Temperature == nil || *cfg.Temperature != 0.5 || cfg.TopP != nil || cfg.TopK != nil {
		t.Fatalf("partial parameters not preserved: %s", stored)
	}
}
