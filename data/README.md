# data — 项目依赖数据

存放不随业务代码变化、但被引擎依赖的数据文件。改这里的文件后需要重新生成/重新构建，见下文。

## sql/

元数据库（保存连接配置、分组、账号、审计等）的建表脚本，按存储驱动各一份：

| 文件 | 状态 | 用途 |
| --- | --- | --- |
| `sqlite.sql` | 运行时使用 | 单机 / 桌面端默认元数据库 |
| `postgres.sql` | 运行时使用 | 集群模式元数据库 |
| `mysql.sql` | 运行时使用 | MySQL 元数据库 |
| `sqlite.v2.sql` | 未启用 | 规范版草稿（统一雪花 ID、JSON 字段等） |
| `postgres.v2.sql` | 未启用 | 同上，PostgreSQL 方言 |
| `mysql.v2.sql` | 未启用 | 同上，MySQL 方言 |

`v2` 系列目前不被 `Load()` 读取，只是留给后续结构升级的参考稿。

## 为什么 SQL 在 data/ 却要生成 Go 代码

`data/` 在 Go 模块（`engine/`）之外，而 `//go:embed` 只能嵌入包目录内的文件。所以建表脚本通过 `go generate` 生成为 `engine/internal/store/sql/sql_data.go` 里的字符串常量，随二进制一起编译——运行时不需要磁盘上的 `data/` 目录，单文件部署仍然成立。

改完 `data/sql/*.sql` 之后：

```powershell
cd engine
go generate ./internal/store/sql
```

生成物 `engine/internal/store/sql/sql_data.go` 需要一起提交。忘记重新生成时，`go test ./internal/store/sql` 会失败（`TestSchemaFilesMatchData` 逐字比对源文件与生成物）。

## schema/（生成物，不入库）

`engine/tools/schemadump` 的输出目录：连上元数据库，反查 `information_schema`，把当前表结构还原成一份带注释的 DDL 快照。

```powershell
cd engine
go run ./tools/schemadump                       # 默认写到 data/schema/omni_console.sql
go run ./tools/schemadump -out data/schema/x.sql
```

这份快照只用于「给人看/发给 DBA」，不是建表的依据——建表依据是上面的 `data/sql/*.sql`。`data/schema/` 已在 `.gitignore` 里，不会入库。
