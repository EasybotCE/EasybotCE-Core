package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"easybot/internal/model"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"strings"
	"time"
)

func (s *Store) State(ctx context.Context, cat, owner, key string, out any) error {
	var raw string
	err := s.db.QueryRowContext(ctx, s.query(`SELECT payload FROM workspace_state WHERE category=? AND owner_id=? AND item_id=?`), cat, owner, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), out)
}
func (s *Store) putState(ctx context.Context, tx *sql.Tx, cat, owner, key string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	q := `INSERT INTO workspace_state(category,owner_id,item_id,payload) VALUES(?,?,?,?) ON CONFLICT(category,owner_id,item_id) DO UPDATE SET payload=excluded.payload`
	if s.dialect == "mysql" {
		q = `INSERT INTO workspace_state(category,owner_id,item_id,payload) VALUES(?,?,?,?) ON DUPLICATE KEY UPDATE payload=VALUES(payload)`
	}
	_, err = tx.ExecContext(ctx, s.query(q), cat, owner, key, string(b))
	return err
}
func (s *Store) WriteState(ctx context.Context, cat, owner, key string, value any, audit bool) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = s.putState(ctx, tx, cat, owner, key, value); e != nil {
		return e
	}
	if audit {
		if e = s.audit(ctx, tx, cat, owner, key, value); e != nil {
			return e
		}
	}
	return tx.Commit()
}

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (s *Store) audit(ctx context.Context, x executor, cat, owner, key string, value any) error {
	b, e := json.Marshal(value)
	if e != nil {
		return e
	}
	_, e = x.ExecContext(ctx, s.query(`INSERT INTO workspace_audit(id,category,owner_id,item_id,payload,occurred_at) VALUES(?,?,?,?,?,?)`), uuid.NewString(), cat, owner, key, string(b), time.Now().UTC())
	return e
}
func (s *Store) WorkspaceLog(ctx context.Context, cat, owner, key string, v any) error {
	return s.audit(ctx, s.db, cat, owner, key, v)
}
func (s *Store) History(ctx context.Context, cat, owner, key string) ([]map[string]any, error) {
	rows, e := s.db.QueryContext(ctx, s.query(`SELECT occurred_at,payload FROM workspace_audit WHERE category=? AND owner_id=? AND item_id=? ORDER BY occurred_at DESC LIMIT 200`), cat, owner, key)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var at time.Time
		var raw string
		if e = rows.Scan(&at, &raw); e != nil {
			return nil, e
		}
		out = append(out, map[string]any{"at": at, "detail": json.RawMessage(raw)})
	}
	return out, rows.Err()
}
func (s *Store) Observe(ctx context.Context, v model.Observation) error {
	owner := v.AdapterID
	if owner == "" {
		owner = v.ServerID
	}
	if v.Identity == "" || owner == "" {
		return nil
	}
	v.Seen = time.Now().UTC()
	return s.WriteState(ctx, "observation", owner, observationKey(v), v, false)
}

func observationKey(v model.Observation) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(v.Platform+"\x00"+v.PeerType+"\x00"+v.PeerID+"\x00"+v.Identity)))
}

