# Omni Console — 统一运维管理工具

桌面端为主、Web 为辅且两者功能完全一致的一体化运维管理工具。参考 FinalShell 的交互体验与 DBeaver/DataGrip 的专业数据工具风格，覆盖数据库、Redis、MongoDB、Elasticsearch、Zookeeper/Kafka、RabbitMQ、SSH/FTP 七大能力域。

## 产品概述

采用「一套 Go 核心引擎 + 一套 React 前端 UI」架构，从根上避免桌面端与 Web 端功能漂移：

- **桌面端**：Tauri 壳内嵌 Go 引擎 sidecar，前端直连 sidecar(127.0.0.1:18000)，本地加密存储。
- **Web 端**：Go 引擎以服务端部署，经 HTTP + WebSocket 调用，支持单机自托管与集群集中部署两种模式。

## 核心功能

- **连接管理**：数据库/Redis/MongoDB/ES/Kafka/RabbitMQ/ZK/SSH 连接配置的新增、编辑、删除、连接测试，支持分组与标签，密码 AES-GCM 加密存储。
- **数据库 SQL IDE**（完整深度）：SQL 编辑（Monaco）、执行、结果集虚拟滚动浏览与增量加载、库/表/列结构树、数据增删改，覆盖 MySQL、PostgreSQL 及国产数据库。
- **Redis 管理**：键值浏览（string/hash/list/set/zset）、TTL、命令执行。
- **MongoDB 管理**：库/集合浏览、文档查询（JSON filter）、文档浏览。
- **Elasticsearch 管理**：集群健康、索引浏览、DSL 查询。
- **Zookeeper 管理**：节点树浏览、节点数据查看、状态（version/ctime/临时节点）。
- **Kafka 管理**：主题/分区浏览、消费者组、消息查看。
- **RabbitMQ 管理**：交换机/队列/绑定关系浏览。
- **SSH/FTP 管理**：交互式终端（xterm.js）、SFTP 文件管理（目录树、在线编辑、删除）。

## 技术栈选型

| 层 | 选型 |
| --- | --- |
| 核心引擎 | Go 1.22+ |
| 数据库驱动 | `pgx` + `go-sql-driver/mysql` + `chunanyong/dm`（达梦独立协议） |
| Redis | `go-redis/v9` |
| MongoDB | `go.mongodb.org/mongo-driver` |
| Elasticsearch | `go-elasticsearch/v8` |
| Kafka | `franz-go` |
| RabbitMQ | Management HTTP API |
| Zookeeper | `go-zookeeper/zk` |
| SSH/SFTP | `x/crypto/ssh` + `pkg/sftp` |
| 通信 | HTTP + WebSocket（Protobuf 契约已定义，可平滑切换 gRPC） |
| 接口契约 | OpenAPI 3.1（`engine/docs/openapi.yaml`，95 个操作） |
| 结果集协议 | 游标流式：开局 → 分块拉取 → 关闭（大结果集不落内存） |
| 前端 | React 18 + TypeScript + Vite + Ant Design |
| 服务端状态 | TanStack Query v5（连接/分组的唯一取数入口，写操作后失效重取） |
| 编辑器/终端 | Monaco Editor + xterm.js |
| 桌面壳 | Tauri 2.x |
| 存储 | SQLite（本地）/ PostgreSQL（服务端，预留） |

## 架构设计

```
前端 UI（React + TS + TDesign + Monaco + xterm）
   ├── 桌面：Tauri 壳（启动 sidecar）→ 直连 127.0.0.1:18000
   └── Web：浏览器 → HTTP/WebSocket
              ↓
Go 核心引擎（同一份二进制）
   ├── 通信层：HTTP + WebSocket（CORS 已开启）
   ├── 连接管理：分组/标签/加密存储/连接测试
   ├── 能力域注册层（Capability 接口）
   │    ├── 数据库（方言适配 + SQL 执行引擎）
   │    ├── Redis / MongoDB / ES
   │    ├── Kafka / RabbitMQ / Zookeeper
   │    └── SSH（终端 + SFTP）
   └── 存储：SQLite（AES-GCM 加密密码）
```

