package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"strings"
	"time"

	"easybot/internal/model"
	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	sqlite "modernc.org/sqlite"
)

var (
	ErrCrossPlatformConfirmationRequired = model.ErrCrossPlatformConfirmationRequired
	ErrBindingLimit                      = model.ErrBindingLimit
	ErrChallengeInvalid                  = model.ErrChallengeInvalid
	ErrBindingConflict                   = model.ErrBindingConflict
	ErrBindingNotFound                   = model.ErrBindingNotFound
)

type Binding = model.Binding
type BindingChallenge = model.BindingChallenge

func (s *Store) CreateBindingChallenge(ctx context.Context, playerUUID, serverID, groupID string, ttl time.Duration, maxAttempts int) (BindingChallenge, error) {
	return s.StartBinding(ctx, playerUUID, "", serverID, ttl, maxAttempts)
}

// StartBinding reuses a live per-player challenge, matching the plugin workflow.
func (s *Store) StartBinding(ctx context.Context, playerUUID, playerName, serverID string, ttl time.Duration, maxAttempts int) (BindingChallenge, error) {
	playerUUID, playerName, serverID = strings.TrimSpace(playerUUID), strings.TrimSpace(playerName), strings.TrimSpace(serverID)
	if playerUUID == "" && playerName != "" {
		playerUUID = "name:" + strings.ToLower(playerName)
	}
	if playerUUID == "" || len(playerUUID) > 128 || len(serverID) > 36 || ttl < time.Minute || ttl > 30*time.Minute || maxAttempts < 1 || maxAttempts > 10 {
		return BindingChallenge{}, errors.New("invalid binding challenge parameters")
	}
	if serverID != "" {
		var enabled bool
		err := s.db.QueryRowContext(ctx, s.query(`SELECT enabled FROM records WHERE kind='servers' AND id=?`), serverID).Scan(&enabled)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !enabled {
			return BindingChallenge{}, ErrChallengeInvalid
		}
		if err != nil {
			return BindingChallenge{}, err
		}
	}
	now := time.Now().UTC()
	var result BindingChallenge
	err := s.db.QueryRowContext(ctx, s.query(`SELECT code,player_uuid,server_id,group_id,expires_at FROM binding_challenges WHERE player_uuid=? AND server_id=? AND consumed_at IS NULL AND attempts<max_attempts ORDER BY created_at DESC LIMIT 1`), playerUUID, serverID).Scan(&result.Code, &result.PlayerUUID, &result.ServerID, &result.GroupID, &result.ExpiresAt)
	if err == nil && now.Before(result.ExpiresAt) {
		result.PlayerName = playerName
		return result, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return BindingChallenge{}, err
	}
	for i := 0; i < 10; i++ {
		var random [3]byte
		if _, err = rand.Read(random[:]); err != nil {
			return BindingChallenge{}, err
		}
		code := strings.ToUpper(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(random[:]))[:4]
		expires := now.Add(ttl)
		_, err = s.db.ExecContext(ctx, s.query(`INSERT INTO binding_challenges(code,player_uuid,server_id,group_id,expires_at,max_attempts,attempts,created_at) VALUES(?,?,?,?,?,?,0,?)`), code, playerUUID, serverID, "", expires, maxAttempts, now)
		if err == nil {
			return BindingChallenge{Code: code, PlayerUUID: playerUUID, PlayerName: playerName, ServerID: serverID, ExpiresAt: expires}, nil
		}
	}
	return BindingChallenge{}, err
}

func (s *Store) ConfirmBinding(ctx context.Context, code, platformType, accountID, displayName, groupID string) (Binding, error) {
	return s.confirmBinding(ctx, "", nil, code, platformType, accountID, displayName)
}

func (s *Store) ConfirmBindingForServer(ctx context.Context, serverID, code, platformType, accountID, displayName, groupID string) (Binding, error) {
	serverID = strings.TrimSpace(serverID)
	if serverID == "" {
		return Binding{}, ErrChallengeInvalid
	}
	return s.confirmBinding(ctx, serverID, nil, code, platformType, accountID, displayName)
}

type bindingConversation struct{ adapterID, peerType, peerID string }

