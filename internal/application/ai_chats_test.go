package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type caseInsensitiveRecordRepo struct{ *recordRepositoryFake }

func (r caseInsensitiveRecordRepo) Get(_ context.Context, kind, id string) (Record, error) {
	if r.getErr != nil {
		return Record{}, r.getErr
	}
	for _, item := range r.items {
		if item.Kind == kind && strings.EqualFold(item.ID, id) {
			return item, nil
		}
	}
	return Record{}, sql.ErrNoRows
}

func seedAIRefs(repo *recordRepositoryFake) {
	repo.items["adapter-1"] = Record{ID: "adapter-1", Kind: "adapters", Name: "适配器一", Detail: `{"adapterType":"Onebot11","config":{}}`, Enabled: true}
	repo.items["provider-1"] = Record{ID: "provider-1", Kind: "ai-providers", Name: "供应商一", Detail: `{"provider":"openai","baseUrl":"https://api.openai.com/v1"}`, Enabled: true}
	repo.items["provider-2"] = Record{ID: "provider-2", Kind: "ai-providers", Name: "供应商二", Detail: `{}`, Enabled: true}
	repo.items["model-1"] = Record{ID: "model-1", Kind: "ai-models", Name: "通用模型", Detail: `{"providerId":"provider-1","model":"gpt-4o-mini"}`, Enabled: true}
	repo.items["model-2"] = Record{ID: "model-2", Kind: "ai-models", Name: "备用模型", Detail: `{"providerId":"provider-2","model":"gpt-4o"}`, Enabled: true}
	repo.items["skill-1"] = Record{ID: "skill-1", Kind: "ai-skills", Name: "服务器状态", Detail: `{}`, Enabled: true}
	repo.items["skill-2"] = Record{ID: "skill-2", Kind: "ai-skills", Name: "玩家查询", Detail: `{}`, Enabled: true}
}

func aiChatRecord(name string, cfg aiChatConfig) Record {
	detail, _ := json.Marshal(cfg)
	return Record{Kind: "ai-chats", Name: name, Detail: string(detail), Enabled: true}
}

func decodeAIChatDetail(t *testing.T, detail string) aiChatConfig {
	t.Helper()
	var cfg aiChatConfig
	if err := json.Unmarshal([]byte(detail), &cfg); err != nil {
		t.Fatalf("detail %q is not valid JSON: %v", detail, err)
	}
	return cfg
}

func validAIChatConfig() aiChatConfig {
	temperature, topP := 0.5, 0.9
	return aiChatConfig{
		AdapterID:        "adapter-1",
		PeerType:         "group",
		PeerID:           "10001",
		ModelID:          "model-1",
		SystemPrompt:     "本群是测试群。",
		SystemPromptMode: aiPromptOverride,
		Skills:           []string{"skill-1", "skill-1", "skill-2"},
		MessagePrefix:    "  ai ",
		Temperature:      &temperature,
		TopP:             &topP,
	}
}