## 结果集协议（流式取数）

SQL 查询结果不再一次性读进内存，而是由引擎持有游标、前端按需增量拉取：

| 步骤 | 接口 | 说明 |
| --- | --- | --- |
| 开局 | `POST /api/database/{id}/query/stream` | 返回 `queryId` + 首块（默认 500 行） |
| 取块 | `GET /api/database/{id}/query/{queryId}?max=500` | 追加下一块，`done=true` 表示取完 |
| 关闭 | `DELETE /api/database/{id}/query/{queryId}` | 及时释放数据库连接 |

约束与保护：

- 会话空闲 3 分钟自动回收（后台每 30 秒扫描），单会话累计上限 50 万行；连接断开 / 切换结果面板时前端会主动关闭。
- 结果面板工具栏显示「结果集未取完」与「加载更多」，状态栏同步已加载行数。
- 小结果集仍可用一次性接口 `POST /api/database/{id}/query`，两者共用同一套列类型归一化。
- 完整字段定义见 `engine/docs/openapi.yaml`。

## 数据流（前端）

连接列表只有一条取数链路，避免各页面各拉一次：

```
AppLayout: useConnectionsQuery()       ← TanStack Query（缓存 / 去重 / 30s 内不重复请求）
        ↓ 镜像写入
connectionStore (zustand + persist)    ← 15 处「按 id 同步查找」的消费点直接读它
        ↑ 写操作后 invalidateQueries
useCreateConnection / useUpdateConnection / useDeleteConnection
```

组件的读点（SqlWorkbench、SchemaTree、七个能力域页面）保持同步读取，不需要 loading 分支；
新增/修改/删除只发一次 mutate，缓存失效后自动重取并回填 store。侧边栏右键「刷新」同样走失效重取。

## 达梦（DM8）接入

达梦走自己的 DM 协议（默认 5236），既不是 PostgreSQL 线协议也不兼容 MySQL，因此：

- **驱动**：`gitee.com/chunanyong/dm`（纯 Go，无 CGO），DSN 形如
  `dm://SYSDBA:密码@host:5236?schema=OMNI&compatibleMode=oracle`
- **元数据**：Oracle 风格的 `DBA_*` / `V$*` 视图（不是 `information_schema`），
  在 `internal/dialect/dm.go` 里逐项实现，能力面与 pg / mysql 对齐
- **模型映射**：达梦是「单实例单库 + 多模式」，库层返回当前库名、模式层等价于 Oracle 的 schema；
  SQL 里不带模式前缀的表名靠 `SET SCHEMA` 命中目标模式
- **自增列**：`DBA_TAB_COLUMNS` 不标识自增，读 `SYSCOLUMNS.INFO2` 最低位，DDL 还原成 `IDENTITY(1, 1)`
- **概览指标取数**（工作台首页四张卡片）：

  | 指标 | 来源 |
  | --- | --- |
  | 服务端版本 | `V$VERSION.BANNER` |
  | 运行时长 | `V$INSTANCE.START_TIME` → `DATEDIFF(SS, START_TIME, SYSDATE)` |
  | 连接数 | `COUNT(*) FROM V$SESSIONS` / 参数 `MAX_SESSIONS` |
  | 查询总量 | `V$SYSSTAT` 中 `sql executed count`（实例启动以来累计） |
  | 慢查询 | `V$SQL_HISTORY` 中 `TIME_USED >= 1000000`（微秒，即 ≥1 秒）的条数，该视图只滚动保留最近约 1 万条 |
  | 模式 / 表总数 / 占用 | 模式清单（`DBA_USERS ∪ SYSOBJECTS(TYPE$='SCH')`）左连 `DBA_SEGMENTS` 汇总字节，表数单独取 `DBA_TABLES` |

  实例级数值用指针返回：**读不到就是 `null`（界面显示 —），真值是 0 就显示 0**，不会把「拿不到」和「没有」混为一谈。
- **不要拿库名当模式**：达梦没有 MySQL 那种「库 = schema」的对应关系，前端历史上会把库名
  （`DAMENG`）当 `schema` 传给 `/tables`、`/views`，直接过滤 `OWNER` 会得到空列表（结构树里每个模式
  都显示 0）。方言层用 `dmSchemaFilter` 校验：传入的不是真实模式名就按「不过滤」处理。

