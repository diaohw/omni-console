# Docker 部署（Web / 自托管）

镜像里跑的是 `engine` 的 **server 模式**：前端构建产物已经被 `//go:embed` 打进 Go 二进制，所以容器里只有一个进程、一个端口，没有 nginx，也没有前后端分域问题。

默认 **cluster 模式**：打开页面先登录，账号在「设置 → 账号与安全」里维护。

| 项 | 值 |
| --- | --- |
| 端口 | 18000 |
| 进程 | 非 root（uid 10001） |
| 数据卷 | `/data`（SQLite 元数据库 + `config.ini` + `runtime.json`） |
| 健康检查 | `GET /healthz` |
| 主密钥 | 环境变量 `OMNI_MASTER_KEY` |
| 内置管理员 | 构建期 `--build-arg ADMIN_USER/ADMIN_PASSWORD`，运行期 `-e OMNI_ADMIN_USER/OMNI_ADMIN_PASSWORD` 覆盖 |

## 快速开始

```bash
# 1. 构建（仓库根目录）
docker build -t omni-console:0.7.0 \
  --build-arg ADMIN_USER=admin \
  --build-arg ADMIN_PASSWORD='ChangeMe#2026' .

# 国内网络建议加镜像站，否则 npm / go 拉依赖会很慢
docker build -t omni-console:0.7.0 \
  --build-arg NPM_REGISTRY=https://registry.npmmirror.com \
  --build-arg GOPROXY=https://goproxy.cn,direct \
  --build-arg ADMIN_PASSWORD='ChangeMe#2026' .

# 2. 运行
docker run -d --name omni-console \
  -p 18000:18000 \
  -e OMNI_MASTER_KEY="$(openssl rand -hex 32)" \
  -e OMNI_ADMIN_PASSWORD='ChangeMe#2026' \
  -v omni-data:/data \
  omni-console:0.7.0
```

打开 `http://127.0.0.1:18000/` → 跳登录页 → 用 `admin / ChangeMe#2026` 登录。

也可以直接用 compose：

```bash
cd deploy/docker
export OMNI_MASTER_KEY="$(openssl rand -hex 32)"
export OMNI_ADMIN_PASSWORD='ChangeMe#2026'
docker compose up -d --build
```

## 必须知道的四件事

**1. `OMNI_MASTER_KEY` 一旦定下就不能换。** 连接密码用 AES-256-GCM 加密后存库，密钥由这个值 SHA-256 派生（`engine/internal/conn/crypto.go`）。换掉它，已保存的密码全部解不开，表现为连接测试突然失败、密码看着像空。镜像里给了默认值 `omni-console`，**仅供试跑**，正式部署务必覆盖：默认值是公开的，等于没加密。

**2. `/data` 就是全部状态。** SQLite 元数据库、`config.ini` 都在卷里，删卷等于把所有连接配置和账号清空。备份就备份这个卷（或 `docker cp omni-console:/data/omni-console/omni-console.db`）。

**3. 管理员账号两层来源，只在「首次初始化」时生效。**

| 层级 | 写法 | 作用 |
| --- | --- | --- |
| 镜像默认值 | `--build-arg ADMIN_USER=admin --build-arg ADMIN_PASSWORD=xxx` | 烤进二进制，`docker run` 不传任何账号变量也能登录 |
| 运行时覆盖 | `-e OMNI_ADMIN_USER=... -e OMNI_ADMIN_PASSWORD=...` | 优先级更高，同一镜像可部署出不同初始账号 |

两者都只在**用户表为空**时被读取。一旦账号建好，改环境变量不会重置密码 —— 改密码请走界面（`设置 → 账号与安全 → 修改我的密码`，管理员还能重置他人）。这避免了「重启容器把线上密码改回去」这类事故。

**4. 默认就是 cluster（要登录）。** 服务器部署不该裸奔，所以镜像默认 `-mode cluster`：所有 `/api/*` 走 Bearer Token，未登录直接回登录页。本机单人试跑想免登录，覆盖成 `-mode standalone` 即可：

```bash
docker run -d --name omni-console -p 18000:18000 \
  -e OMNI_MASTER_KEY=... -v omni-data:/data \
  omni-console:0.7.0 -mode standalone
```

## 账号与权限

登录后的维护入口在「设置 → 账号与安全」：

- 管理员：新增账号、调角色（管理员 / 普通用户）、重置他人密码、删除账号；
- 所有人：修改自己的密码（要输原密码）；
- 约束：不能删除当前登录账号，也不能把最后一个管理员降级或删掉；
- 侧边栏底部显示当前登录身份，带「退出登录」（会吊销服务端 token）。

审计日志记在库里（`GET /api/auth/audits`，仅管理员），包含登录、登录失败、建号、改角色、改密、删号。

## 换成外部 PostgreSQL 元数据库

镜像支持把元数据存到 PG，多实例/集群部署时需要（每个实例的 `worker_id` 必须不同，否则雪花 ID 会撞）：

```bash
docker run -d --name omni-console \
  -p 18000:18000 \
  -e OMNI_MASTER_KEY=... \
  omni-console:0.7.0 \
  -mode cluster -addr :18000 \
  -store postgres \
  -store-dsn "host=pg.internal port=5432 user=omni password=xxx dbname=omni_console sslmode=disable"
```

用 `-store postgres` 时 `/data` 只剩 `config.ini`，卷可以留在那儿不挂。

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