func TestAIChatCreateNormalizesAndUpdateKeepsOverrides(t *testing.T) {
	repo := newRecordRepositoryFake()
	seedAIRefs(repo)
	service := NewRecords(repo)
	ctx := context.Background()
	created, err := service.Create(ctx, aiChatRecord("  测试群配置  ", validAIChatConfig()))
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "测试群配置" {
		t.Fatalf("name = %q, want trimmed name", created.Name)
	}
	stored := decodeAIChatDetail(t, repo.items[created.ID].Detail)
	if stored.MessagePrefix != "ai" {
		t.Fatalf("messagePrefix = %q, want trimmed prefix", stored.MessagePrefix)
	}
	if len(stored.Skills) != 2 || stored.Skills[0] != "skill-1" || stored.Skills[1] != "skill-2" {
		t.Fatalf("skills = %v, want deduplicated order [skill-1 skill-2]", stored.Skills)
	}
	if stored.Temperature == nil || *stored.Temperature != 0.5 || stored.TopP == nil || *stored.TopP != 0.9 {
		t.Fatalf("overrides lost: %s", repo.items[created.ID].Detail)
	}
	if stored.TopK != nil || stored.PresencePenalty != nil || stored.FrequencyPenalty != nil {
		t.Fatalf("unset overrides should stay absent: %s", repo.items[created.ID].Detail)
	}

	cfg := validAIChatConfig()
	cfg.SystemPromptMode = ""
	cfg.Temperature = nil
	cfg.TopP = nil
	topK := 20.0
	cfg.TopK = &topK
	update := aiChatRecord("测试群配置", cfg)
	update.ID = created.ID
	if _, err := service.Update(ctx, update); err != nil {
		t.Fatal(err)
	}
	saved := decodeAIChatDetail(t, repo.items[created.ID].Detail)
	if saved.SystemPromptMode != aiPromptAppend {
		t.Fatalf("empty mode = %q, want default append", saved.SystemPromptMode)
	}
	if saved.Temperature != nil || saved.TopP != nil {
		t.Fatalf("removed overrides persisted: %s", repo.items[created.ID].Detail)
	}
	if saved.TopK == nil || *saved.TopK != 20 {
		t.Fatalf("topK override missing: %s", repo.items[created.ID].Detail)
	}

	moved := aiChatRecord("测试群配置", cfg)
	moved.ID = created.ID
	movedCfg := validAIChatConfig()
	movedCfg.PeerID = "20002"
	movedDetail, _ := json.Marshal(movedCfg)
	moved.Detail = string(movedDetail)
	_, err = service.Update(ctx, moved)
	requireValidation(t, err, "不能修改配置所属的群聊")
}

