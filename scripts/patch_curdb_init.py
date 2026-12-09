# -*- coding: utf-8 -*-
"""currentDb 从 localStorage 恢复；执行与显示统一当前库优先。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) currentDb 初始从 localStorage 恢复
OLD1 = '  const [currentDb, setCurrentDb] = useState("");'
NEW1 = '  const [currentDb, setCurrentDb] = useState(\n    () => localStorage.getItem("omni.currentDb") || ""\n  );'
assert OLD1 in s, "currentDb 未匹配"
s = s.replace(OLD1, NEW1, 1)

# 2) targetDb 优先当前库（与下拉显示一致）
OLD2 = "      const targetDb = conn?.database || currentDb || undefined;"
NEW2 = "      // 与下拉显示保持一致：优先用户选择的库，其次连接默认库\n      const targetDb = currentDb || conn?.database || undefined;"
assert OLD2 in s, "targetDb 未匹配"
s = s.replace(OLD2, NEW2, 1)

# 3) 库列表加载后校验 currentDb 是否属于当前连接
OLD3 = """  // 库下拉
  useEffect(() => {
    if (!connId) return;
    listDatabases(connId)
      .then(setDbOptions)
      .catch(() => setDbOptions([]));
  }, [connId]);"""
NEW3 = """  // 库下拉
  useEffect(() => {
    if (!connId) return;
    listDatabases(connId)
      .then((dbs) => {
        const list = dbs ?? [];
        setDbOptions(list);
        // 校验 localStorage 里的库是否属于当前连接，否则回退
        const saved = localStorage.getItem("omni.currentDb") || "";
        if (list.length && !list.includes(saved)) {
          const fallback = list.includes(conn?.database ?? "") ? conn!.database! : list[0];
          setCurrentDb(fallback);
          localStorage.setItem("omni.currentDb", fallback);
        } else if (!saved && list.length) {
          setCurrentDb(conn?.database || list[0]);
        }
      })
      .catch(() => setDbOptions([]));
    // conn?.database 作为回退依据
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId]);"""
assert OLD3 in s, "库下拉未匹配"
s = s.replace(OLD3, NEW3, 1)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
