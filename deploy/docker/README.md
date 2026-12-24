# Docker 部署（Web / 自托管）

镜像里跑的是 `engine` 的 **server 模式**：前端构建产物已经被 `//go:embed` 打进 Go 二进制，所以容器里只有一个进程、一个端口，没有 nginx，也没有前后端分域问题。

默认 **cluster 模式（集群·需登录）**：打开页面先登录，账号在「设置 → 账号与安全」里维护。部署模式只有两种：`cluster` 与 `standalone`（单机·免登录）。

| 项 | 值 |
| --- | --- |
| 端口 | 18000 |
| 进程 | 非 root（uid 10001） |
| 数据卷 | `/data`（SQLite 元数据库 + `config.toml` + `runtime.json`） |
| 健康检查 | `GET /healthz` |
| 主密钥 | 环境变量 `OMNI_MASTER_KEY`，集群模式必须显式提供至少 32 字节的高熵随机值 |
| 初始管理员 | 首次启动读取 `OMNI_ADMIN_USER`（默认 `admin`）与 `OMNI_ADMIN_PASSWORD`；未设口令时随机生成并仅在 stderr 打印一次 |

## 快速开始

```bash
# 1. 构建（仓库根目录；Dockerfile 在 deploy/docker/ 下）
docker build -f deploy/docker/Dockerfile -t omni-console:0.7.2 .

# 国内网络建议加镜像站，否则 npm / go 拉依赖会很慢
docker build -f deploy/docker/Dockerfile -t omni-console:0.7.2 \
  --build-arg NPM_REGISTRY=https://registry.npmmirror.com \
  --build-arg GOPROXY=https://goproxy.cn,direct .

# 2. 运行
docker run -d --name omni-console \
  -p 18000:18000 \
  -e OMNI_MASTER_KEY="$(openssl rand -hex 32)" \
  -e OMNI_ADMIN_PASSWORD='ChangeMe#2026' \
  -v omni-data:/data \
  omni-console:0.7.2
```

打开 `http://127.0.0.1:18000/` → 跳登录页 → 用 `admin / ChangeMe#2026` 登录。

也可以直接用 compose：

```bash
cd deploy/docker
export OMNI_MASTER_KEY="$(openssl rand -hex 32)"
export OMNI_ADMIN_PASSWORD='ChangeMe#2026'
docker compose up -d --build
```

### 多架构：x86 服务器 / Apple Silicon / ARM 服务器

镜像是 **Linux 镜像**。Windows 和 macOS 上由 Docker Desktop 提供 Linux 容器运行时，所以“全平台”的做法是同一份 Dockerfile 构建 `linux/amd64` + `linux/arm64` 两种架构，Docker Desktop 和各服务器按自身架构自动挑：

```bash
docker buildx create --use --name omni-builder   # 一次性；Docker Desktop 自带，可跳过
docker buildx build -f deploy/docker/Dockerfile --platform linux/amd64,linux/arm64 \
  --build-arg NPM_REGISTRY=https://registry.npmmirror.com \
  --build-arg GOPROXY=https://goproxy.cn,direct \
  -t your-registry/omni-console:0.7.2 --push .
```

- 两个构建阶段固定在 `--platform=$BUILDPLATFORM`，运行时层同样在构建平台上装配好再 `COPY` 过去（证书、时区、账户都是数据），Go 用 `TARGETARCH` 交叉编译，所以**整个多架构构建不需要 QEMU**：普通 amd64 机器就能直接产出 arm64 镜像（已实测 `arch=arm64` 产物）。
- 只在本机用就直接 `docker build -f deploy/docker/Dockerfile -t omni-console:0.7.2 .`，默认 amd64。
- 多架构产物必须 `--push` 到 registry（或 `--output type=oci`）；`--load` 只能装单个架构进本地镜像库。
- 在 amd64 机器上 `--platform linux/arm64 --load` 能构建出 arm64 镜像，但**跑不起来**（exec format error）：运行需要 ARM 机器或 qemu binfmt，这和“能不能构建”是两件事。
- 不需要 `windows/amd64` 容器镜像：Windows 上跑的就是 Docker Desktop 的 Linux 容器，同一个镜像直接可用。

