package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"easybot/internal/model"
)

// ServerBindingSettings returns one server's binding limit. A missing row means
// the server has not customised the policy and uses the product default.
func (s *Store) ServerBindingSettings(ctx context.Context, serverID string) (int, error) {
	if _, err := s.Get(ctx, "servers", serverID); err != nil {
		return 0, err
	}
	var value int
	err := s.db.QueryRowContext(ctx, s.query(`SELECT max_players_per_account FROM server_binding_settings WHERE server_id=?`), serverID).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DefaultMaxPlayersPerAccount, nil
	}
	if err != nil {
		return 0, err
	}
	return model.ClampPlayersPerAccount(value), nil
}

func (s *Store) SetServerBindingSettings(ctx context.Context, serverID string, value int) (int, error) {
	if _, err := s.Get(ctx, "servers", serverID); err != nil {
		return 0, err
	}
	value = model.ClampPlayersPerAccount(value)
	now := time.Now().UTC()
	statement := `INSERT INTO server_binding_settings(server_id,max_players_per_account,updated_at) VALUES(?,?,?) ON CONFLICT(server_id) DO UPDATE SET max_players_per_account=excluded.max_players_per_account,updated_at=excluded.updated_at`
	if s.dialect == "mysql" {
		statement = `INSERT INTO server_binding_settings(server_id,max_players_per_account,updated_at) VALUES(?,?,?) ON DUPLICATE KEY UPDATE max_players_per_account=VALUES(max_players_per_account),updated_at=VALUES(updated_at)`
	}
	if _, err := s.db.ExecContext(ctx, s.query(statement), serverID, value, now); err != nil {
		return 0, err
	}
	return value, nil
}

// ServerSocialGroup returns one server's independent conversation settings.
func (s *Store) ServerSocialGroup(ctx context.Context, serverID, adapterID, peerType, peerID string) (model.ServerSocialGroup, error) {
	var g model.ServerSocialGroup
	var allowed sql.NullString
	err := s.db.QueryRowContext(ctx, s.query(`SELECT sg.adapter_id,sg.peer_type,sg.peer_id,COALESCE(g.name,''),sg.enabled,sg.commands_enabled,sg.allowed_commands FROM server_social_groups sg LEFT JOIN social_groups g ON g.adapter_id=sg.adapter_id AND g.peer_type=sg.peer_type AND g.peer_id=sg.peer_id WHERE sg.server_id=? AND sg.adapter_id=? AND sg.peer_type=? AND sg.peer_id=?`), serverID, adapterID, peerType, peerID).
		Scan(&g.AdapterID, &g.PeerType, &g.PeerID, &g.Name, &g.Enabled, &g.CommandsEnabled, &allowed)
	if err != nil {
		return g, err
	}
	g.Linked = true
	if allowed.Valid {
		if err = json.Unmarshal([]byte(allowed.String), &g.AllowedCommands); err != nil {
			return g, err
		}
	}
	if g.AllowedCommands == nil {
		g.AllowedCommands = []string{}
	}
	return g, nil
}

