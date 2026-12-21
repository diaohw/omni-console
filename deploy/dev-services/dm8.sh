#!/usr/bin/env bash
# 启动达梦 DM8 容器（WSL 内 Docker），并等待实例可登录。
#
# 用法：
#   ./dm8.sh                 # 拉镜像（如缺）→ 启动容器 → 等实例 OPEN
#   ./dm8.sh --purge         # 先删容器和数据卷，再全新初始化
#   ./dm8.sh --seed          # 启动后灌入 demo 数据（OMNI 模式 + 表、注释、索引、外键）
#   ./dm8.sh --status        # 只看容器与实例状态
#
# 账号：SYSDBA / SYSDBA001   端口：5236
#
# 镜像说明：达梦官方 dm8_docker.tar 需要商务授权才能下载，社区维护的
# xuxuclassmate/dameng（基于 DM8 8.1.2.128 重打包，内置开发版授权）在
# 国内镜像站可直连，因此默认用它。ghcr.io/renfei/dm8 的授权已过期（2022），
# 启动会直接 halt，不要再用。
set -euo pipefail

IMAGE=${DM8_IMAGE:-dm8:2025}
PULL_FROM=${DM8_PULL:-docker.1ms.run/xuxuclassmate/dameng:latest}
NAME=omni-dm8
NET=omni-dev
VOL=omni-dm8-data
PASS=SYSDBA001

SEED=0
for arg in "$@"; do
  case "$arg" in
    --purge)
      docker rm -f "$NAME" >/dev/null 2>&1 || true
      docker volume rm "$VOL" >/dev/null 2>&1 || true
      echo "已清理容器与数据卷"
      ;;
    --seed)  SEED=1 ;;
    --status)
      docker ps -a --filter "name=$NAME" --format 'table {{.Names}}\t{{.Status}}\t{{.Ports}}'
      docker exec -e LD_LIBRARY_PATH=/opt/dmdbms/bin "$NAME" \
        /opt/dmdbms/bin/disql SYSDBA/"$PASS"@localhost:5236 -e "select name from v\$database;" 2>/dev/null || true
      exit 0
      ;;
    *) echo "未知参数: $arg"; exit 1 ;;
  esac
done

docker network inspect "$NET" >/dev/null 2>&1 || docker network create "$NET"

if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "本地没有 $IMAGE，从 $PULL_FROM 拉取"
  docker pull "$PULL_FROM"
  docker tag "$PULL_FROM" "$IMAGE"
fi

if docker ps -a --format '{{.Names}}' | grep -qx "$NAME"; then
  docker start "$NAME" >/dev/null
  echo "已启动既有容器 $NAME"
else
  docker run -d --name "$NAME" --network "$NET" --restart unless-stopped --privileged \
    -p 5236:5236 \
    -e PAGE_SIZE=16 -e EXTENT_SIZE=32 -e CASE_SENSITIVE=1 \
    -e UNICODE_FLAG=1 -e LENGTH_IN_CHAR=1 -e INSTANCE_NAME=DAMENG \
    -e LD_LIBRARY_PATH=/opt/dmdbms/bin \
    -v "$VOL:/opt/dmdbms/data" \
    "$IMAGE" >/dev/null
  echo "已创建并启动 $NAME"
fi

echo "等待达梦实例就绪（首次初始化约 1-2 分钟）…"
for i in $(seq 1 60); do
  if docker exec -e LD_LIBRARY_PATH=/opt/dmdbms/bin "$NAME" \
      /opt/dmdbms/bin/disql SYSDBA/"$PASS"@localhost:5236 -e "select 1;" >/dev/null 2>&1; then
    echo "实例已就绪：127.0.0.1:5236  SYSDBA / $PASS"
    break
  fi
  if [ "$i" = 60 ]; then
    echo "等待超时，查看日志：docker logs $NAME"
    exit 1
  fi
  sleep 3
done

if [ "$SEED" = 1 ]; then
  SEED_SQL="$(cd "$(dirname "$0")" && pwd)/dm8-seed.sql"
  if command -v go >/dev/null 2>&1; then
    echo "用引擎同款驱动灌入 demo 数据…"
    ( cd "$(dirname "$0")/../../engine" && go run ./tools/dmsql -file "$SEED_SQL" )
  else
    cat <<EOF
当前环境没有 Go，无法自动灌数据。两个办法任选：
  1) 在装有 Go 的主机上执行（仓库根目录下）：
     cd engine && go run ./tools/dmsql -file ../deploy/dev-services/dm8-seed.sql
  2) 直接在 Omni Console 的 SQL IDE 里粘贴 dm8-seed.sql 执行（连 127.0.0.1:5236 / SYSDBA）
EOF
  fi
fi

docker ps --filter "name=$NAME" --format 'table {{.Names}}\t{{.Status}}\t{{.Ports}}'