func TestAIChatValidation(t *testing.T) {
	mutate := func(fn func(*aiChatConfig)) Record {
		cfg := validAIChatConfig()
		fn(&cfg)
		return aiChatRecord("测试群配置", cfg)
	}
	manySkills := make([]string, 51)
	for i := range manySkills {
		manySkills[i] = "skill-" + strings.Repeat("x", i%3) + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	cases := []struct {
		name    string
		record  Record
		message string
	}{
		{"missing name", aiChatRecord("", validAIChatConfig()), "请填写配置名称"},
		{"long name", aiChatRecord(strings.Repeat("群", 81), validAIChatConfig()), "配置名称不能超过 80 个字符"},
		{"invalid detail", Record{Kind: "ai-chats", Name: "测试群配置", Detail: "{"}, "AI 对话配置格式无效"},
		{"missing adapter", mutate(func(c *aiChatConfig) { c.AdapterID = "  " }), "适配器标识无效"},
		{"unknown adapter", mutate(func(c *aiChatConfig) { c.AdapterID = "missing" }), "所选适配器不存在"},
		{"invalid peer type", mutate(func(c *aiChatConfig) { c.PeerType = "private" }), "会话类型无效"},
		{"missing peer", mutate(func(c *aiChatConfig) { c.PeerID = "" }), "群聊标识无效"},
		{"long peer", mutate(func(c *aiChatConfig) { c.PeerID = strings.Repeat("9", 129) }), "群聊标识无效"},
		{"missing model", mutate(func(c *aiChatConfig) { c.ModelID = "" }), "请选择模型"},
		{"long model id", mutate(func(c *aiChatConfig) { c.ModelID = strings.Repeat("m", 121) }), "模型标识无效"},
		{"unknown model", mutate(func(c *aiChatConfig) { c.ModelID = "missing" }), "所选模型不存在"},
		{"invalid prompt mode", mutate(func(c *aiChatConfig) { c.SystemPromptMode = "replace" }), "系统提示词模式无效"},
		{"long system prompt", mutate(func(c *aiChatConfig) { c.SystemPrompt = strings.Repeat("a", 32001) }), "系统提示词不能超过 32000 个字符"},
		{"too many skills", mutate(func(c *aiChatConfig) { c.Skills = manySkills }), "最多启用 50 个 Skill"},
		{"blank skill id", mutate(func(c *aiChatConfig) { c.Skills = []string{" "} }), "Skill 标识无效"},
		{"unknown skill", mutate(func(c *aiChatConfig) { c.Skills = []string{"missing"} }), "所选 Skill 不存在"},
		{"long prefix", mutate(func(c *aiChatConfig) { c.MessagePrefix = strings.Repeat("a", 31) }), "消息前缀不能超过 30 个字符"},
		{"prefix whitespace", mutate(func(c *aiChatConfig) { c.MessagePrefix = "a b" }), "消息前缀不能包含空白或控制字符"},
		{"context rounds below unlimited", mutate(func(c *aiChatConfig) { v := -2; c.MaxContextRounds = &v }), "最大上下文轮数需为 -1（无上限）或 0 到 100 之间的整数"},
		{"context rounds too large", mutate(func(c *aiChatConfig) { v := 101; c.MaxContextRounds = &v }), "最大上下文轮数需为 -1（无上限）或 0 到 100 之间的整数"},
		{"temperature out of range", mutate(func(c *aiChatConfig) { v := 2.5; c.Temperature = &v }), "温度需在 0 到 2 之间"},
		{"top p out of range", mutate(func(c *aiChatConfig) { v := 1.5; c.TopP = &v }), "Top P 需在 0 到 1 之间"},
		{"top k fractional", mutate(func(c *aiChatConfig) { v := 1.5; c.TopK = &v }), "Top K 需为 0 到 200 之间的整数"},
		{"top k out of range", mutate(func(c *aiChatConfig) { v := 201.0; c.TopK = &v }), "Top K 需为 0 到 200 之间的整数"},
		{"presence out of range", mutate(func(c *aiChatConfig) { v := -3.0; c.PresencePenalty = &v }), "出现惩罚需在 -2 到 2 之间"},
		{"frequency out of range", mutate(func(c *aiChatConfig) { v := 2.1; c.FrequencyPenalty = &v }), "频率惩罚需在 -2 到 2 之间"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRecordRepositoryFake()
			seedAIRefs(repo)
			service := NewRecords(repo)
			_, err := service.Create(context.Background(), tc.record)
			requireValidation(t, err, tc.message)
			if repo.saves != 0 {
				t.Fatal("invalid chat config reached persistence")
			}
		})
	}
}

func TestAIChatRejectsDuplicateGroupConfig(t *testing.T) {
	repo := newRecordRepositoryFake()
	seedAIRefs(repo)
	service := NewRecords(repo)
	ctx := context.Background()
	first, err := service.Create(ctx, aiChatRecord("群 A", validAIChatConfig()))
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Create(ctx, aiChatRecord("群 A 重复", validAIChatConfig()))
	requireValidation(t, err, "该群聊已存在 AI 对话配置")

	other := aiChatRecord("群 B", validAIChatConfig())
	otherCfg := validAIChatConfig()
	otherCfg.PeerID = "20002"
	otherDetail, _ := json.Marshal(otherCfg)
	other.Detail = string(otherDetail)
	if _, err := service.Create(ctx, other); err != nil {
		t.Fatalf("different group should be accepted: %v", err)
	}

	update := aiChatRecord("群 A 更新", validAIChatConfig())
	update.ID = first.ID
	if _, err := service.Update(ctx, update); err != nil {
		t.Fatalf("updating own config should not conflict with itself: %v", err)
	}
	channels := aiChatRecord("频道", validAIChatConfig())
	channelCfg := validAIChatConfig()
	channelCfg.PeerType = "channel"
	channelDetail, _ := json.Marshal(channelCfg)
	channels.Detail = string(channelDetail)
	if _, err := service.Create(ctx, channels); err != nil {
		t.Fatalf("channel config for the same peer id should be accepted: %v", err)
	}
}

