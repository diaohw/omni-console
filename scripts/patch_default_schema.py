# -*- coding: utf-8 -*-
"""PG 切库后默认模式为 public。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) switchDb 不再清空 schema（交给下面的 effect 统一处理）
s = s.replace(
    """  /** 切换库（不离开编辑器，仅更新 currentDb + 重载补全） */
  const switchDb = (db: string) => {
    localStorage.setItem("omni.currentDb", db);
    setCurrentDb(db);
    setCurrentSchema("");
    setSelectedDb(null);
  };""",
    """  /** 切换库（不离开编辑器，仅更新 currentDb + 重载补全） */
  const switchDb = (db: string) => {
    localStorage.setItem("omni.currentDb", db);
    setCurrentDb(db);
    setSelectedDb(null);
    // 模式由下方 effect 按数据库类型自动设置（PG 默认 public）
  };""",
    1,
)

# 2) 统一按类型设置默认模式
s = s.replace(
    """  // 模式下拉（PG 才有；MySQL 返回空）
  useEffect(() => {""",
    """  // 切库 / 切连接后重置默认模式：PostgreSQL 用 public，MySQL 无模式概念
  useEffect(() => {
    const t = conn?.type;
    if (!t) return;
    setCurrentSchema(t === "postgresql" || t === "dm" ? "public" : "");
  }, [conn?.type, currentDb, connId]);

  // 模式下拉（PG 才有；MySQL 返回空）
  useEffect(() => {""",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
