# -*- coding: utf-8 -*-
"""工具条：去掉「浏览 xxx」，按钮改为与导航一致的轻量风格。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
s = io.open(P, encoding="utf-8").read()

OLD = """            <div className="flex items-center gap-2 border-b border-line px-4 py-2">
            <Button
              type="primary"
              icon={<Play className="h-4 w-4" />}
              loading={running}
              onClick={run}
            >
              执行
            </Button>
            <Button variant="outlined" icon={<Wand2 className="h-4 w-4" />} onClick={formatSql}>
              格式化
            </Button>
            {lastTable && (
              <Button
                variant="outlined"
                icon={<Table className="h-4 w-4" />}
                onClick={() => openObjTab("data", lastTable.schema, lastTable.table)}
              >
                浏览 {lastTable.table}
              </Button>
            )}
            <Dropdown
              menu={{
                items: history.map((h, i) => ({
                  key: String(i),
                  label: h.length > 60 ? h.slice(0, 60) + "…" : h,
                })),
                onClick: ({ key }) => {
                  setSql(history[Number(key)]);
                },
              }}
            >
              <Button type="text" icon={<History className="h-4 w-4" />}>
                历史
              </Button>
            </Dropdown>"""

NEW = """            <div className="flex items-center gap-1 border-b border-line px-2 py-1">
            <button
              type="button"
              onClick={run}
              disabled={running}
              className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] font-medium text-primary-light transition-colors hover:bg-primary-subtle disabled:cursor-wait disabled:opacity-60"
              title="Ctrl+Enter 执行全部"
            >
              <Play className="h-3.5 w-3.5" />
              {running ? "执行中…" : "执行"}
            </button>
            <button
              type="button"
              onClick={formatSql}
              className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
              title="格式化 SQL"
            >
              <Wand2 className="h-3.5 w-3.5" />
              格式化
            </button>
            <Dropdown
              menu={{
                items: history.map((h, i) => ({
                  key: String(i),
                  label: h.length > 60 ? h.slice(0, 60) + "…" : h,
                })),
                onClick: ({ key }) => {
                  setSql(history[Number(key)]);
                },
              }}
            >
              <button
                type="button"
                className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
                title="执行历史"
              >
                <History className="h-3.5 w-3.5" />
                历史
              </button>
            </Dropdown>"""

assert OLD in s, "工具条锚点未匹配"
s = s.replace(OLD, NEW, 1)

# lastTable 已不再用于工具条；保留状态（数据网格「切回」仍可能用到）但避免未使用告警
io.open(P, "w", encoding="utf-8").write(s)
print("ok")
