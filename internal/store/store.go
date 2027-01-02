package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

type Store struct {
	db             *sql.DB
	dialect        string
	serverRevision atomic.Uint64
	configRevision atomic.Uint64
}

func Open(dsn string) (*Store, error) {
	dialect, source := "sqlite", dsn
	if source == "" {
		source = os.Getenv("EASYBOT_SQLITE_PATH")
		if source == "" {
			executable, err := os.Executable()
			if err != nil {
				return nil, fmt.Errorf("resolve database directory: %w", err)
			}
			dir := filepath.Dir(executable)
			source = filepath.Join(dir, "appdata", "easybot.db")
		}
		if err := os.MkdirAll(filepath.Dir(source), 0750); err != nil {
			return nil, err
		}
		dialect = "sqlite"
	} else if strings.HasPrefix(source, "mysql://") {
		dialect = "mysql"
		var err error
		source, err = mysqlDSN(source)
		if err != nil {
			return nil, err
		}
	} else if strings.HasPrefix(source, "postgres://") || strings.HasPrefix(source, "postgresql://") {
		dialect = "postgres"
	} else if strings.Contains(source, "://") && !strings.HasPrefix(source, "file://") {
		return nil, fmt.Errorf("unsupported database URL scheme")
	}
	if dialect == "sqlite" {
		if err := os.MkdirAll(filepath.Dir(source), 0750); err != nil {
			return nil, err
		}
	}
	driver := map[string]string{"sqlite": "sqlite", "mysql": "mysql", "postgres": "pgx"}[dialect]
	db, err := sql.Open(driver, source)
	if err != nil {
		return nil, err
	}
	if dialect == "sqlite" {
		// SQLite 只有一个写入者。固定单连接可让 WAL / busy_timeout 这类
		// 连接级 PRAGMA 对每条语句生效，避免异步日志写入与管理 API 写入
		// 争抢锁产生 SQLITE_BUSY。
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		db.SetMaxOpenConns(16)
		db.SetMaxIdleConns(4)
		db.SetConnMaxLifetime(30 * time.Minute)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = db.PingContext(ctx); err == nil {
		if dialect == "sqlite" {
			_, err = db.ExecContext(ctx, `PRAGMA journal_mode=WAL`)
			if err == nil {
				_, err = db.ExecContext(ctx, `PRAGMA busy_timeout=5000`)
			}
		}
	}
	instance := &Store{db: db, dialect: dialect}
	if err == nil {
		err = instance.migrate(ctx)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return instance, nil
}

func mysqlDSN(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	password, _ := parsed.User.Password()
	config := mysql.NewConfig()
	config.User, config.Passwd = parsed.User.Username(), password
	config.Net, config.Addr = "tcp", parsed.Host
	config.DBName = strings.TrimPrefix(parsed.Path, "/")
	config.ParseTime = true
	config.Params = map[string]string{"charset": "utf8mb4"}
	params, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return "", errors.New("invalid MySQL URL parameters")
	}
	for key, values := range params {
		if len(values) != 1 {
			return "", fmt.Errorf("duplicate MySQL parameter %q", key)
		}
		switch strings.ToLower(key) {
		case "parsetime":
			if !strings.EqualFold(values[0], "true") {
				return "", errors.New("MySQL requires parseTime=true")
			}
		case "charset":
			if !strings.EqualFold(values[0], "utf8mb4") {
				return "", errors.New("MySQL requires charset=utf8mb4")
			}
		default:
			config.Params[key] = values[0]
		}
	}
	return config.FormatDSN(), nil
}

// SchemaVersion 是当前迁移的最高版本号。新增迁移时同步递增，
// 测试统一引用该常量，避免每次迁移都要手工改断言。
const SchemaVersion = 25

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, applied_at TIMESTAMP NOT NULL)`); err != nil {
		return err
	}
	var version int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version)
	if err != nil {
		return err
	}
	if version < 1 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS records (
			id VARCHAR(36) PRIMARY KEY, kind VARCHAR(48) NOT NULL, name VARCHAR(255) NOT NULL,
			detail TEXT NOT NULL, enabled BOOLEAN NOT NULL DEFAULT TRUE,
			created_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL)`); err == nil {
			_, err = tx.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`), 1, time.Now().UTC())
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 1
	}
	if version < 2 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		statements := []string{
			`CREATE TABLE IF NOT EXISTS users (
				id VARCHAR(36) PRIMARY KEY, username VARCHAR(64) NOT NULL UNIQUE,
				password_hash VARCHAR(255) NOT NULL, created_at TIMESTAMP NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS sessions (
				token_hash VARCHAR(64) PRIMARY KEY, user_id VARCHAR(36) NOT NULL,
				created_at TIMESTAMP NOT NULL, expires_at TIMESTAMP NOT NULL,
				revoked_at TIMESTAMP NULL, FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE)`,
			`CREATE TABLE IF NOT EXISTS setup_state (
				id INTEGER PRIMARY KEY, setup_complete BOOLEAN NOT NULL DEFAULT FALSE)`,
		}
		for _, statement := range statements {
			if _, err = tx.ExecContext(ctx, statement); err != nil {
				tx.Rollback()
				return err
			}
		}
		seed := `INSERT INTO setup_state(id, setup_complete) VALUES(1, FALSE)`
		switch s.dialect {
		case "sqlite":
			seed = `INSERT OR IGNORE INTO setup_state(id, setup_complete) VALUES(1, FALSE)`
		case "mysql":
			seed = `INSERT IGNORE INTO setup_state(id, setup_complete) VALUES(1, FALSE)`
		case "postgres":
			seed = `INSERT INTO setup_state(id, setup_complete) VALUES(1, FALSE) ON CONFLICT(id) DO NOTHING`
		}
		if _, err = tx.ExecContext(ctx, seed); err == nil {
			_, err = tx.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`), 2, time.Now().UTC())
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 2
	}
	if version < 3 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		statements := []string{
			`CREATE TABLE IF NOT EXISTS runtime_logs (
				id VARCHAR(64) PRIMARY KEY, occurred_at TIMESTAMP NOT NULL, level VARCHAR(16) NOT NULL,
				component VARCHAR(96) NOT NULL, message TEXT NOT NULL, request_id VARCHAR(128) NOT NULL DEFAULT '')`,
			`CREATE INDEX idx_runtime_logs_occurred ON runtime_logs(occurred_at)`,
			`CREATE INDEX idx_runtime_logs_level_time ON runtime_logs(level, occurred_at)`,
			`CREATE INDEX idx_runtime_logs_component_time ON runtime_logs(component, occurred_at)`,
		}
		for _, statement := range statements {
			if _, err = tx.ExecContext(ctx, statement); err != nil {
				tx.Rollback()
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`), 3, time.Now().UTC()); err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 3
	}
	if version < 4 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS runtime_log_settings (
			id INTEGER PRIMARY KEY, persistent BOOLEAN NOT NULL, retention_days INTEGER NOT NULL,
			max_rows INTEGER NOT NULL, updated_at TIMESTAMP NOT NULL)`); err != nil {
			tx.Rollback()
			return err
		}
		seed := `INSERT INTO runtime_log_settings(id,persistent,retention_days,max_rows,updated_at) VALUES(1,TRUE,30,100000,?)`
		switch s.dialect {
		case "sqlite":
			seed = `INSERT OR IGNORE INTO runtime_log_settings(id,persistent,retention_days,max_rows,updated_at) VALUES(1,TRUE,30,100000,?)`
		case "mysql":
			seed = `INSERT IGNORE INTO runtime_log_settings(id,persistent,retention_days,max_rows,updated_at) VALUES(1,TRUE,30,100000,?)`
		case "postgres":
			seed = `INSERT INTO runtime_log_settings(id,persistent,retention_days,max_rows,updated_at) VALUES(1,TRUE,30,100000,?) ON CONFLICT(id) DO NOTHING`
		}
		if _, err = tx.ExecContext(ctx, s.query(seed), time.Now().UTC()); err != nil {
			tx.Rollback()
			return err
		}
		if _, err = tx.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`), 4, time.Now().UTC()); err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 4
	}
	if version < 5 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		statements := []string{
			`CREATE TABLE IF NOT EXISTS binding_challenges (code VARCHAR(32) PRIMARY KEY, player_uuid VARCHAR(128) NOT NULL, server_id VARCHAR(36) NOT NULL DEFAULT '', group_id VARCHAR(128) NOT NULL DEFAULT '', expires_at TIMESTAMP NOT NULL, max_attempts INTEGER NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, consumed_at TIMESTAMP NULL, created_at TIMESTAMP NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS player_bindings (id VARCHAR(36) PRIMARY KEY, player_uuid VARCHAR(128) NOT NULL, server_id VARCHAR(36) NOT NULL DEFAULT '', platform_type VARCHAR(48) NOT NULL, account_id VARCHAR(128) NOT NULL, display_name VARCHAR(255) NOT NULL DEFAULT '', bound_at TIMESTAMP NOT NULL, UNIQUE(player_uuid, platform_type, server_id))`,
			`CREATE TABLE IF NOT EXISTS binding_audit (id VARCHAR(36) PRIMARY KEY, action VARCHAR(32) NOT NULL, player_uuid VARCHAR(128) NOT NULL, platform_type VARCHAR(48) NOT NULL DEFAULT '', account_id VARCHAR(128) NOT NULL DEFAULT '', occurred_at TIMESTAMP NOT NULL, detail VARCHAR(512) NOT NULL DEFAULT '')`,
			`CREATE INDEX idx_binding_player ON player_bindings(player_uuid)`,
			`CREATE INDEX idx_binding_challenge_expiry ON binding_challenges(expires_at)`,
		}
		for _, statement := range statements {
			if _, err = tx.ExecContext(ctx, statement); err != nil {
				tx.Rollback()
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`), 5, time.Now().UTC()); err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 5
	}
	if version < 6 {
		hasServerID, err := s.tableColumn(ctx, "player_bindings", "server_id")
		if err != nil {
			return err
		}
		if !hasServerID {
			tempExists, err := s.tableExists(ctx, "player_bindings_v6")
			if err != nil {
				return err
			}
			if tempExists {
				oldExists, err := s.tableExists(ctx, "player_bindings")
				if err != nil {
					return err
				}
				if oldExists {
					if _, err := s.db.ExecContext(ctx, `DROP TABLE player_bindings_v6`); err != nil {
						return err
					}
				} else {
					var count int
					if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM player_bindings_v6").Scan(&count); err != nil {
						return err
					}
					if count == 0 {
						return errors.New("empty player_bindings_v6 without source table: verify the database backup before migration")
					}
					if _, err := s.db.ExecContext(ctx, `ALTER TABLE player_bindings_v6 RENAME TO player_bindings`); err != nil {
						return err
					}
				}
			}
			hasServerID, err = s.tableColumn(ctx, "player_bindings", "server_id")
			if err != nil {
				return err
			}
			if !hasServerID {
				for _, statement := range []string{
					`CREATE TABLE player_bindings_v6 (id VARCHAR(36) PRIMARY KEY, player_uuid VARCHAR(128) NOT NULL, server_id VARCHAR(36) NOT NULL DEFAULT '', platform_type VARCHAR(48) NOT NULL, account_id VARCHAR(128) NOT NULL, display_name VARCHAR(255) NOT NULL DEFAULT '', bound_at TIMESTAMP NOT NULL, UNIQUE(player_uuid, platform_type))`,
					`INSERT INTO player_bindings_v6(id,player_uuid,server_id,platform_type,account_id,display_name,bound_at) SELECT id,player_uuid,'',platform_type,account_id,display_name,bound_at FROM player_bindings`,
					`DROP TABLE player_bindings`,
					`ALTER TABLE player_bindings_v6 RENAME TO player_bindings`,
				} {
					if _, err := s.db.ExecContext(ctx, statement); err != nil {
						return err
					}
				}
			}
		}
		if exists, err := s.indexExists(ctx, "player_bindings", "idx_binding_player"); err != nil {
			return err
		} else if !exists {
			if _, err := s.db.ExecContext(ctx, `CREATE INDEX idx_binding_player ON player_bindings(player_uuid)`); err != nil {
				return err
			}
		}
		if _, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`), 6, time.Now().UTC()); err != nil {
			return err
		}
	}
	if version < 7 {
		hasLevel, err := s.tableColumn(ctx, "runtime_log_settings", "level")
		if err != nil {
			return err
		}
		if !hasLevel {
			if _, err = s.db.ExecContext(ctx, `ALTER TABLE runtime_log_settings ADD COLUMN level VARCHAR(16) NOT NULL DEFAULT 'debug'`); err != nil {
				return err
			}
		}
		if _, err = s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`), 7, time.Now().UTC()); err != nil {
			return err
		}
		version = 7
	}
	if version < 8 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS social_groups (
            adapter_id VARCHAR(36) NOT NULL, peer_type VARCHAR(16) NOT NULL, peer_id VARCHAR(128) NOT NULL,
            name VARCHAR(255) NOT NULL, enabled BOOLEAN NOT NULL DEFAULT FALSE,
            commands_enabled BOOLEAN NOT NULL DEFAULT FALSE, updated_at TIMESTAMP NOT NULL,
            PRIMARY KEY(adapter_id,peer_type,peer_id))`); err == nil {
			_, err = tx.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 8, time.Now().UTC())
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 9 {
		if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS social_inbox (
            event_key VARCHAR(64) PRIMARY KEY, adapter_id VARCHAR(36) NOT NULL,
            payload TEXT NOT NULL, finished BOOLEAN NOT NULL DEFAULT FALSE,
            created_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL)`); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 9, time.Now().UTC()); err != nil {
			return err
		}
	}
	if version < 10 {
		hasColumn, err := s.socialAllowedColumn(ctx)
		if err != nil {
			return err
		}
		if !hasColumn {
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE social_groups ADD COLUMN allowed_commands TEXT`); err != nil {
				return err
			}
		}
		if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS command_executions (
            id VARCHAR(64) PRIMARY KEY, command_id VARCHAR(36) NOT NULL, adapter_id VARCHAR(36) NOT NULL,
            peer_type VARCHAR(16) NOT NULL, peer_id VARCHAR(128) NOT NULL, sender_id VARCHAR(128) NOT NULL,
            event_id VARCHAR(255) NOT NULL, state VARCHAR(32) NOT NULL, reason VARCHAR(128) NOT NULL,
            duration_ms BIGINT NOT NULL DEFAULT 0, updated_at TIMESTAMP NOT NULL)`); err != nil {
			return err
		}
		if err := s.socialIndexes(ctx); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 10, time.Now().UTC()); err != nil {
			return err
		}
	}
	if version < 11 {
		hasColumn, err := s.socialColumn(ctx, "activation_blocked")
		if err != nil {
			return err
		}
		if !hasColumn {
			// Old disabled rows cannot distinguish discovery from administrator
			// intent. Protect them on upgrade; future discoveries default to false.
			if _, err = s.db.ExecContext(ctx, `ALTER TABLE social_groups ADD COLUMN activation_blocked BOOLEAN NOT NULL DEFAULT FALSE`); err != nil {
				return err
			}
		}
		// A resumed upgrade may run after 17 already dropped the legacy columns, so
		// only backfill while the conversation-level switch still exists.
		hasEnabled, err := s.socialColumn(ctx, "enabled")
		if err != nil {
			return err
		}
		if hasEnabled {
			if _, err := s.db.ExecContext(ctx, `UPDATE social_groups SET activation_blocked=TRUE WHERE enabled=FALSE`); err != nil {
				return err
			}
		}
		if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS social_group_activations (
            event_key VARCHAR(64) PRIMARY KEY, adapter_id VARCHAR(36) NOT NULL,
            state VARCHAR(32) NOT NULL, reply_state VARCHAR(32) NOT NULL,
            updated_at TIMESTAMP NOT NULL)`); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 11, time.Now().UTC()); err != nil {
			return err
		}
	}
	if version < 12 {
		if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS binding_settings (
            id INTEGER PRIMARY KEY, max_players_per_account INTEGER NOT NULL,
            updated_at TIMESTAMP NOT NULL)`); err != nil {
			return err
		}
		// 单行表：id 固定为 1，首次升级时写入默认上限（2）。
		seed := `INSERT INTO binding_settings(id,max_players_per_account,updated_at) VALUES(1,2,?)`
		if s.dialect == "sqlite" {
			seed = `INSERT OR IGNORE INTO binding_settings(id,max_players_per_account,updated_at) VALUES(1,2,?)`
		} else if s.dialect == "mysql" {
			seed = `INSERT IGNORE INTO binding_settings(id,max_players_per_account,updated_at) VALUES(1,2,?)`
		} else {
			seed = `INSERT INTO binding_settings(id,max_players_per_account,updated_at) VALUES(1,2,?) ON CONFLICT(id) DO NOTHING`
		}
		if _, err := s.db.ExecContext(ctx, s.query(seed), time.Now().UTC()); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 12, time.Now().UTC()); err != nil {
			return err
		}
	}
	if version < 13 {
		// Commands and identities belong to a server. Empty scope is retained only
		// for development fixtures created before the server-scoped console.
		for _, target := range []struct{ table, column, statement string }{
			{"records", "server_id", `ALTER TABLE records ADD COLUMN server_id VARCHAR(36) NOT NULL DEFAULT ''`},
			{"command_executions", "server_id", `ALTER TABLE command_executions ADD COLUMN server_id VARCHAR(36) NOT NULL DEFAULT ''`},
			{"binding_audit", "server_id", `ALTER TABLE binding_audit ADD COLUMN server_id VARCHAR(36) NOT NULL DEFAULT ''`},
		} {
			hasColumn, err := s.tableColumn(ctx, target.table, target.column)
			if err != nil {
				return err
			}
			if !hasColumn {
				if _, err := s.db.ExecContext(ctx, target.statement); err != nil {
					return err
				}
			}
		}
		for _, statement := range []string{
			`CREATE TABLE IF NOT EXISTS server_social_groups (
				server_id VARCHAR(36) NOT NULL, adapter_id VARCHAR(36) NOT NULL,
				peer_type VARCHAR(16) NOT NULL, peer_id VARCHAR(128) NOT NULL,
				enabled BOOLEAN NOT NULL DEFAULT FALSE, commands_enabled BOOLEAN NOT NULL DEFAULT FALSE,
				allowed_commands TEXT, updated_at TIMESTAMP NOT NULL,
				PRIMARY KEY(server_id,adapter_id,peer_type,peer_id))`,
			`CREATE TABLE IF NOT EXISTS server_binding_settings (
				server_id VARCHAR(36) PRIMARY KEY, max_players_per_account INTEGER NOT NULL,
				updated_at TIMESTAMP NOT NULL)`,
		} {
			if _, err := s.db.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		if _, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 13, time.Now().UTC()); err != nil {
			return err
		}
	}
	if version < 14 {
		if err := s.migrateBindingScope(ctx); err != nil {
			return err
		}
	}
	if version < 16 {
		if err := s.migrateServerConversationScope(ctx); err != nil {
			return err
		}
	}
	if version < 17 {
		if err := s.migrateSocialDiscoveryScope(ctx); err != nil {
			return err
		}
	}
	if version < 18 {
		for _, stmt := range []string{
			`CREATE TABLE IF NOT EXISTS workspace_state (category VARCHAR(24) NOT NULL, owner_id VARCHAR(36) NOT NULL, item_id VARCHAR(240) NOT NULL, payload TEXT NOT NULL, PRIMARY KEY(category,owner_id,item_id))`,
			`CREATE TABLE IF NOT EXISTS workspace_audit (id VARCHAR(36) PRIMARY KEY,category VARCHAR(24) NOT NULL,owner_id VARCHAR(36) NOT NULL,item_id VARCHAR(240) NOT NULL,payload TEXT NOT NULL, occurred_at TIMESTAMP NOT NULL)`,
		} {
			if _, err := s.db.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		if _, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 18, time.Now().UTC()); err != nil {
			return err
		}
		version = 18
	}
	upgradeAccountKey := version >= 19 && version < 21
	if version < 19 {
		if err := s.migrateBindingAccountMultiplicity(ctx); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 19, time.Now().UTC()); err != nil {
			return err
		}
		version = 19
	}
	if version < 20 {
		for _, index := range []struct{ name, table, columns string }{
			{"idx_server_social_peer", "server_social_groups", "adapter_id,peer_type,peer_id,enabled"},
			{"idx_binding_challenge_player", "binding_challenges", "player_uuid,server_id,consumed_at"},
			{"idx_binding_audit_server_time", "binding_audit", "server_id,occurred_at"},
			{"idx_workspace_audit_owner_time", "workspace_audit", "owner_id,occurred_at"},
		} {
			if err := s.ensureIndex(ctx, index.table, index.name, index.columns); err != nil {
				return err
			}
		}
		if err := s.markMigration(ctx, 20); err != nil {
			return err
		}
	}
	if version < 21 {
		// A database already marked v19 or v20 may still have the v5 two-column key.
		if upgradeAccountKey {
			if err := s.migrateBindingAccountMultiplicity(ctx); err != nil {
				return err
			}
		}
		if err := s.ensureIndex(ctx, "records", "idx_records_server_updated", "kind,server_id,updated_at"); err != nil {
			return err
		}
		if err := s.markMigration(ctx, 21); err != nil {
			return err
		}
	}
	if version < 22 {
		if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS managed_server_jobs (
			id VARCHAR(64) PRIMARY KEY, server_id VARCHAR(36) NOT NULL, state VARCHAR(32) NOT NULL,
			stage VARCHAR(64) NOT NULL, progress INTEGER NOT NULL DEFAULT 0, message TEXT NOT NULL,
			error TEXT NOT NULL, payload TEXT NOT NULL, created_at TIMESTAMP NOT NULL,
			updated_at TIMESTAMP NOT NULL)`); err != nil {
			return err
		}
		if err := s.ensureIndex(ctx, "managed_server_jobs", "idx_managed_server_jobs_updated", "updated_at"); err != nil {
			return err
		}
		if err := s.markMigration(ctx, 22); err != nil {
			return err
		}
	}
	if version < 23 {
		for _, ddl := range []string{
			"CREATE TABLE IF NOT EXISTS route_config (id INTEGER PRIMARY KEY,revision BIGINT NOT NULL,detail TEXT NOT NULL)",
			"CREATE TABLE IF NOT EXISTS gateway_history (id VARCHAR(36) PRIMARY KEY,category VARCHAR(20) NOT NULL,at_ms BIGINT NOT NULL,detail TEXT NOT NULL)",
			"INSERT INTO route_config(id,revision,detail) SELECT 1,0,'{}' WHERE NOT EXISTS (SELECT 1 FROM route_config WHERE id=1)",
		} {
			if _, err := s.db.ExecContext(ctx, ddl); err != nil {
				return err
			}
		}
		if err := s.ensureIndex(ctx, "gateway_history", "idx_gateway_history_time", "category,at_ms"); err != nil {
			return err
		}
		if err := s.markMigration(ctx, 23); err != nil {
			return err
		}
	}
	if version < 24 {
		// Skill 内容最多 200000 字符、提示词最多 32000 字符，utf8mb4 下会超过
		// TEXT 的 64 KiB 上限；MySQL 需升级为 MEDIUMTEXT，SQLite/PostgreSQL 无需调整。
		if s.dialect == "mysql" {
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE records MODIFY COLUMN detail MEDIUMTEXT NOT NULL`); err != nil {
				return err
			}
		}
		if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ai_chat_targets (
			record_id VARCHAR(36) PRIMARY KEY,
			adapter_id VARCHAR(120) NOT NULL,
			peer_type VARCHAR(16) NOT NULL,
			peer_id VARCHAR(128) NOT NULL,
			UNIQUE(adapter_id, peer_type, peer_id))`); err != nil {
			return err
		}
		if err := s.backfillAIChatTargets(ctx); err != nil {
			return err
		}
		if err := s.markMigration(ctx, 24); err != nil {
			return err
		}
	}
	if version < 25 {
		// v24 可能已静默跳过历史重复/孤立配置，且 peer_id 仅允许 120 字符；
		// 升级时重新校验目标表，清理适配器已不存在的孤立配置，并统一为 128 字符。
		switch s.dialect {
		case "mysql":
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE ai_chat_targets MODIFY COLUMN peer_id VARCHAR(128) NOT NULL`); err != nil {
				return err
			}
		case "postgres":
			if _, err := s.db.ExecContext(ctx, `ALTER TABLE ai_chat_targets ALTER COLUMN peer_id TYPE VARCHAR(128)`); err != nil {
				return err
			}
		}
		if err := s.backfillAIChatTargets(ctx); err != nil {
			return err
		}
		return s.markMigration(ctx, 25)
	}
	return nil
}

