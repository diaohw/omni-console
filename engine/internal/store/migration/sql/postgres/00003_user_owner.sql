-- +goose Up
-- 初始账户标记（见 sqlite/00003_user_owner.sql 的说明）
ALTER TABLE "user" ADD COLUMN IF NOT EXISTS is_owner INTEGER NOT NULL DEFAULT 0;

UPDATE "user"
SET is_owner = 1
WHERE username = (
    SELECT username FROM "user"
    WHERE role = 'admin'
    ORDER BY created_at ASC, id ASC
    LIMIT 1
);