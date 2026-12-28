#!/usr/bin/env bash
# Read-only WSL environment probe used by the 0.9.0 acceptance run.
set -u
export PATH="$PATH:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

echo "=== identity ==="
date -Is
uname -a
id
echo "PWD=$(pwd)"

echo "=== os / resources ==="
. /etc/os-release && echo "$PRETTY_NAME"
nproc
free -h
df -h / /mnt/e 2>/dev/null

echo "=== toolchain ==="
for x in docker docker-compose node npm go python3 curl sqlite3 mysql psql redis-cli; do
  printf '%-16s ' "$x"
  command -v "$x" || echo "(missing)"
done
docker --version 2>&1 || true
docker compose version 2>&1 || true

echo "=== listening TCP (top) ==="
ss -ltnp 2>/dev/null | head -100

echo "=== docker containers ==="
docker ps -a --format 'table {{.Names}}\t{{.Status}}\t{{.Ports}}' 2>&1 | head -80

echo "=== selected processes ==="
ps -eo pid,ppid,user,etimes,comm,args --sort=-rss 2>/dev/null \
  | grep -Ei 'omni|postgres|mysqld|redis|mongo|elastic|kafka|rabbit|rocket|emqx|zookeeper|influx|clickhouse|nginx|docker|vite|node' \
  | grep -Ev 'grep -Ei|wsl-probe' | head -80
