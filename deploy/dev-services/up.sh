#!/usr/bin/env bash
# 启动本地联调用的中间件容器（等价于同目录 docker-compose.yml）
# 用法：
#   ./up.sh                 # mongo / elasticsearch / rabbitmq / sshd
#   ./up.sh --with-zk       # 追加独立 Zookeeper（占用 2181，需先停掉本机 Kafka 自带的 ZK）
#   ./up.sh --with-redis    # 追加 Redis（宿主机 6380，requirepass 123456）
#   ./up.sh --with-clickhouse  # 追加 ClickHouse（HTTP 8123 默认 / native 9000 → 宿主 19000，omni:omni123）
#                              # 9000/9001 留给 MinIO，故 native TCP 在宿主侧错开到 19000；8443 HTTPS 默认不启用故不映射
#   ./down.sh [--purge]     # 停止，--purge 同时删除数据卷
set -euo pipefail

NET=omni-dev
ZK=0
REDIS=0
CH=0
for arg in "$@"; do
  case "$arg" in
    --with-zk) ZK=1 ;;
    --with-redis) REDIS=1 ;;
    --with-clickhouse) CH=1 ;;
    *) echo "未知参数: $arg"; exit 1 ;;
  esac
done

docker network inspect "$NET" >/dev/null 2>&1 || docker network create "$NET"

start() { # name image ports... 由调用方拼接完整 docker run 参数
  local name=$1; shift
  if docker ps -a --format '{{.Names}}' | grep -qx "$name"; then
    docker rm -f "$name" >/dev/null
  fi
  docker run -d --name "$name" --network "$NET" --restart unless-stopped "$@" >/dev/null
  echo "已启动 $name"
}

start omni-mongo \
  -p 27017:27017 -v omni-mongo-data:/data/db \
  mongo:7.0

start omni-es \
  -p 9200:9200 \
  -e discovery.type=single-node \
  -e xpack.security.enabled=false \
  -e xpack.ml.enabled=false \
  -e ES_JAVA_OPTS=-Xms1g\ -Xmx1g \
  -v omni-es-data:/usr/share/elasticsearch/data \
  docker.elastic.co/elasticsearch/elasticsearch:7.17.24

start omni-rabbitmq \
  -p 5672:5672 -p 15672:15672 \
  -e RABBITMQ_DEFAULT_USER=omni \
  -e RABBITMQ_DEFAULT_PASS=omni123 \
  -v omni-rabbit-data:/var/lib/rabbitmq \
  rabbitmq:3.13-management

start omni-sshd \
  -p 2222:2222 \
  -e PUID=1000 -e PGID=1000 -e TZ=Asia/Shanghai \
  -e USER_NAME=omnitest -e USER_PASSWORD=OmniTest123 \
  -e PASSWORD_ACCESS=true -e SUDO_ACCESS=false \
  -v omni-sshd-config:/config \
  linuxserver/openssh-server:latest

if [ "$ZK" = 1 ]; then
  start omni-zookeeper \
    -p 2181:2181 \
    -e ZOO_4LW_COMMANDS_WHITELIST=ruok,stat \
    -v omni-zk-data:/data \
    zookeeper:3.9
fi

if [ "$REDIS" = 1 ]; then
  start omni-redis \
    -p 6380:6379 \
    -v omni-redis-data:/data \
    redis:7-alpine redis-server --requirepass 123456
fi

if [ "$CH" = 1 ]; then
  start omni-clickhouse \
    -p 8123:8123 -p 19000:9000 \
    -e CLICKHOUSE_USER=omni -e CLICKHOUSE_PASSWORD=omni123 \
    -e CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1 -e TZ=Asia/Shanghai \
    -v omni-clickhouse-data:/var/lib/clickhouse \
    -v omni-clickhouse-logs:/var/log/clickhouse-server \
    --ulimit nofile=262144:262144 \
    clickhouse/clickhouse-server:24.8
  echo "  种子数据：docker exec -i omni-clickhouse clickhouse-client --user omni --password omni123 --multiquery < clickhouse-seed.sql"
fi

echo
docker ps --filter network="$NET" --format 'table {{.Names}}\t{{.Status}}\t{{.Ports}}'