// ConfirmBindingFromConversation uses the challenge's server as the binding
// owner. An optional expectedServerID further restricts explicitly scoped callers;
// shared conversations do not inherit their command consumer's server scope.
func (s *Store) ConfirmBindingFromConversation(ctx context.Context, expectedServerID, code, platformType, accountID, displayName, adapterID, peerType, peerID string) (Binding, error) {
	expectedServerID = strings.TrimSpace(expectedServerID)
	adapterID, peerType, peerID = strings.TrimSpace(adapterID), strings.TrimSpace(peerType), strings.TrimSpace(peerID)
	if adapterID == "" || peerID == "" || (peerType != "group" && peerType != "channel" && peerType != "private") {
		return Binding{}, ErrChallengeInvalid
	}
	return s.confirmBinding(ctx, expectedServerID, &bindingConversation{adapterID, peerType, peerID}, code, platformType, accountID, displayName)
}

func (s *Store) confirmBinding(ctx context.Context, expectedServerID string, conversation *bindingConversation, code, platformType, accountID, displayName string) (Binding, error) {
	code, platformType, accountID = strings.TrimSpace(strings.ToUpper(code)), strings.TrimSpace(model.Platform(platformType)), strings.TrimSpace(accountID)
	displayName = strings.TrimSpace(displayName)
	if code == "" || platformType == "" || accountID == "" || len(platformType) > 48 || len(accountID) > 128 || len(displayName) > 255 {
		return Binding{}, ErrChallengeInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Binding{}, err
	}
	defer tx.Rollback()
	var playerUUID, serverID, allowedGroup string
	var expires time.Time
	var attempts, maxAttempts int
	var consumed sql.NullTime
	query := `SELECT player_uuid,server_id,group_id,expires_at,attempts,max_attempts,consumed_at FROM binding_challenges WHERE code=?`
	if s.dialect != "sqlite" {
		query += ` FOR UPDATE`
	}
	err = tx.QueryRowContext(ctx, s.query(query), code).Scan(&playerUUID, &serverID, &allowedGroup, &expires, &attempts, &maxAttempts, &consumed)
	if errors.Is(err, sql.ErrNoRows) {
		return Binding{}, ErrChallengeInvalid
	}
	if err != nil {
		return Binding{}, err
	}
	if (conversation == nil && expectedServerID != serverID) || (conversation != nil && expectedServerID != "" && expectedServerID != serverID) || consumed.Valid || !time.Now().UTC().Before(expires) || attempts >= maxAttempts {
		return Binding{}, ErrChallengeInvalid
	}
	// The server row also serializes quota checks across distinct challenges on
	// databases with multiple writers. Disabled servers cannot consume challenges.
	if serverID != "" {
		var enabled bool
		query := `SELECT enabled FROM records WHERE kind='servers' AND id=?`
		if s.dialect != "sqlite" {
			query += ` FOR UPDATE`
		}
		err = tx.QueryRowContext(ctx, s.query(query), serverID).Scan(&enabled)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !enabled {
			return Binding{}, ErrChallengeInvalid
		}
		if err != nil {
			return Binding{}, err
		}
	}
	if conversation != nil {
		var active int
		err = tx.QueryRowContext(ctx, s.query(`SELECT 1 FROM server_social_groups sg JOIN records r ON r.id=sg.server_id AND r.kind='servers' AND r.enabled=TRUE WHERE sg.server_id=? AND sg.adapter_id=? AND sg.peer_type=? AND sg.peer_id=? AND sg.enabled=TRUE`), serverID, conversation.adapterID, conversation.peerType, conversation.peerID).Scan(&active)
		if serverID == "" || errors.Is(err, sql.ErrNoRows) {
			return Binding{}, ErrChallengeInvalid
		}
		if err != nil {
			return Binding{}, err
		}
	}
	// Increment attempts for every well-formed attempt. A uniqueness conflict does
	// not reveal which identity already owns the platform account.
	if _, err = tx.ExecContext(ctx, s.query(`UPDATE binding_challenges SET attempts=attempts+1 WHERE code=? AND consumed_at IS NULL`), code); err != nil {
		return Binding{}, err
	}
	reject := func(reason error) (Binding, error) {
		if commitErr := tx.Commit(); commitErr != nil {
			return Binding{}, commitErr
		}
		return Binding{}, reason
	}
	var samePlayerPlatform int
	err = tx.QueryRowContext(ctx, s.query(`SELECT COUNT(*) FROM player_bindings WHERE player_uuid=? AND CASE WHEN LOWER(TRIM(platform_type))='onebot11' THEN 'qq' ELSE LOWER(TRIM(platform_type)) END=? AND server_id=?`), playerUUID, model.Platform(platformType), serverID).Scan(&samePlayerPlatform)
	if err != nil {
		return Binding{}, err
	}
	if samePlayerPlatform > 0 {
		return reject(ErrBindingConflict)
	}
	var platformCount int
	err = tx.QueryRowContext(ctx, s.query(`SELECT COUNT(DISTINCT platform_type) FROM player_bindings WHERE player_uuid=? AND server_id=?`), playerUUID, serverID).Scan(&platformCount)
	if err != nil {
		return Binding{}, err
	}
	if platformCount > 0 {
		return reject(ErrCrossPlatformConfirmationRequired)
	}
	var accountPlayers int
	err = tx.QueryRowContext(ctx, s.query(`SELECT COUNT(DISTINCT player_uuid) FROM player_bindings WHERE CASE WHEN LOWER(TRIM(platform_type))='onebot11' THEN 'qq' ELSE LOWER(TRIM(platform_type)) END=? AND account_id=? AND server_id=?`), model.Platform(platformType), accountID, serverID).Scan(&accountPlayers)
	if err != nil {
		return Binding{}, err
	}
	limit := model.DefaultMaxPlayersPerAccount
	if serverID != "" {
		err = tx.QueryRowContext(ctx, s.query(`SELECT max_players_per_account FROM server_binding_settings WHERE server_id=?`), serverID).Scan(&limit)
		if errors.Is(err, sql.ErrNoRows) {
			limit = model.DefaultMaxPlayersPerAccount
			err = nil
		}
		if err != nil {
			return Binding{}, err
		}
		limit = model.ClampPlayersPerAccount(limit)
	} else {
		// Development fixtures without a server retain the legacy global policy.
		limit, err = s.maxPlayersPerAccountTx(ctx, tx)
		if err != nil {
			return Binding{}, err
		}
	}
	if accountPlayers >= limit {
		return reject(ErrBindingLimit)
	}
	now := time.Now().UTC()
	id := uuid.NewString()
	if _, err = tx.ExecContext(ctx, s.query(`INSERT INTO player_bindings(id,player_uuid,server_id,platform_type,account_id,display_name,bound_at) VALUES(?,?,?,?,?,?,?)`), id, playerUUID, serverID, platformType, accountID, displayName, now); err != nil {
		if isBindingUniqueViolation(err) {
			return Binding{}, ErrBindingConflict
		}
		return Binding{}, err
	}
	consumption, err := tx.ExecContext(ctx, s.query(`UPDATE binding_challenges SET consumed_at=? WHERE code=? AND consumed_at IS NULL`), now, code)
	if err != nil {
		return Binding{}, err
	}
	consumedCount, err := consumption.RowsAffected()
	if err != nil {
		return Binding{}, err
	}
	if consumedCount != 1 {
		return Binding{}, ErrChallengeInvalid
	}
	if _, err = tx.ExecContext(ctx, s.query(`INSERT INTO binding_audit(id,action,player_uuid,platform_type,account_id,occurred_at,detail,server_id) VALUES(?,?,?,?,?,?,?,?)`), uuid.NewString(), "bind", playerUUID, platformType, accountID, now, "", serverID); err != nil {
		return Binding{}, err
	}
	if err = tx.Commit(); err != nil {
		return Binding{}, err
	}
	return Binding{ID: id, PlayerUUID: playerUUID, ServerID: serverID, PlatformType: platformType, AccountID: accountID, DisplayName: displayName, BoundAt: now}, nil
}

