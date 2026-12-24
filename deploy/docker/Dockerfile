# syntax=docker/dockerfile:1.7
#
# Omni Console —— 单镜像部署（Web 版）
#
#   前端构建产物通过 //go:embed 打进 Go 二进制，运行时只有「一个进程 + 一个端口」，
#   不需要 nginx，也不存在前后端分域/跨域的配置问题。
#
# 构建（在仓库根执行；本文件位于 deploy/docker/，构建上下文仍是仓库根）：
#   docker build -f deploy/docker/Dockerfile -t omni-console:0.7.0 .
#
# 运行（两个变量都必须显式提供；镜像内没有任何默认密钥/口令）：
#   docker run -d --name omni-console -p 18000:18000 \
#     -e OMNI_MASTER_KEY="$(openssl rand -hex 32)" \
#     -e OMNI_ADMIN_PASSWORD='自己设置的强口令（至少 12 字符、四类字符至少三类）' \
#     -v omni-data:/data omni-console:0.7.0
#
# 元数据库三选一（不配置 = 默认 SQLite，数据落在 /data 卷）：
#
#   # 1) SQLite（默认）：元数据库文件落在 /data/omni-console/omni-console.db
#   docker run ... omni-console:0.7.0
#
#   # 2) MySQL：目标库不存在会自动创建（utf8mb4）
#   docker run ... \
#     -e OMNI_STORE_DRIVER=mysql \
#     -e OMNI_STORE_HOST=mysql -e OMNI_STORE_PORT=3306 \
#     -e OMNI_STORE_USER=root -e OMNI_STORE_PASSWORD=*** \
#     -e OMNI_STORE_DBNAME=omni_console \
#     omni-console:0.7.0
#
#   # 3) PostgreSQL：目标库不存在会自动创建（账号需具备 CREATEDB 权限）
#   docker run ... \
#     -e OMNI_STORE_DRIVER=postgres \
#     -e OMNI_STORE_HOST=postgres -e OMNI_STORE_PORT=5432 \
#     -e OMNI_STORE_USER=postgres -e OMNI_STORE_PASSWORD=*** \
#     -e OMNI_STORE_DBNAME=omni_console -e OMNI_STORE_SSLMODE=disable \
#     omni-console:0.7.0
#
# 说明：
#   - 默认 cluster 模式，打开页面先登录；账号在「设置 → 账号与安全」里维护；
#   - 管理员账号：首次启动（用户表为空）读取 -e OMNI_ADMIN_USER（默认 admin）与
#     OMNI_ADMIN_PASSWORD；未设置 OMNI_ADMIN_PASSWORD 时会随机生成一次性初始口令并
#     仅在该次启动的 stderr 打印，请立即保存并登录后修改。已有用户数据时绝不改写；
#   - 集群模式强制要求高熵 OMNI_MASTER_KEY（至少 32 字节、至少 8 种不同字符），
#     未配置或过弱会拒绝启动，不会回退内置默认值；
#   - 运行时数据（SQLite 元数据库、config.toml、runtime.json）全部落在 /data，挂卷即可持久化；
#   - OMNI_MASTER_KEY 是连接密码/私钥等敏感字段 AES-GCM 加密的主密钥，必须在首次启动前定好并长期不变，
#     否则库里已保存的连接密码全部解不开（表现为「连接测试失败、密码像被清空」）；
#   - 桌面端（cmd/sidecar）不在镜像范围内，镜像只跑 engine 的 server 入口；
#   - 元数据库结构由 goose 版本化管理，容器启动时自动升级到最新版本；
#     多副本集群建议先用同一镜像跑一次迁移再起服务：
#       docker run --rm -e OMNI_STORE_DRIVER=postgres ... omni-console:0.7.0 -migrate-only

ARG NODE_IMAGE=node:24.22.2-alpine
ARG GO_IMAGE=golang:1.27.5-alpine
ARG RUNTIME_IMAGE=alpine:3.25

# ---------------------------------------------------------------------------
# 1) 前端：产出 frontend/dist
# ---------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM ${NODE_IMAGE} AS web

