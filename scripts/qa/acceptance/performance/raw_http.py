"""Minimal HTTP/1.1 keep-alive client that writes the whole request in ONE sendall.

Why: over the Windows -> WSL localhost relay, Python's requests/http.client POST
sends headers and body in two segments and then suffers a ~40ms delayed-ACK
stall on every keep-alive request (measured: 45ms vs raw 1.2ms; see
probe_keepalive.py).  The server itself answers in ~1ms.  Benchmarking 18001
(POST /query) with requests would therefore be a client artifact.  This client
removes it while remaining a normal persistent HTTP/1.1 client.
"""
from __future__ import annotations

import json
import socket
import time


class RawSession:
    def __init__(self, host: str, port: int, timeout: float = 300.0):
        self.host = host
        self.port = port
        self.timeout = timeout
        self.sock: socket.socket | None = None
        self.buf = b""
        self.last_headers: dict = {}

    def close(self):
        if self.sock is not None:
            try:
                self.sock.close()
            except OSError:
                pass
        self.sock = None
        self.buf = b""

    def _connect(self):
        self.close()
        s = socket.create_connection((self.host, self.port), timeout=self.timeout)
        s.settimeout(self.timeout)
        try:
            s.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
        except OSError:
            pass
        self.sock = s
        self.buf = b""

    def _read_until(self, marker: bytes) -> bytes:
        while marker not in self.buf:
            chunk = self.sock.recv(262144)
            if not chunk:
                raise ConnectionError("eof before header end")
            self.buf += chunk
        idx = self.buf.index(marker) + len(marker)
        out, self.buf = self.buf[:idx], self.buf[idx:]
        return out

    def _read_exact(self, n: int) -> bytes:
        if len(self.buf) >= n:
            out, self.buf = self.buf[:n], self.buf[n:]
            return out
        parts = [self.buf] if self.buf else []
        remaining = n - len(self.buf)
        self.buf = b""
        while remaining > 0:
            chunk = self.sock.recv(min(1048576, remaining))
            if not chunk:
                raise ConnectionError("eof mid body")
            parts.append(chunk)
            remaining -= len(chunk)
        return b"".join(parts)

    def _read_chunked(self) -> bytes:
        out = bytearray()
        while True:
            line = self._read_until(b"\r\n").strip()
            size = int(line.split(b";")[0], 16)
            if size == 0:
                # trailer until blank line
                while True:
                    t = self._read_until(b"\r\n")
                    if t == b"\r\n":
                        return bytes(out)
            out += self._read_exact(size)
            self._read_exact(2)  # CRLF after chunk

    def request(self, method: str, path: str, json_body=None, headers=None, retry=True):
        """Returns (status:int, body:bytes). Raises on network error."""
        body = b""
        hdrs = {"Host": f"{self.host}:{self.port}", "Connection": "keep-alive",
                "Accept": "*/*"}
        if headers:
            hdrs.update(headers)
        if json_body is not None:
            body = json.dumps(json_body, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
            hdrs.setdefault("Content-Type", "application/json")
            hdrs["Content-Length"] = str(len(body))
        data = (f"{method} {path} HTTP/1.1\r\n" + "".join(f"{k}: {v}\r\n" for k, v in hdrs.items())).encode("latin1") + b"\r\n" + body

        try:
            if self.sock is None:
                self._connect()
            self.sock.sendall(data)
            head = self._read_until(b"\r\n\r\n")
        except (ConnectionError, OSError):
            if not retry:
                raise
            # server may have closed an idle keep-alive connection: reconnect once
            self._connect()
            self.sock.sendall(data)
            head = self._read_until(b"\r\n\r\n")

        lines = head.decode("latin1").split("\r\n")
        status = int(lines[0].split(" ", 2)[1])
        h = {}
        for ln in lines[1:]:
            if ":" in ln:
                k, v = ln.split(":", 1)
                h[k.strip().lower()] = v.strip()
        self.last_headers = h
        if status in (204, 304) or 100 <= status < 200 or method == "HEAD":
            # RFC 9110: these responses never carry a body; Go keeps the
            # connection alive without Content-Length.  Reading to EOF here
            # would block until the client timeout.
            body_bytes = b""
        elif h.get("transfer-encoding", "").lower() == "chunked":
            body_bytes = self._read_chunked()
        elif "content-length" in h:
            body_bytes = self._read_exact(int(h["content-length"]))
        else:
            # read to EOF
            out = bytearray(self.buf)
            self.buf = b""
            while True:
                ch = self.sock.recv(262144)
                if not ch:
                    break
                out += ch
            body_bytes = bytes(out)
            self.close()
        if h.get("connection", "").lower() == "close":
            self.close()
        return status, body_bytes


def timed(session: RawSession, method: str, path: str, json_body=None):
    t0 = time.perf_counter()
    status, body = session.request(method, path, json_body=json_body)
    return status, body, (time.perf_counter() - t0) * 1000.0
