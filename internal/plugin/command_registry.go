package plugin

import (
	"context"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
)

// PlayerRef is the minimal player information a plugin may read.
type PlayerRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
}

// PlayerAPI exposes read-only player data. Implementations are supplied by the
// application layer and are scoped to one server.
type PlayerAPI interface {
	Online(ctx context.Context, serverID string) ([]PlayerRef, error)
	Trigger(ctx context.Context, serverID, platformType, accountID string) (*PlayerRef, error)
}

// BindingAPI exposes read-only binding state.
type BindingAPI interface {
	IsBound(ctx context.Context, serverID, platformType, accountID string) (bool, error)
}

// QueryAPI exposes bounded, read-only server data. Implementations must never
// execute arbitrary commands and must return bounded results.
type QueryAPI interface {
	Query(ctx context.Context, serverID, key string) (any, error)
}

// PluginCommand is a command a plugin registered. Handler is only held while the
// plugin runtime is active and is never serialized.
type PluginCommand struct {
	PluginID   string
	ServerID   string
	ID         string
	Keyword    string
	Prefix     string
	Match      string
	Aliases    []string
	Permission string
	Handler    func(ctx context.Context, args []string) (any, error)
}

// PluginCommandMeta is the serializable description used by the command system
// to match a plugin command before it is invoked.
type PluginCommandMeta struct {
	PluginID   string   `json:"pluginId"`
	ServerID   string   `json:"serverId"`
	ID         string   `json:"id"`
	Keyword    string   `json:"keyword"`
	Prefix     string   `json:"prefix,omitempty"`
	Match      string   `json:"match"`
	Aliases    []string `json:"aliases,omitempty"`
	Permission string   `json:"permission"`
}

func (c PluginCommand) Meta() PluginCommandMeta {
	return PluginCommandMeta{PluginID: c.PluginID, ServerID: c.ServerID, ID: c.ID, Keyword: c.Keyword, Prefix: c.Prefix, Match: c.Match, Aliases: c.Aliases, Permission: c.Permission}
}

const maxPluginCommands = 32

// CommandRegistry keeps plugin commands per server so the command system can
// match and invoke them alongside database-owned commands.
type CommandRegistry struct {
	mu       sync.RWMutex
	commands map[string]*PluginCommand
}

func NewCommandRegistry() *CommandRegistry {
	return &CommandRegistry{commands: map[string]*PluginCommand{}}
}

func commandKey(pluginID, serverID, id string) string {
	return pluginID + "\x00" + serverID + "\x00" + id
}

func (r *CommandRegistry) Register(command PluginCommand) error {
	if command.PluginID == "" || command.ServerID == "" || command.ID == "" || command.Keyword == "" {
		return errors.New("plugin, server, command id and keyword are required")
	}
	if command.Match != "exact" && command.Match != "regex" {
		return errors.New("command match must be exact or regex")
	}
	if command.Permission == "" {
		command.Permission = "all"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	scopeCount := 0
	prefix := command.PluginID + "\x00" + command.ServerID + "\x00"
	for key := range r.commands {
		if strings.HasPrefix(key, prefix) {
			scopeCount++
		}
	}
	if scopeCount >= maxPluginCommands {
		return errors.New("plugin command limit exceeded")
	}
	if _, exists := r.commands[commandKey(command.PluginID, command.ServerID, command.ID)]; exists {
		return errors.New("plugin command already registered")
	}
	r.commands[commandKey(command.PluginID, command.ServerID, command.ID)] = &command
	return nil
}

func (r *CommandRegistry) UnregisterPluginServer(pluginID, serverID string) {
	prefix := pluginID + "\x00" + serverID + "\x00"
	r.mu.Lock()
	for key := range r.commands {
		if strings.HasPrefix(key, prefix) {
			delete(r.commands, key)
		}
	}
	r.mu.Unlock()
}

func (r *CommandRegistry) ListForServer(serverID string) []PluginCommandMeta {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PluginCommandMeta, 0)
	for _, command := range r.commands {
		if command.ServerID == serverID {
			out = append(out, command.Meta())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PluginID == out[j].PluginID {
			return out[i].ID < out[j].ID
		}
		return out[i].PluginID < out[j].PluginID
	})
	return out
}

func (r *CommandRegistry) Invoke(pluginID, serverID, id string, ctx context.Context, args []string) (any, error) {
	r.mu.RLock()
	command, ok := r.commands[commandKey(pluginID, serverID, id)]
	r.mu.RUnlock()
	if !ok {
		return nil, os.ErrNotExist
	}
	if command.Handler == nil {
		return nil, errors.New("plugin command handler unavailable")
	}
	return command.Handler(ctx, args)
}