// ServerGroupDirectory lists every discovered conversation, including those not
// yet linked to the server. The UI can therefore configure without global state.
func (s *Store) ServerGroupDirectory(ctx context.Context, serverID string) ([]model.ServerSocialGroup, error) {
	if _, err := s.Get(ctx, "servers", serverID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT g.adapter_id,g.peer_type,g.peer_id,g.name,sg.server_id,sg.enabled,sg.commands_enabled,sg.allowed_commands FROM social_groups g LEFT JOIN server_social_groups sg ON sg.adapter_id=g.adapter_id AND sg.peer_type=g.peer_type AND sg.peer_id=g.peer_id AND sg.server_id=? UNION ALL SELECT adapter_id,peer_type,peer_id,peer_id,server_id,enabled,commands_enabled,allowed_commands FROM server_social_groups WHERE server_id=? AND peer_type='private' ORDER BY 1,2,4,3`), serverID, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []model.ServerSocialGroup{}
	for rows.Next() {
		var g model.ServerSocialGroup
		var linked sql.NullString
		var allowed sql.NullString
		var enabled, commands sql.NullBool
		if err := rows.Scan(&g.AdapterID, &g.PeerType, &g.PeerID, &g.Name, &linked, &enabled, &commands, &allowed); err != nil {
			return nil, err
		}
		g.Linked = linked.Valid
		g.Enabled = enabled.Valid && enabled.Bool
		g.CommandsEnabled = commands.Valid && commands.Bool
		g.AllowedCommands = []string{}
		if allowed.Valid && allowed.String != "" {
			if err := json.Unmarshal([]byte(allowed.String), &g.AllowedCommands); err != nil {
				return nil, err
			}
		}
		items = append(items, g)
	}
	return items, rows.Err()
}

// SetServerSocialGroup creates or removes a server/conversation association.
// A conversation may be linked to multiple servers; each server stores an
// independent policy, selected by the authenticated server ID on each event.
func (s *Store) SetServerSocialGroup(ctx context.Context, serverID string, g model.ServerSocialGroup) error {
	if _, err := s.Get(ctx, "servers", serverID); err != nil {
		return err
	}
	if _, err := s.Get(ctx, "adapters", g.AdapterID); err != nil {
		return err
	}
	if (g.PeerType != "group" && g.PeerType != "channel" && g.PeerType != "private") || strings.TrimSpace(g.PeerID) == "" || len(g.PeerID) > 128 || len(g.AllowedCommands) > 1000 {
		return errors.New("会话类型、ID 或命令范围无效")
	}
	if g.Linked && g.PeerType != "private" {
		if _, err := s.SocialGroup(ctx, g.AdapterID, g.PeerType, g.PeerID); err != nil {
			return err
		}
	}
	if g.Linked {
		old, oldErr := s.ServerSocialGroup(ctx, serverID, g.AdapterID, g.PeerType, g.PeerID)
		if oldErr != nil && !errors.Is(oldErr, sql.ErrNoRows) {
			return oldErr
		}
		for _, id := range g.AllowedCommands {
			command, err := s.Get(ctx, "commands", id)
			if err == nil && command.ServerID == serverID {
				continue
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			// An existing orphan must not prevent disabling its conversation.
			if (!g.Enabled || !g.CommandsEnabled) && slices.Contains(old.AllowedCommands, id) {
				continue
			}
			return errors.New("允许的命令必须属于当前服务器")
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !g.Linked {
		if _, err = tx.ExecContext(ctx, s.query(`DELETE FROM server_social_groups WHERE server_id=? AND adapter_id=? AND peer_type=? AND peer_id=?`), serverID, g.AdapterID, g.PeerType, g.PeerID); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		s.configRevision.Add(1)
		return nil
	}
	if g.AllowedCommands == nil {
		g.AllowedCommands = []string{}
	}
	allowed, err := json.Marshal(g.AllowedCommands)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	result, err := tx.ExecContext(ctx, s.query(`UPDATE server_social_groups SET enabled=?,commands_enabled=?,allowed_commands=?,updated_at=? WHERE server_id=? AND adapter_id=? AND peer_type=? AND peer_id=?`), g.Enabled, g.CommandsEnabled, string(allowed), now, serverID, g.AdapterID, g.PeerType, g.PeerID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		var exists int
		if err = tx.QueryRowContext(ctx, s.query(`SELECT COUNT(*) FROM server_social_groups WHERE server_id=? AND adapter_id=? AND peer_type=? AND peer_id=?`), serverID, g.AdapterID, g.PeerType, g.PeerID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			_, err = tx.ExecContext(ctx, s.query(`INSERT INTO server_social_groups(server_id,adapter_id,peer_type,peer_id,enabled,commands_enabled,allowed_commands,updated_at) VALUES(?,?,?,?,?,?,?,?)`), serverID, g.AdapterID, g.PeerType, g.PeerID, g.Enabled, g.CommandsEnabled, string(allowed), now)
			if err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.configRevision.Add(1)
	return nil
}

// ServerConversationPolicy distinguishes an unassociated discovery row from a
// conversation that has server links but none currently enabled.
func (s *Store) ServerConversationPolicy(ctx context.Context, adapterID, peerType, peerID string) (linked, enabled bool, err error) {
	var links, active int
	err = s.db.QueryRowContext(ctx, s.query(`SELECT COUNT(*),COALESCE(SUM(CASE WHEN enabled=TRUE THEN 1 ELSE 0 END),0) FROM server_social_groups WHERE adapter_id=? AND peer_type=? AND peer_id=?`), adapterID, peerType, peerID).Scan(&links, &active)
	return links > 0, active > 0, err
}

// SetServerPrivateAccount links a user-initiated private conversation.
func (s *Store) SetServerPrivateAccount(ctx context.Context, serverID, adapterID, accountID string, enabled bool) error {
	g := model.ServerSocialGroup{AdapterID: adapterID, PeerType: "private", PeerID: accountID, Linked: true, Enabled: enabled, CommandsEnabled: enabled}
	return s.SetServerSocialGroup(ctx, serverID, g)
}

func (s *Store) ServerHasConversation(ctx context.Context, serverID, adapterID, peerType, peerID string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, s.query(`SELECT COUNT(*) FROM server_social_groups WHERE server_id=? AND adapter_id=? AND peer_type=? AND peer_id=?`), serverID, adapterID, peerType, peerID).Scan(&count)
	return count > 0, err
}

// ServerIDsForConversation returns every enabled server association for a social session.
// A shared group is intentionally evaluated once in each server scope.
func (s *Store) ServerIDsForConversation(ctx context.Context, adapterID, peerType, peerID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT sg.server_id FROM server_social_groups sg JOIN records r ON r.id=sg.server_id AND r.kind='servers' AND r.enabled=TRUE WHERE sg.adapter_id=? AND sg.peer_type=? AND sg.peer_id=? AND sg.enabled=TRUE AND sg.commands_enabled=TRUE ORDER BY sg.server_id`), adapterID, peerType, peerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		items = append(items, id)
	}
	return items, rows.Err()
}

