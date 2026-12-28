# Omni Console 0.9.0 全方位测试报告

- 测试对象：`E:\Workspace\omni-console`，版本 0.9.0（HEAD `5c3e8ef` + 本机工作区改动）
- 测试与修复时间：2026-12-24
- 测试环境：Windows 11 + PowerShell 7.6.4；引擎 `engine/bin/omni-engine-server.exe`（standalone，`127.0.0.1:18000`，PID 45328）；元数据库 PostgreSQL `omni_console`（goose `schema_version`=2）
- 测试方式：静态检查 + 全量单测 + 逐接口 HTTP 实测（含真实读写）+ 无头 Edge(CDP) 逐页遍历 + 缺陷修复后回归

## 一、结论摘要

| 维度 | 结果 | 判定 |
| --- | --- | --- |
| Go 静态检查 `go vet ./...` | 0 告警 | 通过 |
| Go 单元测试 `go test ./... -count=1` | 20 个包全部 ok | 通过 |
| 前端类型检查 `tsc -b` | 0 错误 | 通过 |
| 前端生产构建 | 成功 9.62s；gzip 后 19.29 MB → 5.39 MB（153 文件） | 通过 |
| 引擎产物 | 73.6 MB（`-trimpath -ldflags "-s -w"`） | 通过 |
| 连接清单 | 15 条，全部在线（RocketMQ 环境已补齐） | 通过 |
| 接口实测 | 数据库 60+ 读接口、DDL/CRUD 写链路、9 类中间件 | 通过 |
| 安全网关（428/令牌/DML 放行） | 符合设计 | 通过 |
| 页面渲染（14 个工作台 + 首页/设置/新建） | 崩溃 0、JS 异常 0、非 2xx 0 | 通过 |
| 首页在线状态灯 | 15 条连接全部探测成功、每个卡片一个状态点 | 通过 |
| 前端单元测试 `npx vitest run` | 3 个文件 21 个用例全部通过 | 通过 |
| 前端 lint `npx eslint src` | 0 error / 42 warning（均为历史 unused 与 deps 提示） | 通过 |
**总体判断：本轮修复了 2 个 P1 级缺陷（"当前库"串台、工作台 hooks 顺序导致整页白屏）、1 个 P2 级契约缺陷（缺参 500 且外泄驱动原文）、3 个 P3 级问题（内嵌 UI 版本落后、首页无在线状态、前端零测试零 lint），并把缺失的 InfluxDB / ZooKeeper / RocketMQ 环境补齐实测。修复后 14 个工作台零崩溃、零 5xx。**

## 二、本轮修复（含根因与验证）

### P1-1 多连接"当前库"串台（已修复）

**现象**：打开一个连接的工作台，首屏会对全部连接各发一轮元数据请求；localStorage 里的全局 `omni.currentDb` 残留上一个连接的库名（本次为 `omni_demo`），PG / 达梦拿错库名 → 单页最多 9 次 5xx。

**根因（两处叠加）**：
1. `frontend/src/api/client.ts` 把全局 `omni.currentDb` 注入所有 `/database/{id}/...` 请求，一个 key 无法表达"每个连接各自的当前库"。
2. `engine/internal/api/database_meta.go` 把 URL 的 `schema` 传给 `h.exec.Tables()`，而 `sqlexec/executor.go` 该形参语义是**库名**，PG 分支用它连库，故 `tables?database=X&schema=public` 会去连 `public` → 500。

**修复**：新增 `frontend/src/lib/currentDb.ts`（`omni.currentDb.<connId>`，启动时丢弃无法判定归属的旧全局 key），拦截器从 URL 解析 connId 取对应库；替换 SQL 工作台、SchemaTree、表设计、表操作、全局搜索、main 共 9 处调用点；后端 tables handler 改为 `database` 优先、回退 `schema`，并把真实库名传给 `Tables`。

**验证**：

