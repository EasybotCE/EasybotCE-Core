package store

import (
	"context"
	"time"
)

// migrateSocialDiscoveryScope drops the conversation-level preferences that the
// server-scoped model replaced. A discovered conversation keeps its adapter,
// identity, display name and update time only; enablement and command state live
// on server_social_groups, so no global switch can leak between servers.
// MySQL DDL commits implicitly, so every step is idempotent and the migration
// resumes after an interrupted upgrade.
func (s *Store) migrateSocialDiscoveryScope(ctx context.Context) error {
	for _, column := range []string{"enabled", "commands_enabled", "allowed_commands", "activation_blocked"} {
		hasColumn, err := s.tableColumn(ctx, "social_groups", column)
		if err != nil {
			return err
		}
		if !hasColumn {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE social_groups DROP COLUMN `+column); err != nil {
			return err
		}
	}
	if _, err := s.db.ExecContext(ctx, `DROP TABLE IF EXISTS social_group_activations`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, s.query(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`), 17, time.Now().UTC())
	return err
}