func isBindingUniqueViolation(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062
	}
	var postgresErr *pgconn.PgError
	if errors.As(err, &postgresErr) {
		return postgresErr.Code == "23505"
	}
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == 19
}

func (s *Store) ListBindings(ctx context.Context) ([]Binding, error) {
	return s.listBindings(ctx, "", "")
}

func (s *Store) ListBindingsForServer(ctx context.Context, serverID string) ([]Binding, error) {
	return s.listBindings(ctx, serverID, "")
}

// Include ambiguous legacy numeric identities so cleanup can fail closed.
func (s *Store) CleanupBindings(ctx context.Context, serverID, target string) ([]Binding, error) {
	return s.listBindings(ctx, serverID, target)
}

func (s *Store) listBindings(ctx context.Context, serverID, target string) ([]Binding, error) {
	statement := `SELECT id,player_uuid,server_id,platform_type,account_id,display_name,bound_at FROM player_bindings`
	statement += ` WHERE server_id=?`
	args := []any{serverID}
	if target != "" {
		statement += ` AND (account_id=? OR LOWER(account_id) LIKE '%e+%')`
		args = append(args, target)
	}
	statement += ` ORDER BY bound_at DESC`
	rows, err := s.db.QueryContext(ctx, s.query(statement), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Binding{}
	for rows.Next() {
		var b Binding
		if err = rows.Scan(&b.ID, &b.PlayerUUID, &b.ServerID, &b.PlatformType, &b.AccountID, &b.DisplayName, &b.BoundAt); err != nil {
			return nil, err
		}
		items = append(items, b)
	}
	return items, rows.Err()
}

func (s *Store) DeleteBinding(ctx context.Context, id string) error {
	return s.deleteBinding(ctx, "", id)
}

func (s *Store) DeleteBindingForServer(ctx context.Context, serverID, id string) error {
	if serverID == "" {
		return ErrBindingNotFound
	}
	return s.deleteBinding(ctx, serverID, id)
}

func (s *Store) deleteBinding(ctx context.Context, serverID, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var b Binding
	err = tx.QueryRowContext(ctx, s.query(`SELECT id,player_uuid,server_id,platform_type,account_id FROM player_bindings WHERE id=? AND server_id=?`), id, serverID).Scan(&b.ID, &b.PlayerUUID, &b.ServerID, &b.PlatformType, &b.AccountID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrBindingNotFound
	}
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, s.query(`DELETE FROM player_bindings WHERE id=? AND server_id=?`), id, serverID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return ErrBindingNotFound
	}
	if _, err = tx.ExecContext(ctx, s.query(`INSERT INTO binding_audit(id,action,player_uuid,platform_type,account_id,occurred_at,detail,server_id) VALUES(?,?,?,?,?,?,?,?)`), uuid.NewString(), "unbind", b.PlayerUUID, b.PlatformType, b.AccountID, time.Now().UTC(), "", b.ServerID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) IsPlayerBound(ctx context.Context, playerUUID string) (bool, error) {
	return s.IsPlayerBoundForServer(ctx, "", playerUUID)
}

func (s *Store) IsPlayerBoundForServer(ctx context.Context, serverID, playerUUID string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, s.query(`SELECT COUNT(*) FROM player_bindings WHERE server_id=? AND player_uuid=?`), serverID, playerUUID).Scan(&count)
	return count > 0, err
}