| 请求 | 修复前 | 修复后 |
| --- | --- | --- |
| `tables?database=postgres&schema=public` | 500 | 200 |
| `tables?schema=postgres`（前端传法） | 500 | 200 |
| `views?database=postgres&schema=public` | 500 | 200 |
| 进 PG / 达梦 / CH / MySQL 工作台 | 最多 9 次 5xx | 0 次 |

### P2-1 缺参数返回 500 并外泄驱动原文（已修复）

`table/ddl?table=` 原本返回 `生成 DDL 失败: 表名 含非法字符: ""`，`table/data?table=` 返回 PG 原文 `zero-length delimited identifier ... SQLSTATE 42601`。现在两处都前置校验，返回 `400 {"error":"缺少 table 参数"}`。

同一类的「库名传错」也已处理：`schemas` / `tables` / `views` / `columns` 在连不上目标库时，不再把驱动原文（含 `user=postgres`、主机端口、`FATAL: database ... does not exist`）回给前端，改为 `400 {"error":"无法连接到库 \"xxx\"：库名可能不存在，或当前账号没有权限"}`，原始错误只进服务端日志（`database_meta.go` 新增 `dbMetaErr`，按 10 种驱动措辞识别「连库失败」）。

| 请求 | 修复前 | 修复后 |
| --- | --- | --- |
| `schemas?database=no_such_db_xyz` | 500 + 驱动原文 | 400 + 中文提示 |
| `tables?schema=no_such_db_xyz` | 500 + 驱动原文 | 400 + 中文提示 |
| `tables?schema=eval_management`（正常） | 200 | 200 |


### P1-2 工作台 hooks 顺序错误导致整页白屏（本轮新发现，已修复）

**现象**：连续访问不同连接的工作台时，页面显示「页面渲染出错 / Minified React error #310」，整页空白；Network、API 均正常，纯前端崩溃。

**根因**：组件把「空态 / 离线态」的 `return` 写在 hooks 中间——`SqlWorkbench/index.tsx:597`、`Kafka/index.tsx:689`、`Mongo/index.tsx:212`、`RabbitMQ/index.tsx:398`。连接数据未到位时组件提前 return，只注册了部分 hook；待 `conn` 可用后继续渲染，hook 数量变多，React 判定 hooks 顺序不一致直接抛 #310（Rendered more hooks than during the previous render），被 App 的错误边界接住 → 白屏。开发模式因数据时序不同未复现，只在生产构建 + 连续导航时稳定出现。

**修复**：四个页面的空态/离线态判断统一下沉到全部 hook 之后；因下沉后 hook 区失去 TS 窄化，在组件顶部引入 `const cid = connId ?? ""` 作为非空别名（与原 `connId \|\| ""` 行为一致），并对 `SavedQuery.connId`、`startSqlLanguageClient({ connId })` 两处对象字面量做了逐处还原。

**验证**：14 个工作台逐页遍历，崩溃 0、JS 异常 0、非 2xx 0（详见第六节）。

### P3-1 内嵌 UI 版本落后（已修复）

重新走完四步构建：`npm run build` → `scripts/gzip-dist.mjs`（153 文件 19.29 MB → 5.39 MB）→ `go build` → 替换并重启引擎。页面左下角已显示 `V0.9.0`。

### P3-2 首页连接卡片无在线状态（已修复）

**改动**：

- 后端新增 `GET /api/connections/health?force=1`（`engine/internal/api/conn_health.go`）：对每条连接调 `Test()`，并发 6、单条 4s 超时，结果按连接 id 缓存 45s；返回 `[{id, online, known}]`。`known=false` 表示探测被取消/超时，前端据此不渲染状态点，避免把「还没探完」误显示成离线。保存与删除连接时清掉该条缓存。
- 前端首页卡片在名字前加 6px 圆点（绿=在线、红=离线，`title` 只有「在线」/「离线」，不给原因），「连接总数」统计卡的副标题由「覆盖 N 个能力域」变为「在线 x / 离线 y」；手动点「测试连通性」成功后本地更新该条状态。

**验证**：

