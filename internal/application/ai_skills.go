package application

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	aiSkillSourceText = "text"
	aiSkillSourceMD   = "md"
	aiSkillSourceZip  = "zip"

	maxAISkillContentRunes = 200000
	maxAISkillNameRunes    = 80
	maxAISkillDescRunes    = 500
	maxAISkillFileRunes    = 255
)

// aiSkillConfig 是 ai-skills（Skill 配置）记录 detail 的规范结构。
// Source 标记内容来源（直接粘贴文本 / 上传 Markdown / 上传 zip 中提取），
// FileName 记录上传时的原始文件名，Content 保存实际用于对话的 Markdown 文本。
type aiSkillConfig struct {
	Description string `json:"description"`
	Content     string `json:"content"`
	Source      string `json:"source"`
	FileName    string `json:"fileName,omitempty"`
}

// applyAISkill 校验并规范化 ai-skills 记录。
func (s *Records) applyAISkill(item Record) (Record, error) {
	cfg, name, err := validateAISkill(item)
	if err != nil {
		return Record{}, err
	}
	detail, err := json.Marshal(cfg)
	if err != nil {
		return Record{}, &ValidationError{Message: "Skill 配置格式无效"}
	}
	item.Name = name
	item.Detail = string(detail)
	return item, nil
}

func validateAISkill(item Record) (aiSkillConfig, string, error) {
	var cfg aiSkillConfig
	name := strings.TrimSpace(item.Name)
	if name == "" {
		return cfg, "", &ValidationError{Message: "请填写 Skill 名称"}
	}
	if utf8.RuneCountInString(name) > maxAISkillNameRunes {
		return cfg, "", &ValidationError{Message: "Skill 名称不能超过 80 个字符"}
	}
	if strings.TrimSpace(item.Detail) == "" || json.Unmarshal([]byte(item.Detail), &cfg) != nil {
		return cfg, "", &ValidationError{Message: "Skill 配置格式无效"}
	}
	cfg.Description = strings.TrimSpace(cfg.Description)
	if utf8.RuneCountInString(cfg.Description) > maxAISkillDescRunes {
		return cfg, "", &ValidationError{Message: "Skill 描述不能超过 500 个字符"}
	}
	cfg.Source = strings.ToLower(strings.TrimSpace(cfg.Source))
	if cfg.Source == "" {
		cfg.Source = aiSkillSourceText
	}
	if cfg.Source != aiSkillSourceText && cfg.Source != aiSkillSourceMD && cfg.Source != aiSkillSourceZip {
		return cfg, "", &ValidationError{Message: "Skill 来源无效"}
	}
	cfg.FileName = strings.TrimSpace(cfg.FileName)
	if utf8.RuneCountInString(cfg.FileName) > maxAISkillFileRunes || strings.IndexFunc(cfg.FileName, unicode.IsControl) >= 0 {
		return cfg, "", &ValidationError{Message: "Skill 文件名无效"}
	}
	cfg.Content = strings.ReplaceAll(cfg.Content, "\r\n", "\n")
	cfg.Content = strings.ReplaceAll(cfg.Content, "\r", "\n")
	if strings.TrimSpace(cfg.Content) == "" {
		return cfg, "", &ValidationError{Message: "请填写 Skill 内容"}
	}
	if utf8.RuneCountInString(cfg.Content) > maxAISkillContentRunes {
		return cfg, "", &ValidationError{Message: "Skill 内容不能超过 200000 个字符"}
	}
	return cfg, name, nil
}
