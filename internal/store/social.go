package store

import (
	"context"
	"easybot/internal/model"
	"encoding/json"
	"fmt"
	"time"
)

func (s *Store) SocialGroups(ctx context.Context, adapterID string) ([]model.SocialGroup, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT adapter_id,peer_type,peer_id,name,updated_at FROM social_groups WHERE adapter_id=? ORDER BY peer_type,peer_id`), adapterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []model.SocialGroup{}
	for rows.Next() {
		var g model.SocialGroup
		if err := rows.Scan(&g.AdapterID, &g.PeerType, &g.PeerID, &g.Name, &g.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, g)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range items {
		items[i].ServerIDs, err = s.serverIDsForConversation(ctx, items[i].AdapterID, items[i].PeerType, items[i].PeerID)
		if err != nil {
			return nil, err
		}
	}
	return items, nil
}

func (s *Store) commandReferences(ctx context.Context, id string) ([]model.SocialGroup, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT sg.adapter_id,sg.peer_type,sg.peer_id,COALESCE(NULLIF(g.name,''),sg.peer_id),sg.allowed_commands FROM server_social_groups sg JOIN records command ON command.id=? AND command.kind='commands' AND command.server_id=sg.server_id LEFT JOIN social_groups g ON g.adapter_id=sg.adapter_id AND g.peer_type=sg.peer_type AND g.peer_id=sg.peer_id WHERE sg.allowed_commands IS NOT NULL ORDER BY sg.adapter_id,sg.peer_type,sg.peer_id`), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []model.SocialGroup{}
	for rows.Next() {
		var g model.SocialGroup
		var raw string
		if err := rows.Scan(&g.AdapterID, &g.PeerType, &g.PeerID, &g.Name, &raw); err != nil {
			return nil, err
		}
		var allowed []string
		if err := json.Unmarshal([]byte(raw), &allowed); err != nil {
			return nil, err
		}
		for _, commandID := range allowed {
			if commandID == id {
				groups = append(groups, g)
				break
			}
		}
	}
	return groups, rows.Err()
}

func (s *Store) SocialGroup(ctx context.Context, adapterID, peerType, peerID string) (model.SocialGroup, error) {
	var g model.SocialGroup
	err := s.db.QueryRowContext(ctx, s.query(`SELECT adapter_id,peer_type,peer_id,name,updated_at FROM social_groups WHERE adapter_id=? AND peer_type=? AND peer_id=?`), adapterID, peerType, peerID).Scan(&g.AdapterID, &g.PeerType, &g.PeerID, &g.Name, &g.UpdatedAt)
	if err != nil {
		return g, err
	}
	g.ServerIDs, err = s.serverIDsForConversation(ctx, adapterID, peerType, peerID)
	return g, err
}

// ObserveSocialGroup records a discovered conversation. Adapter-side state is
// discovery only; it never carries enablement or command preferences.
func (s *Store) ObserveSocialGroup(ctx context.Context, g model.SocialGroup) error {
	if len(g.AdapterID) > 36 || len(g.PeerID) > 128 || g.PeerID == "" || len(g.Name) > 255 || (g.PeerType != "group" && g.PeerType != "channel") {
		return fmt.Errorf("invalid observed conversation")
	}
	query := `INSERT INTO social_groups(adapter_id,peer_type,peer_id,name,updated_at) SELECT ?,?,?,?,? FROM records WHERE id=? AND kind='adapters' ON CONFLICT(adapter_id,peer_type,peer_id) DO NOTHING`
	if s.dialect == "mysql" {
		query = `INSERT IGNORE INTO social_groups(adapter_id,peer_type,peer_id,name,updated_at) SELECT ?,?,?,?,? FROM records WHERE id=? AND kind='adapters'`
	}
	_, err := s.db.ExecContext(ctx, s.query(query), g.AdapterID, g.PeerType, g.PeerID, g.Name, time.Now().UTC(), g.AdapterID)
	return err
}