## 必须知道的五件事

**1. `OMNI_MASTER_KEY` 必须显式配置高熵随机值，且一旦定下就不能换。** 连接密码、SSH 口令、SSL 私钥、HTTP 隧道口令以及 `extra` 中的 OAuth token/client secret/Schema Registry 密码都用 AES-256-GCM 加密后存库，密钥由这个值派生。集群模式要求至少 32 字节、至少 8 种不同字符；未配置、过短或使用内置默认值 `omni-console` 都会拒绝启动。换掉它，已保存的敏感字段全部解不开，表现为连接测试突然失败、密码看着像空。镜像里不再内置任何默认密钥，请用 `openssl rand -hex 32` 或 `openssl rand -base64 32` 生成并妥善保管。

**2. `/data` 就是全部状态。** SQLite 元数据库、`config.toml` 都在卷里，删卷等于把所有连接配置和账号清空。备份就备份这个卷（或 `docker cp omni-console:/data/omni-console/omni-console.db`）。

**3. 管理员账号只在「首次初始化」时由运行时环境变量决定。**

镜像不再烤入默认管理员口令。首次启动（用户表为空）时：

- 账号取 `OMNI_ADMIN_USER`（默认 `admin`），口令取 `OMNI_ADMIN_PASSWORD`；口令至少 12 个字符、在大小写字母/数字/符号中至少包含三类，且不能是 `admin123` 等常见弱口令，否则拒绝启动；
- 未设置 `OMNI_ADMIN_PASSWORD` 时，进程会安全随机生成一次性初始口令并**只在这次启动的 stderr 打印一次**（`docker logs omni-console` 可看到），请立即保存并在登录后修改；
- 一旦账号建好（用户表非空），之后启动不再读取或覆盖任何账号/口令环境变量。改密码请走界面（`设置 → 账号与安全 → 修改我的密码`，管理员还能重置他人）。这避免了「重启容器把线上密码改回去」这类事故。

**3.1 集群模式的权限与跨域。** 普通 `user` 角色只能访问自己的信息、登出、修改自己的密码和使用自己的偏好设置，其余管理/数据接口默认拒绝；只有 `admin` 可管理连接、查询数据、查看审计和用户。默认只允许同源请求；跨域部署请用 `OMNI_CORS_ORIGINS` 配置精确来源白名单（逗号分隔，不支持通配符）。

**4. 默认就是 cluster（要登录）。** 服务器部署不该裸奔，所以镜像默认 `OMNI_MODE=cluster`：所有 `/api/*` 走 Bearer Token，未登录直接回登录页。模式只有 `cluster`（集群·需登录）与 `standalone`（单机·免登录）两种，本机单人试跑覆盖成 `OMNI_MODE=standalone` 即可：

```bash
docker run -d --name omni-console -p 18000:18000 \
  -e OMNI_MODE=standalone \
  -v omni-data:/data \
  omni-console:0.7.2
```

`standalone` 面向单人本机使用，不做登录拦截，请勿直接暴露到公网。该模式未设置 `OMNI_MASTER_KEY` 时会告警并沿用仅用于解密旧本地数据的兼容密钥；显式设置的值会原样使用。共享/服务器部署请始终使用 `cluster` 模式并配置强随机主密钥。

**5. 重启不掉线。** 登录会话（token）和账号一起落在元数据库里，`docker restart`、升级镜像、宿主机重启之后浏览器**不用重新登录**，只要 token 没到期：

- 默认 30 天有效期，滑动续期（每次使用把到期时间往后推，剩余不足一半时续满），`-e OMNI_SESSION_TTL_HOURS=720` 可改；
- 退出登录、改密码、删账号都会立即吊销对应会话，而且是**同步删库** —— 刚点完退出就被重启，token 也不会“复活”；
- 多实例共享同一个 PostgreSQL 元数据库时会话天然共享：在一个实例登录，负载均衡到另一个实例照样认。

## 账号与权限

登录后的维护入口在「设置 → 账号与安全」：

