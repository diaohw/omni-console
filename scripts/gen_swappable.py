# -*- coding: utf-8 -*-
"""生成 store.Swappable —— 支持运行时热替换底层 Store 的代理。"""
import io

METHODS = [
    ("ListConnections", "[]*ConnRecord", ""),
    ("GetConnection", "*ConnRecord", "id string"),
    ("SaveConnection", "error", "r *ConnRecord"),
    ("DeleteConnection", "error", "id string"),
    ("GetDBConnection", "*DBConnectionRecord", "id string"),
    ("ListDBConnections", "[]*DBConnectionRecord", ""),
    ("SaveDBConnection", "error", "r *DBConnectionRecord"),
    ("DeleteDBConnection", "error", "id string"),
    ("ListGroups", "[]*GroupRecord", ""),
    ("GetGroup", "*GroupRecord", "id string"),
    ("GetGroupByName", "*GroupRecord", "name string"),
    ("SaveGroup", "error", "r *GroupRecord"),
    ("DeleteGroup", "error", "id string"),
    ("CountConnectionsInGroup", "int", "groupID string"),
    ("MoveConnectionsToGroup", "error", "fromID, toID string"),
    ("ListUsers", "[]*UserRecord", ""),
    ("GetUser", "*UserRecord", "username string"),
    ("SaveUser", "error", "r *UserRecord"),
    ("DeleteUser", "error", "username string"),
    ("ListAudits", "[]*AuditRecord", ""),
    ("AppendAudit", "error", "r *AuditRecord"),
]

RET = "error"
lines = []
lines.append("package store")
lines.append("")
lines.append('import "sync"')
lines.append("")
lines.append("// Swappable 支持运行时热替换底层 Store（用于在线切换元数据库）。")
lines.append("// 所有调用转发到当前实例；Swap 期间读操作短暂阻塞。")
lines.append("type Swappable struct {")
lines.append("\tmu  sync.RWMutex")
lines.append("\tcur Store")
lines.append("}")
lines.append("")
lines.append("// NewSwappable 用初始存储创建可切换代理。")
lines.append("func NewSwappable(s Store) *Swappable { return &Swappable{cur: s} }")
lines.append("")
lines.append("// Current 返回当前存储实例。")
lines.append("func (s *Swappable) Current() Store {")
lines.append("\ts.mu.RLock()")
lines.append("\tdefer s.mu.RUnlock()")
lines.append("\treturn s.cur")
lines.append("}")
lines.append("")
lines.append("// Swap 替换底层存储，返回旧实例（由调用方决定何时 Close）。")
lines.append("func (s *Swappable) Swap(next Store) Store {")
lines.append("\ts.mu.Lock()")
lines.append("\told := s.cur")
lines.append("\ts.cur = next")
lines.append("\ts.mu.Unlock()")
lines.append("\treturn old")
lines.append("}")
lines.append("")

for name, ret, params in METHODS:
    retsig = ""
    argnames = []
    if ret != "error":
        if not ret.startswith("[]") and not ret.startswith("*") and ret not in ("int",):
            retsig = "(%s, error)" % ret
        else:
            retsig = "(%s, error)" % ret
    else:
        retsig = "error"

    if ret != "error":
        call = "return s.Current().%s(%s)" % (name, argnames_str := ", ".join(
            p.split(" ")[0] for p in [x.strip() for x in params.split(",")] if p
        ))
    else:
        call = "return s.Current().%s(%s)" % (name, ", ".join(
            p.split(" ")[0] for p in [x.strip() for x in params.split(",")] if p
        ))

    lines.append("func (s *Swappable) %s(%s) %s {" % (name, params, retsig))
    lines.append("\t" + call)
    lines.append("}")
    lines.append("")

lines.append("// Close 关闭当前存储。")
lines.append("func (s *Swappable) Close() error {")
lines.append("\ts.mu.Lock()")
lines.append("\tdefer s.mu.Unlock()")
lines.append("\tif s.cur == nil {")
lines.append("\t\treturn nil")
lines.append("\t}")
lines.append("\treturn s.cur.Close()")
lines.append("}")
lines.append("")

out = "\n".join(lines)
p = r"E:\Workspace\omni-console\engine\internal\store\swappable.go"
io.open(p, "w", encoding="utf-8").write(out)
print("generated", len(METHODS), "methods")
