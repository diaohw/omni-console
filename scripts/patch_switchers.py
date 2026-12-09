# -*- coding: utf-8 -*-
"""查询页加「连接 / 库 / 模式」切换（参考 Navicat）。"""
import io

# ---------- 1) listSchemas 支持 database ----------
P1 = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s1 = io.open(P1, encoding="utf-8").read()
s1 = s1.replace(
    """export async function listSchemas(id: string): Promise<string[]> {
  const { data } = await http.get<string[]>(`/database/${id}/schemas`);
  return data;
}""",
    """export async function listSchemas(id: string, database?: string): Promise<string[]> {
  const { data } = await http.get<string[]>(`/database/${id}/schemas`, {
    params: database ? { database } : undefined,
  });
  return data;
}""",
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------- 2) index.tsx ----------
P2 = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s2 = io.open(P2, encoding="utf-8").read()

# 2a) 状态：当前模式 + 库/模式选项
s2 = s2.replace(
    "  // 当前库：连接未设默认库时，执行 SQL 需要它（后端 USE / search_path）\n  const [currentDb, setCurrentDb] = useState(\"\");",
    """  // 当前库：连接未设默认库时，执行 SQL 需要它（后端 USE / search_path）
  const [currentDb, setCurrentDb] = useState("");
  // 当前模式（PG schema）：只影响补全与树过滤，不改连接 search_path
  const [currentSchema, setCurrentSchema] = useState("");
  const [dbOptions, setDbOptions] = useState<string[]>([]);
  const [schemaOptions, setSchemaOptions] = useState<string[]>([]);
  const [connOptions, setConnOptions] = useState<{ id: string; name: string; type: string }[]>([]);""",
    1,
)

# 2b) 加载选项
s2 = s2.replace(
    """  useEffect(() => {
    if (!connId) return;
    getDatabaseStats(connId)""",
    """  // 连接下拉（同类连接，便于切换）
  useEffect(() => {
    if (!conn?.type) return;
    listConnections()
      .then((cs) =>
        setConnOptions(
          cs
            .filter((c) => c.category === "database" && c.type === conn.type)
            .map((c) => ({ id: c.id, name: c.name, type: c.type }))
        )
      )
      .catch(() => setConnOptions([]));
  }, [conn?.type]);

  // 库下拉
  useEffect(() => {
    if (!connId) return;
    listDatabases(connId)
      .then(setDbOptions)
      .catch(() => setDbOptions([]));
  }, [connId]);

  // 模式下拉（PG 才有；MySQL 返回空）
  useEffect(() => {
    if (!connId) return;
    listSchemas(connId, currentDb || undefined)
      .then((ss) => setSchemaOptions(ss ?? []))
      .catch(() => setSchemaOptions([]));
  }, [connId, currentDb]);

  useEffect(() => {
    if (!connId) return;
    getDatabaseStats(connId)""",
    1,
)

# 2c) 切换函数（插在 handleSelectDb 之后）
s2 = s2.replace(
    """  // 从表设计页返回时带 ?db=xxx：直接定位到该库的表列表""",
    """  /** 切换库（不离开编辑器，仅更新 currentDb + 重载补全） */
  const switchDb = (db: string) => {
    localStorage.setItem("omni.currentDb", db);
    setCurrentDb(db);
    setCurrentSchema("");
    setSelectedDb(null);
  };

  /** 切换连接：带上当前 SQL 跳到新连接工作台 */
  const switchConn = (nextId: string) => {
    if (!nextId || nextId === connId) return;
    sessionStorage.setItem("omni.pendingSql", sql);
    navigate(`/sql/${nextId}`);
  };

  // 从表设计页返回时带 ?db=xxx：直接定位到该库的表列表""",
    1,
)

# 2d) 恢复 pendingSql
s2 = s2.replace(
    """  // 记录最近访问的连接（顶部「工作台」入口使用）
  useEffect(() => {
    if (connId) localStorage.setItem("omni.lastConnId", connId);
  }, [connId]);""",
    """  // 记录最近访问的连接（顶部「工作台」入口使用）
  useEffect(() => {
    if (connId) localStorage.setItem("omni.lastConnId", connId);
  }, [connId]);

  // 从其它连接切过来时恢复未提交的 SQL
  useEffect(() => {
    const pending = sessionStorage.getItem("omni.pendingSql");
    if (!pending) return;
    sessionStorage.removeItem("omni.pendingSql");
    setSql(pending);
    setShowEditor(true);
    // 仅在切换连接时执行一次
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId]);""",
    1,
)

io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
