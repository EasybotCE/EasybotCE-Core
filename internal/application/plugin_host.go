package application

import (
	"context"
	"errors"

	"easybot/internal/plugin"
	"easybot/internal/rendering"
)

// PluginHostBackend wires the plugin guest APIs to application capabilities.
// Every call is scoped to the server the plugin runs under; the plugin cannot
// choose a different server.
type PluginHostBackend struct {
	Store   RenderContextStore
	Players PlayerListProvider
}

func (b PluginHostBackend) Player() plugin.PlayerAPI   { return pluginPlayerAPI{b} }
func (b PluginHostBackend) Binding() plugin.BindingAPI { return pluginBindingAPI{b} }
func (b PluginHostBackend) Query() plugin.QueryAPI     { return pluginQueryAPI{b} }

type pluginPlayerAPI struct{ backend PluginHostBackend }

func (a pluginPlayerAPI) Online(ctx context.Context, serverID string) ([]plugin.PlayerRef, error) {
	if a.backend.Players == nil {
		return []plugin.PlayerRef{}, nil
	}
	players, err := a.backend.Players.OnlinePlayers(ctx, serverID)
	if err != nil {
		return nil, err
	}
	out := make([]plugin.PlayerRef, 0, len(players))
	for _, player := range players {
		out = append(out, plugin.PlayerRef{ID: player.ID, Name: player.Name, Online: player.Online})
	}
	return out, nil
}

func (a pluginPlayerAPI) Trigger(ctx context.Context, serverID, platformType, accountID string) (*plugin.PlayerRef, error) {
	if a.backend.Store == nil {
		return nil, nil
	}
	playerUUID, playerName, bound, err := a.backend.Store.ServerPlayerBindingForAccount(ctx, serverID, platformType, accountID)
	if err != nil || !bound {
		return nil, err
	}
	return &plugin.PlayerRef{ID: playerUUID, Name: playerName, Online: true}, nil
}

type pluginBindingAPI struct{ backend PluginHostBackend }

func (a pluginBindingAPI) IsBound(ctx context.Context, serverID, platformType, accountID string) (bool, error) {
	if a.backend.Store == nil {
		return false, nil
	}
	_, _, bound, err := a.backend.Store.ServerPlayerBindingForAccount(ctx, serverID, platformType, accountID)
	return bound, err
}

// pluginQueryAPI exposes a small, read-only set of server facts. It never runs
// arbitrary commands; unknown keys are rejected so a plugin cannot probe for
// unintended data.
type pluginQueryAPI struct{ backend PluginHostBackend }

func (a pluginQueryAPI) Query(ctx context.Context, serverID, key string) (any, error) {
	switch key {
	case "serverName":
		if a.backend.Store == nil {
			return "", nil
		}
		return a.backend.Store.ServerName(ctx, serverID)
	case "onlineCount":
		if a.backend.Players == nil {
			return 0, nil
		}
		players, err := a.backend.Players.OnlinePlayers(ctx, serverID)
		if err != nil {
			return nil, err
		}
		return len(players), nil
	case "onlinePlayers":
		if a.backend.Players == nil {
			return []rendering.Player{}, nil
		}
		return a.backend.Players.OnlinePlayers(ctx, serverID)
	}
	return nil, errors.New("unsupported query key")
}