- 管理员：新增账号、调角色（管理员 / 普通用户）、重置他人密码、删除账号；
- 所有人：修改自己的密码（要输原密码）；
- 约束：不能删除当前登录账号，也不能把最后一个管理员降级或删掉；
- 侧边栏底部显示当前登录身份，带「退出登录」（会吊销服务端 token）。

审计日志记在库里（`GET /api/auth/audits`，仅管理员），包含登录、登录失败、建号、改角色、改密、删号。

## 元数据库：SQLite / MySQL / PostgreSQL

元数据库（连接配置、账号、审计、偏好）三种后端任选，全部通过环境变量配置，不需要挂配置文件。**目标库不存在时会自动创建**。

| 变量 | 说明 |
| --- | --- |
| `OMNI_STORE_DRIVER` | `sqlite`（默认）/ `postgres` / `mysql` |
| `OMNI_STORE_HOST` / `OMNI_STORE_PORT` | 数据库地址，端口默认 5432（PG）/ 3306（MySQL） |
| `OMNI_STORE_USER` / `OMNI_STORE_PASSWORD` | 连接账号与口令 |
| `OMNI_STORE_DBNAME` | 库名，默认 `omni_console` |
| `OMNI_STORE_SSLMODE` | 仅 PostgreSQL，默认 `disable` |
| `OMNI_STORE_PATH` | 仅 SQLite，元数据库文件路径 |
| `OMNI_STORE_DSN` | 高级覆盖：直接给完整连接串，优先级高于上面的分列配置 |

优先级别：**命令行参数 > 环境变量 > `config.toml` > 内置默认值**。容器里自动生成的 `config.toml` 不会盖掉环境变量。

### PostgreSQL（多实例/集群部署）

```bash
docker run -d --name omni-console \
  -p 18000:18000 \
  -e OMNI_MASTER_KEY="$(openssl rand -hex 32)" \
  -e OMNI_STORE_DRIVER=postgres \
  -e OMNI_STORE_HOST=pg.internal \
  -e OMNI_STORE_PORT=5432 \
  -e OMNI_STORE_USER=omni \
  -e OMNI_STORE_PASSWORD='xxx' \
  -e OMNI_STORE_DBNAME=omni_console \
  -e OMNI_STORE_SSLMODE=disable \
  omni-console:0.7.2
```

多实例部署时每个实例的 `OMNI_WORKER_ID`（0–1023）必须不同，否则雪花 ID 会撞。

用外部库时 `/data` 只剩 `config.toml` 和 `runtime.json`，卷可以留在那儿不挂。

### MySQL

```bash
docker run -d --name omni-console \
  -p 18000:18000 \
  -e OMNI_MASTER_KEY="$(openssl rand -hex 32)" \
  -e OMNI_STORE_DRIVER=mysql \
  -e OMNI_STORE_HOST=mysql.internal \
  -e OMNI_STORE_USER=root \
  -e OMNI_STORE_PASSWORD='xxx' \
  -e OMNI_STORE_DBNAME=omni_console \
  omni-console:0.7.2
```

### 自动建库的权限要求

- **MySQL**：账号需要 `CREATE` 权限，库以 `utf8mb4 / utf8mb4_unicode_ci` 创建；
- **PostgreSQL**：账号需要 `CREATEDB` 权限（`CREATE DATABASE` 不能在事务里跑、也不支持 `IF NOT EXISTS`，引擎会先连到维护库 `postgres` 再建）；
- 权限不足时启动日志会明确提示「数据库 xxx 不存在，自动创建失败（请确认账号具备 … 权限，或先手工建库）」，不会抛一个裸的 permission denied。

### 结构变更：goose 版本化迁移

元数据库结构由 `pressly/goose` 管理，脚本内嵌在二进制里（`engine/internal/store/migration/sql/<dialect>/`），启动时自动升级到最新版本：

```bash
docker logs omni-console | grep migrate
# [migrate] OK   00001_init.sql (15.68ms)
# [migrate] goose: successfully migrated database to version: 1
```

