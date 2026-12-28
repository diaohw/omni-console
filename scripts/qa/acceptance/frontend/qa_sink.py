#!/usr/bin/env python3
"""Tiny loopback HTTP sink for browser-side QA reports (POST body -> logs/sink/<name>).

Used by CUA-driven E2E: javascript: bookmarklets in the real Edge window POST
diagnostics / DOM snapshots here because CDP/Playwright cannot run in this sandbox.
"""
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler
import json
import os
import time
import urllib.parse

ROOT = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(ROOT, "logs", "sink")
os.makedirs(OUT, exist_ok=True)
INDEX = os.path.join(OUT, "_index.jsonl")


class H(BaseHTTPRequestHandler):
    def _cors(self):
        self.send_header("Access-Control-Allow-Origin", "*")
        self.send_header("Access-Control-Allow-Headers", "*")
        self.send_header("Access-Control-Allow-Methods", "GET,POST,OPTIONS")

    def do_OPTIONS(self):
        self.send_response(204)
        self._cors()
        self.end_headers()

    def do_GET(self):
        self.send_response(200)
        self._cors()
        self.send_header("Content-Type", "text/plain; charset=utf-8")
        self.end_headers()
        self.wfile.write(b"sink-ok")

    def do_POST(self):
        try:
            n = int(self.headers.get("Content-Length", 0) or 0)
            body = self.rfile.read(n) if n else b""
            q = urllib.parse.urlparse(self.path).query
            params = urllib.parse.parse_qs(q)
            name = (params.get("name") or ["unnamed"])[0]
            safe = "".join(ch for ch in name if ch.isalnum() or ch in "-_.") or "unnamed"
            ts = time.strftime("%Y%m%d-%H%M%S")
            path = os.path.join(OUT, f"{safe}.json")
            with open(path, "wb") as f:
                f.write(body)
            with open(INDEX, "a", encoding="utf-8") as f:
                f.write(json.dumps({"t": ts, "name": safe, "bytes": len(body)}, ensure_ascii=False) + "\n")
            self.send_response(200)
            self._cors()
            self.send_header("Content-Type", "text/plain")
            self.end_headers()
            self.wfile.write(b"ok")
        except Exception as e:  # noqa: BLE001
            self.send_response(500)
            self.end_headers()
            self.wfile.write(str(e).encode())

    def log_message(self, *a):
        pass


if __name__ == "__main__":
    print("sink listening on 127.0.0.1:18999", flush=True)
    ThreadingHTTPServer(("127.0.0.1", 18999), H).serve_forever()
