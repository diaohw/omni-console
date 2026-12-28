#!/usr/bin/env bash
# Start/stop two isolated acceptance-test instances (SQLite metadata) inside WSL.
#   standalone -> 127.0.0.1:18001  (fresh SQLite, no demo data)
#   cluster    -> 127.0.0.1:18002  (fresh SQLite, admin bootstrap, CORS allow-list)
# The live instance on 18000 is never touched by this script.
set -euo pipefail

ROOT=/mnt/e/Workspace/omni-console
BIN="$ROOT/.qa-runtime/omni-linux-qa"
BASE="${OMNI_QA_BASE:-/tmp/omni-accept}"
ACTION="${1:-status}"

CLUSTER_MASTER_KEY="${QA_CLUSTER_MASTER_KEY:-qa-omni-acceptance-2026-MasterKey-7f3c9e1a5b2d4c8f}"
CLUSTER_ADMIN_USER="qaadmin"
CLUSTER_ADMIN_PASS="${QA_CLUSTER_ADMIN_PASS:-QaAdmin#2026!Strong}"
ALLOWED_ORIGIN="https://allowed.example.test"

if [ ! -x "$BIN" ]; then
  echo "missing Linux QA binary: $BIN" >&2
  exit 2
fi

wait_http() {
  local url="$1" tries="${2:-80}"
  for _ in $(seq 1 "$tries"); do
    if curl -fsS --max-time 1 "$url" >/dev/null 2>&1; then return 0; fi
    sleep 0.25
  done
  return 1
}

alive() {
  local name="$1"
  local pf="$BASE/$name/engine.pid"
  [ -s "$pf" ] && kill -0 "$(cat "$pf")" 2>/dev/null
}

start_one() {
  local name="$1" port="$2"
  local dir="$BASE/$name"
  if alive "$name"; then
    echo "$name already running pid=$(cat "$dir/engine.pid") port=$port"
    return 0
  fi
  mkdir -p "$dir/home" "$dir/config"
  local -a common=(
    "HOME=$dir/home"
    "XDG_CONFIG_HOME=$dir/config"
    "TMPDIR=$dir/tmp"
  )
  mkdir -p "$dir/tmp"
  if [ "$name" = "cluster" ]; then
    setsid nohup env -u HOME -u XDG_CONFIG_HOME -u TMPDIR \
      "${common[@]}" \
      OMNI_MASTER_KEY="$CLUSTER_MASTER_KEY" \
      OMNI_ADMIN_USER="$CLUSTER_ADMIN_USER" \
      OMNI_ADMIN_PASSWORD="$CLUSTER_ADMIN_PASS" \
      OMNI_CORS_ORIGINS="$ALLOWED_ORIGIN" \
      OMNI_SESSION_TTL_HOURS=1 \
      "$BIN" -mode cluster -addr "0.0.0.0:$port" -store sqlite -store-dsn "$dir/omni.db" \
      >"$dir/engine.log" 2>&1 </dev/null &
  else
    setsid nohup env -u HOME -u XDG_CONFIG_HOME -u TMPDIR -u OMNI_MASTER_KEY \
      "${common[@]}" \
      "$BIN" -mode standalone -addr "0.0.0.0:$port" -store sqlite -store-dsn "$dir/omni.db" \
      >"$dir/engine.log" 2>&1 </dev/null &
  fi
  echo $! >"$dir/engine.pid"
  if wait_http "http://127.0.0.1:$port/healthz" 120; then
    echo "$name started pid=$(cat "$dir/engine.pid") port=$port"
  else
    echo "$name FAILED to start; log tail:" >&2
    tail -40 "$dir/engine.log" >&2 || true
    return 1
  fi
}

stop_one() {
  local name="$1"
  local pf="$BASE/$name/engine.pid"
  if [ -s "$pf" ]; then
    local pid; pid="$(cat "$pf")"
    if kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
      for _ in $(seq 1 40); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
      kill -0 "$pid" 2>/dev/null && kill -9 "$pid" 2>/dev/null || true
      echo "$name stopped pid=$pid"
    else
      echo "$name not running (stale pid $pid)"
    fi
    rm -f "$pf"
  else
    echo "$name no pid file"
  fi
}

status_one() {
  local name="$1" port="$2"
  if alive "$name"; then
    echo "$name RUNNING pid=$(cat "$BASE/$name/engine.pid") port=$port"
  else
    echo "$name STOPPED"
  fi
}

case "$ACTION" in
  start)
    start_one standalone 18001
    start_one cluster 18002
    ;;
  stop)
    stop_one cluster
    stop_one standalone
    ;;
  restart)
    stop_one cluster
    stop_one standalone
    start_one standalone 18001
    start_one cluster 18002
    ;;
  reset)
    stop_one cluster
    stop_one standalone
    rm -rf "$BASE/standalone" "$BASE/cluster"
    start_one standalone 18001
    start_one cluster 18002
    ;;
  status)
    status_one standalone 18001
    status_one cluster 18002
    ;;
  *)
    echo "usage: $0 {start|stop|restart|reset|status}" >&2
    exit 2
    ;;
esac
