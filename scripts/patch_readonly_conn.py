# -*- coding: utf-8 -*-
"""conn 层透传 ReadOnly 字段。"""
import io

P1 = r"E:\Workspace\omni-console\engine\internal\conn\config.go"
s = io.open(P1, encoding="utf-8").read()
OLD = '\tRememberPassword bool            `json:"rememberPassword,omitempty"` // 记住密码'
NEW = (
    '\tRememberPassword bool            `json:"rememberPassword,omitempty"` // 记住密码\n'
    '\tReadOnly         bool            `json:"readOnly,omitempty"`         // 只读连接（拒绝非查询语句）'
)
assert OLD in s, "ConnConfig 字段未匹配"
s = s.replace(OLD, NEW, 1)
io.open(P1, "w", encoding="utf-8").write(s)

P2 = r"E:\Workspace\omni-console\engine\internal\conn\service.go"
s = io.open(P2, encoding="utf-8").read()
assert "\t\t\tRememberPassword: cfg.RememberPassword," in s
s = s.replace(
    "\t\t\tRememberPassword: cfg.RememberPassword,",
    "\t\t\tRememberPassword: cfg.RememberPassword,\n\t\t\tReadOnly:         cfg.ReadOnly,",
    1,
)
assert "\t\t\tcfg.RememberPassword = db.RememberPassword" in s
s = s.replace(
    "\t\t\tcfg.RememberPassword = db.RememberPassword",
    "\t\t\tcfg.RememberPassword = db.RememberPassword\n\t\t\tcfg.ReadOnly = db.ReadOnly",
    1,
)
io.open(P2, "w", encoding="utf-8").write(s)

print("ok")
