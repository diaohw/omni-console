# -*- coding: utf-8 -*-
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

OLD = """            {currentDb && (
              <span className="ml-auto font-mono text-xs text-content-faint">
                当前库：{currentDb}
              </span>
            )}"""

NEW = """            {/* 参考 Navicat：连接 / 库 / 模式 三个切换器 */}
            <div className="ml-auto flex items-center gap-1.5">
              {connOptions.length > 1 && (
                <>
                  <span className="text-xs text-content-faint">连接</span>
                  <Select
                    size="small"
                    value={connId}
                    onChange={switchConn}
                    style={{ width: 150 }}
                    options={connOptions.map((c) => ({ label: c.name, value: c.id }))}
                  />
                </>
              )}
              {dbOptions.length > 0 && (
                <>
                  <span className="text-xs text-content-faint">库</span>
                  <Select
                    size="small"
                    value={currentDb || conn?.database || undefined}
                    onChange={switchDb}
                    style={{ width: 150 }}
                    showSearch
                    options={dbOptions.map((d) => ({ label: d, value: d }))}
                  />
                </>
              )}
              {schemaOptions.length > 0 && (
                <>
                  <span className="text-xs text-content-faint">模式</span>
                  <Select
                    size="small"
                    value={currentSchema || undefined}
                    onChange={setCurrentSchema}
                    style={{ width: 130 }}
                    allowClear
                    placeholder="全部"
                    options={schemaOptions.map((x) => ({ label: x, value: x }))}
                  />
                </>
              )}
            </div>"""

assert OLD in s, "锚点未匹配"
s = s.replace(OLD, NEW, 1)

# 补全按 currentSchema 过滤
s = s.replace(
    "        const hints = tableHintsRef.current;",
    "        const allHints = tableHintsRef.current;\n"
    "        const hints = currentSchema\n"
    "          ? allHints.filter((h) => h.schema === currentSchema)\n"
    "          : allHints;",
    1,
)

# 导入
if 'from "../../api/connections"' not in s:
    s = s.replace("import { http }", "import { http }", 1)  # 占位

if "listConnections," not in s and "listConnections }" not in s:
    # 找一个已有 import 块插入
    anchor = 'import {\n  execDatabase,'
    if anchor in s:
        s = s.replace(anchor, 'import { listConnections } from "../../api/connections";\n' + anchor, 1)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