WORKDIR /src/frontend

# 依赖层单独成层：源码改动不会导致重新 npm ci
# package.json 中存在 file:vendor/xlsx-*.tgz 本地依赖，必须在 npm ci 前先复制 vendor
COPY frontend/package.json frontend/package-lock.json ./
COPY frontend/vendor ./vendor
# 不要随手把这里换成 registry.npmmirror.com：实测它会缺 @codingame/monaco-vscode-*-service-override
# 这类 scoped 包（例如 41.0.0 的 view-status-bar-service-override 直接 404），npm ci 会整体失败。
# 国内网络慢就用 --build-arg NPM_PROXY 之类的外层手段，或只给非 @codingame 的 scope 配镜像源。
ARG NPM_REGISTRY=https://registry.npmjs.org
RUN npm config set registry "$NPM_REGISTRY" \
 && npm ci --no-audit --no-fund

COPY frontend/ ./
# prebuild 的 version:sync 读取仓库根 VERSION 与 scripts/sync-version.mjs
COPY VERSION /src/VERSION
COPY scripts/sync-version.mjs /src/scripts/sync-version.mjs
COPY scripts/gzip-dist.mjs /src/scripts/gzip-dist.mjs
# monaco + 路由级 code-split 的打包比较吃内存，兜底给到 4G
ENV NODE_OPTIONS=--max-old-space-size=4096
RUN npm run build && test -f dist/index.html
# 预压缩：go:embed 是原样嵌入、不做压缩，19MB 的前端会让二进制直接胖 19MB。
# 这里生成 gz-only 目录（图片/字体等已压缩格式原样保留），运行时按 Accept-Encoding 返回 gzip。
RUN node ../scripts/gzip-dist.mjs dist dist-gz && test -f dist-gz/index.html.gz

# ---------------------------------------------------------------------------
# 2) 引擎：静态编译 + 前端 embed
# ---------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS engine

WORKDIR /src/engine

# 所有驱动都是纯 Go 实现（modernc.org/sqlite、chunanyong/dm、pgx、go-redis…），
# 关掉 CGO 后是静态二进制，运行时不需要任何 libc 兼容层，也不需要达梦/MySQL 客户端。
ENV CGO_ENABLED=0
ENV GOOS=linux
ENV GOFLAGS=-trimpath

# 目标架构由 buildx 注入：
#   docker buildx build --platform linux/amd64,linux/arm64 ...
# 直接 docker build（单架构）时 TARGETARCH 回退到 amd64。
# arm64 覆盖 Apple Silicon（M 系列 Mac）与 ARM 服务器；
# amd64 覆盖 x86 服务器、Intel Mac、Windows（Docker Desktop 默认）。
ARG TARGETARCH=amd64
ENV GOARCH=${TARGETARCH}
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}

COPY engine/go.mod engine/go.sum ./
RUN go mod download

COPY engine/ ./

# //go:embed all:dist 要求目录存在且内容是「本次构建的前端」，
# 仓库里的 engine/internal/web/dist 是本地中间产物，这里整体替换掉。
# 注意取的是 web 阶段产出的 dist-gz（预压缩形态），不是 dist：后者会让二进制多背 13MB。
RUN rm -rf ./internal/web/dist
COPY --from=web /src/frontend/dist-gz ./internal/web/dist

# 不向镜像烤入任何默认管理员口令或主密钥：集群初始凭据只在运行时由环境变量提供。
RUN go build -ldflags "-s -w" -o /out/omni-engine ./cmd/server

# ---------------------------------------------------------------------------
# 3) 运行时
#
# 注意这一层的写法：不是直接在目标架构镜像里 RUN，而是先在**构建平台**
# （--platform=$BUILDPLATFORM，即本机 amd64）上把要用的东西装配好，再 COPY 进目标镜像。
# 原因：在 amd64 机器上构建 linux/arm64 时，对 arm64 基础镜像执行 RUN 需要 QEMU(binfmt)；
# ca-certificates / tzdata 都是架构无关的数据，先装配再拷过去，
# 就能「一条命令产出 amd64 + arm64，且不需要 QEMU」。
# ---------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM ${RUNTIME_IMAGE} AS runtime-prep

