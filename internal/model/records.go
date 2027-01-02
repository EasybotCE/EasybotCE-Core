// Package model contains shared data contracts without infrastructure dependencies.
package model

import (
	"errors"
	"time"
)

// ErrDuplicateAIChat 表示同一群聊/频道已存在 AI 对话配置，由存储层唯一约束返回。
var ErrDuplicateAIChat = errors.New("duplicate AI chat conversation")

// RecordDependencyError identifies a record still used by another configuration.
type RecordDependencyError struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func (e *RecordDependencyError) Error() string {
	if e.Kind == "routes" {
		return "请先移除引用此服务器的路由 " + e.ID
	}
	return "请先从群组或频道的允许命令列表中移除此命令"
}

type Record struct {
	ServerID  string    `json:"serverId,omitempty"`
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	Detail    string    `json:"detail"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ManagedJobRecord stores a resumable local hosting task without coupling the
// storage package to the managedserver package.
type ManagedJobRecord struct {
	ID        string
	ServerID  string
	State     string
	Stage     string
	Progress  int
	Message   string
	Error     string
	Payload   string
	CreatedAt time.Time
	UpdatedAt time.Time
}

var Kinds = map[string]bool{
	"command-identities": true,
	"adapters":           true, "servers": true, "players": true, "social-accounts": true,
	"groups": true, "whitelist": true, "blacklist": true, "commands": true,
	"ai-providers": true, "ai-models": true, "ai-chats": true, "ai-skills": true, "image-templates": true, "plugins": true, "settings": true,
	"routes": true, "chat-images": true, "placeholders": true, "player-statistics": true, "skins": true,
}