本地实例（WSL + Docker）一键起：

```bash
cd deploy/dev-services
./dm8.sh            # 拉镜像、起容器、等实例 OPEN
./dm8.sh --seed     # 额外灌入 OMNI 模式的 demo 数据
./dm8.sh --status   # 看容器与实例状态
```

连上后可以用探针把整条链路逐项验一遍（复用产品同一套代码路径）：

```bash
cd engine
go run ./cmd/dmcheck -host 127.0.0.1 -port 5236 -user SYSDBA -pass SYSDBA001 -schema OMNI -table T_ORDER -verbose
```

探针覆盖 18 项：握手、`SELECT 1`、`v$version`、`LIMIT/OFFSET` 分页、双引号标识符、`?` 绑定、
`DBA_TABLES`、方言层 `Tables/Schemas/Columns/Indexes/ForeignKeys/Views/Procedures/Stats`、
`SET SCHEMA` 切模式、流式游标分块、DDL 采集回环（`-verbose` 会打印重建出的建表语句）。

灌 SQL 脚本用附带的小执行器（走产品同一条驱动链路，不依赖容器里的 disql）：

```bash
cd engine
go run ./cmd/dmsql -file ../deploy/dev-services/dm8-seed.sql
go run ./cmd/dmsql -e "select count(*) from OMNI.T_USER"
```

## 能力域实现状态

各中间件均为真实协议实现（非桩）。下表为代码落点与实测结论：全部能力域都在 WSL 里起了真实
服务跑过一遍（Windows 侧连 WSL IP）。

| 能力域 | 实现落点 | 接口数 | 实测结论（WSL 真实实例） |
| --- | --- | --- | --- |
| MySQL / PostgreSQL | `dialect` + `sqlexec` | 30+ | 查询、流式取数、12 路并发通过 |
| 达梦 DM8 | `dialect/dm.go` + `cmd/dmcheck` | 同上 | WSL Docker 实例 18 项探针全通过（含 DDL 回环建表） |
| Redis | `internal/redis` | 11 | info/keys/value/detail/expire/set/exec/delete 全通过 |
| Kafka | `internal/kafka` | 6 | 34 主题、分区、生产→消费回环、30 路并发首连通过 |
| MongoDB 7.0 | `internal/mongo` | 6 | databases/collections/find/insert/update/delete 全通过 |
| Elasticsearch 7.17 | `internal/es` | 6 | health/indices/mapping/search/index(指定 ID)/delete 全通过 |
| RabbitMQ | `internal/rabbitmq` | 6 | overview/exchanges/queues/bindings/publish/messages 全通过 |
| ZooKeeper 3.9 | `internal/zookeeper` | 5 | children/node 通过；digest ACL 节点无认证读被拒、带认证可读 |
| SSH / SFTP | `internal/ssh` | 9 | 密码登录、列目录、读/写文件、建目录通过；错误密码 3.2s 内明确报错 |

实现细节约定：

- **Kafka 认证**：连接填了 `user` 即启用 SASL，机制由 `extra.saslMechanism` 决定
  （`plain` 默认 / `scram-sha-256` / `scram-sha-512`）；不填用户则按无认证集群连接。
- **Kafka 消息浏览**：先按 start/end offset 算出可读条数再拉取，空主题立即返回，不再空转等
  5 秒；整体上限 5 秒。
- **RabbitMQ**：走 Management HTTP API。连接端口填 AMQP 的 `5672/5671` 时自动换算为
  `15672/15671`，不必让用户记两个端口。
- **客户端缓存并发**：`redis/mongo/es/kafka/zookeeper/ssh` 六个 Manager 均改为
  `sync.RWMutex` 保护连接缓存，并发首连只建一个客户端，其余复用。
- **SSH 建连超时**：TCP 拨号 5 秒、协议握手 10 秒（失败信息区分「网络不可达」与「握手/认证失败」），
  可用 `extra.dialTimeoutSeconds` 覆盖（1~120 秒）。不会再把请求挂到系统 TCP 超时 20 秒以上。
