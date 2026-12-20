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
	return s.UnassignedPage(ctx, 0, 0)
}
func (s *Store) UnassignedPage(ctx context.Context, limit, offset int) ([]Record, error) {
	query := `SELECT id,kind,name,detail,enabled,created_at,updated_at,server_id FROM records WHERE kind='commands' AND server_id='' ORDER BY updated_at DESC,id`
	var args []any
	if limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = []any{limit, offset}
	}
	rows, err := s.db.QueryContext(ctx, s.query(query), args...)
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
	if serverID == "" {
		return sql.ErrNoRows
	}
	_, err := s.ResolveLegacyCommand(ctx, id, serverID, nil, nil)
	return err
}

// CommandSnapshot keeps ownership, identity and conversation checks on the
// same transaction as the conditional write.
type CommandSnapshot struct {
	*Store
	tx *sql.Tx
}

func (v CommandSnapshot) Get(ctx context.Context, kind, id string) (Record, error) {
	var r Record
	err := v.tx.QueryRowContext(ctx, v.query("SELECT id,kind,name,detail,enabled,created_at,updated_at,server_id FROM records WHERE kind=? AND id=?"), kind, id).Scan(&r.ID, &r.Kind, &r.Name, &r.Detail, &r.Enabled, &r.CreatedAt, &r.UpdatedAt, &r.ServerID)
	return r, err
}
func (v CommandSnapshot) ServerHasConversation(ctx context.Context, serverID, adapterID, peerType, peerID string) (bool, error) {
	var count int
	err := v.tx.QueryRowContext(ctx, v.query("SELECT COUNT(*) FROM server_social_groups WHERE server_id=? AND adapter_id=? AND peer_type=? AND peer_id=?"), serverID, adapterID, peerType, peerID).Scan(&count)
	return count > 0, err
}

// An empty target archives a legacy definition in the audit trail.
func (s *Store) ResolveLegacyCommand(ctx context.Context, id, serverID string, detail *string, validate func(CommandSnapshot, string) error) (Record, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return Record{}, err
	}
	defer tx.Rollback()
	view := CommandSnapshot{s, tx}
	item, err := view.Get(ctx, "commands", id)
	if err != nil {
		return Record{}, err
	}
	if item.ServerID != "" {
		return Record{}, sql.ErrNoRows
	}
	original := item
	action := "discard"
	var result sql.Result
	if serverID == "" {
		result, err = tx.ExecContext(ctx, s.query("DELETE FROM records WHERE kind='commands' AND server_id='' AND id=?"), id)
	} else {
		action = "assign"
		if _, err = view.Get(ctx, "servers", serverID); err != nil {
			return Record{}, err
		}
		if detail != nil {
			item.Detail = *detail
		}
		if validate != nil {
			if err = validate(view, item.Detail); err != nil {
				return Record{}, err
			}
		}
		result, err = tx.ExecContext(ctx, s.query("UPDATE records SET server_id=?,detail=?,enabled=FALSE,updated_at=? WHERE id=? AND kind='commands' AND server_id=''"), serverID, item.Detail, time.Now().UTC(), id)
	}
	if err != nil {
		return Record{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return Record{}, err
	}
	if count != 1 {
		return Record{}, sql.ErrNoRows
	}
	if err = s.audit(ctx, tx, "legacy-command", serverID, id, map[string]any{"action": action, "original": original}); err != nil {
		return Record{}, err
	}
	if serverID != "" {
		item, err = view.Get(ctx, "commands", id)
		if err != nil {
			return Record{}, err
		}
	}
	return item, tx.Commit()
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