func (s *Store) ServerForConversation(ctx context.Context, adapterID, peerType, peerID string) (string, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT sg.server_id FROM server_social_groups sg JOIN records r ON r.id=sg.server_id AND r.kind='servers' AND r.enabled=TRUE WHERE sg.adapter_id=? AND sg.peer_type=? AND sg.peer_id=? AND sg.enabled=TRUE AND sg.commands_enabled=TRUE ORDER BY sg.server_id LIMIT 2`), adapterID, peerType, peerID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var serverID string
	if rows.Next() {
		if err = rows.Scan(&serverID); err != nil {
			return "", err
		}
	} else {
		return "", sql.ErrNoRows
	}
	if rows.Next() {
		return "", fmt.Errorf("conversation has multiple active server owners")
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	return serverID, nil
}

// ListScoped returns records owned by a server. Other record kinds retain their
// existing global behaviour; commands and identities are always isolated.
func (s *Store) ListScoped(ctx context.Context, kind, serverID string) ([]model.Record, error) {
	if kind != "commands" && kind != "command-identities" {
		return s.List(ctx, kind)
	}
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT id,kind,name,detail,enabled,created_at,updated_at,server_id FROM records WHERE kind=? AND server_id=? ORDER BY updated_at DESC`), kind, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []model.Record{}
	for rows.Next() {
		var item model.Record
		if err := rows.Scan(&item.ID, &item.Kind, &item.Name, &item.Detail, &item.Enabled, &item.CreatedAt, &item.UpdatedAt, &item.ServerID); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) serverIDsForConversation(ctx context.Context, adapterID, peerType, peerID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT server_id FROM server_social_groups WHERE adapter_id=? AND peer_type=? AND peer_id=? ORDER BY server_id`), adapterID, peerType, peerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
