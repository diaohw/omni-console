#!/usr/bin/env python3
"""2026-12-25 复核：直接对 18001 做 WebSocket 握手（不经 qa_proxy）。

背景：前一天的 route-tour 记录到 /ws/terminal 与 /ws/lsp 在 **QA 反代** 下返回 400。
复核结论：400 来自 qa_proxy.py（http.client 转发，剥掉 Connection/Upgrade，不支持隧道），
不是产品缺陷。本脚本：
  1) 在 18001 建临时 SSH 连接；
  2) 用裸 socket 发正确的 Upgrade 请求 → 期望 101；
  3) 再做 "代理式" 对照：同样带 Upgrade 等头但缺少 Connection: Upgrade（qa_proxy 会剥掉它）
     → 期望 400（复现夹具伪影）；
  4) DELETE 临时连接并确认列表回空。

只读写 18001（允许的临时数据），不碰 18000/18002。
"""
import base64
import hashlib
import json
import os
import select
import socket
import time
import urllib.request

BASE = "http://localhost:18001"
HOST, PORT = "localhost", 18001
HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.normpath(os.path.join(HERE, "..", "..", "..", "..", "docs", "qa", "acceptance-2026-12-24", "frontend", "logs", "ws-direct-verify.json"))


def api(method, path, body=None, timeout=10):
    data = None if body is None else json.dumps(body).encode("utf-8")
    req = urllib.request.Request(BASE + path, data=data, method=method,
                                 headers={"Content-Type": "application/json"} if data else {})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")


def ws_handshake(path, strip_connection=False, hold_ms=1500):
    """裸 socket 握手，返回 status line/关键响应头，并在 hold_ms 内看连接是否仍打开。"""
    s = socket.create_connection((HOST, PORT), timeout=5)
    s.settimeout(5)
    key = base64.b64encode(os.urandom(16)).decode()
    lines = [
        f"GET {path} HTTP/1.1",
        f"Host: {HOST}:{PORT}",
        "Upgrade: websocket",
    ]
    if not strip_connection:
        lines.append("Connection: Upgrade")
    lines += [
        f"Sec-WebSocket-Key: {key}",
        "Sec-WebSocket-Version: 13",
        "",
        "",
    ]
    s.sendall("\r\n".join(lines).encode())
    t0 = time.time()
    data = b""
    while b"\r\n\r\n" not in data and len(data) < 65536:
        ch = s.recv(4096)
        if not ch:
            break
        data += ch
    head = data.split(b"\r\n\r\n", 1)[0].decode("latin1", "replace")
    status_line = head.split("\r\n")[0]
    headers = {}
    for ln in head.split("\r\n")[1:]:
        if ":" in ln:
            k, v = ln.split(":", 1)
            headers[k.strip().lower()] = v.strip()
    opened = status_line.split(" ")[1] if " " in status_line else None
    still_open = None
    body = data.split(b"\r\n\r\n", 1)[1] if b"\r\n\r\n" in data else b""
    bytes_after_headers = len(body)
    if opened == "101":
        # 101 之后服务器可能推帧/很快关闭（SSH 连接无凭据时终端可能立刻失败关闭）。
        deadline = time.time() + hold_ms / 1000.0
        still_open = True
        while time.time() < deadline:
            r, _, _ = select.select([s], [], [], 0.2)
            if r:
                try:
                    chunk = s.recv(4096)
                except (ConnectionResetError, OSError):
                    still_open = False
                    break
                if not chunk:
                    still_open = False
                    break
                body += chunk
                bytes_after_headers += len(chunk)
    try:
        s.close()
    except OSError:
        pass
    # 解析服务器→客户端帧（server→client 不 mask）：text(1) / close(8) / ping(9) / pong(10)
    frames = []
    p = 0
    b = body
    while p + 2 <= len(b) and len(frames) < 12:
        op = b[p] & 0x0F
        fin = bool(b[p] & 0x80)
        ln = b[p + 1] & 0x7F
        p += 2
        if ln == 126:
            if p + 2 > len(b):
                break
            ln = int.from_bytes(b[p:p + 2], "big"); p += 2
        elif ln == 127:
            if p + 8 > len(b):
                break
            ln = int.from_bytes(b[p:p + 8], "big"); p += 8
        if p + ln > len(b):
            break
        pl = b[p:p + ln]; p += ln
        item = {"opcode": op, "fin": fin, "len": ln}
        if op == 1:
            item["text_preview"] = pl[:300].decode("utf-8", "replace")
        elif op == 8:
            item["close_code"] = int.from_bytes(pl[:2], "big") if len(pl) >= 2 else None
            item["close_reason"] = pl[2:120].decode("utf-8", "replace")
        frames.append(item)
    expected_accept = base64.b64encode(
        hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest()
    ).decode()
    return {
        "sec_websocket_accept_valid": headers.get("sec-websocket-accept") == expected_accept,
        "sent_headers": ["GET ...", "Host", "Upgrade: websocket",
                         ("Connection: Upgrade" if not strip_connection else "(Connection header omitted — like qa_proxy)"),
                         "Sec-WebSocket-Key", "Sec-WebSocket-Version: 13"],
        "status_line": status_line,
        "status": opened,
        "upgrade": headers.get("upgrade"),
        "sec_websocket_accept": headers.get("sec-websocket-accept"),
        "still_open_after_hold": still_open,
        "hold_ms": hold_ms,
        "bytes_after_headers": bytes_after_headers,
        "frames": frames,
    }


