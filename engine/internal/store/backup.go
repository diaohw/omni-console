package store

import (
	"database/sql"
	"time"
)

func (s *SQLStore) ListBackupPlans(connID string) ([]*BackupPlanRecord, error) {
	q := `SELECT id, name, conn_id, conn_name, config_json, enabled, next_run_at, created_at, updated_at FROM backup_plan WHERE 1=1`
	args := []any{}
	if connID != "" {
		q += ` AND conn_id = ?`
		args = append(args, connID)
	}
	q += ` ORDER BY created_at DESC, id DESC`
	rows, err := s.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*BackupPlanRecord
	for rows.Next() {
		var r BackupPlanRecord
		var enabled int
		var created, updated string
		if err := rows.Scan(&r.ID, &r.Name, &r.ConnID, &r.ConnName, &r.ConfigJSON, &enabled, &r.NextRunAt, &created, &updated); err != nil {
			return nil, err
		}
		r.Enabled = enabled != 0
		r.CreatedAt = parseStoreTime(created)
		r.UpdatedAt = parseStoreTime(updated)
		out = append(out, &r)
	}
	return out, rows.Err()
}

func (s *SQLStore) GetBackupPlan(id string) (*BackupPlanRecord, error) {
	row := s.QueryRow(`SELECT id, name, conn_id, conn_name, config_json, enabled, next_run_at, created_at, updated_at FROM backup_plan WHERE id = ?`, id)
	var r BackupPlanRecord
	var enabled int
	var created, updated string
	if err := row.Scan(&r.ID, &r.Name, &r.ConnID, &r.ConnName, &r.ConfigJSON, &enabled, &r.NextRunAt, &created, &updated); err != nil {
		return nil, err
	}
	r.Enabled = enabled != 0
	r.CreatedAt = parseStoreTime(created)
	r.UpdatedAt = parseStoreTime(updated)
	return &r, nil
}

func (s *SQLStore) SaveBackupPlan(r *BackupPlanRecord) error {
	now := time.Now().UTC()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	r.UpdatedAt = now
	enabled := 0
	if r.Enabled {
		enabled = 1
	}
	upsert := `INSERT INTO backup_plan (id, name, conn_id, conn_name, config_json, enabled, next_run_at, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?) ` + s.onConflict([]string{"id"}, []string{"name", "conn_id", "conn_name", "config_json", "enabled", "next_run_at", "updated_at"})
	_, err := s.Exec(upsert, r.ID, r.Name, r.ConnID, r.ConnName, r.ConfigJSON, enabled, r.NextRunAt,
		r.CreatedAt.UTC().Format(time.RFC3339Nano), r.UpdatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *SQLStore) DeleteBackupPlan(id string) error {
	_, err := s.Exec(`DELETE FROM backup_plan WHERE id = ?`, id)
	return err
}

func (s *SQLStore) ListBackupHistory(connID, planID string, limit int) ([]*BackupHistoryRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT id, plan_id, conn_id, conn_name, trigger_type, status, file_path, file_name, format, file_size, tables_json, error, started_at, finished_at, elapsed_ms FROM backup_history WHERE 1=1`
	args := []any{}
	if connID != "" {
		q += ` AND conn_id = ?`
		args = append(args, connID)
	}
	if planID != "" {
		q += ` AND plan_id = ?`
		args = append(args, planID)
	}
	q += ` ORDER BY started_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*BackupHistoryRecord
	for rows.Next() {
		r, err := scanBackupHistory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanBackupHistory(rows *sql.Rows) (*BackupHistoryRecord, error) {
	var r BackupHistoryRecord
	if err := rows.Scan(&r.ID, &r.PlanID, &r.ConnID, &r.ConnName, &r.TriggerType, &r.Status,
		&r.FilePath, &r.FileName, &r.Format, &r.FileSize, &r.TablesJSON, &r.Error,
		&r.StartedAt, &r.FinishedAt, &r.ElapsedMs); err != nil {
		return nil, err
	}
	if r.StartedAt > 0 {
		r.CreatedAt = time.UnixMilli(r.StartedAt).UTC()
	}
	return &r, nil
}

func (s *SQLStore) GetBackupHistory(id string) (*BackupHistoryRecord, error) {
	row := s.QueryRow(`SELECT id, plan_id, conn_id, conn_name, trigger_type, status, file_path, file_name, format, file_size, tables_json, error, started_at, finished_at, elapsed_ms FROM backup_history WHERE id = ?`, id)
	var r BackupHistoryRecord
	if err := row.Scan(&r.ID, &r.PlanID, &r.ConnID, &r.ConnName, &r.TriggerType, &r.Status,
		&r.FilePath, &r.FileName, &r.Format, &r.FileSize, &r.TablesJSON, &r.Error,
		&r.StartedAt, &r.FinishedAt, &r.ElapsedMs); err != nil {
		return nil, err
	}
	if r.StartedAt > 0 {
		r.CreatedAt = time.UnixMilli(r.StartedAt).UTC()
	}
	return &r, nil
}

func (s *SQLStore) SaveBackupHistory(r *BackupHistoryRecord) error {
	if r.TablesJSON == "" {
		r.TablesJSON = "[]"
	}
	upsert := `INSERT INTO backup_history
(id, plan_id, conn_id, conn_name, trigger_type, status, file_path, file_name, format, file_size, tables_json, error, started_at, finished_at, elapsed_ms)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
` + s.onConflict([]string{"id"}, []string{"plan_id", "conn_id", "conn_name", "trigger_type", "status", "file_path", "file_name", "format", "file_size", "tables_json", "error", "started_at", "finished_at", "elapsed_ms"})
	_, err := s.Exec(upsert, r.ID, r.PlanID, r.ConnID, r.ConnName, r.TriggerType, r.Status,
		r.FilePath, r.FileName, r.Format, r.FileSize, r.TablesJSON, r.Error,
		r.StartedAt, r.FinishedAt, r.ElapsedMs)
	return err
}

func (s *SQLStore) DeleteBackupHistory(id string) error {
	_, err := s.Exec(`DELETE FROM backup_history WHERE id = ?`, id)
	return err
}

func parseStoreTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}
