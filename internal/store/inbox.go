package store

import (
	"context"
	"crypto/sha256"
	"easybot/internal/adapter/types"
	"easybot/internal/model"
	"encoding/hex"
	"encoding/json"
	"github.com/google/uuid"
	"time"
)

// Pending payloads survive restart. Completed payloads are erased, retaining
// only a short-lived receipt to suppress platform redelivery.
func (s *Store) EnqueueSocial(ctx context.Context, id string, e types.Event) error {
	// Only scoped notice/request plugin events promise the upstream payload.
	// Never retain an extra copy of a message body in the durable inbox.
	if (e.Type != "notice" && e.Type != "request") || (e.Platform != "qq" && e.Platform != "qqbot") ||
		len(e.Raw) > 32<<10 || !json.Valid(e.Raw) {
		e.Raw = nil
	}
	eventID := e.ID
	if eventID == "" {
		eventID = e.MessageID
	}
	if eventID == "" {
		eventID = uuid.NewString()
		e.ID = eventID
	}
	data, err := json.Marshal(e)
	// MySQL TEXT is limited to 65535 bytes. JSON escaping may expand raw data.
	if err == nil && len(e.Raw) > 0 && len(data) > 65535 {
		e.Raw = nil
		data, err = json.Marshal(e)
	}
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(id + "\x00" + e.Type + "\x00" + e.MessageType + "\x00" + e.PeerID + "\x00" + e.SenderID + "\x00" + eventID))
	key := hex.EncodeToString(sum[:])
	now := time.Now().UTC()
	_, err = s.db.ExecContext(ctx, s.query(`DELETE FROM social_inbox WHERE finished=TRUE AND updated_at<?`), now.Add(-24*time.Hour))
	if err != nil {
		return err
	}
	q := `INSERT INTO social_inbox(event_key,adapter_id,payload,finished,created_at,updated_at) VALUES(?,?,?,FALSE,?,?) ON CONFLICT(event_key) DO NOTHING`
	if s.dialect == "mysql" {
		q = `INSERT IGNORE INTO social_inbox(event_key,adapter_id,payload,finished,created_at,updated_at) VALUES(?,?,?,FALSE,?,?)`
	}
	_, err = s.db.ExecContext(ctx, s.query(q), key, id, string(data), now, now)
	return err
}
func (s *Store) PendingSocial(ctx context.Context, adapterIDs ...string) ([]model.InboxEvent, error) {
	q := `SELECT event_key,adapter_id,payload,created_at FROM social_inbox WHERE finished=FALSE`
	args := []any{}
	if len(adapterIDs) > 0 {
		q += ` AND adapter_id=?`
		args = append(args, adapterIDs[0])
	}
	q += ` ORDER BY created_at,event_key LIMIT 32`
	rows, err := s.db.QueryContext(ctx, s.query(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []model.InboxEvent{}
	for rows.Next() {
		var item model.InboxEvent
		var raw string
		if err = rows.Scan(&item.Key, &item.AdapterID, &raw, &item.CreatedAt); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &item.Event); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (s *Store) FinishSocial(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, s.query(`UPDATE social_inbox SET payload='',finished=TRUE,updated_at=? WHERE event_key=?`), time.Now().UTC(), key)
	return err
}
