# -*- coding: utf-8 -*-
"""数据页工具栏：去掉表名、加长 WHERE、按钮图标化。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDataGrid.tsx"
s = io.open(P, encoding="utf-8").read()

START = "      {/* 工具栏 */}"
END = "\n      {/* 表格（右键提供导入/导出） */}"
i = s.index(START)
j = s.index(END)

NEW = '''      {/* 工具栏（表名已在 tab 上显示，此处不再重复） */}
      <div className="flex items-center gap-2 border-b border-line px-2 py-1">
        {/* WHERE 条件：自己写 WHERE 之后的部分，占满可用宽度 */}
        <div className="flex min-w-0 flex-1 items-center gap-1">
          <span className="shrink-0 font-mono text-[11px] text-content-faint">WHERE</span>
          <Input
            size="small"
            value={whereInput}
            onChange={(e) => setWhereInput(e.target.value)}
            onPressEnter={applyWhere}
            placeholder="state = 1 AND created_time > '2026-01-01'"
            className="font-mono text-xs"
            allowClear
            onClear={() => {
              setWhereInput("");
              setAppliedWhere("");
              setOffset(0);
              load(0, appliedFilters, "");
            }}
          />
          <button
            type="button"
            onClick={applyWhere}
            disabled={whereInput.trim() === appliedWhere}
            className="shrink-0 cursor-pointer rounded px-2 py-1 text-[11px] font-medium text-primary-light transition-colors hover:bg-primary-subtle disabled:cursor-default disabled:text-content-faint disabled:hover:bg-transparent"
            title="应用条件（Enter）"
          >
            应用
          </button>
          {appliedWhere && (
            <span className="shrink-0 rounded bg-primary-subtle px-1.5 py-0.5 text-[10px] text-primary-light">
              已筛选
            </span>
          )}
        </div>

        {/* 右侧操作：全部图标化 */}
        <div className="ml-auto flex shrink-0 items-center gap-0.5">
          {hasFilterInput && (
            <>
              <button
                type="button"
                onClick={applyFilters}
                className="cursor-pointer rounded px-2 py-1 text-[11px] text-primary-light transition-colors hover:bg-primary-subtle"
              >
                全表筛选
              </button>
              <button
                type="button"
                onClick={clearFilters}
                className="cursor-pointer rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
              >
                清除
              </button>
            </>
          )}

          {selectedRows.size > 0 && (
            <button
              type="button"
              onClick={batchDelete}
              className="flex cursor-pointer items-center gap-1 rounded px-1.5 py-1 text-[11px] text-danger transition-colors hover:bg-danger/10"
              title={`删除选中 ${selectedRows.size} 行`}
            >
              <Trash2 className="h-3.5 w-3.5" />
              {selectedRows.size}
            </button>
          )}

          <IconBtn title="新增行" onClick={openInsert}>
            <Plus className="h-3.5 w-3.5" />
          </IconBtn>

          <IconBtn
            title="复制选中行为 INSERT 语句"
            disabled={selectedRows.size === 0}
            onClick={copyInsert}
          >
            <Copy className="h-3.5 w-3.5" />
          </IconBtn>

          <Dropdown
            trigger={["click"]}
            placement="bottomRight"
            menu={{
              items: [
                { key: "ddl", label: "导出为 DDL", icon: <FileCode className="h-3.5 w-3.5" /> },
                { key: "export", label: "导出向导…", icon: <Download className="h-3.5 w-3.5" /> },
                { key: "import", label: "导入向导…", icon: <Upload className="h-3.5 w-3.5" /> },
              ],
              onClick: ({ key }) => {
                if (key === "ddl") showDDL();
                else if (key === "export") setExportVisible(true);
                else if (key === "import") setImportVisible(true);
              },
            }}
          >
            <IconBtn title="导入 / 导出">
              <MoreHorizontal className="h-3.5 w-3.5" />
            </IconBtn>
          </Dropdown>

          <Popover
            trigger="click"
            placement="bottomRight"
            content={
              <div className="w-56">
                <div className="mb-2 flex items-center justify-between">
                  <span className="text-xs text-content-muted">显示列</span>
                  <button
                    type="button"
                    onClick={() => setHiddenCols(new Set())}
                    className="cursor-pointer text-xs text-primary-light hover:text-primary"
                  >
                    全部显示
                  </button>
                </div>
                <div className="max-h-72 overflow-auto pr-1">
                  <Checkbox.Group
                    value={visibleColumns.map((c) => c.name)}
                    onChange={(vals) => {
                      const shown = new Set(vals as string[]);
                      setHiddenCols(
                        new Set(
                          (data?.columns ?? [])
                            .filter((c) => !shown.has(c.name))
                            .map((c) => c.name)
                        )
                      );
                    }}
                    className="flex flex-col gap-1"
                  >
                    {(data?.columns ?? []).map((c) => (
                      <Checkbox key={c.name} value={c.name}>
                        <span className="font-mono text-xs">{c.name}</span>
                      </Checkbox>
                    ))}
                  </Checkbox.Group>
                </div>
              </div>
            }
          >
            <button
              type="button"
              className="flex cursor-pointer items-center gap-1 rounded px-1.5 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
              title="显示/隐藏列"
            >
              <Columns3 className="h-3.5 w-3.5" />
              {hiddenCols.size > 0 && (
                <span className="font-mono text-[10px]">
                  {visibleColumns.length}/{data?.columns.length ?? 0}
                </span>
              )}
            </button>
          </Popover>

          <IconBtn title="刷新" onClick={() => load(offset)}>
            <RefreshCw className="h-3.5 w-3.5" />
          </IconBtn>

          <span className="ml-1.5 flex items-center gap-1 border-l border-line pl-2 text-[11px] text-content-muted">
            自动提交
            <Switch size="small" checked={autoCommit} onChange={(v) => setAutoCommit(v)} />
          </span>
        </div>
      </div>
'''

s = s[:i] + NEW + s[j:]

# IconBtn 小组件（文件末尾追加）
if "function IconBtn" not in s:
    s = s.rstrip() + '''

/** 轻量图标按钮（与整体风格一致）。 */
function IconBtn({
  title,
  onClick,
  disabled,
  children,
}: {
  title: string;
  onClick?: () => void;
  disabled?: boolean;
  children: React.ReactNode;
}) {
  return (
    <button
      type="button"
      title={title}
      aria-label={title}
      disabled={disabled}
      onClick={onClick}
      className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-secondary transition-colors hover:bg-surface-raised hover:text-content disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
    >
      {children}
    </button>
  );
}
'''

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