- 现有结构固化为 **v1.0**（`00001_init.sql`）；之后每次结构变更新增 `00002_xxx.sql`、`00003_xxx.sql`；
- **沿用旧部署的库**（v0.8.0 之前创建、没有版本表）启动时会自动对齐到基线 v1，不会重放建表脚本；
- 已发布的迁移脚本不要再改（goose 不记录校验和，改了不会被发现，但会让新老库结构分叉）。

### 升级老部署：数据、账号、会话都会保留

换镜像升级（同一 `/data` 卷、同一 `OMNI_MASTER_KEY`）不会动业务数据。迁移只做「补版本表 + 补齐缺失列」，已有行逐字段保持原样：

| 项目 | 升级后表现 |
| --- | --- |
| 连接、分组、账号 | 全部保留，条数与名称不变 |
| 账号口令 | 不变，仍用原来的密码登录（`user.password` 存的是 bcrypt 哈希，迁移不重写） |
| 已登录会话 | `session` 表不清理，已签发 token 仍然有效，不会把在线用户踢下线 |
| 连接密码/私钥 | `password_enc` 密文逐字节不变；只要 `OMNI_MASTER_KEY` 与升级前一致就能正常解密 |
| 表结构 | 只增不删：缺失的列（如 `read_only`）由补偿逻辑补上，版本表为 `schema_version` |

因此「升级后登不上、数据像没了」几乎只有两种原因，且都在日志里能直接看到：

1. **存储后端被改到了另一个库**。容器的环境变量优先级高于 `config.toml`，例如多写了一个 `-e OMNI_STORE_DRIVER=sqlite`，引擎就会去连一个全新的空 SQLite 库，表现为「账号不存在、连接为空」。出现这种覆盖时启动日志会明确告警：

   ```text
   [config] 环境变量改写了元数据库配置: driver postgres → sqlite
   [config] 注意：存储后端已从 postgres 切到 sqlite，若原数据还在 postgres 上，将表现为「数据为空、账号不存在」
   ```

   **镜像本身不预设任何 `OMNI_STORE_*` 变量**，就是为了避免这种静默切库；需要换后端请显式 `-e`，并确认与 `config.toml` 一致。

2. **`OMNI_MASTER_KEY` 与首次启动时不一致**。这不会影响登录，但库里已保存的连接密码全部解不开（表现为「连接测试失败、密码像被清空」）。主密钥必须长期不变。

多副本集群建议先用同一镜像单独跑一次迁移，再起服务，避免多实例抢同一把迁移锁：

```bash
docker run --rm \
  -e OMNI_STORE_DRIVER=postgres -e OMNI_STORE_HOST=pg.internal \
  -e OMNI_STORE_USER=omni -e OMNI_STORE_PASSWORD='xxx' \
  omni-console:0.7.2 -migrate-only
```

## 关于镜像内容

- **没有 CGO**：SQLite（`modernc.org/sqlite`）、达梦（`chunanyong/dm`）、MySQL、PG、Redis、Mongo、Kafka、ZK、RabbitMQ 驱动全是纯 Go，`CGO_ENABLED=0` 静态编译，`alpine` 里不需要任何客户端库，也不需要 glibc 兼容层。
- **不含桌面端**：`desktop/`（Tauri）与 `cmd/sidecar` 不进这个镜像，桌面端是另一条分发路径。
- **镜像里没有源码和 node_modules**：多阶段构建，最终层只有一个静态二进制 + ca-certificates + tzdata。
- 想看最终体积：`docker images omni-console`，正常在 70–90MB。

## 排障

```bash
docker logs -f omni-console            # 启动日志里有实际监听地址、存储驱动、连接串（已脱敏）
docker exec -it omni-console sh        # 进容器（alpine，有 wget）
curl -s localhost:18000/healthz        # 健康检查
docker inspect --format '{{.State.Health.Status}}' omni-console
```

启动日志里出现 `已启用内置前端托管（访问 http://127.0.0.1:18000/）` 才说明前端真的打进镜像了；如果只看到 API 没这行，说明构建时 `dist` 没进 embed 目录，回头检查 Dockerfile 第 2 阶段。
