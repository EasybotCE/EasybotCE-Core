package rendering

import "time"

// RenderContext is the deliberately small, server-scoped value exposed to a template.
// Template content cannot select or change ServerID; callers must construct it from an authenticated session.
type RenderContext struct {
	ServerID   string            `json:"serverId,omitempty"`
	ServerName string            `json:"serverName,omitempty"`
	UserID     string            `json:"userId,omitempty"`
	UserName   string            `json:"userName,omitempty"`
	PlayerName string            `json:"playerName,omitempty"`
	Bound      bool              `json:"bound"`
	Players    []Player          `json:"players,omitempty"`
	Values     map[string]string `json:"values,omitempty"`
	Now        time.Time         `json:"now"`
}
type Player struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
}

func (c RenderContext) Validate() error {
	if c.ServerID == "" {
		return ErrInvalidContext
	}
	return nil
}
