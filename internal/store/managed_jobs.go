package store

import (
	"context"
	"easybot/internal/model"
)

func (s *Store) SaveManagedJob(ctx context.Context, job model.ManagedJobRecord) error {
	statement := `INSERT INTO managed_server_jobs(id,server_id,state,stage,progress,message,error,payload,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET server_id=excluded.server_id,state=excluded.state,stage=excluded.stage,progress=excluded.progress,message=excluded.message,error=excluded.error,payload=excluded.payload,updated_at=excluded.updated_at`
	if s.dialect == "mysql" {
		statement = `INSERT INTO managed_server_jobs(id,server_id,state,stage,progress,message,error,payload,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE server_id=VALUES(server_id),state=VALUES(state),stage=VALUES(stage),progress=VALUES(progress),message=VALUES(message),error=VALUES(error),payload=VALUES(payload),updated_at=VALUES(updated_at)`
	}
	_, err := s.db.ExecContext(ctx, s.query(statement), job.ID, job.ServerID, job.State, job.Stage, job.Progress, job.Message, job.Error, job.Payload, job.CreatedAt, job.UpdatedAt)
	return err
}

func (s *Store) GetManagedJob(ctx context.Context, id string) (model.ManagedJobRecord, error) {
	var job model.ManagedJobRecord
	err := s.db.QueryRowContext(ctx, s.query(`SELECT id,server_id,state,stage,progress,message,error,payload,created_at,updated_at FROM managed_server_jobs WHERE id=?`), id).
		Scan(&job.ID, &job.ServerID, &job.State, &job.Stage, &job.Progress, &job.Message, &job.Error, &job.Payload, &job.CreatedAt, &job.UpdatedAt)
	return job, err
}

func (s *Store) ListManagedJobs(ctx context.Context, limit int) ([]model.ManagedJobRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT id,server_id,state,stage,progress,message,error,payload,created_at,updated_at FROM managed_server_jobs ORDER BY updated_at DESC LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []model.ManagedJobRecord
	for rows.Next() {
		var job model.ManagedJobRecord
		if err := rows.Scan(&job.ID, &job.ServerID, &job.State, &job.Stage, &job.Progress, &job.Message, &job.Error, &job.Payload, &job.CreatedAt, &job.UpdatedAt); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (s *Store) DeleteManagedJob(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, s.query(`DELETE FROM managed_server_jobs WHERE id=?`), id)
	return err
}