| 项 | 结果 |
| --- | --- |
| 15 条连接首次探测 | 386 ms，全部 `online=true known=true` |
| 45s 内重复请求（缓存命中） | 22 ms |
| 临时建一条 `127.0.0.1:1` 的连接 | `online=false known=true`，卡片显示红点、统计「离线 1」 |
| 删除该连接后再探测 | 结果 15 条，该条已消失（缓存清理生效） |
| 首页真实渲染 | 15 张卡、15 个状态点、无误报离线，`/api/` 非 2xx 0 条 |

### P3-3 前端零自动化测试、零 lint（已修复）

**改动**：

- 引入 `vitest`（node 环境，`frontend/vitest.config.ts`），新增 `npm run test` / `test:watch`。
- 引入 `eslint` 9 flat config（`frontend/eslint.config.js`）：`@eslint/js` + `typescript-eslint` + `react-hooks`（`rules-of-hooks` / `exhaustive-deps`）+ `react-refresh`，新增 `npm run lint` / `lint:fix`。只保留能拦住「页面白屏」这类事故的规则，纯风格规则不开，避免和历史代码互相打架。
- 补 3 个纯函数共 21 个用例：`splitSqlStatements`（8）、`buildCreateTemplate`（7）、`extractConnId`（6）——都是出错后最难在浏览器里定位的拼接类逻辑。

**结果**：`npx vitest run` → 3 文件 21 用例全通过；`npx eslint src` → **0 error**、42 warning（历史未使用变量/依赖数组提示）；`npx eslint src --fix` 顺带修掉 1 处冗余布尔转换与若干 unused import，修后 `tsc -b`、`npm run build` 仍 exit 0。

### 顺带修复：首页分组卡片重复与名字截断

- **重复卡片**：分组用逐组 `filter` 匹配 `category`/`type`，InfluxDB 的 `category` 是 `database`、`type` 是 `influxdb`，于是同时落进「数据库」和「时序数据库」两组（卡片视图 16 张 vs 磁贴 15 张）。改为按分组顺序「首个命中」分配，一条连接只出现一次；统计口径也直接取分组结果，避免三处数字互相打架。
- **名字截断**：磁贴视图的操作按钮原来占着名字行的宽度（`opacity-0` 也占位），加上状态点后名字只剩几个字符。操作按钮改为绝对定位在卡片右上角，磁贴最小宽度 220→240px，名字恢复完整显示。

## 三、静态检查与单元测试

```
go vet ./...             → exit 0，无输出
go test ./... -count=1   → api / app / auth / batchjob / capability / conn / dialect /
                           idgen / idle / influxdb / kafka / policy / rabbitmq / redis /
                           sqlexec / ssh / store / store/sql / tlsutil / zookeeper 全部 ok
npx tsc -b               → exit 0
npm run build            → 8.04s，exit 0（仅 chunk>500kB 提示）
npx vitest run           → 3 文件 21 用例全通过
npx eslint src           → 0 error / 42 warning
```

无测试文件的后端包：`es`、`mongo`、`mqtt`、`rocketmq`、`lsp`、`config`、`web`、`schemadoc`、`store/migration`。
前端测试覆盖 `splitSqlStatements`、`buildCreateTemplate`、`extractConnId` 三个纯函数；组件级渲染测试仍未覆盖（需要 jsdom + 组件测试框架，建议作为下一步）。

## 四、连接与环境（15 条，全部在线）

