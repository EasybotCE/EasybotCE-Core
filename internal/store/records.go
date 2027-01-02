package store

import (
	"context"

	"database/sql"
	"easybot/internal/model"
	"encoding/json"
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

// CommandPreview is a request-local lookup for legacy command validation.
// Only the referenced identity owners and target server links are needed.
// Actual assignment always uses a fresh transactional CommandSnapshot.
type CommandPreview struct {
	*Store
	server Record
	owners map[string]string
	links  map[[3]string]bool
}

func (s *Store) CommandPreview(ctx context.Context, serverID string, ids []string, needLinks bool) (*CommandPreview, error) {
	server, err := s.Get(ctx, "servers", serverID)
	if err != nil {
		return nil, err
	}
	view := &CommandPreview{Store: s, server: server, owners: make(map[string]string), links: make(map[[3]string]bool)}
	// The legacy API also supports unpaginated reads.
	for len(ids) > 0 {
		n := min(500, len(ids))
		args := make([]any, n)
		for i, id := range ids[:n] {
			args[i] = id
		}
		ids = ids[n:]
		marks := strings.TrimSuffix(strings.Repeat("?,", n), ",")
		rows, err := s.db.QueryContext(ctx, s.query("SELECT id,server_id FROM records WHERE kind='command-identities' AND id IN ("+marks+")"), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, owner string
			if err := rows.Scan(&id, &owner); err != nil {
				rows.Close()
				return nil, err
			}
			view.owners[id] = owner
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	if needLinks {
		rows, err := s.db.QueryContext(ctx, s.query("SELECT adapter_id,peer_type,peer_id FROM server_social_groups WHERE server_id=?"), serverID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var key [3]string
			if err := rows.Scan(&key[0], &key[1], &key[2]); err != nil {
				return nil, err
			}
			view.links[key] = true
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return view, nil
}

func (v *CommandPreview) Get(_ context.Context, kind, id string) (Record, error) {
	if kind == "servers" && id == v.server.ID {
		return v.server, nil
	}
	if owner, ok := v.owners[id]; kind == "command-identities" && ok {
		return Record{ID: id, Kind: kind, ServerID: owner}, nil
	}
	return Record{}, sql.ErrNoRows
}

func (v *CommandPreview) ServerHasConversation(_ context.Context, serverID, adapterID, peerType, peerID string) (bool, error) {
	return serverID == v.server.ID && v.links[[3]string{adapterID, peerType, peerID}], nil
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

// ServerRevision invalidates Bridge authorization after a local server change.
// The periodic check also covers changes made by other database clients.
func (s *Store) ServerRevision() uint64 { return s.serverRevision.Load() }

// ConfigRevision invalidates derived routing state after any local record or
// server/group link change. It is separate from ServerRevision because Bridge
// authorization only depends on server records.
func (s *Store) ConfigRevision() uint64 { return s.configRevision.Load() }

func (s *Store) Save(ctx context.Context, item Record) (Record, error) {
	if item.Kind == "ai-chats" {
		return s.saveAIChat(ctx, item)
	}
	saved, err := s.saveRecord(ctx, s.db, item)
	if err == nil {
		s.configRevision.Add(1)
		if item.Kind == "servers" && item.ID != "" {
			s.serverRevision.Add(1)
		}
	}
	return saved, err
}

type aiChatTarget struct {
	AdapterID string `json:"adapterId"`
	PeerType  string `json:"peerType"`
	PeerID    string `json:"peerId"`
}

func parseAIChatTarget(detail string) (aiChatTarget, bool) {
	var target aiChatTarget
	if json.Unmarshal([]byte(detail), &target) != nil {
		return target, false
	}
	if target.AdapterID == "" || target.PeerType == "" || target.PeerID == "" {
		return target, false
	}
	return target, true
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "unique constraint") ||
		strings.Contains(message, "duplicate entry") ||
		strings.Contains(message, "duplicate key")
}

// saveAIChat 在同一事务中写入配置与群聊唯一目标表，数据库唯一约束保证
// 多实例并发下同一群聊也只能存在一条 AI 对话配置。
func (s *Store) saveAIChat(ctx context.Context, item Record) (Record, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Record{}, err
	}
	defer tx.Rollback()
	saved, err := s.saveRecord(ctx, tx, item)
	if err != nil {
		return Record{}, err
	}
	if _, err := tx.ExecContext(ctx, s.query(`DELETE FROM ai_chat_targets WHERE record_id=?`), saved.ID); err != nil {
		return Record{}, err
	}
	if target, ok := parseAIChatTarget(saved.Detail); ok {
		if _, err := tx.ExecContext(ctx, s.query(`INSERT INTO ai_chat_targets(record_id,adapter_id,peer_type,peer_id) VALUES(?,?,?,?)`), saved.ID, target.AdapterID, target.PeerType, target.PeerID); err != nil {
			if isUniqueViolation(err) {
				return Record{}, model.ErrDuplicateAIChat
			}
			return Record{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Record{}, err
	}
	s.configRevision.Add(1)
	return saved, nil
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
		if kind == "servers" {
			// Serialize with ApplyRoutes without changing the topology revision.
			if _, err := tx.ExecContext(ctx, "UPDATE route_config SET revision=revision WHERE id=1"); err != nil {
				return err
			}
			if err := checkServerRoutes(ctx, tx, id); err != nil {
				return err
			}
		}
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
		if kind == "adapters" {
			// 适配器删除后，其群聊配置在控制台不可访问；同步清理以释放模型/Skill 引用。
			rows, err := tx.QueryContext(ctx, `SELECT id, detail FROM records WHERE kind='ai-chats'`)
			if err != nil {
				return err
			}
			var chatIDs []string
			for rows.Next() {
				var chatID, detail string
				if err := rows.Scan(&chatID, &detail); err != nil {
					rows.Close()
					return err
				}
				if target, ok := parseAIChatTarget(detail); ok && strings.EqualFold(target.AdapterID, id) {
					chatIDs = append(chatIDs, chatID)
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
			for _, chatID := range chatIDs {
				if _, err := tx.ExecContext(ctx, s.query(`DELETE FROM records WHERE kind='ai-chats' AND id=?`), chatID); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, s.query(`DELETE FROM ai_chat_targets WHERE record_id=?`), chatID); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, s.query(`DELETE FROM ai_chat_targets WHERE adapter_id=?`), id); err != nil {
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		s.configRevision.Add(1)
		if kind == "servers" {
			s.serverRevision.Add(1)
		}
		return nil
	}
	if kind == "ai-chats" {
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
		if _, err := tx.ExecContext(ctx, s.query(`DELETE FROM ai_chat_targets WHERE record_id=?`), id); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		s.configRevision.Add(1)
		return nil
	}
	result, err := s.db.ExecContext(ctx, s.query(`DELETE FROM records WHERE kind=? AND id=?`), kind, id)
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
	s.configRevision.Add(1)
	return nil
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

// UpdateServerDetail serializes read-modify-write with binding policy changes.
func (s *Store) UpdateServerDetail(ctx context.Context, id string, update func(string) (string, error)) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := "SELECT detail FROM records WHERE kind='servers' AND id=?"
	if s.dialect != "sqlite" {
		query += " FOR UPDATE"
	}
	var raw string
	if err := tx.QueryRowContext(ctx, s.query(query), id).Scan(&raw); err != nil {
		return err
	}
	next, err := update(raw)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.query("UPDATE records SET detail=?,updated_at=? WHERE kind='servers' AND id=?"), next, time.Now().UTC(), id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.configRevision.Add(1)
	s.serverRevision.Add(1)
	return nil
}