- **ZooKeeper 认证与超时**：填了 `user` 即启用 `digest` ACL 认证（`user:password`，
  scheme 可用 `extra.zkAuthScheme` 覆盖）；建连后最多等 8 秒会话建立，未建立直接报
  「未建立会话」，不会把「还没连上」误判成节点不存在。会话超时可用
  `extra.sessionTimeoutSeconds` 调整（2~120 秒）。
- **MongoDB 无认证实例**：未填用户时不往 URI 里塞空凭据（此前会拼出 `mongodb://:@host`，
  驱动直接报错）；填了用户则对用户名/密码做 URL 转义。连接与选主超时均为 5 秒。
- **Elasticsearch 写文档**：`index` 接口支持指定文档 ID（不填由 ES 生成），写入带
  `refresh=true`，写完立刻可搜到；同一 ID 重复写入为覆盖而非新增。

### 本地联调环境（Docker）

联调用的中间件一律用容器起，不在宿主机装包。定义在 `deploy/dev-services/`：

```bash
cd deploy/dev-services
./up.sh                 # mongo 27017 / elasticsearch 9200 / rabbitmq 5672+15672 / sshd 2222
./up.sh --with-zk       # 追加独立 Zookeeper 2181（需先停掉本地 Kafka 自带的 ZK）
./up.sh --with-redis    # 追加 Redis 6380（requirepass 123456）
./seed.sh               # 灌验证数据：ES 索引 omni-test、Mongo 库 omni_test、队列 omni-q
./down.sh [--purge]     # 停止容器；--purge 连数据卷一起删
./status.sh             # 看容器与本机端口占用
./zk-clean.sh           # 清掉 ZK 认证测试遗留的 /omni-secret、/omni-public 节点
```

账号约定：

| 服务 | 端口 | 凭据 |
| --- | --- | --- |
| MongoDB 7.0 | 27017 | 无认证 |
| Elasticsearch 7.17.24 | 9200 | 无认证，单节点 |
| RabbitMQ 3.13 | 5672 / 15672 | omni / omni123 |
| SSH（linuxserver/openssh-server） | 2222 | omnitest / OmniTest123，家目录 `/config` |
| ZooKeeper 3.9（可选） | 2181 | 无认证 |
| Redis 7（可选） | 6380 | 密码 123456 |

同一份定义也保留为 `docker-compose.yml`（含 `docker-compose.zk.yml`、`docker-compose.extra.yml`
两个可选覆盖文件）。注意 compose v2 插件在本机拉不下来（GitHub 与 docker.com 均不通），
自带的 `docker-compose` 1.29 又与 Docker 29 的 API 不兼容，所以日常用 `up.sh`/`down.sh`
（内部是等价的 `docker run`）。

WSL 的端口 Windows 侧一般不能直接用 `127.0.0.1` 访问，连接里填 `wsl hostname -I` 返回的
WSL IP（本次为 `172.27.10.249`）；SSH 容器端口是 2222，填同一个 IP 即可。

## 界面与设计系统（v0.5.0 重设计）

界面按「控制台」而非「网页」来组织：左侧常驻的域导航 + 连接列表，顶部只保留上下文
（面包屑）与检索，右侧是工作区。八个能力域因此不必来回跳路由，点侧栏里的连接即进入对应工作台。

**设计语言**

- 三层表面：`surface`（工作区）/ `surface-panel`（侧栏、面板）/ `surface-raised`（悬浮、选中）；
  分区靠 1px 边框与层级色差，不用大投影做大色块。
- 13px 基准字号、32px 控件、8px 圆角；数值、地址、标识一律等宽字体并开启 tabular-nums。
- 主色只承担交互态（选中、聚焦、主按钮），各域用图标色区分身份（Redis 红、Mongo 绿、Kafka 紫…）。

**共享原语**（`frontend/src/components/ui/`）

