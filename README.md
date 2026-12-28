# Omni Console

**一个控制台，管完整个技术栈。** 把关系型数据库、时序数据库、缓存、文档库、搜索引擎、消息队列、协调服务和远程终端收进同一套界面：一套 Go 核心引擎 + 一套 React 前端，桌面端（Tauri）与 Web 端（浏览器）跑的是同一份代码，不存在「桌面版功能多、网页版功能少」的割裂。

`v0.9.1` · Go 1.26 · React 18 + TypeScript · Tauri 2 · [Apache-2.0](LICENSE)

[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE) [![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](engine/go.mod) [![React](https://img.shields.io/badge/React-18-61DAFB?logo=react&logoColor=white)](frontend/package.json)



***

## 为什么需要它

管一套线上系统，桌面上往往同时开着五六个客户端：SQL 客户端、Redis 客户端、Mongo 客户端、Kafka 工具、SSH 终端、还有浏览器里的 ES 控制台。它们的交互方式、连接配置、快捷键各不一样，凭据散落在各处明文配置里。

Omni Console 想解决的就是这件事：



* **一套连接管理**：14 种连接类型统一录入、分组、打标签、连通性测试，密码用 AES-GCM 加密存储。

* **一套交互语言**：各能力域共用同一个外壳，左侧域导航 + 连接列表，中栏数据层级，右侧工作区。切域不跳页面，换连接只换上下文。

* **一份引擎**：业务逻辑全在 Go 引擎里，桌面端把引擎当 sidecar 内嵌，Web 端把同一个二进制当服务跑。前端只负责画界面。

## 界面

**SQL 工作台**：Monaco 编辑器 + 结构树 + 虚拟滚动结果集，补全走 LSP。




**Elasticsearch**：集群健康、索引体量，选中索引即进 DSL 查询工作台。



![Elasticsearch](assets/ui/es-workbench.png)

**InfluxDB**：概览、Bucket 管理与 Flux 查询工作台，支持测量 / 字段 / Tag 浏览、Line Protocol 写入与按时间范围删除。

**MongoDB**：库 → 集合 → 文档三级浏览，嵌套文档与数组原样展开。



![MongoDB](assets/ui/mongo-workbench.png)

**Kafka**：主题/消费者组列表、按分区浏览消息（JSON 自动格式化、搜索、导出），另有流量模拟工作台可多主题并发投递并观察组 lag。



![Kafka 消息浏览](assets/ui/kafka-messages.png)

## 功能一览



| 能力域                             | 能做什么                                                                                                |
| ------------------------------- | --------------------------------------------------------------------------------------------------- |
| **连接管理**                        | 新建 / 编辑 / 测试 / 删除，分组与标签，AES-GCM 加密存储，TLS 与 SSH 隧道复用，磁贴墙总览                                           |
| **MySQL / PostgreSQL / 达梦 DM8** | Monaco SQL IDE、Schema 结构树、结果集虚拟滚动与增量拉取、数据增删改、DDL 编辑与执行、表设计器、执行历史、库 / 表 / 列 / 索引 / 外键 / 视图 / 存储过程元数据 |
| **ClickHouse**                  | SQL 工作台、库 / 表 / 列 / 视图 / 物化视图 / 函数 / 索引元数据、数据分页与增删改（ALTER UPDATE / DELETE mutation）、表设计器与 DDL、快照同步、用户与权限管理、OPTIMIZE 维护；不支持外键 / 触发器 / 检查约束 / 存储过程 |
| **Redis**                       | 库与键的二级树（每库显示键数）、string/hash/list/set/zset 全类型浏览与编辑、TTL、命令行、SCAN 检索                                  |
| **MongoDB**                     | 库 / 集合浏览、JSON filter 查询、分页、插入 / 更新 / 删除、嵌套文档展示                                                      |
| **Elasticsearch**               | 集群健康与概览、索引列表与体量、DSL 查询工作台、mapping、单文档写入与删除                                                          |
| **InfluxDB（时序数据库）**       | 概览、Bucket 列表 / 搜索 / 新建、测量 / 字段 / Tag 浏览、Flux 查询工作台与结果表（列选择、分页）、Line Protocol 写入（精度选择）、按时间范围与 predicate 删除（二次确认）；首版聚焦 InfluxDB 2.x（不支持 1.x / 3.x） |
| **Kafka**                       | 主题增删与批量治理、分区与副本重分配、消息浏览 / 搜索 / 导出、消费者组位点重置与导入导出、主题与 broker 配置、ACL、Schema Registry、流量模拟（含循环发送）       |
| **RabbitMQ**                    | 概览、连接 / 通道、交换机 / 队列 / 绑定、vhost、用户与权限、策略 / 参数 / 限制、定义导入导出、消息 peek、发布与 purge、批量发布 |
| **RocketMQ**                    | 主题 / 队列、消费组堆积与成员、位点重置、消息与消费轨迹查询、死信、发布消息（含批量与进度） |
| **MQTT（EMQX）**                 | 主题 / 客户端 / 订阅浏览、按 QoS 0/1/2 发布消息、批量发布与进度 |
| **ZooKeeper**                   | 节点树、节点数据与 stat、digest ACL 认证                                                                        |
| **SSH / SFTP**                  | xterm.js 交互式终端、目录浏览、文件上传下载与在线编辑                                                                     |

技术要点：



* **流式结果集**：查询结果不整体进内存，引擎持游标、前端分块拉取（默认 500 行 / 块），空闲 3 分钟自动回收，单会话上限 50 万行。

* **SQL 补全走 LSP**：引擎内置 `omni-sql-lsp`，通过 `/ws/lsp/{connId}` 用标准 JSON-RPC 对话 Monaco，换编辑器不用重写语言逻辑。

* **真实协议实现**：各能力域使用真实协议 / 驱动，没有桩；Kafka 用 franz-go、ES 用官方 v8 客户端、达梦走独立 DM 协议、ClickHouse 用官方 clickhouse-go/v2 原生 / HTTP 协议、InfluxDB 直连 v2 HTTP API（Flux）、RabbitMQ 走 Management API、MQTT 对接 EMQX v5 REST API、RocketMQ 使用官方 Go 客户端。

* **接口契约**：`engine/docs/openapi.yaml` / `openapi.json`（OpenAPI 3.1，202 条路径、258 个操作，覆盖当前注册的 255 条 REST 路由、2 个 WebSocket 与 `/healthz`；请求 schema 多数从 Go DTO 提取，动态 payload 使用宽松对象）。

## 架构



```
前端 UI（React + TS + Vite + Ant Design + Monaco + xterm.js）
   ├── 桌面：Tauri 壳 → 启动 Go sidecar → 直连 127.0.0.1:18000
   └── Web：浏览器 → HTTP / WebSocket
                     ↓
Go 核心引擎（同一份二进制，两种运行模式）
   ├── 通信层：HTTP + WebSocket（CORS 可配）
   ├── 连接管理：分组 / 标签 / AES-GCM 加密 / 连接测试 / TLS / SSH 隧道
   ├── 能力域注册层
    │    ├── 数据库：方言适配（MySQL / PostgreSQL / 达梦 / ClickHouse）+ SQL 执行引擎 + 流式游标
    │    ├── 时序数据库：InfluxDB 2.x（HTTP API / Flux）
    │    ├── 中间件：Redis / MongoDB / Elasticsearch / Kafka / RabbitMQ / RocketMQ / MQTT / ZooKeeper
    │    └── 远程：SSH 终端 + SFTP
    └── 存储：SQLite（桌面/单机默认）/ PostgreSQL / MySQL（服务端元数据库）
```

两种运行形态，共用一份引擎与一份前端：

| 模式           | 入口            | 场景                 | 登录鉴权        |
| ------------ | ------------- | ------------------ | ----------- |
| `standalone` | `cmd/server` / `cmd/sidecar` | 单机：Web 自托管或桌面端（Tauri 内嵌） | 不需要（本机单人） |
| `cluster`    | `cmd/server`  | 集群：集中部署、多用户        | 需要（含审计日志） |

桌面端与 Web 单机是同一个模式（`standalone`），区别只在入口：`cmd/sidecar` 额外把默认端口固定为 `127.0.0.1:18000` 并用本机 SQLite，供 Tauri 壳内嵌。

另有 `cmd/backend`：仅启动后端（只提供 `/api`、`/ws`、`/healthz`，不托管内嵌前端），用于前后端分离调试或只调接口的场景：

```
cd engine
go run ./cmd/backend -mode standalone -addr 127.0.0.1:18000
# 想连内嵌 dist 也不打进二进制：go run -tags nodist ./cmd/backend
```

## 快速开始

### 一键启动（源码直跑，不用手动 go build）

| 入口 | 用法 | 说明 |
| --- | --- | --- |
| `scripts\startup.bat` | 双击，或 `scripts\startup.bat restart` | 引擎用 `go run` 从源码起（不产出 bin 文件）+ vite dev，日志在 `logs\` |
| `scripts\dev.ps1` | `.\scripts\dev.ps1 start\|restart\|stop\|status` | `startup.bat` 的实现，可加 `-EnginePort` / `-WebPort` / `-Build` |
| `omni`（全局命令） | `omni restart` / `omni stop` / `omni status` | 先跑一次 `scripts\install-global-command.ps1`，之后任意目录可用 |

改完 Go 代码跑 `omni restart`（或 `scripts\startup.bat restart`）就是最新源码；前端由 vite HMR 自动热更新，不用重启。`go run` 同样需要 `engine\internal\web\dist` 存在（`scripts\build.ps1` 会构建前端并复制过去）。

### 从源码跑起来（Web 开发模式）



```
# 1. 引擎
cd engine
go mod tidy
go run ./cmd/server -mode standalone -addr :18000

# 2. 前端（/api、/ws 已代理到 18000）
cd frontend
npm install
npm run dev        # http://localhost:5173
```

集群模式首次启动会初始化管理员：设置 `OMNI_ADMIN_USER`（默认 `admin`）和可选的 `OMNI_ADMIN_PASSWORD`（至少 12 字符、不超过 72 字节，大写/小写/数字/符号至少三类，且不能是常见弱口令）；未设置口令时，仅首次启动会在 stderr 打印一次随机初始口令。已有用户数据不会被环境变量改动，`OMNI_ADMIN_PASSWORD` 也不会重置既有账号。`standalone` 模式不需要登录。

### 打包成单文件（推荐）



```
powershell -ExecutionPolicy Bypass -File scripts\build.ps1
# 产物 engine/bin/omni-engine-server.exe：前端已内嵌，启动后 UI 与 API 同域
# 直接访问 http://127.0.0.1:18000/
```

> `engine/internal/web/dist`
>
>  是前端构建产物（
>
> `//go:embed`
>
>  的内嵌目录），已加入 
>
> `.gitignore`
>
> ，由脚本每次重建。干净仓库上直接 
>
> `go build`
>
>  会因 dist 不存在而失败。

### 桌面端



```
# 1. 编译桌面端引擎入口（Windows 需带 target triple 后缀）
cd engine && go build -o ../desktop/src-tauri/binaries/omni-engine-x86_64-pc-windows-msvc.exe ./cmd/sidecar

# 2. 启桌面壳
cd desktop && npm install && npm run tauri dev
```

### 本地联调环境

`deploy/dev-services/` 里备好了 Docker 一键起 MySQL、PostgreSQL、达梦、MongoDB、Elasticsearch、RabbitMQ、Redis、ZooKeeper、SSH 的脚本，以及灌演示数据的 `seed` 脚本，不往宿主机装任何服务。`./up.sh --with-clickhouse` 会追加启动 ClickHouse（HTTP 8123，演示账号 omni / omni123），并用 `clickhouse-seed.sql` 灌入演示表。

## 技术栈



| 层        | 选型                                                                                                      |
| -------- | ------------------------------------------------------------------------------------------------------- |
| 引擎       | Go 1.26，标准库 `net/http` + WebSocket                                                                      |
| 数据库驱动    | `pgx`、`go-sql-driver/mysql`、`chunanyong/dm`（达梦，纯 Go 无 CGO）、`ClickHouse/clickhouse-go/v2`（ClickHouse）                                              |
| 时序数据库    | InfluxDB 2.x（HTTP API / Flux）                                                                           |
| 中间件客户端   | `go-redis/v9`、`mongo-driver`、`go-elasticsearch/v8`、`franz-go`、RabbitMQ Management API、RocketMQ Go 客户端 / Admin API、EMQX v5 REST API、`go-zookeeper/zk` |
| 远程       | `x/crypto/ssh` + `pkg/sftp`                                                                             |
| 接口契约     | OpenAPI 3.1 + Protobuf（预留 gRPC）                                                                         |
| 前端       | React 18、TypeScript、Vite 5、Ant Design、TanStack Query / Table / Virtual、Zustand                          |
| 编辑器 / 终端 | Monaco（含 monaco-languageclient）、xterm.js                                                                |
| 桌面壳      | Tauri 2（Rust）                                                                                           |
| 存储       | SQLite（本地默认）/ PostgreSQL / MySQL（服务端元数据库）                                                            |
| 结构迁移     | `pressly/goose`（脚本内嵌进二进制，启动时自动升级）                                                                       |

规模参考：Go 引擎约 3 万行，前端 TS/TSX 约 3.6 万行（含测试与生成代码，随开发变动）。

## 元数据库与结构升级

元数据库可以是 SQLite（默认）、PostgreSQL 或 MySQL，配置文件为 `config.toml`（TOML），
也可以用环境变量覆盖，优先级：**命令行参数 > 环境变量 > 配置文件 > 内置默认值**。

```bash
# 容器/服务化部署：只给环境变量即可，目标库不存在会自动创建
OMNI_STORE_DRIVER=postgres
OMNI_STORE_HOST=127.0.0.1
OMNI_STORE_USER=omni
OMNI_STORE_PASSWORD=***
OMNI_STORE_DBNAME=omni_console
```

结构变更由 goose 做版本化管理，脚本在 `engine/internal/store/migration/sql/<dialect>/`：

- `00001_init.sql` 是 v1.0，收敛了早期版本反复 `ALTER` 补齐后的完整结构；
- 之后每次结构变更新增一个 `00002_xxx.sql`、`00003_xxx.sql`，只放增量；
- 既有数据库（没有版本表的旧部署）启动时自动对齐到基线 v1，不会重放建表；
- 需要单独跑迁移时用 `-migrate-only`（K8s Job / init container 场景）。

## 目录结构



```
omni-console/
├── engine/                  # Go 核心引擎
│   ├── cmd/                 # server（Web）、sidecar（桌面）、backend（仅后端）
│   ├── docs/                # OpenAPI 3.1 契约（YAML + JSON，内容一致）
│   ├── proto/               # Protobuf 契约
│   └── internal/
│       ├── api/             # HTTP / WebSocket 路由与 handler
│       ├── conn/ store/     # 连接管理与加密存储
│       ├── auth/            # 会话、RBAC 与审计（cluster 模式）
│       ├── dialect/ sqlexec/# 数据库方言与 SQL 执行（含流式游标）
│       ├── redis|mongo|es|influxdb|kafka|rabbitmq|rocketmq|mqtt|zookeeper|ssh/
│       ├── tlsutil/         # 连接 TLS 配置
│       ├── lsp/             # 内置 SQL language server
│       └── web/             # 内嵌前端（编译产物）
├── frontend/                # React + TypeScript + Vite
│   └── src/                 # api/、pages/、components/ 等
├── desktop/                 # Tauri 桌面壳
├── deploy/dev-services/     # 本地联调中间件（Docker）
├── scripts/build.ps1        # 一键打包（前端构建 → 内嵌 → 编译引擎）
└── assets/ui/               # README 截图
```

## 安全说明



* 连接密码、SSH 密码、SSL 私钥、HTTP 隧道密码，以及 `extra` 中的 OAuth token、client secret、Schema Registry 密码，均使用 **AES-256-GCM** 加密后落库；连接 API 不回传这些字段的明文，只通过 `secretsSet` 提示已保存的键名。更新/测试时密钥留空或填写掩码占位符表示沿用已保存值；显式清除用 `clearSecrets`（`password` / `sshPass` / `sslKey` / `httpPassword` / `extra:<key>`），占位符不会落库。旧版本已存的明文 `extra` 敏感值仍可读取，重新保存后改为加密存储。

* 集群模式必须显式配置 `OMNI_MASTER_KEY`（至少 32 字节、至少 8 种不同字符的高熵文本，例如 `openssl rand -base64 32`）；未配置或强度不足会拒绝启动，不再回退内置密钥。`OMNI_MASTER_KEY` 必须在首次写入加密凭据前确定并长期保持不变，否则历史密码无法解密。`standalone` 未配置时会告警并沿用兼容密钥，以解密已有本地数据；该兼容行为仅用于单机/本地部署。

* 集群模式启用多用户登录与审计日志：管理员可访问管理与数据 API；普通 `user` 仅可访问 `GET /api/auth/me`、`POST /api/auth/logout`、`POST /api/auth/password` 和自己的 `GET/PUT/DELETE /api/preferences`，其余接口默认返回 403；未登录返回 401。权限以服务端会话对应的当前用户记录为准。审计只记录操作者、目标与动作，不记录密码、token 或密钥。

* 集群模式默认只允许同源请求；跨域部署需用 `OMNI_CORS_ORIGINS` 配置精确来源白名单（逗号分隔，不使用通配符，不启用 Cookie 凭证，未授权来源的预检和 WebSocket 升级会被拒绝）。`standalone` 保持宽松的本地跨域策略。

* 数据库、Redis、MongoDB、Elasticsearch、InfluxDB、Kafka、RabbitMQ、ZooKeeper 等连接支持 TLS 配置（可指定 CA、客户端证书，也可按需跳过校验）；MQTT 与 RocketMQ 当前不使用该 TLS 配置。InfluxDB 的 API Token 使用已有加密 `password` 字段保存，组织名存于 `extra.org`。连接可通过 SSH 隧道复用跳板机，凭据不写入日志。

* `standalone`（含桌面端）面向单人本机使用，不做登录拦截，请勿直接暴露到公网。

## 项目状态

`v0.9.1`：数据库（MySQL / PostgreSQL / 达梦 / ClickHouse）、时序库（InfluxDB）、Redis、MongoDB、Elasticsearch、Kafka、RabbitMQ、RocketMQ、MQTT、ZooKeeper、SSH/SFTP 等能力页均已完成并跑过真实实例联调；导入导出对标 Navicat（引擎侧流式导出 CSV/XLSX/JSON/XML/HTML/SQL、流式导入、实时进度、桌面端原生落盘），多表百万行不占前端内存；集群模式带登录鉴权与审计；Web / 桌面双形态可用；界面为 2024 年以来重写的控制台风格（双主题、品牌图标、两级导航）。

已知待办：集群模式的高可用与多副本调度、桌面端自动更新、部分能力域（Kerberos、Schema Registry）只做到「配置可用、错误可读」。

## 参与与反馈

* 问题与建议走 Issues；提交代码前请至少运行 `cd engine && go test ./...` 与 `cd frontend && npm run build`（后者包含 `tsc -b` 类型检查），并确保 `scripts/build.ps1` 能跑通。涉及鉴权 / RBAC、CORS、密钥脱敏、连接归属或批量任务的改动，还需覆盖对应安全测试。

* 改动涉及接口时，请同步 `engine/docs/openapi.yaml` 与 `engine/docs/openapi.json`（两者内容保持一致），前后端契约以它们为准。

### 版本号

版本号只有一个事实来源：仓库根目录的 `VERSION`（一行，如 `0.8.0`）。发版只改它，然后执行一次同步：

```bash
node scripts/sync-version.mjs          # 把 VERSION 写进所有派生清单
node scripts/sync-version.mjs --check  # 只校验是否漂移（不一致退出码 1，可挂 CI / 提交前钩子）
```

派生位置：`frontend/package.json`（vite 注入 `__APP_VERSION__`，侧栏显示的就是它）、`frontend/package-lock.json`、`desktop/package.json`、`desktop/package-lock.json`、`desktop/src-tauri/tauri.conf.json`、`desktop/src-tauri/Cargo.toml`、`desktop/src-tauri/Cargo.lock`、`engine/docs/openapi.yaml|json` 的 `info.version`、`README.md` 里的 `vX.Y.Z`。

日常不用记：`npm run dev` / `npm run build`（`predev` / `prebuild`）、`npm run tauri …`（`pretauri`）和 `scripts/build.ps1` 都会先自动同步，只有直接调用 `cargo tauri build` 这类绕过 npm 的入口才需要手动跑一次。

## 许可证

[Apache License 2.0](LICENSE) © 2026 D-Hw

可自由使用、修改、分发与商用（含闭源集成），需保留版权与许可声明，并对修改过的文件做出显著标注；协议内含明确的专利授权条款，若有人就本项目发起专利诉讼，其获得的专利许可即行终止。

* 二次分发时请随附 `LICENSE` 与 [NOTICE](NOTICE)，NOTICE 里列了依赖清单与品牌图标的商标说明。

* 品牌图标（MySQL、PostgreSQL、Redis、MongoDB、Elasticsearch、InfluxDB、Kafka、RabbitMQ）为各自所有者的商标，仅用于标识对应产品，协议不授予商标使用权。
