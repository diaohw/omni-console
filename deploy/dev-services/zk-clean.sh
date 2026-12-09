#!/usr/bin/env bash
# 清掉 ZK 认证/ACL 测试时写入的演示节点（/omni-secret、/omni-public）。
# 用法：./zk-clean.sh [host:port]，默认 127.0.0.1:2181（宿主机上的 ZK）。
set -euo pipefail
SERVER="${1:-127.0.0.1:2181}"
printf 'addauth digest omni:omni123\ndeleteall /omni-secret\ndeleteall /omni-public\nls /\nquit\n' \
  | docker run --rm -i --network host zookeeper:3.9 zkCli.sh -server "$SERVER" 2>&1 \
  | grep -viE 'INFO|WARN|log4j|JLine|Welcome|WATCHER|WatchedEvent' \
  | sed 's/\r$//'