| 组件 | 用途 |
| --- | --- |
| `PageHeader` | 页面标题 + 说明 + 右侧操作，统一八个域的头部节奏 |
| `ConnBar` | 能力域页面的连接条：域图标 + 连接名 + host:port，右侧挂页面操作 |
| `Panel` | 面板容器，40px 标题条 + 内容区，可选 flush / scroll |
| `StatTile` | 指标块（11px 标签 + 17px 等宽数值），用于概览与统计条 |
| `EmptyState` | 空态：图标 + 主文案 + 说明 + 操作 |
| `BrandIcon` | 连接类型图标：品牌矢量图（本地 SVG）+ CSS mask 上色，亮/暗两档色 |
| `typeMeta` | 域图标/名称/强调色/路由的唯一映射，侧栏、卡片、面包屑共用 |

**改动范围**：应用外壳（`AppLayout` + `Sidebar`）、设计令牌（`index.css` + `theme/antdTheme.ts`）、
连接管理页（按域分组 + 卡片 + 空态）、八个能力域的连接条、Redis 页工具条拆分、
工作台概览栅格自适应。业务逻辑、接口调用、路由与状态管理未做改动。

**错误提示统一**：全部请求失败不再只写控制台。`lib/toast.ts` 提供 `toastError(前缀, error)`，
由 `ToastBridge` 在 antd App 上下文中注入 message 实例（保证跟随主题与语言），
69 处原先的 `console.error` 全部改为「界面弹提示 + 控制台留原文」。文案优先取引擎返回的
`error` 字段，网络层错误映射为「引擎未就绪或网络不可达」，超长文本截断到 110 字，
相同文案 2 秒内只弹一次（避免严格模式双挂载与批量请求刷屏）。
渲染级异常仍由 `ErrorBoundary` 接管，不走 toast。

**品牌图标**：MySQL、PostgreSQL、Redis、MongoDB、Elasticsearch、Kafka、RabbitMQ 用各家官方矢量标识
（Simple Icons，转成 `frontend/src/assets/brands/*.svg` 随包打包，不依赖 CDN，Tauri 离线可用）。
实现上 SVG 只取形状（`mask-image`），颜色由 `TYPE_META` 给，因此同一份图标在亮/暗主题下自动换成对应的品牌色，
不需要准备两套素材。ZooKeeper 与 SSH 在 Simple Icons 无对应条目，仍用线性图标。

侧栏保留全部连接（按能力域分组），当前连接用「左侧品牌色竖条 + 抬升底色 + 细描边 + 常显端口」定位；
悬停时才在非当前行上显示端口。

**连接管理布局**：默认是磁贴墙——所有连接同一尺寸、同一层级，只按能力域排序，域名缩成右上角注脚；
末尾留一个虚线的「新建连接」位，网格不会在最后一行留缺口。整块可点直接进入对应工作台，
悬停才露出测试/编辑/删除三个小按钮。右上角可切到卡片视图（按域分组、带类型标签与打开/测试按钮），
选择存在 `localStorage` 的 `omni.connView`。顶部四个指标（连接总数 / 数据库 / 缓存与消息 / 远程）
按连接数据实时计数，数值用 22px 等宽字体，承担「一眼看规模」的作用。

**新建连接**：点「新建连接」直接进编辑页，类型在页头一行 8 个品牌图标里选（新建与编辑都一样），
表单随所选大类切换（数据库走 常规/SSL/SSH/HTTP/高级，其余走精简表单），端口按类型给默认值。
类型只由页头那行图标决定：精简表单里的「类型」是只读回显，数据库表单里的「数据库类型」
（MySQL / PostgreSQL / 达梦）只用于同一大类内换实现，不会出现两个都能改全类型的入口。
早期版本是「先弹类型窗口再跳页」，弹窗与紧接着的点击容易落在第一个格子上，
表现为「点新建就进了数据库表单」；改成页内选择后这条误触路径不复存在。

**工作台导航（两级）**：连接只出现在左栏，中栏只负责当前连接的数据层级——SQL 工作台是
库 / 模式 / 表，Redis 是库 / 键，Mongo 是库 / 集合。两处都默认只列库、全部折叠：进页面先看
库清单，点开哪个库才加载哪个库的下一层（Redis 展开时 SCAN 该库的键），不做首屏自动展开，
也不预取用不到的对象。Redis 每个库后面直接跟该库的键数（`35 键` / `0 键`），空库也列出来，
一眼能看出键落在哪个库。早期中栏的 SchemaTree 又把全部连接、分组列了一遍，与左栏重复，
现已收成单连接模式：树根就是当前连接下的库列表，头部统计也从「N 个连接」改为「N 个库」。

