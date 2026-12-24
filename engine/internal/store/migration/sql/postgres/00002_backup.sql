-- +goose Up
CREATE TABLE IF NOT EXISTS backup_plan (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL DEFAULT '',
    conn_id      TEXT NOT NULL DEFAULT '',
    conn_name    TEXT NOT NULL DEFAULT '',
    config_json  TEXT NOT NULL DEFAULT '{}',
    enabled      INTEGER NOT NULL DEFAULT 1,
    next_run_at  BIGINT NOT NULL DEFAULT 0,
    created_at   TEXT NOT NULL DEFAULT '',
    updated_at   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_backup_plan_conn ON backup_plan(conn_id);
CREATE TABLE IF NOT EXISTS backup_history (
    id           TEXT PRIMARY KEY,
    plan_id      TEXT NOT NULL DEFAULT '',
    conn_id      TEXT NOT NULL DEFAULT '',
    conn_name    TEXT NOT NULL DEFAULT '',
    trigger_type TEXT NOT NULL DEFAULT 'manual',
    status       TEXT NOT NULL DEFAULT 'running',
    file_path    TEXT NOT NULL DEFAULT '',
    file_name    TEXT NOT NULL DEFAULT '',
    format       TEXT NOT NULL DEFAULT 'sql',
    file_size    BIGINT NOT NULL DEFAULT 0,
    tables_json  TEXT NOT NULL DEFAULT '[]',
    error        TEXT NOT NULL DEFAULT '',
    started_at   BIGINT NOT NULL DEFAULT 0,
    finished_at  BIGINT NOT NULL DEFAULT 0,
    elapsed_ms   BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_backup_history_conn ON backup_history(conn_id, started_at);
CREATE INDEX IF NOT EXISTS idx_backup_history_plan ON backup_history(plan_id, started_at);
COMMENT ON TABLE backup_plan IS '数据库备份计划：定时策略、对象过滤、目标目录与保留份数';
COMMENT ON TABLE backup_history IS '备份执行历史：状态、文件、表清单、耗时与错误';

-- +goose Down
DROP TABLE IF EXISTS backup_history;
DROP TABLE IF EXISTS backup_plan;