// IsAccountBoundForServer reports whether a social account owns at least one
// player binding on the given server. It is the read-only check used by commands
// that require a bound player identity.
func (s *Store) IsAccountBoundForServer(ctx context.Context, serverID, platformType, accountID string) (bool, error) {
	if serverID == "" || accountID == "" {
		return false, nil
	}
	var count int
	err := s.db.QueryRowContext(ctx, s.query(`SELECT COUNT(*) FROM player_bindings WHERE server_id=? AND CASE WHEN LOWER(TRIM(platform_type))='onebot11' THEN 'qq' ELSE LOWER(TRIM(platform_type)) END=? AND account_id=?`), serverID, model.Platform(platformType), accountID).Scan(&count)
	return count > 0, err
}

func (s *Store) SocialAccountForPlayer(ctx context.Context, serverID, playerUUID string) (Binding, error) {
	var b Binding
	err := s.db.QueryRowContext(ctx, s.query(`SELECT id,player_uuid,server_id,platform_type,account_id,display_name,bound_at FROM player_bindings WHERE server_id=? AND player_uuid=? ORDER BY bound_at,id LIMIT 1`), serverID, playerUUID).Scan(&b.ID, &b.PlayerUUID, &b.ServerID, &b.PlatformType, &b.AccountID, &b.DisplayName, &b.BoundAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Binding{}, ErrBindingNotFound
	}
	return b, err
}

