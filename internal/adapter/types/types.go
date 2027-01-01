package types

import (
	"encoding/json"
	"time"
)

type State string

const (
	StateStopped      State = "stopped"
	StateStarting     State = "starting"
	StateConnected    State = "connected"
	StateReconnecting State = "reconnecting"
	StateStopping     State = "stopping"
	StateFailed       State = "failed"
)

type Status struct {
	Transport      string     `json:"transport,omitempty"`
	QueueError     string     `json:"queueError,omitempty"`
	DroppedEvents  uint64     `json:"droppedEvents"`
	State          State      `json:"state"`
	ConnectedAt    *time.Time `json:"connectedAt,omitempty"`
	LastReceivedAt *time.Time `json:"lastReceivedAt,omitempty"`
	LastError      string     `json:"lastError,omitempty"`
	LastErrorCode  string     `json:"lastErrorCode,omitempty"`
	ReconnectCount uint64     `json:"reconnectCount"`
	Received       uint64     `json:"received"`
	Sent           uint64     `json:"sent"`
	SelfID         string     `json:"selfId,omitempty"`
	Nickname       string     `json:"nickname,omitempty"`
	ConnectionID   string     `json:"connectionId,omitempty"`
}

type Event struct {
	// ServerID is resolved from the server-conversation association, never from
	// an untrusted platform payload. Simulations use the server route context.
	ServerID        string    `json:"serverId,omitempty"`
	OriginalContent string    `json:"originalContent,omitempty"`
	Mentioned       bool      `json:"mentioned,omitempty"`
	Platform        string    `json:"platform"`
	AdapterID       string    `json:"adapterId"`
	SenderRole      string    `json:"senderRole"`
	IsBot           bool      `json:"isBot"`
	ID              string    `json:"id"`
	Type            string    `json:"type"`
	SubType         string    `json:"subType,omitempty"`
	MetaEventType   string    `json:"metaEventType,omitempty"`
	NoticeType      string    `json:"noticeType,omitempty"`
	MessageID       string    `json:"messageId,omitempty"`
	MessageType     string    `json:"messageType,omitempty"`
	SelfID          string    `json:"selfId,omitempty"`
	PeerID          string    `json:"peerId,omitempty"`
	SenderID        string    `json:"senderId,omitempty"`
	SenderName      string    `json:"senderName,omitempty"`
	Content         string    `json:"content,omitempty"`
	Segments        []Segment `json:"segments,omitempty"`
	// 通知与请求事件的常用扩展字段（OneBot 11 notice/request）。
	OperatorID string          `json:"operatorId,omitempty"`
	TargetID   string          `json:"targetId,omitempty"`
	Comment    string          `json:"comment,omitempty"`
	Flag       string          `json:"flag,omitempty"`
	Duration   int             `json:"duration,omitempty"`
	FileName   string          `json:"fileName,omitempty"`
	FileSize   int64           `json:"fileSize,omitempty"`
	OccurredAt time.Time       `json:"occurredAt"`
	Raw        json.RawMessage `json:"raw,omitempty"`
}

type Segment struct {
	Type string            `json:"type"`
	Data map[string]string `json:"data,omitempty"`
}

type APIError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func (e *APIError) Error() string { return e.Message }
