package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func decodeAISkillDetail(t *testing.T, detail string) aiSkillConfig {
	t.Helper()
	var cfg aiSkillConfig
	if err := json.Unmarshal([]byte(detail), &cfg); err != nil {
		t.Fatalf("detail %q is not valid JSON: %v", detail, err)
	}
	return cfg
}

func TestAISkillCreateAndUpdateNormalizeContent(t *testing.T) {
	repo := newRecordRepositoryFake()
	service := NewRecords(repo)
	ctx := context.Background()

	created, err := service.Create(ctx, Record{
		Kind:    "ai-skills",
		Name:    "  服务器状态  ",
		Detail:  `{"description":"  查询服务器在线状态的方法  ","content":"# 状态\r\n\r\n先查询在线人数。\r\n","source":"md","fileName":" skill.md "}`,
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "服务器状态" {
		t.Fatalf("name = %q, want trimmed name", created.Name)
	}
	stored := decodeAISkillDetail(t, repo.items[created.ID].Detail)
	if stored.Source != "md" || stored.FileName != "skill.md" {
		t.Fatalf("source/fileName = %q/%q, want md/skill.md", stored.Source, stored.FileName)
	}
	if stored.Description != "查询服务器在线状态的方法" {
		t.Fatalf("description = %q, want trimmed", stored.Description)
	}
	if stored.Content != "# 状态\n\n先查询在线人数。\n" {
		t.Fatalf("content = %q, want normalized line endings", stored.Content)
	}

	update := Record{
		ID:      created.ID,
		Kind:    "ai-skills",
		Name:    "服务器状态",
		Detail:  `{"content":"  直接粘贴的文本  "}`,
		Enabled: false,
	}
	updated, err := service.Update(ctx, update)
	if err != nil {
		t.Fatal(err)
	}
	saved := decodeAISkillDetail(t, repo.items[updated.ID].Detail)
	if saved.Source != "text" || saved.FileName != "" {
		t.Fatalf("source/fileName = %q/%q, want text/empty", saved.Source, saved.FileName)
	}
	if saved.Content != "  直接粘贴的文本  " {
		t.Fatalf("content = %q, want preserved", saved.Content)
	}
	if updated.Enabled {
		t.Fatal("update should keep disabled state")
	}
}

func TestAISkillValidationRejectsInvalidInput(t *testing.T) {
	repo := newRecordRepositoryFake()
	service := NewRecords(repo)
	ctx := context.Background()
	cases := []struct {
		name    string
		item    Record
		message string
	}{
		{
			name:    "missing name",
			item:    Record{Kind: "ai-skills", Name: "  ", Detail: `{"content":"内容"}`},
			message: "请填写 Skill 名称",
		},
		{
			name:    "invalid detail",
			item:    Record{Kind: "ai-skills", Name: "坏配置", Detail: `{`},
			message: "Skill 配置格式无效",
		},
		{
			name:    "missing content",
			item:    Record{Kind: "ai-skills", Name: "空内容", Detail: `{"content":"  \n  ","source":"text"}`},
			message: "请填写 Skill 内容",
		},
		{
			name:    "invalid source",
			item:    Record{Kind: "ai-skills", Name: "来源错误", Detail: `{"content":"内容","source":"docx"}`},
			message: "Skill 来源无效",
		},
		{
			name:    "invalid fileName",
			item:    Record{Kind: "ai-skills", Name: "文件名错误", Detail: `{"content":"内容","source":"zip","fileName":"bad\nname.zip"}`},
			message: "Skill 文件名无效",
		},
		{
			name:    "description too long",
			item:    Record{Kind: "ai-skills", Name: "描述过长", Detail: `{"description":"` + strings.Repeat("描", 501) + `","content":"内容"}`},
			message: "Skill 描述不能超过 500 个字符",
		},
		{
			name:    "content too long",
			item:    Record{Kind: "ai-skills", Name: "内容过长", Detail: `{"content":"` + strings.Repeat("字", 200001) + `"}`},
			message: "Skill 内容不能超过 200000 个字符",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := service.Create(ctx, tc.item)
			if err == nil || err.Error() != tc.message {
				t.Fatalf("err = %v, want %q", err, tc.message)
			}
		})
	}
}