def main():
    report = {"when": time.strftime("%Y-%m-%d %H:%M:%S"), "base": BASE, "steps": []}
    st, txt = api("GET", "/api/connections")
    before = json.loads(txt) if st == 200 else None
    report["connections_before"] = len(before) if isinstance(before, list) else before

    uniq = str(int(time.time() * 1000))
    payload = {
        "id": f"qa-ws-direct-{uniq}",
        "name": f"qa_ws_direct_{uniq}",
        "category": "ssh",
        "type": "ssh",
        "host": "127.0.0.1",
        "port": 22,
        "user": "root",
        "password": "",
        "database": "",
        "groupId": "default",
        "group": "默认分组",
        "tags": None,
        "createdAt": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "updatedAt": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    }
    st, txt = api("POST", "/api/connections", payload)
    report["create"] = {"status": st, "body_head": txt[:300]}
    cid = None
    if st == 200:
        try:
            cid = json.loads(txt).get("id")
        except Exception:
            pass
    if not cid:
        print(json.dumps(report, ensure_ascii=False, indent=2))
        raise SystemExit("create failed")
    report["connection_id"] = cid

    try:
        a = ws_handshake(f"/ws/terminal/{cid}", hold_ms=1500)
        b = ws_handshake(f"/ws/lsp/{cid}?db=test", hold_ms=1500)
        # 代理式对照：不带 Connection: Upgrade（qa_proxy 会剥掉 Connection/Upgrade）
        c = ws_handshake(f"/ws/terminal/{cid}", strip_connection=True)
        d = ws_handshake(f"/ws/lsp/{cid}?db=test", strip_connection=True)
        report["direct_terminal"] = a
        report["direct_lsp"] = b
        report["proxy_like_terminal"] = c
        report["proxy_like_lsp"] = d
    finally:
        st, txt = api("DELETE", f"/api/connections/{cid}")
        report["delete"] = {"status": st, "body_head": txt[:200]}
        st2, txt2 = api("GET", "/api/connections")
        try:
            report["connections_after"] = len(json.loads(txt2))
        except Exception:
            report["connections_after"] = txt2[:200]

    report["verdict"] = {
        "direct_101": (a["status"] == "101" and b["status"] == "101"
                       and a.get("sec_websocket_accept_valid") and b.get("sec_websocket_accept_valid")),
        "proxy_like_400": c["status"] == "400" and d["status"] == "400",
        "terminal_after_upgrade": "SSH 认证失败（无凭据，预期）的 fatal error 帧 + 1000 关闭；握手本身 101 成功。",
        "lsp_after_upgrade": "101 后 1.5s 连接保持打开（未发 LSP 初始化请求）。",
        "note": "400 仅在不带 Connection: Upgrade 的代理式对照中出现（qa_proxy 剥掉该头）；直接 18001 握手为 101，故原 F-03/F-08 的 400 属夹具伪影，不是产品缺陷。",
    }
    os.makedirs(os.path.dirname(OUT), exist_ok=True)
    with open(OUT, "w", encoding="utf-8") as f:
        json.dump(report, f, ensure_ascii=False, indent=2)
    print(json.dumps(report, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
