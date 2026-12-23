# 表数据导入 / 导出测试报告

- 测试日期：2026-12-22
- 测试范围：`omni-console` SQL 工作台 → 表数据 →「导入 / 导出」向导；CSV、JSON、XML、SQL、Excel（.xlsx）
- 测试环境：本机 dev（前端 127.0.0.1:5174，后端 127.0.0.1:18000）；MySQL、PostgreSQL
- 测试库：`omni_ie_test`；源表 `ie_people`（8 行），目标空表 `ie_people_imported`（同结构）
- 结论：**5 种格式的导入、导出均通过**。唯一的已知差异是 Excel 单元格内 `CRLF` 被规范化为 `LF`，见「已知限制」。

## 测试数据与判定

测试表有 8 列（`id, name, age, score, active, note, created_at, payload`），8 行样本覆盖：带引号/逗号的姓名、多行文本（LF 与 CRLF）、emoji/中文、空串与 NULL 的区分、字面量 `"NULL"`、首尾空格、反斜杠、分号、SQL 注释样式文本、负/极大数值、毫秒时间戳、JSON/JSONB 内的引号和反斜杠、全 NULL 行等。

判定方式：把导出文件导入空目标表后，按列类型对源表与目标表做规范化，再逐行比较（`NULL`、数值、布尔、时间均按数据库返回结果归一）。脚本级回归直接加载与页面相同的 `exportFormats.ts` 和 `dataImport.ts`，再通过真实的表数据 API 写库。

## 结果矩阵

| 格式 | 脚本级 / MySQL | 脚本级 / PostgreSQL | 浏览器 UI / MySQL |
| --- | --- | --- | --- |
| CSV | ✅ 8/8 | ✅ 8/8 | ✅ 导出 + 导入 8/8 |
| JSON | ✅ 8/8 | ✅ 8/8 | ✅ 导出 + 导入 8/8 |
| XML | ✅ 8/8 | ✅ 8/8 | ✅ 导出 + 导入 8/8 |
| SQL | ✅ 8/8 | ✅ 8/8 | ✅ 导出 + 导入 8/8 |
| Excel (.xlsx) | ⚠️ 8/8，1 处 CRLF→LF | ⚠️ 8/8，1 处 CRLF→LF | ⚠️ 导出 + 导入 8/8，同一处差异 |

- 脚本级矩阵每轮都会先清空目标表；CSV/JSON/XML/XLSX 自动跳过自增主键 `id`，其余 7 列按表头/列名映射。SQL 导入走执行 SQL 文件的路径。
- 浏览器 UI 用真实文件选择框完成 5 种格式的导出与导入；导出下载文件的 SHA-256 与脚本导出的对应文件完全一致；导入结果（`ui-results.jsonl`）与脚本级一致：
  - `csv-ui`、`json-ui`、`xml-ui`、`sql-ui`：`same=true, src=8, sink=8`
  - `xlsx-ui`：`same=false`，`src=8, sink=8`，仅索引 4（第 5 行）的 `name`：`line1\r\nline2` → `line1\nline2`，其余字段全部一致。
- UI 导出 5 个格式均提示「已导出 8 行」；UI 导入 4 个文本格式提示「已导入 8 行」，SQL 提示「已执行 8 条 SQL」。
- SQL 导入是执行文件中的原始 SQL 语句：为测独立空目标表，测试时把导出文件中的 `` `omni_ie_test`.`ie_people` `` 替换为 `` `omni_ie_test`.`ie_people_imported` ``，得到 `artifacts/ui-mysql/ie_people_sink.sql`。真实使用时导回同名空表即可。这属于 SQL 导入的既有语义，不是缺陷。

## 发现并修复的问题

修复前，脚本级基线中 MySQL 的 CSV 导入报 1366 列表错位（简单 `split(",")` 把带引号的姓名/逗号拆错）；JSON/XML 对引号、反斜杠、空串/NULL 的处理不一致；SQL 导出把表名按 PG 风格引用、MySQL 字符串未转义反斜杠且 DATETIME 不接受带 T/Z 的 RFC3339 文本；Excel 导入没有被实现；UI 首次导出 MySQL 报 `Error 1046 (3D000): No database selected`（向导的 schema 默认空串，而 MySQL 该参数要传库名）。这些均已修复并验证。

