# -*- coding: utf-8 -*-
"""把含 "user" 双引号的 Go 字符串改为反引号原始字符串。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
src = io.open(P, encoding="utf-8").read()

REPLACEMENTS = [
    (
        's.Query("SELECT id, username, password_hash, role, created_at FROM "user" ORDER BY created_at")',
        's.Query(`SELECT id, username, password_hash, role, created_at FROM "user" ORDER BY created_at`)',
    ),
    (
        's.QueryRow("SELECT id, username, password_hash, role, created_at FROM "user" WHERE username = ?", username)',
        's.QueryRow(`SELECT id, username, password_hash, role, created_at FROM "user" WHERE username = ?`, username)',
    ),
    (
        's.Exec("DELETE FROM "user" WHERE username = ?", username)',
        's.Exec(`DELETE FROM "user" WHERE username = ?`, username)',
    ),
    (
        's.Query("SELECT time, "user", action, detail FROM audit ORDER BY id DESC LIMIT 500")',
        's.Query(`SELECT time, "user", action, detail FROM audit ORDER BY id DESC LIMIT 500`)',
    ),
    (
        's.Exec("INSERT INTO audit (time, "user", action, detail) VALUES (?,?,?,?)",',
        's.Exec(`INSERT INTO audit (time, "user", action, detail) VALUES (?,?,?,?)`,',
    ),
]

n = 0
for old, new in REPLACEMENTS:
    if old in src:
        src = src.replace(old, new)
        n += 1

io.open(P, "w", encoding="utf-8").write(src)
print("patched:", n, "/", len(REPLACEMENTS))
