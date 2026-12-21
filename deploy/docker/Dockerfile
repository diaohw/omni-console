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
# 运行：
#   docker run -d --name omni-console -p 18000:18000 \
#     -e OMNI_MASTER_KEY='换成你自己的长随机串' \
#     -e OMNI_ADMIN_PASSWORD='首次初始化用的管理员密码' \
#     -v omni-data:/data omni-console:0.7.0
#
# 说明：
#   - 默认 cluster 模式，打开页面先登录；账号在「设置 → 账号与安全」里维护；
#   - 管理员账号密码有两层：构建时 --build-arg ADMIN_USER/ADMIN_PASSWORD 烤成默认值，
#     运行时 -e OMNI_ADMIN_USER/OMNI_ADMIN_PASSWORD 覆盖它（只在首次初始化时读取）；
#     用户已存在时（含改名/改密后）不会被环境变量覆盖，避免重启把密码重置；
#   - 运行时数据（SQLite 元数据库、config.ini、runtime.json）全部落在 /data，挂卷即可持久化；
#   - OMNI_MASTER_KEY 是连接密码 AES-GCM 加密的主密钥，必须在首次启动前定好并长期不变，
#     否则库里已保存的连接密码全部解不开（表现为「连接测试失败、密码像被清空」）；
#   - 桌面端（cmd/sidecar）不在镜像范围内，镜像只跑 engine 的 server 入口；

ARG NODE_IMAGE=node:22-alpine
ARG GO_IMAGE=golang:1.26-alpine
ARG RUNTIME_IMAGE=alpine:3.21

# ---------------------------------------------------------------------------
# 1) 前端：产出 frontend/dist
# ---------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM ${NODE_IMAGE} AS web

WORKDIR /src/frontend

# 依赖层单独成层：源码改动不会导致重新 npm ci
COPY frontend/package.json frontend/package-lock.json ./
ARG NPM_REGISTRY=https://registry.npmjs.org
RUN npm config set registry "$NPM_REGISTRY" \
 && npm ci --no-audit --no-fund

COPY frontend/ ./
# monaco + 路由级 code-split 的打包比较吃内存，兜底给到 4G
ENV NODE_OPTIONS=--max-old-space-size=4096
RUN npm run build && test -f dist/index.html

# ---------------------------------------------------------------------------
# 2) 引擎：静态编译 + 前端 embed
# ---------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS engine

WORKDIR /src/engine

# 内置管理员账号：构建时可烤进镜像作为默认值，
# 运行时还能用 -e OMNI_ADMIN_USER / OMNI_ADMIN_PASSWORD 覆盖（仅首次初始化时读取）。
ARG ADMIN_USER=admin
ARG ADMIN_PASSWORD=admin123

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
RUN rm -rf ./internal/web/dist
COPY --from=web /src/frontend/dist ./internal/web/dist

# 默认管理员用 -X 注入：镜像里不出现明文密码文件，运行时仍可被环境变量覆盖
RUN go build -ldflags "-s -w \
      -X omni-console/engine/internal/auth.DefaultAdminUser=${ADMIN_USER} \
      -X omni-console/engine/internal/auth.DefaultAdminPassword=${ADMIN_PASSWORD}" \
    -o /out/omni-engine ./cmd/server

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

# XDG_CONFIG_HOME 决定 config.ini 与 SQLite 文件的落点：
#   /data/omni-console/config.ini
#   /data/omni-console/omni-console.db
#   /data/omni-console/runtime.json
ENV XDG_CONFIG_HOME=/data
ENV TZ=Asia/Shanghai
ENV OMNI_MASTER_KEY=omni-console

USER omni
WORKDIR /data
VOLUME ["/data"]
EXPOSE 18000

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -q -T 2 -O /dev/null http://127.0.0.1:18000/healthz || exit 1

ENTRYPOINT ["omni-engine"]
# 模式只有两种：cluster（集群·需登录，服务器部署默认）与 standalone（单机·免登录）。
# 服务器部署一律要登录（admin 权限 + 用户管理 + 审计日志）；本机单人试跑可改成 -mode standalone。
# 首次启动会按 ADMIN_USER / ADMIN_PASSWORD 初始化管理员，之后不再覆盖；
# 登录后在「设置 → 账号与安全」里维护账号、改密码。
CMD ["-mode", "cluster", "-addr", ":18000"]