// BoundPlayerNames returns only known names for the Java GET_BIND_INFO response.
// UUID-only records cannot be safely resolved to names here.
func (s *Store) BoundPlayerNames(ctx context.Context, serverID, platform, accountID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT player_uuid FROM player_bindings
        WHERE server_id=? AND account_id=? AND CASE WHEN LOWER(TRIM(platform_type))='onebot11' THEN 'qq' ELSE LOWER(TRIM(platform_type)) END=?
        AND player_uuid LIKE 'name:%' ORDER BY bound_at,id`), serverID, accountID, model.Platform(platform))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var identity string
		if err := rows.Scan(&identity); err != nil {
			return nil, err
		}
		if name, ok := strings.CutPrefix(identity, "name:"); ok && name != "" {
			names = append(names, name)
		}
	}
	return names, rows.Err()
}

// ServerPlayerBindingForAccount resolves the Minecraft player bound to one
// social account on one server. It returns bound=false when the account has no
// binding there, so template context can distinguish "not bound" from "bound".
func (s *Store) ServerPlayerBindingForAccount(ctx context.Context, serverID, platformType, accountID string) (playerUUID, playerName string, bound bool, err error) {
	if serverID == "" || accountID == "" {
		return "", "", false, nil
	}
	err = s.db.QueryRowContext(ctx, s.query(`SELECT player_uuid, display_name FROM player_bindings WHERE server_id=? AND CASE WHEN LOWER(TRIM(platform_type))='onebot11' THEN 'qq' ELSE LOWER(TRIM(platform_type)) END=? AND account_id=? ORDER BY bound_at,id LIMIT 1`), serverID, model.Platform(platformType), accountID).Scan(&playerUUID, &playerName)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return playerUUID, playerName, true, nil
}

// MaxPlayersPerAccount 读取管理员配置的单账号可绑定玩家上限。
// 迁移会写入种子行；即使行缺失也回落到默认值，避免旧库或手工清理后报错。
func (s *Store) MaxPlayersPerAccount(ctx context.Context) (int, error) {
	var value int
	err := s.db.QueryRowContext(ctx, `SELECT max_players_per_account FROM binding_settings WHERE id=1`).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DefaultMaxPlayersPerAccount, nil
	}
	if err != nil {
		return 0, err
	}
	return model.ClampPlayersPerAccount(value), nil
}

func (s *Store) maxPlayersPerAccountTx(ctx context.Context, tx *sql.Tx) (int, error) {
	var value int
	err := tx.QueryRowContext(ctx, `SELECT max_players_per_account FROM binding_settings WHERE id=1`).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DefaultMaxPlayersPerAccount, nil
	}
	if err != nil {
		return 0, err
	}
	return model.ClampPlayersPerAccount(value), nil
}

// SetMaxPlayersPerAccount 持久化上限；返回值是收敛后的规范值。
// 使用各方言的 upsert 而非「先 UPDATE 再 COUNT」，避免并发首写产生重复行。
func (s *Store) SetMaxPlayersPerAccount(ctx context.Context, value int) (int, error) {
	value = model.ClampPlayersPerAccount(value)
	now := time.Now().UTC()
	// SQLite 与 PostgreSQL 都支持 ON CONFLICT；MySQL 需要 ON DUPLICATE KEY。
	statement := `INSERT INTO binding_settings(id,max_players_per_account,updated_at) VALUES(1,?,?) ON CONFLICT(id) DO UPDATE SET max_players_per_account=excluded.max_players_per_account, updated_at=excluded.updated_at`
	if s.dialect == "mysql" {
		statement = `INSERT INTO binding_settings(id,max_players_per_account,updated_at) VALUES(1,?,?) ON DUPLICATE KEY UPDATE max_players_per_account=VALUES(max_players_per_account), updated_at=VALUES(updated_at)`
	}
	if _, err := s.db.ExecContext(ctx, s.query(statement), value, now); err != nil {
		return 0, err
	}
	return value, nil
}

func (s *Store) BindingAudit(ctx context.Context, limit int) ([]map[string]any, error) {
	return s.bindingAudit(ctx, "", limit)
}

func (s *Store) BindingAuditForServer(ctx context.Context, serverID string, limit int) ([]map[string]any, error) {
	return s.bindingAudit(ctx, serverID, limit)
}

func (s *Store) bindingAudit(ctx context.Context, serverID string, limit int) ([]map[string]any, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	statement := `SELECT action,player_uuid,platform_type,account_id,occurred_at,detail,server_id FROM binding_audit`
	statement += ` WHERE server_id=?`
	args := []any{serverID}
	statement += ` ORDER BY occurred_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.query(statement), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var action, player, platform, account, detail, server string
		var at time.Time
		if err = rows.Scan(&action, &player, &platform, &account, &at, &detail, &server); err != nil {
			return nil, err
		}
		items = append(items, map[string]any{"action": action, "playerUuid": player, "platformType": platform, "accountId": account, "occurredAt": at, "detail": detail, "serverId": server})
	}
	return items, rows.Err()
}
