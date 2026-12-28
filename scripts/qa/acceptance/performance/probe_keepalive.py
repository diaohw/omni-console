"""Localise the 45ms keep-alive POST penalty on the WSL localhost relay."""
import json
import socket
import time

ST = json.loads(open(r"E:\Workspace\omni-console\docs\qa\acceptance-2026-12-24\performance\fixture_18001.json", encoding="utf-8").read())
CONN = ST["conn_id"]
PATH = f"/api/database/{CONN}/query"
BODY = json.dumps({"sql": "SELECT 1 AS one", "limit": 10})
HOST, PORT = "localhost", 18001
REQ = (f"POST {PATH} HTTP/1.1\r\nHost: {HOST}:{PORT}\r\nContent-Type: application/json\r\n"
       f"Content-Length: {len(BODY)}\r\n\r\n{BODY}").encode()
GET = f"GET /healthz HTTP/1.1\r\nHost: {HOST}:{PORT}\r\n\r\n".encode()


def read_resp(so):
    buf = b""
    # read headers
    while b"\r\n\r\n" not in buf:
        chunk = so.recv(65536)
        if not chunk:
            break
        buf += chunk
    head, _, rest = buf.partition(b"\r\n\r\n")
    hdrs = head.decode("latin1").split("\r\n")
    cl = 0
    for h in hdrs[1:]:
        if h.lower().startswith("content-length:"):
            cl = int(h.split(":", 1)[1].strip())
    while len(rest) < cl:
        chunk = so.recv(65536)
        if not chunk:
            break
        rest += chunk
    return rest[:cl]


print("== raw keep-alive: POST then GET then POST ==")
so = socket.create_connection((HOST, PORT))
for i in range(3):
    t = time.perf_counter(); so.sendall(REQ); b = read_resp(so)
    print("POST keepalive", i, round((time.perf_counter() - t) * 1000, 2), len(b))
t = time.perf_counter(); so.sendall(GET); b = read_resp(so)
print("GET keepalive after POST", round((time.perf_counter() - t) * 1000, 2), len(b))
t = time.perf_counter(); so.sendall(REQ); b = read_resp(so)
print("POST keepalive", round((time.perf_counter() - t) * 1000, 2), len(b))
so.close()

print("== fresh connection each: POST with Connection: close ==")
for i in range(3):
    t = time.perf_counter()
    so = socket.create_connection((HOST, PORT))
    so.sendall(REQ.replace(b"\r\n\r\n", b"\r\nConnection: close\r\n\r\n", 1))
    b = read_resp(so); so.close()
    print("POST fresh-close", i, round((time.perf_counter() - t) * 1000, 2), len(b))

print("== raw keepalive: header only, wait for 100-continue-ish? no; send header, sleep 0.05, then body ==")
so = socket.create_connection((HOST, PORT))
head, _, body = REQ.partition(b"\r\n\r\n")
for i in range(2):
    t = time.perf_counter()
    so.sendall(head + b"\r\n\r\n"); time.sleep(0.05); so.sendall(body)
    b = read_resp(so)
    print("POST split 50ms", round((time.perf_counter() - t) * 1000, 2), len(b))
so.close()

print("== http.client keep-alive: POST then GET ==")
import http.client
c = http.client.HTTPConnection(HOST, PORT)
for i in range(2):
    t = time.perf_counter(); c.request("POST", PATH, body=BODY, headers={"Content-Type": "application/json"}); r = c.getresponse(); r.read()
    print("hc POST", i, round((time.perf_counter() - t) * 1000, 2), r.status)
t = time.perf_counter(); c.request("GET", "/healthz"); r = c.getresponse(); r.read()
print("hc GET", round((time.perf_counter() - t) * 1000, 2), r.status)
c.close()