// backfillAIChatTargets 为已有 ai-chats 记录补建唯一性约束行。
// 先清理适配器已不存在的历史孤立配置，再校验已有目标行：仅记录 ID 与会话目标
// 都一致才视为已迁移；存在重复配置或目标不一致时返回错误并列出相关记录，避免静默标记成功。
func (s *Store) backfillAIChatTargets(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	type chatEntry struct {
		id     string
		target aiChatTarget
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, detail FROM records WHERE kind='ai-chats' ORDER BY id`)
	if err != nil {
		return err
	}
	var entries []chatEntry
	allChatIDs := make(map[string]bool)
	for rows.Next() {
		var id, detail string
		if err := rows.Scan(&id, &detail); err != nil {
			rows.Close()
			return err
		}
		allChatIDs[id] = true
		if target, ok := parseAIChatTarget(detail); ok {
			entries = append(entries, chatEntry{id: id, target: target})
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	type storedTarget struct {
		recordID string
		target   aiChatTarget
	}
	targetRows, err := tx.QueryContext(ctx, `SELECT record_id, adapter_id, peer_type, peer_id FROM ai_chat_targets ORDER BY record_id`)
	if err != nil {
		return err
	}
	var stored []storedTarget
	for targetRows.Next() {
		var row storedTarget
		if err := targetRows.Scan(&row.recordID, &row.target.AdapterID, &row.target.PeerType, &row.target.PeerID); err != nil {
			targetRows.Close()
			return err
		}
		stored = append(stored, row)
	}
	if err := targetRows.Err(); err != nil {
		targetRows.Close()
		return err
	}
	targetRows.Close()

	existingByRecord := make(map[string]aiChatTarget, len(stored))
	for _, row := range stored {
		if !allChatIDs[row.recordID] {
			if _, err := tx.ExecContext(ctx, s.query(`DELETE FROM ai_chat_targets WHERE record_id=?`), row.recordID); err != nil {
				return err
			}
			continue
		}
		existingByRecord[row.recordID] = row.target
	}

	var orphanIDs []string
	valid := make([]chatEntry, 0, len(entries))
	for _, entry := range entries {
		var adapterID string
		err := tx.QueryRowContext(ctx, s.query(`SELECT id FROM records WHERE kind='adapters' AND id=?`), entry.target.AdapterID).Scan(&adapterID)
		if errors.Is(err, sql.ErrNoRows) {
			orphanIDs = append(orphanIDs, entry.id)
			continue
		}
		if err != nil {
			return err
		}
		entry.target.AdapterID = adapterID
		valid = append(valid, entry)
	}
	for _, id := range orphanIDs {
		if _, err := tx.ExecContext(ctx, s.query(`DELETE FROM records WHERE kind='ai-chats' AND id=?`), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.query(`DELETE FROM ai_chat_targets WHERE record_id=?`), id); err != nil {
			return err
		}
		delete(existingByRecord, id)
	}

	entryByID := make(map[string]aiChatTarget, len(valid))
	for _, entry := range valid {
		entryByID[entry.id] = entry.target
	}
	for recordID := range existingByRecord {
		if _, ok := entryByID[recordID]; !ok {
			if _, err := tx.ExecContext(ctx, s.query(`DELETE FROM ai_chat_targets WHERE record_id=?`), recordID); err != nil {
				return err
			}
			delete(existingByRecord, recordID)
		}
	}
	for _, entry := range valid {
		existing, ok := existingByRecord[entry.id]
		if !ok {
			continue
		}
		if !strings.EqualFold(existing.AdapterID, entry.target.AdapterID) || existing.PeerType != entry.target.PeerType || existing.PeerID != entry.target.PeerID {
			return fmt.Errorf(
				"AI 对话配置目标冲突：记录 %s 的目标表为 %s/%s/%s，但配置内容为 %s/%s/%s；请修正 ai_chat_targets 或配置记录后重新启动",
				entry.id, existing.AdapterID, existing.PeerType, existing.PeerID,
				entry.target.AdapterID, entry.target.PeerType, entry.target.PeerID,
			)
		}
	}
	owners := make(map[[3]string]string, len(valid))
	for _, entry := range valid {
		key := [3]string{entry.target.AdapterID, entry.target.PeerType, entry.target.PeerID}
		if first, ok := owners[key]; ok {
			return fmt.Errorf(
				"AI 对话配置目标冲突：记录 %s 与 %s 均指向会话 %s/%s/%s；请删除或修正重复的 ai-chats 记录后重新启动",
				first, entry.id, entry.target.AdapterID, entry.target.PeerType, entry.target.PeerID,
			)
		}
		owners[key] = entry.id
	}
	for _, entry := range valid {
		if existing, ok := existingByRecord[entry.id]; ok {
			if existing.AdapterID != entry.target.AdapterID {
				if _, err := tx.ExecContext(ctx, s.query(`UPDATE ai_chat_targets SET adapter_id=? WHERE record_id=?`), entry.target.AdapterID, entry.id); err != nil {
					return err
				}
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, s.query(`INSERT INTO ai_chat_targets(record_id,adapter_id,peer_type,peer_id) VALUES(?,?,?,?)`),
			entry.id, entry.target.AdapterID, entry.target.PeerType, entry.target.PeerID); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("AI 对话配置目标冲突：记录 %s 的会话目标 %s/%s/%s 已被占用；请删除或修正重复的 ai-chats 记录后重新启动", entry.id, entry.target.AdapterID, entry.target.PeerType, entry.target.PeerID)
			}
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) markMigration(ctx context.Context, version int) error {
	_, err := s.db.ExecContext(ctx, s.query("INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)"), version, time.Now().UTC())
	if err != nil {
		var v int
		if s.db.QueryRowContext(ctx, s.query("SELECT version FROM schema_migrations WHERE version=?"), version).Scan(&v) == nil {
			return nil
		}
	}
	return err
}
func (s *Store) ensureIndex(ctx context.Context, table, name, columns string) error {
	prefix := "CREATE INDEX IF NOT EXISTS "
	if s.dialect == "mysql" {
		exists, err := s.indexExists(ctx, table, name)
		if err != nil || exists {
			return err
		}
		prefix = "CREATE INDEX "
	}
	_, err := s.db.ExecContext(ctx, prefix+name+" ON "+table+"("+columns+")")
	if err != nil {
		if exists, _ := s.indexExists(ctx, table, name); exists {
			return nil
		}
	}
	return err
}

func (s *Store) Dialect() string { return s.dialect }
func (s *Store) Close() error    { return s.db.Close() }

// Get loads a single record by kind and id.
func (s *Store) query(statement string) string {
	if s.dialect != "postgres" {
		return statement
	}
	var out strings.Builder
	arg := 1
	for _, ch := range statement {
		if ch == '?' {
			fmt.Fprintf(&out, "$%d", arg)
			arg++
		} else {
			out.WriteRune(ch)
		}
	}
	return out.String()
}