Redis 的库切换从顶部下拉搬到了树上，代价是键操作必须能指定库：引擎的 `/redis/{id}/*` 全部
接受可选 `?db=N`，`/redis/{id}/databases` 返回库号与键数量（键数来自 `INFO keyspace`，库总数
来自 `CONFIG GET databases`）。展开哪个库就把哪个库设为当前库，命令行、删除、改 TTL 都落在
这个库上，不再改编连接配置里的默认库。「当前库 DB n」仍在工具条上常显。

截图见 `docs/ui/`（`connections-light.png`、`connections-dark.png`、`connection-new.png`、`sql-dark.png`、`redis-tree.png`、`sql-completion.png`）。

## SQL 智能提示（LSP）

补全不是在前端拼字符串，而是走标准的 **Language Server Protocol**：引擎里有一个
`omni-sql-lsp`（`engine/internal/lsp`），挂在 `GET /ws/lsp/{connId}?db=<库>` 的 WebSocket 上，
用 JSON-RPC 2.0 与编辑器对话。这样补全、悬浮、诊断、格式化以后都走同一条通道，换编辑器
（Monaco → VS Code）不用重写语言逻辑。

引擎侧只做三件事：取元数据（`sqlexec.Executor.Tables/Columns`，按「连接 + 库」缓存，表清单
30s 复用、列清单常驻）、按文本推断上下文（`FROM/JOIN` 后的表位、`别名.`、`schema.table.`、
裸列位）、按优先级返回候选（作用域列 > 表 > 模式 > 函数 > 关键字，`sortText` 分层）。别名是
从全文的 `FROM/JOIN` 里解析出来的，表名本身也能当别名用，所以 `SELECT a.` 与 `SELECT 表名.`
都能直接出列。

前端走 `monaco-languageclient`（v11）：`MonacoVscodeApiWrapper` 初始化 vscode 服务层，
`LanguageClientWrapper` 用 `LcWebSocket` 直连 `/ws/lsp/{connId}?db=<库>`。文档同步（didOpen /
didChange）、能力协商、provider 注册、请求取消与重连都由 `vscode-languageclient` 负责，前端只剩
「连到哪个地址」这一件事；以后引擎实现 hover / diagnostics / definition，前端零改动即可生效。

这套库要求编辑器内核换成为 VS Code Web 准备的那份构建，所以 `main.tsx` 里 Monaco 实例改成
`@codingame/monaco-vscode-editor-api`，语言包用 `@codingame/monaco-vscode-sql/json-default-extension`，
worker 交给 `configureDefaultWorkerFactory`（Vite 以 ES 模块打包）。两处踩过的坑写在代码注释里：

- `monaco-vscode-api` 接管 layout 服务后 `automaticLayout` 不再跟随容器，首帧会得到 5×5 的尺寸，
  所以 SQL 编辑器用 `ResizeObserver` 手动 `layout()`；
- React StrictMode 会「挂载 → 卸载 → 再挂载」，直接起客户端会得到两份 provider、候选成对重复，
  所以语言客户端延到下一个 tick 启动并与 cleanup 里的 dispose 配对。

代价是主包从 4.1MB 涨到 12.1MB（gzip 3.2MB），换来的是后续每加一项语言能力只需改引擎。

补全项带信息：列显示 `类型 · PK · 表名`，表显示 `表/视图 · schema`，函数带签名与 snippet 占位
（`COUNT(${1:*})` 这类按 Tab 跳位）。

## 目录结构