| 类型 | 名称 | 地址 | 状态 |
| --- | --- | --- | --- |
| mysql | ?? MySQL | 127.0.0.1:3306 | 在线 |
| postgresql | ?? PostgreSQL | 127.0.0.1:5432 | 在线 |
| dm | 达梦 | 127.0.0.1:5236 | 在线 |
| clickhouse | WSL ClickHouse | 127.0.0.1:19000 | 在线 |
| influxdb | WSL InfluxDB（本轮新建） | 127.0.0.1:8086 | 在线 |
| redis | ?? Redis | 127.0.0.1:6379 | 在线 |
| mongodb | 本地 MongoDB | 127.0.0.1:27017 | 在线 |
| elasticsearch | 本地 Elasticsearch | 127.0.0.1:9200 | 在线 |
| kafka | kafka | 127.0.0.1:9092 | 在线 |
| rabbitmq | WSL Rabbit | 127.0.0.1:5672 | 在线 |
| rocketmq | WSL RocketMQ | 127.0.0.1:8081 | 在线（namesrv+broker 已启动） |
| mqtt | WSL EMQX | 127.0.0.1:18083 | 在线 |
| zookeeper | WSL ZooKeeper（本轮新建） | 127.0.0.1:2182 | 在线 |
| ssh | WSL 测试 | WSL | 在线 |
| ssh | 17 | 10.1.117.17:22 | 在线 |

本轮补齐的环境（WSL docker）：`omni-influxdb`（influxdb:2.7，`-p 8086:8086`，org=omni，bucket=omni_demo）、`omni-zookeeper`（宿主 2182 → 容器 2181，因 WSL 内 2181 被占用）、`omni-rocketmq-namesrv` / `omni-rocketmq-broker`（原 Exited 137，已 start）。

## 五、接口实测

### 5.1 数据库类

MySQL `eval_management` 21 个读接口全部 200（databases、schemas、tables、columns、views、matviews、indexes、procedures、foreignkeys、checks、triggers、stats、table/count、table/data、table/ddl、table/maintenance、privileges、er、lineage、schema-doc、dialects）；写链路实测：

| 场景 | 首次响应 | 最终 |
| --- | --- | --- |
| 只读 `SELECT 1` | 200 | 200 |
| 写 SQL 走 `/query` | 428（challengeId） | 正确拦截 |
| `CREATE TABLE` / `ALTER` / `DROP` | 428 | 确认后 200 |
| `INSERT` / `UPDATE` / `DELETE` | 200 | 200（DML 放行，符合设计） |
| 表维护 optimize/analyze/check/repair | 200×4 | 语句级结果集 |

PG：`current_database()` 切库正确；`hmdb.branch_table` 的 DDL 带 `"hmdb"."branch_table"` 前缀。达梦、ClickHouse 的 databases / tables / query / columns 均 200。

### 5.2 InfluxDB 与 ZooKeeper（本轮新增实测）

| 组件 | 接口 | 结果 |
| --- | --- | --- |
| InfluxDB | `health` | 200，v2.7.12 |
| InfluxDB | `overview` / `buckets` | 200（含 system `_monitoring`） |
| InfluxDB | `query`（`buckets()`） | 200，返回行数据 |
| InfluxDB | `schema?bucket=omni_demo` | 400「measurement is required」（需 measurement 参数，属正常校验） |
| ZooKeeper | `children?path=/` | 200 → `["zookeeper"]` |
| ZooKeeper | `node?path=/` | 200 → `{path:"/",version:0,ephemeral:false}` |

### 5.3 其它中间件

Redis（info/keys/value/slowlog）、MongoDB（databases/collections/find/count）、ES（health/overview/indices/mapping/search）、Kafka（cluster/topics/groups/topicstats/partitions/acls/logdirs/messages）、RabbitMQ（overview/queues/exchanges/bindings/vhosts/policies）、MQTT（clients/subscriptions/topics）均 200。SSH `sysinfo`/`stats`/`procs` 200，`files?path=/root` 500（非 root 用户，预期）。

## 六、页面遍历（无头 Edge + CDP，修复后）

