package model

import (
	"time"
)

// SocialGroup is a conversation discovered by an adapter. The adapter side keeps
// discovery and basic profile only; enablement, command switches and allow lists
// live on ServerSocialGroup so that one server never changes another's state.
type SocialGroup struct {
	ServerIDs []string  `json:"serverIds"`
	AdapterID string    `json:"adapterId"`
	PeerType  string    `json:"peerType"`
	PeerID    string    `json:"peerId"`
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ServerSocialGroup is one server’s independent configuration for a platform conversation.
type ServerSocialGroup struct {
	AdapterID       string   `json:"adapterId"`
	PeerType        string   `json:"peerType"`
	PeerID          string   `json:"peerId"`
	Name            string   `json:"name"`
	Linked          bool     `json:"linked"`
	Enabled         bool     `json:"enabled"`
	CommandsEnabled bool     `json:"commandsEnabled"`
	AllowedCommands []string `json:"allowedCommands"`
}
