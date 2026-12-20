package model

import (
	"strings"
	"time"
)

type BindingPolicy struct {
	MaxPlayers int    `json:"maxPlayersPerAccount"`
	Min        int    `json:"minPlayersPerAccount"`
	Max        int    `json:"maxPlayersLimit"`
	Require    bool   `json:"requireBinding"`
	Kick       string `json:"kickMessage"`
	Lifetime   int    `json:"lifetimeSeconds"`
	Attempts   int    `json:"maxAttempts"`
	Success    string `json:"success"`
	Expired    string `json:"expired"`
	Conflict   string `json:"conflict"`
	Limit      string `json:"limit"`
}

func Platform(p string) string {
	p = strings.ToLower(strings.TrimSpace(p))
	if p == "onebot11" {
		return "qq"
	}
	return p
}

type AccessEntry struct {
	Identity string     `json:"identity"`
	Allow    bool       `json:"allow"`
	Reason   string     `json:"reason"`
	Expires  *time.Time `json:"expiresAt"`
}
type Access struct {
	Whitelist bool          `json:"whitelist"`
	Entries   []AccessEntry `json:"entries"`
}

// NewBans excludes whitelist changes, previously active bans and expired entries.
func (a Access) NewBans(previous Access, now time.Time) Access {
	active := make(map[string]bool)
	for _, e := range previous.Entries {
		if !e.Allow && (e.Expires == nil || e.Expires.After(now)) {
			active[e.Identity] = true
		}
	}
	var added Access
	for _, e := range a.Entries {
		if !e.Allow && !active[e.Identity] && (e.Expires == nil || e.Expires.After(now)) {
			added.Entries = append(added.Entries, e)
		}
	}
	return added
}

func (a Access) Denied(uuid, name string, now time.Time) string {
	allowed := !a.Whitelist
	for _, e := range a.Entries {
		if e.Expires != nil && !e.Expires.After(now) {
			continue
		}
		if !strings.EqualFold(e.Identity, uuid) && !strings.EqualFold(e.Identity, "name:"+name) {
			continue
		}
		if !e.Allow {
			return "已被本服禁止进入。" + e.Reason
		}
		allowed = true
	}
	if !allowed {
		return "未加入本服白名单。"
	}
	return ""
}

type Observation struct {
	ServerID  string    `json:"serverId,omitempty"`
	AdapterID string    `json:"adapterId,omitempty"`
	PeerID    string    `json:"peerId,omitempty"`
	PeerType  string    `json:"peerType,omitempty"`
	Platform  string    `json:"platform,omitempty"`
	Identity  string    `json:"identity"`
	Name      string    `json:"name"`
	Joined    bool      `json:"joined"`
	Seen      time.Time `json:"seen"`
}

type Member struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Joined int64  `json:"joined"`
	Bot    bool   `json:"bot"`
}

// MembershipCheck identifies the bot in this group, not its application ID.
type MembershipCheck struct {
	// RuntimeID changes when a bot account is restarted or replaced.
	RuntimeID string
	Platform  string
	Self      string
	CanRemove bool
	Members   []Member
}
