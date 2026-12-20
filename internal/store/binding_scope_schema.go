package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// migrateBindingScope changes player identity uniqueness from global scope to a
// per-server scope. New installations use this contract directly; the migration
// is also restartable for local development databases.
func (s *Store) migrateBindingScope(ctx context.Context) error {
	switch s.dialect {
	case "sqlite":
		if err := s.migrateSQLiteBindingScope(ctx); err != nil {
			return err
		}
	case "postgres":
		if err := s.migratePostgresBindingScope(ctx); err != nil {
			return err
		}
	case "mysql":
		if err := s.migrateMySQLBindingScope(ctx); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 14, time.Now().UTC())
	return err
}

func legacyAccountKey(columns []string) bool {
	return bindingUniqueColumns(columns, "platform_type", "account_id") || bindingUniqueColumns(columns, "platform_type", "account_id", "server_id")
}

// migrateBindingAccountMultiplicity removes the legacy uniqueness constraint
// that limited each social account to one player per server. The binding limit
// is enforced by the application policy and may allow multiple players.
func (s *Store) migrateBindingAccountMultiplicity(ctx context.Context) error {
	switch s.dialect {
	case "sqlite":
		rows, err := s.db.QueryContext(ctx, `PRAGMA index_list(player_bindings)`)
		if err != nil {
			return err
		}
		type indexInfo struct {
			name, origin string
			unique       int
		}
		var indexes []indexInfo
		for rows.Next() {
			var seq, unique, partial int
			var name, origin string
			if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
				rows.Close()
				return err
			}
			indexes = append(indexes, indexInfo{name: name, origin: origin, unique: unique})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		removeInlineConstraint := false
		obsolete := map[string]bool{}
		for _, index := range indexes {
			if index.unique == 0 {
				continue
			}
			cols, err := s.db.QueryContext(ctx, `PRAGMA index_info(`+quoteBindingIdentifier("sqlite", index.name)+`)`)
			if err != nil {
				return err
			}
			var names []string
			for cols.Next() {
				var indexSeq, cid int
				var column sql.NullString
				if err := cols.Scan(&indexSeq, &cid, &column); err != nil {
					cols.Close()
					rows.Close()
					return err
				}
				if column.Valid {
					names = append(names, column.String)
				}
			}
			err = cols.Err()
			cols.Close()
			if err != nil {
				return err
			}
			if legacyAccountKey(names) {
				if index.origin == "u" {
					removeInlineConstraint = true
				}
				if index.origin == "c" {
					obsolete[index.name] = true
				}
			}
		}
		if !removeInlineConstraint && len(obsolete) == 0 {
			return nil
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for name := range obsolete {
			if _, err := tx.ExecContext(ctx, "DROP INDEX "+quoteBindingIdentifier("sqlite", name)); err != nil {
				return err
			}
		}
		if !removeInlineConstraint {
			return tx.Commit()
		}
		objects, err := tx.QueryContext(ctx, `SELECT sql FROM sqlite_master WHERE tbl_name='player_bindings' AND type IN ('index','trigger') AND sql IS NOT NULL`)
		if err != nil {
			return err
		}
		var restore []string
		for objects.Next() {
			var stmt string
			if err = objects.Scan(&stmt); err != nil {
				objects.Close()
				return err
			}
			restore = append(restore, stmt)
		}
		err = objects.Err()
		objects.Close()
		if err != nil {
			return err
		}
		for _, statement := range []string{
			`CREATE TABLE player_bindings_m19 (id VARCHAR(36) PRIMARY KEY, player_uuid VARCHAR(128) NOT NULL, server_id VARCHAR(36) NOT NULL DEFAULT '', platform_type VARCHAR(48) NOT NULL, account_id VARCHAR(128) NOT NULL, display_name VARCHAR(255) NOT NULL DEFAULT '', bound_at TIMESTAMP NOT NULL, UNIQUE(player_uuid,platform_type,server_id))`,
			`INSERT INTO player_bindings_m19(id,player_uuid,server_id,platform_type,account_id,display_name,bound_at) SELECT id,player_uuid,server_id,platform_type,account_id,display_name,bound_at FROM player_bindings`,
			`DROP TABLE player_bindings`, `ALTER TABLE player_bindings_m19 RENAME TO player_bindings`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		for _, stmt := range append(restore, "CREATE INDEX IF NOT EXISTS idx_binding_player ON player_bindings(player_uuid)") {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return tx.Commit()
	case "mysql":
		rows, err := s.db.QueryContext(ctx, `SELECT index_name,GROUP_CONCAT(column_name ORDER BY seq_in_index SEPARATOR ',') FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name='player_bindings' AND non_unique=0 GROUP BY index_name`)
		if err != nil {
			return err
		}
		var names []string
		for rows.Next() {
			var name, columns string
			if err := rows.Scan(&name, &columns); err != nil {
				rows.Close()
				return err
			}
			if legacyAccountKey(strings.Split(columns, ",")) {
				names = append(names, name)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, name := range names {
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE player_bindings DROP INDEX `+quoteBindingIdentifier("mysql", name)); err != nil {
				return err
			}
		}
	case "postgres":
		rows, err := s.db.QueryContext(ctx, `SELECT c.conname,string_agg(a.attname,',' ORDER BY x.n) FROM pg_constraint c CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY x(attnum,n) JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=x.attnum WHERE c.conrelid='player_bindings'::regclass AND c.contype='u' GROUP BY c.oid,c.conname`)
		if err != nil {
			return err
		}
		var names []string
		for rows.Next() {
			var name, columns string
			if err := rows.Scan(&name, &columns); err != nil {
				rows.Close()
				return err
			}
			if legacyAccountKey(strings.Split(columns, ",")) {
				names = append(names, name)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, name := range names {
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE player_bindings DROP CONSTRAINT `+quoteBindingIdentifier("postgres", name)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) migrateSQLiteBindingScope(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `PRAGMA index_list(player_bindings)`)
	if err != nil {
		return err
	}
	type idx struct {
		name   string
		unique bool
	}
	indexes := []idx{}
	for rows.Next() {
		var seq, unique, partial int
		var name, origin string
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			rows.Close()
			return err
		}
		indexes = append(indexes, idx{name, unique != 0 && partial == 0})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	globalUnique, scopedUnique := false, false
	for _, index := range indexes {
		if !index.unique {
			continue
		}
		cols, err := s.db.QueryContext(ctx, `PRAGMA index_info(`+quoteBindingIdentifier("sqlite", index.name)+`)`)
		if err != nil {
			return err
		}
		var names []string
		for cols.Next() {
			var seq, cid int
			var name sql.NullString
			if err := cols.Scan(&seq, &cid, &name); err != nil {
				cols.Close()
				return err
			}
			if name.Valid {
				names = append(names, name.String)
			}
		}
		err = cols.Err()
		cols.Close()
		if err != nil {
			return err
		}
		globalUnique = globalUnique || bindingUniqueColumns(names, "player_uuid", "platform_type")
		scopedUnique = scopedUnique || bindingUniqueColumns(names, "server_id", "player_uuid", "platform_type")
	}
	if !globalUnique && scopedUnique {
		return nil
	}
	if !globalUnique {
		_, err := s.db.ExecContext(ctx, `CREATE UNIQUE INDEX uq_binding_server_player_platform ON player_bindings(server_id,player_uuid,platform_type)`)
		return err
	}
	// SQLite cannot drop an inline UNIQUE constraint. Preserve data while
	// rebuilding the table with the server-owned identity contract.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`CREATE TABLE player_bindings_scope_v14 (id VARCHAR(36) PRIMARY KEY, player_uuid VARCHAR(128) NOT NULL, server_id VARCHAR(36) NOT NULL DEFAULT '', platform_type VARCHAR(48) NOT NULL, account_id VARCHAR(128) NOT NULL, display_name VARCHAR(255) NOT NULL DEFAULT '', bound_at TIMESTAMP NOT NULL, UNIQUE(server_id,player_uuid,platform_type))`,
		`INSERT INTO player_bindings_scope_v14(id,player_uuid,server_id,platform_type,account_id,display_name,bound_at) SELECT id,player_uuid,server_id,platform_type,account_id,display_name,bound_at FROM player_bindings`,
		`DROP TABLE player_bindings`,
		`ALTER TABLE player_bindings_scope_v14 RENAME TO player_bindings`,
		`CREATE INDEX IF NOT EXISTS idx_binding_player ON player_bindings(player_uuid)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) migratePostgresBindingScope(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT c.conname,string_agg(a.attname,',' ORDER BY x.n) FROM pg_constraint c CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY x(attnum,n) JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=x.attnum WHERE c.conrelid='player_bindings'::regclass AND c.contype='u' GROUP BY c.oid,c.conname`)
	if err != nil {
		return err
	}
	var old []string
	scopedUnique := false
	for rows.Next() {
		var name, columns string
		if err := rows.Scan(&name, &columns); err != nil {
			rows.Close()
			return err
		}
		names := strings.Split(columns, ",")
		if bindingUniqueColumns(names, "player_uuid", "platform_type") {
			old = append(old, name)
		}
		scopedUnique = scopedUnique || bindingUniqueColumns(names, "server_id", "player_uuid", "platform_type")
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, constraint := range old {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE player_bindings DROP CONSTRAINT `+quoteBindingIdentifier("postgres", constraint)); err != nil {
			return err
		}
	}
	if !scopedUnique {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE player_bindings ADD CONSTRAINT uq_binding_server_player_platform UNIQUE(server_id,player_uuid,platform_type)`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) migrateMySQLBindingScope(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT index_name,GROUP_CONCAT(column_name ORDER BY seq_in_index SEPARATOR ',') FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name='player_bindings' AND non_unique=0 GROUP BY index_name`)
	if err != nil {
		return err
	}
	var alterations []string
	scopedUnique := false
	for rows.Next() {
		var name, columns string
		if err := rows.Scan(&name, &columns); err != nil {
			rows.Close()
			return err
		}
		names := strings.Split(columns, ",")
		if bindingUniqueColumns(names, "player_uuid", "platform_type") {
			alterations = append(alterations, "DROP INDEX "+quoteBindingIdentifier("mysql", name))
		}
		scopedUnique = scopedUnique || bindingUniqueColumns(names, "server_id", "player_uuid", "platform_type")
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if !scopedUnique {
		alterations = append(alterations, "ADD UNIQUE INDEX uq_binding_server_player_platform(server_id,player_uuid,platform_type)")
	}
	if len(alterations) == 0 {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `ALTER TABLE player_bindings `+strings.Join(alterations, ", "))
	return err
}

func bindingUniqueColumns(actual []string, expected ...string) bool {
	if len(actual) != len(expected) {
		return false
	}
	columns := make(map[string]bool, len(actual))
	for _, column := range actual {
		columns[column] = true
	}
	for _, column := range expected {
		if !columns[column] {
			return false
		}
	}
	return len(columns) == len(expected)
}

func quoteBindingIdentifier(dialect, name string) string {
	quote := `"`
	if dialect == "mysql" {
		quote = "`"
	}
	return fmt.Sprintf("%s%s%s", quote, strings.ReplaceAll(name, quote, quote+quote), quote)
}
