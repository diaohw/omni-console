"""Diagnose the ~45ms POST latency seen on 18001 (WSL localhost relay).

Compares: requests POST, curl, raw socket single-send, http.client.
If single-send is much faster than requests, the gap is a Nagle/delayed-ACK
client artifact over the WSL localhost relay, not server processing time.
"""
import json
import socket
import subprocess
import time
import http.client

import requests

ST = json.loads(open(r"E:\Workspace\omni-console\docs\qa\acceptance-2026-12-24\performance\fixture_18001.json", encoding="utf-8").read())
CONN = ST["conn_id"]
PATH = f"/api/database/{CONN}/query"
BODY = json.dumps({"sql": "SELECT 1 AS one", "limit": 10})
HOST, PORT = "localhost", 18001

# 1) requests, keep-alive
s = requests.Session()
for i in range(5):
    t = time.perf_counter()
    r = s.post(f"http://{HOST}:{PORT}{PATH}", json={"sql": "SELECT 1 AS one", "limit": 10})
    print("requests keepalive", i, round((time.perf_counter() - t) * 1000, 2), r.status_code)

# 2) raw socket single send
for i in range(5):
    t = time.perf_counter()
    so = socket.create_connection((HOST, PORT))
    req = (f"POST {PATH} HTTP/1.1\r\nHost: {HOST}:{PORT}\r\nContent-Type: application/json\r\n"
           f"Content-Length: {len(BODY)}\r\nConnection: close\r\n\r\n{ BODY }").encode()
    so.sendall(req)
    data = b""
    while True:
        ch = so.recv(65536)
        if not ch:
            break
        data += ch
    so.close()
    print("raw single-send", i, round((time.perf_counter() - t) * 1000, 2), len(data))

# 3) raw socket split header/body (mimic requests)
for i in range(3):
    t = time.perf_counter()
    so = socket.create_connection((HOST, PORT))
    hdr = (f"POST {PATH} HTTP/1.1\r\nHost: {HOST}:{PORT}\r\nContent-Type: application/json\r\n"
           f"Content-Length: {len(BODY)}\r\nConnection: close\r\n\r\n").encode()
    so.sendall(hdr)
    time.sleep(0.001)
    so.sendall(BODY.encode())
    data = b""
    while True:
        ch = so.recv(65536)
        if not ch:
            break
        data += ch
    so.close()
    print("raw split", i, round((time.perf_counter() - t) * 1000, 2), len(data))

# 4) curl (single process, two urls reuses connection)
p = subprocess.run(["curl", "-s", "-o", "NUL", "-w", "%{time_total}\\n",
                    f"http://{HOST}:{PORT}{PATH}", "-H", "Content-Type: application/json", "-d", BODY,
                    f"http://{HOST}:{PORT}{PATH}", "-H", "Content-Type: application/json", "-d", BODY],
                   capture_output=True, text=True)
print("curl", p.stdout, p.stderr[:200])

# 5) http.client keepalive
c = http.client.HTTPConnection(HOST, PORT)
for i in range(5):
    t = time.perf_counter()
    c.request("POST", PATH, body=BODY, headers={"Content-Type": "application/json"})
    r = c.getresponse(); r.read()
    print("http.client", i, round((time.perf_counter() - t) * 1000, 2), r.status)
c.close()
