# -*- coding: utf-8 -*-
"""切换引擎 config.json 的存储驱动（sqlite / postgres）。"""
import io
import json
import os
import sys

CFG = os.path.join(os.environ["APPDATA"], "omni-console", "config.json")

driver = sys.argv[1] if len(sys.argv) > 1 else "sqlite"
dsn = sys.argv[2] if len(sys.argv) > 2 else ""

cfg = {
    "mode": "standalone",
    "addr": ":18000",
    "store": {"driver": "sqlite", "dsn": ""},
}
if os.path.exists(CFG):
    with io.open(CFG, encoding="utf-8") as f:
        cfg = json.load(f)

cfg["store"]["driver"] = driver
if dsn:
    cfg["store"]["dsn"] = dsn
elif driver == "sqlite" and not cfg["store"].get("dsn"):
    cfg["store"]["dsn"] = os.path.join(os.environ["APPDATA"], "omni-console", "omni-console.db")

os.makedirs(os.path.dirname(CFG), exist_ok=True)
with io.open(CFG, "w", encoding="utf-8") as f:
    json.dump(cfg, f, ensure_ascii=False, indent=2)
    f.write("\n")

print("driver =", cfg["store"]["driver"])
print("dsn    =", cfg["store"]["dsn"][:80])