```
omni-console/
├── engine/                 # Go 核心引擎
│   ├── cmd/                # sidecar / server 两个入口
│   ├── docs/openapi.yaml   # 引擎接口契约（OpenAPI 3.1）
│   ├── proto/              # Protobuf 契约（conn.proto）
│   └── internal/
│       ├── app/            # 统一初始化
│       ├── api/            # HTTP/WebSocket API
│       ├── conn/           # 连接管理 + 加密
│       ├── capability/     # 能力域接口与注册
│       ├── dialect/        # 数据库方言（MySQL/PG/达梦）
│       ├── sqlexec/        # SQL 执行引擎（含流式游标会话）
│       ├── redis|mongo|es|kafka|rabbitmq|zookeeper|ssh/
│       └── store/          # SQLite 存储
├── frontend/               # React + TS + Vite
│   └── src/
│       ├── pages/          # Connection/SqlWorkbench/Redis/Mongo/ES/Kafka/RabbitMQ/ZK/Terminal
│       ├── components/     # 布局、结果集虚拟表格
│       ├── stores/         # Zustand 状态
│       └── api/            # HTTP/WebSocket 客户端封装
├── desktop/                # Tauri 桌面壳（启动 sidecar）
└── README.md
```

## 实施路线

| 阶段 | 内容 | 状态 |
| --- | --- | --- |
| 1 | 设计系统 + Go 引擎 / React 前端 / Tauri 壳 / Protobuf 骨架 | ✅ |
| 2 | 连接管理：加密存储、连接测试、分组标签、连接管理页 | ✅ |
| 3 | 数据库方言适配层与 SQL 执行引擎 | ✅ |
| 4 | SQL IDE：Monaco 编辑器、结果集虚拟表格、结构树 | ✅ |
| 5 | Redis 管理：键值类型适配与命令执行 | ✅ |
| 6 | MongoDB 与 Elasticsearch 管理 | ✅ |
| 7 | Kafka、RabbitMQ、Zookeeper 管理 | ✅ |
| 8 | SSH/SFTP 终端与 FTP 文件管理 | ✅ |
| 9 | 双形态整合：sidecar + server 部署 + Tauri 打包 | 🔨 |
| 10 | 结果集流式协议 + OpenAPI 契约 + 引擎并发安全加固 | ✅ |
| 11 | TanStack Query 接管连接数据源 + 达梦能力探针 | ✅ |
| 12 | 中间件域并发加锁、Kafka SASL/消息浏览、RabbitMQ 端口换算 | ✅ |
| 13 | SSH 建连超时、ZooKeeper digest 认证与会话超时 | ✅ |
| 14 | WSL 真实实例联调：Mongo/ES/RabbitMQ 修复与全接口验证 | ✅ |
| 15 | 联调中间件容器化（deploy/dev-services：up.sh/down.sh/seed.sh） | ✅ |
| 16 | 前端界面重设计：侧栏域导航 + 设计令牌 + 共享组件原语 | ✅ |
| 17 | 请求失败统一可见提示（lib/toast + ToastBridge，69 处接入） | ✅ |
| 18 | 连接品牌图标（本地 SVG + mask 上色）+ 侧栏当前连接高亮 | ✅ |
| 19 | 连接管理磁贴墙（同级图标 + 概览指标，可切卡片视图） | ✅ |
| 20 | 新建连接改为页内选类型（去掉前置弹窗，修误触即进数据库表单） | ✅ |
| 21 | SQL 智能提示走 LSP：引擎内 omni-sql-lsp + 前端 monaco-languageclient | ✅ |

## 构建与运行

### Web 形态（server 模式）

```bash
# 1. 启动引擎服务端（单机自托管 standalone；集群集中部署用 cluster）
cd engine && go mod tidy
go run ./cmd/server -mode standalone -addr :18000

# 2. 启动前端开发服务（/api 与 /ws 已代理到 18000）
cd frontend && npm install && npm run dev    # http://localhost:5173
```

### 桌面形态（sidecar 模式 + Tauri）

```bash
# 1. 编译引擎 sidecar 二进制（Go 1.22+）
cd engine && go build -o ../desktop/src-tauri/binaries/omni-engine ./cmd/sidecar
# Windows 需按 target triple 命名：omni-engine-x86_64-pc-windows-msvc.exe

# 2. 安装 Rust + Tauri CLI 后启动桌面壳
cd desktop && npm install && npm run tauri dev
# 桌面壳会自动启动 sidecar（127.0.0.1:18000），前端直连引擎
```