| 改动 | 说明 |
| --- | --- |
| `frontend/src/pages/SqlWorkbench/dataImport.ts`（新） | 增加 CSV/JSON/XML/SQL/XLSX 解析与字段归一：RFC4180 引号/换行/BOM；JSON 校验对象数组；XML 按导出格式解析 `<row><col name>` 并还原 XML 实体/`&#13;`；SQL 语句切分（字符串/注释内分号、dollar quote、反斜杠）；Excel 首表读取；表头按名匹配、跳过自增列、空串与 NULL 区分。 |
| `frontend/src/pages/SqlWorkbench/exportFormats.ts` | CSV 序列化区分 NULL/空串/字面 NULL，必要时加引号并双写引号；按方言引用标识符、转义字符串；MySQL/ClickHouse 反斜杠转义；非时区 datetime 列把 RFC3339 归一为 `YYYY-MM-DD HH:mm:ss[.fff]`；XML 转义含 `\r` → `&#13;`；增加 `xlsx` 导出。 |
| `frontend/src/pages/SqlWorkbench/ImportExportWizard.tsx` | 导入/导出使用上述模块；向 `exportRows` 传 `dbType/schema/columnTypes`；MySQL 的 schema 为空时根据 `listTables` 返回值自动设为库名，修复「No database selected」；导入按列类型归一值。 |
| `frontend/src/pages/SqlWorkbench/TableDataGrid.tsx`、`useTableActions.tsx`、`index.tsx` | 数据页的导出/内联编辑沿用共享的 `csvField`/`sqlVal`/方言上下文，修正回环中值丢失的问题。 |
| `frontend/package.json`、`package-lock.json`、`vendor/xlsx-0.20.3.tgz` | 引入本地 vendor 的 SheetJS `xlsx@0.20.3` 供导入/导出使用。 |
| `engine/internal/sqlexec/table.go` | MySQL 字符串字面量按 MySQL 规则转义（`\`、单引号、`\n`/`\r`/`\t`/`\0`/`\x1a`）；`InsertRow` 增加列/值数量校验，避免越界；更新/删除条件也使用同一转义。 |
| `engine/internal/sqlexec/table_literal_test.go`（新） | 2 个回归单测：MySQL 反斜杠转义、insert 使用方言字面量。`go test ./internal/sqlexec -count=1` 通过。 |

## 已知限制（不计为失败）

- **Excel 的换行归一化**：导出再导入后，第 5 行 `name` 由 `"line1\r\nline2"` 变为 `"line1\nline2"`，8/8 行数与其余字段均相等。这是 SheetJS/OOXML 读取单元格文本时把 `CRLF` 规范为 `LF` 的行为，非解析丢失。若后续有依赖 CRLF 精确字节的消费方，需在 Excel 场景明确这一约束。
- UI 自动化只在 MySQL 上完整执行 5×2 矩阵；PostgreSQL 的 5 种格式由脚本级回归验证。
- 本轮为功能回环测试，未覆盖大文件/千万行性能、并发导入、权限与错误注入。

## 复现与证据

```powershell
# 重新导出 5 种脚本级样本（写入 scripts/qa/import-export/artifacts/{mysql,postgres}/）
node scripts/qa/import-export/capture.mjs
# 脚本级 5 格式 × 2 数据库回环；输出同时写入 api-results.txt
node scripts/qa/import-export/run-matrix.mjs
# 某次 UI 导入后的比对（先由向导完成导入）
node scripts/qa/import-export/ui-verify.mjs mysql sql-ui
```

- 脚本级结果：`scripts/qa/import-export/api-results.txt`
- UI 结果：`scripts/qa/import-export/ui-results.jsonl`
- 导出样本：`scripts/qa/import-export/artifacts/mysql|postgres/ie_people.{csv,json,xml,sql,xlsx}`
- UI 下载的样本：`scripts/qa/import-export/artifacts/ui-mysql/ie_people.{csv,json,xml,sql,xlsx}`，以及改写表名后的 `ie_people_sink.sql`
- 回归脚本：`scripts/qa/import-export/{live,capture,import-new,baseline-current,ui-verify,ui-clear,run-matrix}.mjs`、`probe-xlsx-diffs.mjs`
- 校验：`npx tsc --noEmit -p tsconfig.app.json`（frontend）通过；`go test ./internal/sqlexec -count=1` 通过。
