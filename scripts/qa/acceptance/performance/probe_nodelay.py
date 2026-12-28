"""Verify TCP_NODELAY removes the WSL-localhost delayed-ACK penalty for POSTs."""
import http.client
import json
import socket
import time

ST = json.loads(open(r"E:\Workspace\omni-console\docs\qa\acceptance-2026-12-24\performance\fixture_18001.json", encoding="utf-8").read())
CONN = ST["conn_id"]
PATH = f"/api/database/{CONN}/query"
BODY = json.dumps({"sql": "SELECT 1 AS one", "limit": 10})


class NDConnection(http.client.HTTPConnection):
    def connect(self):
        super().connect()
        self.sock.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)


for label, cls in (("plain", http.client.HTTPConnection), ("nodelay", NDConnection)):
    c = cls("localhost", 18001)
    for i in range(5):
        t = time.perf_counter()
        c.request("POST", PATH, body=BODY, headers={"Content-Type": "application/json"})
        r = c.getresponse()
        r.read()
        print(label, i, round((time.perf_counter() - t) * 1000, 2), r.status)
    c.close()