func TestAIChatBlocksDeletingReferencedProviderModelAndSkill(t *testing.T) {
	repo := newRecordRepositoryFake()
	seedAIRefs(repo)
	service := NewRecords(repo)
	ctx := context.Background()
	chat, err := service.Create(ctx, aiChatRecord("群 A", validAIChatConfig()))
	if err != nil {
		t.Fatal(err)
	}
	err = service.Delete(ctx, "ai-providers", "provider-1")
	requireValidation(t, err, "该供应商下仍有模型，请先删除对应模型")
	err = service.Delete(ctx, "ai-models", "model-1")
	requireValidation(t, err, "该模型正被 AI 对话配置引用，请先在 AI 对话中更换模型")
	err = service.Delete(ctx, "ai-skills", "skill-1")
	requireValidation(t, err, "该 Skill 正被 AI 对话配置启用，请先在 AI 对话中停用该 Skill")
	if repo.deletes != 0 {
		t.Fatal("referenced records were deleted")
	}
	if err := service.Delete(ctx, "ai-models", "model-2"); err != nil {
		t.Fatalf("unreferenced model should be deletable: %v", err)
	}
	if err := service.Delete(ctx, "ai-providers", "provider-2"); err != nil {
		t.Fatalf("provider without models should be deletable: %v", err)
	}
	if err := service.Delete(ctx, "ai-chats", chat.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(ctx, "ai-models", "model-1"); err != nil {
		t.Fatalf("model should be deletable after chat config removal: %v", err)
	}
	if err := service.Delete(ctx, "ai-providers", "provider-1"); err != nil {
		t.Fatalf("provider should be deletable after its models are removed: %v", err)
	}
	if err := service.Delete(ctx, "ai-skills", "skill-1"); err != nil {
		t.Fatalf("skill should be deletable after chat config removal: %v", err)
	}
}

func TestAIChatCanonicalizesReferencedIDsAndProtectsCaseVariants(t *testing.T) {
	repo := newRecordRepositoryFake()
	seedAIRefs(repo)
	service := NewRecords(caseInsensitiveRecordRepo{repo})
	ctx := context.Background()
	cfg := validAIChatConfig()
	cfg.AdapterID = "ADAPTER-1"
	cfg.ModelID = "MODEL-1"
	cfg.Skills = []string{"SKILL-1", "skill-1", "skill-2"}
	created, err := service.Create(ctx, aiChatRecord("大小写引用", cfg))
	if err != nil {
		t.Fatal(err)
	}
	stored := decodeAIChatDetail(t, repo.items[created.ID].Detail)
	if stored.AdapterID != "adapter-1" || stored.ModelID != "model-1" {
		t.Fatalf("referenced IDs were not canonicalized: %s", repo.items[created.ID].Detail)
	}
	if len(stored.Skills) != 2 || stored.Skills[0] != "skill-1" || stored.Skills[1] != "skill-2" {
		t.Fatalf("canonicalized skills = %v, want deduplicated [skill-1 skill-2]", stored.Skills)
	}
	requireValidation(t, service.Delete(ctx, "ai-skills", "SKILL-1"), "该 Skill 正被 AI 对话配置启用，请先在 AI 对话中停用该 Skill")
	requireValidation(t, service.Delete(ctx, "ai-models", "MODEL-1"), "该模型正被 AI 对话配置引用，请先在 AI 对话中更换模型")
	requireValidation(t, service.Delete(ctx, "ai-providers", "PROVIDER-1"), "该供应商下仍有模型，请先删除对应模型")
}

func TestAIChatPeerIDLimitMatchesDiscovery(t *testing.T) {
	repo := newRecordRepositoryFake()
	seedAIRefs(repo)
	service := NewRecords(repo)
	ctx := context.Background()
	cfg := validAIChatConfig()
	cfg.PeerID = strings.Repeat("9", 128)
	if _, err := service.Create(ctx, aiChatRecord("最长群标识", cfg)); err != nil {
		t.Fatalf("128-byte peer ID should be accepted: %v", err)
	}
	cfg.PeerID = strings.Repeat("9", 129)
	_, err := service.Create(ctx, aiChatRecord("超长群标识", cfg))
	requireValidation(t, err, "群聊标识无效")
}

func TestConcurrentAIChatCreatesKeepGroupUnique(t *testing.T) {
	repo := newRecordRepositoryFake()
	seedAIRefs(repo)
	service := NewRecords(repo)
	ctx := context.Background()
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := service.Create(ctx, aiChatRecord("并发配置", validAIChatConfig()))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success, duplicated := 0, 0
	for err := range results {
		if err == nil {
			success++
			continue
		}
		if !strings.Contains(err.Error(), "该群聊已存在 AI 对话配置") {
			t.Fatalf("unexpected error: %v", err)
		}
		duplicated++
	}
	if success != 1 || duplicated != workers-1 {
		t.Fatalf("success=%d duplicated=%d, want 1 and %d", success, duplicated, workers-1)
	}
}

func TestConcurrentChatCreationAndReferenceDeletionNeverLeaveDanglingReference(t *testing.T) {
	for i := 0; i < 20; i++ {
		repo := newRecordRepositoryFake()
		seedAIRefs(repo)
		service := NewRecords(repo)
		ctx := context.Background()
		var wg sync.WaitGroup
		var createErr, deleteErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, createErr = service.Create(ctx, aiChatRecord("并发引用", validAIChatConfig()))
		}()
		go func() {
			defer wg.Done()
			deleteErr = service.Delete(ctx, "ai-models", "model-1")
		}()
		wg.Wait()
		if createErr == nil && deleteErr == nil {
			t.Fatalf("iteration %d: model deleted while chat creation succeeded", i)
		}
		if createErr == nil {
			if _, err := repo.Get(ctx, "ai-models", "model-1"); err != nil {
				t.Fatalf("iteration %d: saved chat references deleted model: %v", i, err)
			}
		}
	}
}

