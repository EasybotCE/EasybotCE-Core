package application

import (
	"context"

	"easybot/internal/rendering"
)

// RenderContextProvider supplies the server-scoped values a template may render.
// Every value is derived from an authenticated server scope; a template can never
// select or change the server identity itself.
type RenderContextProvider interface {
	ServerName(ctx context.Context, serverID string) (string, error)
	// AccountBinding resolves the player bound to one social account. bound is
	// false when the account has no binding on that server, which lets templates
	// distinguish an unbound user from a bound one.
	AccountBinding(ctx context.Context, serverID, platformType, accountID string) (playerUUID, playerName string, bound bool, err error)
	OnlinePlayers(ctx context.Context, serverID string) ([]rendering.Player, error)
}

// RenderContextStore is the narrow store surface the provider needs. Keeping it
// narrow lets tests substitute a fake without a database.
type RenderContextStore interface {
	ServerName(ctx context.Context, serverID string) (string, error)
	ServerPlayerBindingForAccount(ctx context.Context, serverID, platformType, accountID string) (playerUUID, playerName string, bound bool, err error)
}

// PlayerListProvider optionally supplies the online player list. A bridge that
// cannot answer must return an empty list rather than an error that blocks render.
type PlayerListProvider interface {
	OnlinePlayers(ctx context.Context, serverID string) ([]rendering.Player, error)
}

// StoreRenderContextProvider adapts the durable store, plus an optional player
// list source, into a RenderContextProvider.
type StoreRenderContextProvider struct {
	Store   RenderContextStore
	Players PlayerListProvider
}

func (p StoreRenderContextProvider) ServerName(ctx context.Context, serverID string) (string, error) {
	if p.Store == nil {
		return "", nil
	}
	return p.Store.ServerName(ctx, serverID)
}

func (p StoreRenderContextProvider) AccountBinding(ctx context.Context, serverID, platformType, accountID string) (playerUUID, playerName string, bound bool, err error) {
	if p.Store == nil {
		return "", "", false, nil
	}
	return p.Store.ServerPlayerBindingForAccount(ctx, serverID, platformType, accountID)
}

func (p StoreRenderContextProvider) OnlinePlayers(ctx context.Context, serverID string) ([]rendering.Player, error) {
	if p.Players == nil {
		return nil, nil
	}
	return p.Players.OnlinePlayers(ctx, serverID)
}