| 页面 | 路径 | 渲染 | 崩溃 | JS 异常 | 非 2xx |
| --- | --- | --- | --- | --- | --- |
| SQL 工作台 PostgreSQL | `/sql/{pg}` | 正常 | 否 | 0 | 0 |
| SQL 工作台 达梦 | `/sql/{dm}` | 正常 | 否 | 0 | 0 |
| SQL 工作台 ClickHouse | `/sql/{ch}` | 正常 | 否 | 0 | 0 |
| SQL 工作台 MySQL | `/sql/{mysql}` | 正常 | 否 | 0 | 0 |
| Redis | `/redis/{id}` | 正常 | 否 | 0 | 0 |
| MongoDB | `/mongo/{id}` | 正常 | 否 | 0 | 0 |
| Elasticsearch | `/es/{id}` | 正常 | 否 | 0 | 0 |
| InfluxDB | `/influxdb/{id}` | 正常 | 否 | 0 | 0 |
| Kafka | `/kafka/{id}` | 正常 | 否 | 0 | 0 |
| RabbitMQ | `/rabbitmq/{id}` | 正常 | 否 | 0 | 0 |
| RocketMQ | `/rocketmq/{id}` | 正常（已在线） | 否 | 0 | 0 |
| MQTT | `/mqtt/{id}` | 正常 | 否 | 0 | 0 |
| ZooKeeper | `/zk/{id}` | 正常 | 否 | 0 | 0 |
| 终端 SSH | `/terminal/{id}` | 正常 | 否 | 0 | 0 |
| 连接管理首页 | `/connections` | 正常，15 连接 + 15 个在线状态点，左下角 `V0.9.0` | 否 | 0 | 0 |

## 七、遗留问题与覆盖缺口

### 已核对消除

- **P2-2 请求风暴**：按「连接首页 → 直接进 Kafka」的干净路径实测，Kafka 页只发 9 条 API、全部指向自身连接，跨连接 `/database/` 请求 0 条；设置页 0 条。此前看到的「进 Kafka 却请求 MySQL」是上一个工作台页遗留的在途请求被测试脚本捕获，不是页面行为。
- **P3-2 首页无在线状态**：已加批量探活接口与卡片状态点，15 条连接全部正确显示在线（详见第二节）。
- **P3-3 前端零测试零 lint**：已补 vitest + eslint，21 个用例通过、lint 0 error（详见第二节）。
- **首页分组卡片重复**：InfluxDB 曾同时出现在「数据库」和「时序数据库」，已改为首个分组命中即归属（详见第二节）。

### 仍未处理 / 观察项

- **RocketMQ groups 偶发 500**：14 页回归中有一次在 ClickHouse 页捕获到在途的 `/api/rocketmq/{id}/groups` 返回 500，随后单独复测 200（3 个消费组）；判断为 namesrv 瞬时不可达时后端直接抛 500，页面上会显示重试空态而非离线态。建议后续统一成 502/`offline` 语义。
- **覆盖缺口**：Kafka 消费组（集群无活跃消费者）、MQTT 发布链路（无客户端）、SSH 上传下载（避免污染用户环境）、`cluster` 模式（登录鉴权/审计日志）、桌面端 Tauri 未构建。
- **后端无单测的包**：`es`、`mongo`、`mqtt`、`rocketmq`、`lsp`、`config`、`web`、`schemadoc`、`store/migration`。
- **前端组件级测试**：目前只有纯函数用例，渲染层仍依赖 CDP 遍历。


## 八、发版建议

1. 本轮改动（`frontend` 4 个页面 + `currentDb` 相关 6 个文件、首页状态灯、`engine` 3 个 handler 文件、测试与 lint 配置）建议作为 0.9.1 提交：白屏属阻断级缺陷，值得单独出一个补丁版本号。
2. 发版前固定执行：`npx eslint src` → `npx vitest run` → `npx tsc -b` → `npm run build` → `gzip-dist` → `go build` → 替换重启，否则内嵌 UI 与产品版本会再次脱节。
3. 后续优先补：RocketMQ 等中间件「不可达 → 离线态」的统一语义、前端组件级测试（jsdom + Testing Library）。


## 九、2026-12-28 追加：存储切换数据迁移（方案 B）与账号权限

本节记录 12-28 的两项功能改动、配套缺陷修复与实测证据。环境：`18000`（standalone，PostgreSQL `omni_console`，本机正式实例）、`18010`（standalone，SQLite 临时库，验证迁移）、`18011`（cluster，SQLite 临时库，验证账号权限）。

