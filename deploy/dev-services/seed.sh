#!/usr/bin/env bash
# 往容器里灌验证数据：ES 索引 omni-test、Mongo 库 omni_test.users
set -uo pipefail

echo "== Elasticsearch：索引 omni-test + 2 条文档 =="
docker exec omni-es curl -s -X DELETE http://localhost:9200/omni-test >/dev/null
docker exec omni-es curl -s -X PUT http://localhost:9200/omni-test -H 'Content-Type: application/json' \
  -d '{"mappings":{"properties":{"name":{"type":"text"},"level":{"type":"integer"}}}}'
echo
docker exec omni-es curl -s -X POST 'http://localhost:9200/omni-test/_doc/1?refresh=true' \
  -H 'Content-Type: application/json' -d '{"name":"alpha","level":1}' >/dev/null
docker exec omni-es curl -s -X POST 'http://localhost:9200/omni-test/_doc/2?refresh=true' \
  -H 'Content-Type: application/json' -d '{"name":"beta","level":2}' >/dev/null
docker exec omni-es curl -s 'http://localhost:9200/omni-test/_count'
echo

echo "== MongoDB：omni_test.users 3 条文档 =="
docker exec omni-mongo mongosh --quiet --eval '
db = db.getSiblingDB("omni_test");
db.users.drop();
db.users.insertMany([
  {name:"alpha", age:20, tags:["a","b"]},
  {name:"beta",  age:30, tags:["b"]},
  {name:"gamma", age:40, tags:[]}
]);
print("count=" + db.users.countDocuments({}));
'

echo "== RabbitMQ：队列 omni-q 绑定到 amq.direct =="
docker exec omni-rabbitmq rabbitmqadmin declare queue name=omni-q durable=true >/dev/null 2>&1 \
  || curl -s -u omni:omni123 -X PUT http://localhost:15672/api/queues/%2F/omni-q \
       -H 'Content-Type: application/json' -d '{"durable":true}' -o /dev/null -w 'queue=%{http_code}\n'
curl -s -u omni:omni123 -X POST http://localhost:15672/api/bindings/%2F/e/amq.direct/q/omni-q \
  -H 'Content-Type: application/json' -d '{"routing_key":"omni-rk"}' -o /dev/null -w 'binding=%{http_code}\n'