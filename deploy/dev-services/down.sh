#!/usr/bin/env bash
# 停止本地联调中间件；--purge 同时删除数据卷
set -uo pipefail

PURGE=0
[ "${1:-}" = "--purge" ] && PURGE=1

for name in omni-mongo omni-es omni-rabbitmq omni-sshd omni-zookeeper omni-redis omni-clickhouse; do
  if docker ps -a --format '{{.Names}}' | grep -qx "$name"; then
    docker rm -f "$name" >/dev/null && echo "已停止 $name"
  fi
done

if [ "$PURGE" = 1 ]; then
  for v in omni-mongo-data omni-es-data omni-rabbit-data omni-sshd-config omni-zk-data omni-redis-data omni-clickhouse-data omni-clickhouse-logs; do
    docker volume rm "$v" >/dev/null 2>&1 && echo "已删除数据卷 $v"
  done
fi

docker network rm omni-dev >/dev/null 2>&1 && echo "已删除网络 omni-dev" || true