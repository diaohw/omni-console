-- +goose Up
-- 初始账户标记：首次初始化写入的内置管理员（bootstrap）置 1。
-- 约定：初始账户不可删除、不可降级，保证实例始终有人能管理；
-- 其他账号可以通过「设为管理员」获得同等管理能力。
ALTER TABLE user ADD COLUMN is_owner INTEGER NOT NULL DEFAULT 0;

-- 既有库回填：把最早创建的管理员认定为初始账户
UPDATE user
SET is_owner = 1
WHERE username = (
    SELECT username FROM user
    WHERE role = 'admin'
    ORDER BY created_at ASC, id ASC
    LIMIT 1
);