func TestAIChatContextRoundsModesAndDefault(t *testing.T) {
	repo := newRecordRepositoryFake()
	seedAIRefs(repo)
	service := NewRecords(repo)
	ctx := context.Background()

	// 缺省未配置时默认保留 10 轮。
	created, err := service.Create(ctx, aiChatRecord("测试群配置", validAIChatConfig()))
	if err != nil {
		t.Fatal(err)
	}
	saved := decodeAIChatDetail(t, repo.items[created.ID].Detail)
	if saved.MaxContextRounds == nil || *saved.MaxContextRounds != defaultAIContextRounds {
		t.Fatalf("maxContextRounds = %v, want default %d", saved.MaxContextRounds, defaultAIContextRounds)
	}

	for _, want := range []int{0, -1, 1, 25, 100} {
		rounds := want
		cfg := validAIChatConfig()
		cfg.MaxContextRounds = &rounds
		cfg.PeerID = "round-" + strconv.Itoa(want)
		rec, err := service.Create(ctx, aiChatRecord("群配置", cfg))
		if err != nil {
			t.Fatalf("rounds=%d create failed: %v", want, err)
		}
		got := decodeAIChatDetail(t, repo.items[rec.ID].Detail)
		if got.MaxContextRounds == nil || *got.MaxContextRounds != want {
			t.Fatalf("rounds = %v, want %d", got.MaxContextRounds, want)
		}
	}

	zero := 0
	updateCfg := validAIChatConfig()
	updateCfg.MaxContextRounds = &zero
	update := aiChatRecord("测试群配置", updateCfg)
	update.ID = created.ID
	if _, err := service.Update(ctx, update); err != nil {
		t.Fatal(err)
	}
	updated := decodeAIChatDetail(t, repo.items[created.ID].Detail)
	if updated.MaxContextRounds == nil || *updated.MaxContextRounds != 0 {
		t.Fatalf("updated maxContextRounds = %v, want 0", updated.MaxContextRounds)
	}
}
