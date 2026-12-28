import re
import sys

import requests

BASE = sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:18000"
s = requests.Session()
r = s.get(BASE + "/", timeout=30)
print("INDEX", r.status_code, len(r.content), r.headers.get("content-type"), r.headers.get("content-encoding"))
print("headers:", {k: v for k, v in r.headers.items() if k.lower() in ("cache-control", "etag", "content-length", "last-modified", "vary")})
print(r.text[:1500])
print("refs:", re.findall(r'(?:src|href)="([^"]+)"', r.text)[:40])
