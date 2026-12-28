-- +goose Up
-- 初始账户标记（见 sqlite/00003_user_owner.sql 的说明）
ALTER TABLE `user` ADD COLUMN is_owner TINYINT NOT NULL DEFAULT 0;

-- MySQL 不允许在 UPDATE 的子查询里引用同一张表，改用派生表 JOIN
UPDATE `user` u
JOIN (
    SELECT username FROM `user`
    WHERE role = 'admin'
    ORDER BY created_at ASC, id ASC
    LIMIT 1
) t ON u.username = t.username
SET u.is_owner = 1;