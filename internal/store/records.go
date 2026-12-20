package store

import (
	"context"

	"database/sql"
	"easybot/internal/model"
	"errors"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// Record and Kinds remain aliases for existing storage callers.
type Record = model.Record

var Kinds = model.Kinds

func (s *Store) Get(ctx context.Context, kind, id string) (Record, error) {
	var item Record
	err := s.db.QueryRowContext(ctx, s.query(`SELECT id,kind,name,detail,enabled,created_at,updated_at,server_id FROM records WHERE kind=? AND id=?`), kind, id).
		Scan(&item.ID, &item.Kind, &item.Name, &item.Detail, &item.Enabled, &item.CreatedAt, &item.UpdatedAt, &item.ServerID)
	if err != nil {
		return Record{}, err
	}
	return item, nil
}

func (s *Store) List(ctx context.Context, kind string) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT id,kind,name,detail,enabled,created_at,updated_at,server_id FROM records WHERE kind=? ORDER BY updated_at DESC`), kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Record, 0)
	for rows.Next() {
		var item Record
		if err := rows.Scan(&item.ID, &item.Kind, &item.Name, &item.Detail, &item.Enabled, &item.CreatedAt, &item.UpdatedAt, &item.ServerID); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ListUnassignedCommands(ctx context.Context) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT id,kind,name,detail,enabled,created_at,updated_at,server_id FROM records WHERE kind='commands' AND server_id='' ORDER BY updated_at DESC`))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Record, 0)
	for rows.Next() {
		var item Record
		if err := rows.Scan(&item.ID, &item.Kind, &item.Name, &item.Detail, &item.Enabled, &item.CreatedAt, &item.UpdatedAt, &item.ServerID); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) AssignUnassignedCommand(ctx context.Context, id, serverID string) error {
	result, err := s.db.ExecContext(ctx, s.query(`UPDATE records SET server_id=?,enabled=FALSE,updated_at=? WHERE id=? AND kind='commands' AND server_id=''`), serverID, time.Now().UTC(), id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) Save(ctx context.Context, item Record) (Record, error) {
	return s.saveRecord(ctx, s.db, item)
}

func (s *Store) saveRecord(ctx context.Context, db executor, item Record) (Record, error) {
	if !Kinds[item.Kind] {
		return item, errors.New("unsupported record kind")
	}
	if strings.TrimSpace(item.Name) == "" {
		return item, errors.New("name is required")
	}
	now := time.Now().UTC()
	if item.ID == "" {
		item.ID = uuid.NewString()
		item.CreatedAt, item.UpdatedAt = now, now
		_, err := db.ExecContext(ctx, s.query(`INSERT INTO records(id,kind,name,detail,enabled,created_at,updated_at,server_id) VALUES(?,?,?,?,?,?,?,?)`), item.ID, item.Kind, item.Name, item.Detail, item.Enabled, item.CreatedAt, item.UpdatedAt, item.ServerID)
		return item, err
	}
	item.UpdatedAt = now
	result, err := db.ExecContext(ctx, s.query(`UPDATE records SET name=?,detail=?,enabled=?,updated_at=?,server_id=? WHERE id=? AND kind=?`), item.Name, item.Detail, item.Enabled, item.UpdatedAt, item.ServerID, item.ID, item.Kind)
	if err != nil {
		return item, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return item, err
	}
	if count == 0 {
		return item, sql.ErrNoRows
	}
	return item, nil
}

func (s *Store) Delete(ctx context.Context, kind, id string) error {
	if kind == "commands" {
		groups, err := s.commandReferences(ctx, id)
		if err != nil {
			return err
		}
		if len(groups) > 0 {
			g := groups[0]
			return &model.RecordDependencyError{ID: g.AdapterID + "/" + g.PeerType + "/" + g.PeerID, Kind: "social-groups", Name: g.Name}
		}
	}
	if kind == "adapters" || kind == "servers" {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		result, err := tx.ExecContext(ctx, s.query(`DELETE FROM records WHERE kind=? AND id=?`), kind, id)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return sql.ErrNoRows
		}
		statements := []string{
			`DELETE FROM workspace_state WHERE owner_id=?`,
			`DELETE FROM server_social_groups WHERE adapter_id=?`,
			`DELETE FROM social_groups WHERE adapter_id=?`,
			`DELETE FROM social_inbox WHERE adapter_id=?`,
		}
		if kind == "servers" {
			// Audit records retain their server ID after its configuration is gone.
			statements = []string{
				`DELETE FROM workspace_state WHERE owner_id=?`,
				`DELETE FROM server_social_groups WHERE server_id=?`,
				`DELETE FROM server_binding_settings WHERE server_id=?`,
				`DELETE FROM records WHERE server_id=? AND kind IN ('commands','command-identities')`,
				`DELETE FROM player_bindings WHERE server_id=?`,
				`DELETE FROM binding_challenges WHERE server_id=?`,
			}
		}
		for _, statement := range statements {
			if _, err = tx.ExecContext(ctx, s.query(statement), id); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	result, err := s.db.ExecContext(ctx, s.query(`DELETE FROM records WHERE kind=? AND id=?`), kind, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return sql.ErrNoRows
	}
	return err
}

func (s *Store) Count(ctx context.Context, kind string) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, s.query(`SELECT COUNT(*) FROM records WHERE kind=?`), kind).Scan(&count)
	return count, err
}

// ServerName returns the display name of one server record. Render context uses
// it so templates can show a human-readable server name instead of a raw ID.
func (s *Store) ServerName(ctx context.Context, serverID string) (string, error) {
	record, err := s.Get(ctx, "servers", serverID)
	if err != nil {
		return "", err
	}
	return record.Name, nil
}
