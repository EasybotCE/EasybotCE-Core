package store

import (
	"context"
	"time"
)

func (s *Store) migrateServerConversationScope(ctx context.Context) error {
	// 群组可以被多个服务器独立关联；Bridge 事件由已认证的 server_id 路由，
	// 因此不应在会话维度设置唯一命令所有权。
	if s.dialect == "mysql" {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name='server_social_groups' AND index_name='ux_server_conversation_commands'`).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			if _, err := s.db.ExecContext(ctx, `DROP INDEX ux_server_conversation_commands ON server_social_groups`); err != nil {
				return err
			}
		}
	} else {
		if _, err := s.db.ExecContext(ctx, `DROP INDEX IF EXISTS ux_server_conversation_commands`); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 16, time.Now().UTC())
	return err
}
