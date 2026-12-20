package store

import "context"

// MySQL DDL commits implicitly. Check columns so interrupted migrations can
// resume after ALTER succeeds but before their version receipt is written.
func (s *Store) socialAllowedColumn(ctx context.Context) (bool, error) {
	return s.socialColumn(ctx, "allowed_commands")
}

func (s *Store) socialColumn(ctx context.Context, column string) (bool, error) {
	return s.tableColumn(ctx, "social_groups", column)
}

func (s *Store) tableColumn(ctx context.Context, table, column string) (bool, error) {
	if s.dialect == "sqlite" {
		rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
		if err != nil {
			return false, err
		}
		defer rows.Close()
		for rows.Next() {
			var cid, notnull, pk int
			var name, typ string
			var value any
			if err = rows.Scan(&cid, &name, &typ, &notnull, &value, &pk); err != nil {
				return false, err
			}
			if name == column {
				return true, nil
			}
		}
		return false, rows.Err()
	}
	query := `SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=? AND column_name=?`
	if s.dialect == "mysql" {
		query = `SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? AND column_name=?`
	}
	var n int
	err := s.db.QueryRowContext(ctx, s.query(query), table, column).Scan(&n)
	return n > 0, err
}

func (s *Store) tableExists(ctx context.Context, table string) (bool, error) {
	query := `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=?`
	if s.dialect == "mysql" {
		query = `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=?`
	}
	if s.dialect == "sqlite" {
		query = `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`
	}
	var count int
	err := s.db.QueryRowContext(ctx, s.query(query), table).Scan(&count)
	return count > 0, err
}

func (s *Store) indexExists(ctx context.Context, table, index string) (bool, error) {
	query := `SELECT COUNT(*) FROM pg_indexes WHERE schemaname=current_schema() AND indexname=?`
	if s.dialect == "mysql" {
		var n int
		err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name=? AND index_name=?`, table, index).Scan(&n)
		return n > 0, err
	}
	if s.dialect == "sqlite" {
		query = `SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`
	}
	var count int
	err := s.db.QueryRowContext(ctx, s.query(query), index).Scan(&count)
	return count > 0, err
}
func (s *Store) socialIndexes(ctx context.Context) error {
	for _, index := range []struct{ name, table, columns string }{{"idx_social_inbox_pending", "social_inbox", "adapter_id,finished,created_at"}, {"idx_social_inbox_expiry", "social_inbox", "finished,updated_at"}, {"idx_command_audit_time", "command_executions", "updated_at"}} {
		query := "CREATE INDEX IF NOT EXISTS " + index.name + " ON " + index.table + "(" + index.columns + ")"
		if s.dialect == "mysql" {
			var n int
			err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name=? AND index_name=?`, index.table, index.name).Scan(&n)
			if err != nil {
				return err
			}
			if n > 0 {
				continue
			}
			query = "CREATE INDEX " + index.name + " ON " + index.table + "(" + index.columns + ")"
		}
		if _, err := s.db.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}
