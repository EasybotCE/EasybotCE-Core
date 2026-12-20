package model

import "time"

type CommandAudit struct {
	ServerID   string    `json:"serverId,omitempty"`
	ID         string    `json:"id"`
	CommandID  string    `json:"commandId"`
	AdapterID  string    `json:"adapterId"`
	PeerType   string    `json:"peerType"`
	PeerID     string    `json:"peerId"`
	SenderID   string    `json:"senderId"`
	EventID    string    `json:"eventId"`
	State      string    `json:"state"`
	Reason     string    `json:"reason"`
	DurationMS int64     `json:"durationMs"`
	UpdatedAt  time.Time `json:"updatedAt"`
}