### 9.1 需求口径

**存储切换**：原来切换驱动只是 `Open` 新库后热替换，旧数据完全不带过去，等于切到一个空库；cluster 模式下连账号一起丢。现在按方案 B 执行——切换时**自动把业务数据复制到新存储**，只搬业务表（分组、连接、库连接、ER 布局、账号、界面偏好、审计、DDL 历史），**不搬会话与安全令牌**，**原库保留不删除**；目标库已有数据时让用户选择「覆盖」或「保留」。

**账号权限**：账号管理只在 cluster 模式出现；初始账户（bootstrap admin）不可删除、不可降级、其密码只能由本人修改；管理员权限可以授予其他账号（多管理员）。

### 9.2 落地位置

| 关注点 | 位置 |
| --- | --- |
| 迁移引擎（按外键顺序、每表一个事务、行数校验、覆盖前快照） | `engine/internal/store/copydata.go` |
| 切换流程（同目标短路 → 探测 → 检查目标是否非空 → 迁移 → 保存配置 → 热替换） | `engine/internal/api/settings.go`（`putEngine`） |
| 初始账户标记列与回填 | `migration/sql/{sqlite,postgres,mysql}/00003_user_owner.sql` |
| 初始账户保护（删除/降级/改密/自锁） | `engine/internal/auth/auth.go`、`bootstrap.go` |
| 账号接口集群限定 | `engine/internal/api/auth.go`（`requireClusterAdmin`） |
| 设置页 tab 条件显示、409 冲突弹窗 | `frontend/src/pages/Settings/index.tsx`、`AccountsPane.tsx` |

### 9.3 存储切换实测（18010，SQLite 三套库 a/b/c）

| 场景 | 请求 | 结果 |
| --- | --- | --- |
| 空目标自动迁移 | a.db（1 连接 1 账号）→ b.db | `switched=true, migrated.total=2, mode=overwrite`，切换后连接仍在 |
| 目标非空且未指定方式 | → b.db（已有 2 连接） | `409 STORE_NOT_EMPTY`，响应带 `tables[].rows`，前端弹「新存储里已经有数据」 |
| 保留（skip） | → b.db, `migrateMode=skip` | `total=0`，b.db 原 2 条不变 |
| 覆盖（overwrite） | → b.db, `migrateMode=overwrite` | `total=5`，b.db 变为当前库的 4 条（含新增） |
| 同目标保存 | → 当前 b.db | `switched=false, migrated=null`，不做自我迁移 |
| 非法参数 | `migrateMode=merge` | `400 migrateMode 只能是 overwrite 或 skip` |
| 目标非法（目录） | path 指向目录 | `400`，**配置文件未被改写** |
| 会话/令牌不迁 | 全部场景 | `session`、`safety_token` 目标表 0 行 |

说明：默认分组由 `store.Open` 自动写入，判定「新库是否非空」时只统计用户数据（`connection_group` 排除 `g_*` 默认行），否则新库永远被判为非空。

### 9.4 账号权限实测（18011，cluster）

| 操作 | 结果 |
| --- | --- |
| `GET /api/auth/mode`（standalone 18000） | `{"authRequired":false}`；`GET /api/auth/users` → `403 AUTH_DISABLED` |
| 设置页 tab（standalone） | 外观 / 数据网格 / 数据存储 / 关于，**无「账号与安全」** |
| 设置页 tab（cluster） | 多出「账号与安全」，页内显示「管理员 · 初始账户」、owner 行带金色「初始账户」标签 |
| 初始账户标记 | `isOwner=true`（新建库与老库升级两条路径都验证） |
| 提升普通用户为管理员 | 成功，`isOwner=false` |
| 降级初始账户 | `400 初始账户不能降级；可先把管理员权限授予其他账号` |
| 删除初始账户（其他管理员发起） | `400 初始账户不能删除；如需停用请先修改其密码` |
| 重置初始账户密码（其他管理员发起） | `400 初始账户的密码只能由该账号自己修改` |
| 降级当前登录账号 | `400 不能降级当前登录账号；请让其他管理员操作` |
| 审计 | `user_create` / `user_role` / `login` 均带真实操作人 |

