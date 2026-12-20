package application

import (
	"context"

	"easybot/internal/rendering"
)

// SnapshotPlayerList supplies the online player list from a bridge snapshot.
// It is deliberately forgiving: a bridge that is offline, a snapshot whose player
// list is unavailable, or an unrecognized payload shape all resolve to an empty
// list so template rendering never fails because of player data.
type SnapshotPlayerList struct {
	Snapshots *BridgeSnapshots
}

func (p SnapshotPlayerList) OnlinePlayers(ctx context.Context, serverID string) ([]rendering.Player, error) {
	if p.Snapshots == nil || serverID == "" {
		return nil, nil
	}
	snapshot, err := p.Snapshots.Read(ctx, serverID, false)
	if err != nil || snapshot.Players.State != "ready" {
		return nil, nil
	}
	players := make([]rendering.Player, 0, len(snapshot.Players.Items))
	for _, item := range snapshot.Players.Items {
		name := snapshotPlayerName(item)
		if name == "" {
			continue
		}
		players = append(players, rendering.Player{ID: name, Name: name, Online: true})
	}
	return players, nil
}

// snapshotPlayerName accepts the shapes a player list entry can take: a bare
// name, or a map carrying one of the name fields bridge implementations use.
func snapshotPlayerName(item any) string {
	switch typed := item.(type) {
	case string:
		return typed
	case map[string]any:
		for _, key := range []string{"player_name", "playerName", "PlayerName", "name", "Name"} {
			if value, ok := typed[key].(string); ok && value != "" {
				return value
			}
		}
	}
	return ""
}
