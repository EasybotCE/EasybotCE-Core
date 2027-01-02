package store

import (
	"context"
	"database/sql"
	"easybot/internal/gateway"
	"easybot/internal/model"
	"encoding/json"
	"errors"
	"time"
)

func (s *Store) RouteConfig(ctx context.Context, out any) (int64, error) {
	var rev int64
	var raw string
	if err := s.db.QueryRowContext(ctx, "SELECT revision,detail FROM route_config WHERE id=1").Scan(&rev, &raw); err != nil {
		return 0, err
	}
	return rev, json.Unmarshal([]byte(raw), out)
}

// ApplyRoutes updates only this feature's records. Never touch pre-release
// data under other kinds or grant command rights when creating a group link.
func (s *Store) ApplyRoutes(ctx context.Context, rev int64, config any, rows []Record, links [][3]string) error {
	data, e := json.Marshal(config)
	if e != nil {
		return e
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	result, e := tx.ExecContext(ctx, s.query("UPDATE route_config SET revision=revision+1,detail=? WHERE id=1 AND revision=?"), string(data), rev)
	if e != nil {
		return e
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return errors.New("路由版本冲突")
	}
	// Deletion takes the same route_config lock. Recheck after the HTTP validation
	// so that a concurrent deletion cannot commit a dangling listener.
	checked := map[string]bool{}
	for _, record := range rows {
		var ends routeEndpoints
		if err := json.Unmarshal([]byte(record.Detail), &ends); err != nil {
			return err
		}
		if ends.ServerID == "" {
			return errors.New("路由缺少服务器")
		}
		for _, id := range []string{ends.ServerID, ends.TargetServerID} {
			if id == "" || checked[id] {
				continue
			}
			var found int
			if err := tx.QueryRowContext(ctx, s.query("SELECT 1 FROM records WHERE kind='servers' AND id=?"), id).Scan(&found); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return errors.New("路由引用的服务器已删除，请刷新后重试")
				}
				return err
			}
			checked[id] = true
		}
	}
	now := time.Now().UTC()
	for _, l := range links {
		if _, e = tx.ExecContext(ctx, s.query("INSERT INTO server_social_groups(server_id,adapter_id,peer_type,peer_id,enabled,commands_enabled,allowed_commands,updated_at) VALUES(?,?,?,?,?,?,?,?)"), l[0], l[1], "group", l[2], true, false, "[]", now); e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM records WHERE kind='routes'"); e != nil {
		return e
	}
	for _, r := range rows {
		if r.CreatedAt.IsZero() {
			r.CreatedAt = now
		}
		if _, e = tx.ExecContext(ctx, s.query("INSERT INTO records(id,kind,name,detail,enabled,created_at,updated_at,server_id) VALUES(?,?,?,?,?,?,?,?)"), r.ID, "routes", r.Name, r.Detail, r.Enabled, r.CreatedAt, now, ""); e != nil {
			return e
		}
	}
	if e = tx.Commit(); e == nil {
		s.configRevision.Add(1)
	}
	return e
}
func (s *Store) SaveGatewaySession(v gateway.Session, p gateway.Policy) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	raw, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if _, e = s.db.ExecContext(ctx, s.query("INSERT INTO gateway_history(id,category,at_ms,detail) VALUES(?,?,?,?)"), v.ID, "session", time.Now().UnixMilli(), string(raw)); e != nil {
		return e
	}
	_, e = s.db.ExecContext(ctx, s.query("DELETE FROM gateway_history WHERE at_ms<?"), time.Now().AddDate(0, 0, -p.HistoryDays).UnixMilli())
	return e
}
func (s *Store) GatewayHistory(ctx context.Context) ([]json.RawMessage, error) {
	rows, e := s.db.QueryContext(ctx, "SELECT detail FROM gateway_history WHERE category='session' ORDER BY at_ms DESC LIMIT 200")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []json.RawMessage{}
	for rows.Next() {
		var raw string
		if e = rows.Scan(&raw); e != nil {
			return nil, e
		}
		out = append(out, json.RawMessage(raw))
	}
	return out, rows.Err()
}

type routeEndpoints struct {
	ServerID       string
	TargetServerID string
}

func (s *Store) CheckServerRoutes(ctx context.Context, id string) error {
	return checkServerRoutes(ctx, s.db, id)
}

func checkServerRoutes(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, id string) error {
	rows, err := db.QueryContext(ctx, "SELECT id,name,detail FROM records WHERE kind='routes'")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		ref := model.RecordDependencyError{Kind: "routes"}
		var raw string
		if err := rows.Scan(&ref.ID, &ref.Name, &raw); err != nil {
			return err
		}
		var ends routeEndpoints
		if err := json.Unmarshal([]byte(raw), &ends); err != nil {
			return err
		}
		if ends.ServerID == id || ends.TargetServerID == id {
			return &ref
		}
	}
	return rows.Err()
}
