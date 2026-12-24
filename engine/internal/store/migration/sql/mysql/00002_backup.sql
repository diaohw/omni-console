-- +goose Up
CREATE TABLE IF NOT EXISTS backup_plan (
    id           VARCHAR(191) PRIMARY KEY,
    name         VARCHAR(255) NOT NULL DEFAULT '',
    conn_id      VARCHAR(191) NOT NULL DEFAULT '',
    conn_name    VARCHAR(255) NOT NULL DEFAULT '',
    config_json  LONGTEXT,
    enabled      INTEGER NOT NULL DEFAULT 1,
    next_run_at  BIGINT NOT NULL DEFAULT 0,
    created_at   VARCHAR(40) NOT NULL DEFAULT '',
    updated_at   VARCHAR(40) NOT NULL DEFAULT '',
    KEY idx_backup_plan_conn (conn_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COMMENT = '数据库备份计划';
CREATE TABLE IF NOT EXISTS backup_history (
    id           VARCHAR(191) PRIMARY KEY,
    plan_id      VARCHAR(191) NOT NULL DEFAULT '',
    conn_id      VARCHAR(191) NOT NULL DEFAULT '',
    conn_name    VARCHAR(255) NOT NULL DEFAULT '',
    trigger_type VARCHAR(32) NOT NULL DEFAULT 'manual',
    status       VARCHAR(32) NOT NULL DEFAULT 'running',
    file_path    TEXT,
    file_name    VARCHAR(255) NOT NULL DEFAULT '',
    format       VARCHAR(16) NOT NULL DEFAULT 'sql',
    file_size    BIGINT NOT NULL DEFAULT 0,
    tables_json  LONGTEXT,
    error        TEXT,
    started_at   BIGINT NOT NULL DEFAULT 0,
    finished_at  BIGINT NOT NULL DEFAULT 0,
    elapsed_ms   BIGINT NOT NULL DEFAULT 0,
    KEY idx_backup_history_conn (conn_id, started_at),
    KEY idx_backup_history_plan (plan_id, started_at)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COMMENT = '数据库备份历史';

-- +goose Down
DROP TABLE IF EXISTS backup_history;
DROP TABLE IF EXISTS backup_plan;