// BoundPlayerName uses the oldest binding, as for templates. The binding's
// display_name is the social nickname, never a Minecraft player name.
func (s *Store) BoundPlayerName(ctx context.Context, serverID, platform, accountID string) (string, bool, error) {
	identity, _, bound, err := s.ServerPlayerBindingForAccount(ctx, serverID, platform, accountID)
	if err != nil || !bound {
		return "", bound, err
	}
	var player model.Observation
	key := observationKey(model.Observation{Identity: identity})
	if err := s.State(ctx, "observation", serverID, key, &player); err != nil {
		return "", true, err
	}
	if player.ServerID == serverID && player.Identity == identity && player.Name != "" {
		return player.Name, true, nil
	}
	name, ok := strings.CutPrefix(identity, "name:")
	if !ok {
		return "", true, nil
	}
	return name, true, nil
}
func (s *Store) Observations(ctx context.Context) ([]model.Observation, error) {
	rows, e := s.db.QueryContext(ctx, `SELECT payload FROM workspace_state WHERE category='observation'`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []model.Observation{}
	for rows.Next() {
		var v model.Observation
		var b []byte
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(b, &v); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) BindingPolicy(ctx context.Context, id string) (model.BindingPolicy, error) {
	p := model.BindingPolicy{Lifetime: 300, Attempts: 5, Min: 1, Max: 32}
	if err := s.State(ctx, "binding", id, "policy", &p); err != nil {
		return p, err
	}
	r, e := s.Get(ctx, "servers", id)
	if e != nil {
		return p, e
	}
	var d struct {
		Require bool   `json:"requireBinding"`
		Kick    string `json:"kickMessage"`
	}
	if r.Detail != "" {
		if e = json.Unmarshal([]byte(r.Detail), &d); e != nil {
			return p, e
		}
	}
	p.Require, p.Kick = d.Require, d.Kick
	p.MaxPlayers, e = s.ServerBindingSettings(ctx, id)
	return p, e
}
func (s *Store) SaveBindingPolicy(ctx context.Context, id string, p model.BindingPolicy) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	q := `SELECT detail FROM records WHERE kind='servers' AND id=?`
	if s.dialect != "sqlite" {
		q += " FOR UPDATE"
	}
	var raw string
	if e = tx.QueryRowContext(ctx, s.query(q), id).Scan(&raw); e != nil {
		return e
	}
	d := map[string]any{}
	if raw != "" {
		if e = json.Unmarshal([]byte(raw), &d); e != nil {
			return e
		}
	}
	if d == nil {
		return errors.New("invalid server detail")
	}
	d["requireBinding"], d["kickMessage"] = p.Require, p.Kick
	b, e := json.Marshal(d)
	if e != nil {
		return e
	}
	now := time.Now().UTC()
	if _, e = tx.ExecContext(ctx, s.query(`UPDATE records SET detail=?,updated_at=? WHERE kind='servers' AND id=?`), string(b), now, id); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, s.query(`DELETE FROM server_binding_settings WHERE server_id=?`), id); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, s.query(`INSERT INTO server_binding_settings(server_id,max_players_per_account,updated_at) VALUES(?,?,?)`), id, model.ClampPlayersPerAccount(p.MaxPlayers), now); e != nil {
		return e
	}
	if e = s.putState(ctx, tx, "binding", id, "policy", p); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) ChallengeServer(ctx context.Context, code string) string {
	var id string
	_ = s.db.QueryRowContext(ctx, s.query(`SELECT server_id FROM binding_challenges WHERE code=?`), code).Scan(&id)
	return id
}

// LinkedServers includes disabled and command-free links in the read-only directory.
func (s *Store) LinkedServers(ctx context.Context, a, kind, peer string) ([]string, error) {
	return s.serverIDsForConversation(ctx, a, kind, peer)
}

// SaveRelayWithLink never replaces permissions on a concurrently created link.
func (s *Store) SaveRelayWithLink(ctx context.Context, sid, adapter, group string, item Record) (Record, error) {
	if item.Kind != "sync-rules" || group == "" || len(group) > 128 {
		return item, errors.New("invalid relay")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return item, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, s.query(`INSERT INTO server_social_groups(server_id,adapter_id,peer_type,peer_id,enabled,commands_enabled,allowed_commands,updated_at) VALUES(?,?,?,?,?,?,?,?)`), sid, adapter, "group", group, true, false, "[]", time.Now().UTC())
	if err != nil {
		return item, err
	}
	item, err = s.saveRecord(ctx, tx, item)
	if err != nil {
		return item, err
	}
	if err := tx.Commit(); err != nil {
		return item, err
	}
	s.configRevision.Add(1)
	return item, nil
}
