#!/usr/bin/env bash
echo "== 容器 =="
docker ps --format 'table {{.Names}}\t{{.Image}}\t{{.Status}}'
echo "== 本机端口 =="
ss -lnt | grep -E ':(22|2181|3306|6379|9092|27017|9200|15672|5672|2222)\b'
echo "== Kafka ZK 根节点（确认测试节点已清掉）=="
printf 'ls /\nquit\n' | /usr/local/src/kafka/bin/zkCli.sh -server 127.0.0.1:2181 2>/dev/null | grep -E 'omni-secret|omni-public|^\[' | tail -2