### 9.5 本节新发现并修复的缺陷

**D4（P1，已修复）`-config` 未传给设置页，切换存储会改写别的实例的配置**

`api.NewSettingsHandler(config.DefaultPath(), ...)` 硬编码默认路径，`-config` 只影响了 `config.Load`。后果：用 `-config` 起的临时实例（18010）每次保存设置，写的是正式实例（18000）的 `%APPDATA%\omni-console\config.toml`——实测把 18000 的配置从 PostgreSQL 改成了 `sqlite + b.db`，18000 进程当时仍在跑旧连接，但**一旦重启就会连到测试库**。

修复：`app.Options` 新增 `ConfigPath`，`cmd/server`、`cmd/backend` 两个入口都传入；`RunWithOptions` 内解析一次并同时给 `NewSettingsHandler` 与 `NewBackupHandler` 使用。

验证：临时实例 `GET /api/settings/engine` 的 `configPath` 指回自己的临时路径；执行一次 overwrite 迁移后，默认配置文件的 SHA256 前后一致（未被触碰）；被误写的 18000 配置已用切换前的 `.bak-*` 复原（`driver=postgres`、`dbname=omni_console`），重启后 `currentDriver=postgres`、15 条连接全部在册。

**D5（P1，已修复）cluster 初始管理员没有 `isOwner` 标记，owner 保护整条失效**

`NewClusterService`（cluster 入口）与 `NewService`（standalone 入口）是两套 bootstrap：只有后者设了 `IsOwner: true`，前者漏了，也没调用 `ensureOwner` 兜底。后果：集群实例里初始账户 `isOwner=false`，删除/降级保护形同虚设——实测把它降级为普通用户会返回成功，操作者随即被自己的账号踢出管理入口（`403 需要管理员权限`）。

修复：`bootstrap.go` 建号时写入 `IsOwner: true`，并在返回前调用 `s.ensureOwner()`（覆盖「老库升级、标记列刚加」的情况）。同时补了两个测试（`TestClusterBootstrapMarksOwner`、`TestClusterServiceBackfillsLegacyOwner`）——此前测试只覆盖 standalone 入口，正是这个缺口漏掉了 D5。

**D6（P2，已修复）其他管理员可通过重置密码接管初始账户**

`SetPassword` 不区分操作者。修复：`SetPassword(username, password, operator)`，目标为初始账户且操作者不是本人时拒绝；`ChangePassword` 内部以本人身份调用，不受影响。前端账号列表里 owner 行与「当前登录账号」行的重置按钮改为禁用并给出原因。

**D7（P3，已修复）可以降级自己，把自己锁在门外**

`SetRole` 增加操作者参数，禁止降级当前登录账号；前端当前账号行的角色下拉同样禁用。

### 9.6 回归与结论

| 检查项 | 结果 |
| --- | --- |
| `go vet ./...` | 0 告警 |
| `go test ./...` | 20 个包全部 ok（新增 4 个 owner/迁移用例） |
| `tsc -b` / `eslint src` / `vitest run` | 0 错误 / 42 warning（历史遗留）/ 27 用例通过 |
| 前端构建 + gzip | 成功，`index-j-mnEKi6.js`；内嵌 dist 154 文件 19.29 MB → 5.39 MB |
| 18000 部署后 | `driver=postgres`、`configPath` 指回默认路径、15 条连接、前端 hash 与本地产物一致 |
| UI（无头 Edge + CDP） | standalone 无「账号与安全」；cluster 有；冲突弹窗正确列出 `connection 4 行 / user 1 行` 并提供「保留新存储数据 / 用当前数据覆盖」 |

结论：两项功能可用，四个缺陷已修复并回归。尚未提交 git（等确认后按一次提交处理）；版本号是否升到 0.9.1 待定。