RUN apk add --no-cache ca-certificates tzdata \
 && mkdir -p /rootfs/data \
 && cp /etc/passwd /etc/group /etc/shadow /rootfs/
RUN echo 'omni:x:10001:10001:omni:/data:/sbin/nologin' >> /rootfs/passwd \
 && echo 'omni:x:10001:' >> /rootfs/group \
 && echo 'omni:!::0:::::' >> /rootfs/shadow \
 && chown -R 10001:10001 /rootfs/data

FROM ${RUNTIME_IMAGE}

# 证书与时区（数据文件，架构无关）
COPY --from=runtime-prep /etc/ssl /etc/ssl
COPY --from=runtime-prep /etc/ca-certificates /etc/ca-certificates
COPY --from=runtime-prep /usr/share/ca-certificates /usr/share/ca-certificates
COPY --from=runtime-prep /usr/share/zoneinfo /usr/share/zoneinfo
# 运行账户：uid/gid 10001 的 omni，家目录 /data（保留属主）
COPY --from=runtime-prep /rootfs/passwd /etc/passwd
COPY --from=runtime-prep /rootfs/group /etc/group
COPY --from=runtime-prep /rootfs/shadow /etc/shadow
# /data 必须属于运行账户（COPY 默认会变成 root:root，程序就写不进 SQLite）
COPY --from=runtime-prep --chown=10001:10001 /rootfs/data /data
COPY --from=engine /out/omni-engine /usr/local/bin/omni-engine

# XDG_CONFIG_HOME 决定 config.toml 与 SQLite 文件的落点：
#   /data/omni-console/config.toml
#   /data/omni-console/omni-console.db
#   /data/omni-console/runtime.json
ENV XDG_CONFIG_HOME=/data
ENV TZ=Asia/Shanghai

USER omni
WORKDIR /data
VOLUME ["/data"]
EXPOSE 18000

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -q -T 2 -O /dev/null http://127.0.0.1:18000/healthz || exit 1

ENTRYPOINT ["omni-engine"]
# 运行模式只有两种：cluster（集群·需登录，服务器部署默认）与 standalone（单机·免登录）。
# 服务器部署一律要登录（admin 权限 + 用户管理 + 审计日志）；本机单人试跑改成 OMNI_MODE=standalone。
# 首次启动按运行时 OMNI_ADMIN_USER / OMNI_ADMIN_PASSWORD 初始化管理员，未给口令则随机生成并只打印一次；
# 集群模式未配置合规的 OMNI_MASTER_KEY 会直接报错退出。
# 用户表已有数据后不再受环境变量影响；登录后在「设置 → 账号与安全」里维护账号、改密码。
#
# 参数一律走环境变量（命令行参数仍可追加覆盖）：
#   OMNI_MODE / OMNI_ADDR
#   OMNI_STORE_DRIVER / OMNI_STORE_HOST / OMNI_STORE_PORT / OMNI_STORE_USER /
#   OMNI_STORE_PASSWORD / OMNI_STORE_DBNAME / OMNI_STORE_SSLMODE / OMNI_STORE_PATH / OMNI_STORE_DSN
# 之所以不用 CMD 固定写 -mode：CMD 里的参数优先级高于环境变量，
# 会把用户在 -e OMNI_MODE= 上的设置覆盖掉。
#
# ⚠ 只设 mode / addr 这两个「部署位置」相关的变量，绝不设任何 OMNI_STORE_* 变量：
#   环境变量优先级高于 config.toml，镜像里一旦固化 OMNI_STORE_DRIVER=sqlite，
#   挂载卷里 config.toml 中配置的 postgres/mysql 就会被静默改回 sqlite，
#   容器去连一个全新的空 SQLite 库，表现为「数据全没了、账号登不上」。
#   元数据库的默认值由代码内置（sqlite），需要换后端请用 -e OMNI_STORE_* 显式指定。
ENV OMNI_MODE=cluster
ENV OMNI_ADDR=:18000
