# 表右键操作 · 路线图

> 参考 Navicat 的表右键菜单，按优先级拆分为 P0 / P1 / P2。
> 更新日期：2026-11-27

## 实现状态

| 优先级 | 菜单项 | 状态 |
| --- | --- | --- |
| P0 | 打开数据 | ✅ 已实现 |
| P0 | 设计表（修改结构） | ✅ 已实现 |
| P0 | 查看建表语句（DDL） | ✅ 已实现 |
| P0 | 复制表名 | ✅ 已实现 |
| P0 | 复制为 SELECT 语句 | ✅ 已实现 |
| P0 | 删除表 | ✅ 已实现 |
| P0 | 截断表（TRUNCATE） | ✅ 已实现 |
| P0 | 清空表（DELETE，可回滚） | ✅ 已实现 |
| P1 | 重命名表 | ✅ 已实现 |
| P1 | 复制表（结构 + 数据） | ✅ 已实现 |
| P1 | 复制为 INSERT 语句 | ✅ 已实现 |
| P2 | 导出 CSV | ⬜ 待办 |
| P2 | 转储 SQL 文件（结构 / 数据 / 全部） | ⬜ 待办 |
| P2 | 表维护（优化 / 检查 / 分析 / 修复，MySQL） | ⬜ 待办 |
| P2 | 导入向导（CSV / Excel / JSON） | ⬜ 待办 |
| P2 | 运行 SQL 文件 | ⬜ 待办 |
| P2 | 权限管理 | ⬜ 待办 |
| P2 | 数据同步 / 结构同步 | ⬜ 待办 |
| P2 | 在 ER 图中查看 | ⬜ 待办 |

## P2 说明

### 导出 CSV
- 后端：流式查询 + CSV 编码返回（`text/csv`，`Content-Disposition`）
- 前端：`<a download>` 触发下载
- 注意：大表需要分批/流式，避免一次性载入内存

### 转储 SQL 文件
- 结构：拼接 `SHOW CREATE TABLE`（MySQL）/ `pg_get_tabledef`（PG）
- 数据：分批 `SELECT` → 生成 `INSERT`（可按行数分批，避免超大文件）
- 选项：仅结构 / 仅数据 / 结构+数据

### 表维护（MySQL）
- `OPTIMIZE TABLE t` / `CHECK TABLE t` / `ANALYZE TABLE t` / `REPAIR TABLE t`
- PostgreSQL 无对应（可用 `VACUUM` / `ANALYZE` 代替）
- 需按方言区分菜单可用性

### 导入向导
- 前端：选文件 → 解析表头 → 字段映射 → 分批 `INSERT`
- 需要事务与错误行跳过策略

### 数据同步 / 结构同步
- 结构同步：比对两侧 `information_schema`，生成 `ALTER` 差异
- 数据同步：基于主键/唯一键比对，生成 `INSERT/UPDATE/DELETE`
- 工作量较大，建议独立迭代

## 相关实现位置

| 层 | 文件 |
| --- | --- |
| 表右键菜单 | `frontend/src/pages/SqlWorkbench/SchemaTree.tsx` |
| 工作台（设计器/删表） | `frontend/src/pages/SqlWorkbench/index.tsx` |
| 数据库 API | `engine/internal/api/database.go` |
| 方言适配 | `engine/internal/dialect/{mysql,postgres}.go` |