### 打包发布

```bash
# Web 形态：一条命令搞定（前端构建 → 复制 dist 到引擎 embed 目录 → 编译引擎）
powershell -ExecutionPolicy Bypass -File scripts\build.ps1
# 产物：engine/bin/omni-engine-server.exe，启动后 UI 与 API 同域，直接访问 http://127.0.0.1:18000/

# 桌面形态：编译 sidecar + Tauri 安装包
cd engine && go build -o ../desktop/src-tauri/binaries/omni-engine-x86_64-pc-windows-msvc.exe ./cmd/sidecar
cd desktop && npm run tauri build
```

### 构建注意事项：`engine/internal/web/dist` 是编译产物，不入库

`engine/internal/web/dist` 只是 `frontend/dist` 的副本，供 `//go:embed all:dist` 把 UI 打进单个二进制。它由 `scripts/build.ps1` 每次**整目录删掉重建**，所以：

- **不要提交它**：已写入 `.gitignore`（与 `frontend/dist/` 同等对待）。手改也会在下次构建时被覆盖。
- **不要在干净仓库上直接 `go build`**：embed 要求 `dist` 目录存在且非空，否则编译报 `pattern dist: no matching files found`。请走 `scripts/build.ps1`，它会保证「前端构建 → 复制 → 编译」的顺序。
- **只改后端时**：`dist` 保持上次构建结果即可，本地连续迭代可以直接 `go build`；但拉取新前端代码后要重新跑一次脚本，否则内置 UI 仍是旧版本。
- 引擎当前**只支持内嵌托管**（`//go:embed all:dist`，由 `app.go` 在 `web.Enabled()` 为真时接一个 SPA handler）。没有「读取外部 web/ 目录」的机制，所以要么用脚本把前端打进二进制，要么让 Nginx 托管前端、`/api` 反代到引擎，二者择一。

### 部署方式（3 种）

| 模式 | 入口 | 场景 | 授权验证 |
| --- | --- | --- | --- |
| `sidecar` | `cmd/sidecar` | 桌面端（Tauri 壳内嵌） | ❌ 不需要 |
| `standalone` | `cmd/server` | Web 单机自托管（个人使用） | ❌ 不需要 |
| `cluster` | `cmd/server` | Web 集群集中部署（多用户） | ✅ 需要登录 |

### Web 部署

```bash
# 前端产物有两种落地方式，二选一：
#   A) 内嵌进二进制（推荐，单文件即可交付）：scripts\build.ps1 会构建前端并复制到 engine/internal/web/dist
#   B) 由 Nginx 托管前端，并把 /api、/ws 反向代理到引擎
# 引擎部署
./omni-engine-server -mode standalone -addr :18000   # 单机自托管（个人，无需登录）
./omni-engine-server -mode cluster -addr :18000      # 集群集中部署（多用户，需登录）
```

集群模式（`cluster`）启动后浏览器访问会跳登录页，默认账号 **admin / admin123**（登录后可管理用户与查看审计日志）。

### 引擎环境变量

- `OMNI_MASTER_KEY`：AES-256 主密码（连接密码加密密钥），不设置则用内置默认值。

### 鉴权规则

- **集群集中部署**（`cluster`）：启用多用户登录鉴权 + 审计日志（多用户场景）。
- **单机自托管**（`standalone`）：不鉴权（个人使用）。
- **桌面端**（`sidecar`）：不鉴权（本机直连 `127.0.0.1`，信任本机）。

### 版本

- 当前版本：**v0.7.0**（七大能力域 + 流式结果集 + OpenAPI 契约 + 并发/超时/认证加固 + 界面重设计（双主题、品牌图标、磁贴墙、两级导航）+ Redis 库/键树 + SQL 智能提示走 LSP + 语言客户端换成 monaco-languageclient）

## 开发环境要求

- Node.js 20+（已就绪 v24）
- Python 3（设计系统脚本，已就绪 v3.14）
- Go 1.22+（待安装）
- Rust + Tauri CLI（待安装）
- protoc（Protobuf 生成，待安装）
