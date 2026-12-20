package model

import (
	"errors"
	"time"
)

var (
	ErrCrossPlatformConfirmationRequired = errors.New("cross-platform binding requires confirmation from an existing linked account")
	ErrBindingLimit                      = errors.New("social account has reached the player binding limit")
	ErrChallengeInvalid                  = errors.New("binding challenge is invalid or expired")
	ErrBindingConflict                   = errors.New("account is already bound")
	ErrBindingNotFound                   = errors.New("binding not found")
)

// 每个平台账号可绑定的游戏玩家数量上限。Default 用于尚未保存过设置的实例。
const (
	DefaultMaxPlayersPerAccount = 2
	MinPlayersPerAccount        = 1
	MaxPlayersPerAccount        = 32
)

// ClampPlayersPerAccount 把任意输入收敛到允许区间，返回规范值。
func ClampPlayersPerAccount(value int) int {
	if value < MinPlayersPerAccount {
		return DefaultMaxPlayersPerAccount
	}
	if value > MaxPlayersPerAccount {
		return MaxPlayersPerAccount
	}
	return value
}

type Binding struct {
	ID           string    `json:"id"`
	PlayerUUID   string    `json:"playerUuid"`
	PlayerName   string    `json:"playerName,omitempty"`
	ServerID     string    `json:"serverId,omitempty"`
	PlatformType string    `json:"platformType"`
	AccountID    string    `json:"accountId"`
	DisplayName  string    `json:"displayName,omitempty"`
	BoundAt      time.Time `json:"boundAt"`
}

type BindingChallenge struct {
	Code       string    `json:"code"`
	PlayerUUID string    `json:"playerUuid"`
	PlayerName string    `json:"playerName,omitempty"`
	ServerID   string    `json:"serverId,omitempty"`
	GroupID    string    `json:"groupId,omitempty"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

type BindingPlayerJoin struct {
	PlayerUUID     string
	PlayerName     string
	ServerID       string
	RequireBinding bool
	KickMessage    string
}
type BindingJoinResult struct {
	Kick        bool
	KickMessage string
	Challenge   *BindingChallenge
}
type BindingGroupMessage struct {
	ServerID     string `json:"serverId,omitempty"`
	AdapterID    string `json:"adapterId,omitempty"`
	PeerType     string `json:"peerType,omitempty"`
	PeerID       string `json:"peerId,omitempty"`
	PlatformType string
	AccountID    string
	DisplayName  string
	GroupID      string
	Text         string
}
type BindingMessageResult struct {
	Handled bool
	Message string
	Binding *Binding
}
