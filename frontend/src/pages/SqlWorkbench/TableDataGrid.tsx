import { toastError } from "../../lib/toast";
import { MI } from "../../components/ui/menuIcons";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import {
  Copy,
  Plus,
  Trash2,
  ChevronLeft,
  ChevronRight,
  RefreshCw,
  KeyRound,
  Play,
  MoreHorizontal,
  Columns3,
} from "lucide-react";
import {
  App,
  AutoComplete,
  Button,
  Checkbox,
  Dropdown,
  Input,
  Modal,
  Popover,
  Select,
  Switch,
  Table as AntTable,
} from "antd";
import {
  pageTable,
  updateRow,
  insertRow,
  deleteRow,
  tableDDL,
} from "../../api/database";
import type { TableData } from "../../api/database";
import { useSettingsStore } from "../../stores/settingsStore";
import {
  formatDisplay,
  isNumericType,
  parseValue,
  quoteIdent,
  sqlVal,
} from "./exportFormats";

/** 表格行：__idx 为原始行索引（用于编辑/删除定位），values 为单元格值。 */
interface RowData {
  __idx: number;
  values: unknown[];
}

interface Props {
  connId: string;
  /** 连接类型：mysql / clickhouse 用反引号，其余用双引号 */
  connType?: string;
  schema: string;
  table: string;
  /** 表级操作（改结构 / 删表）：挂在工具行最右侧，页面不再单独占一行 */
  actions?: ReactNode;
}

export default function TableDataGrid({
  connId,
  connType,
  schema,
  table,
  actions,
}: Props) {
  const pageSize = useSettingsStore((s) => s.pageSize);
  const nullDisplay = useSettingsStore((s) => s.nullDisplay);
  const [data, setData] = useState<TableData | null>(null);
  const [offset, setOffset] = useState(0);
  const [editing, setEditing] = useState<{ row: number; col: number } | null>(null);
  const [editValue, setEditValue] = useState("");
  const [insertVisible, setInsertVisible] = useState(false);
  const [insertValues, setInsertValues] = useState<Record<string, string>>({});
  const [ddlVisible, setDdlVisible] = useState(false);
  const [ddl, setDdl] = useState("");
  const [selectedRows, setSelectedRows] = useState<Set<number>>(new Set());
  // 隐藏的列（列显示控制）
  const [hiddenCols, setHiddenCols] = useState<Set<string>>(new Set());
  const visibleColumns = (data?.columns ?? []).filter((c) => !hiddenCols.has(c.name));
  // 原始 WHERE 条件（WHERE 之后的部分）
  const [whereInput, setWhereInput] = useState("");
  const [appliedWhere, setAppliedWhere] = useState("");
  const [autoCommit, setAutoCommit] = useState(true);
  // 表格区域高度（让表头和横向滚动条始终留在视口内）
  const bodyRef = useRef<HTMLDivElement>(null);
  const [bodyHeight, setBodyHeight] = useState(0);
  const { message } = App.useApp();

  const load = (o: number, w: string = appliedWhere) => {
    pageTable(connId, schema, table, o, pageSize, undefined, w)
      .then(setData)
      .catch((e) => toastError("加载数据失败", e));
  };

  /** 应用手写的 WHERE 条件 */
  const applyWhere = () => {
    const w = whereInput.trim();
    setAppliedWhere(w);
    setOffset(0);
    load(0, w);
  };

  useEffect(() => {
    setOffset(0);
    load(0, "");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId, schema, table]);

  // 表格区域高度随窗口/侧栏变化，交给 AntTable 的 scroll.y 管纵向，
  // 这样横向滚动条固定在视口底部，不用滚到底才能横向拖动
  useEffect(() => {
    const el = bodyRef.current;
    if (!el) return;
    const sync = () => setBodyHeight(el.clientHeight);
    const ro = new ResizeObserver(sync);
    ro.observe(el);
    sync();
    return () => ro.disconnect();
  }, []);

  const pkNames = useMemo(() => {
    if (!data) return [];
    return data.columns.filter((c) => c.primaryKey).map((c) => c.name);
  }, [data]);

  const totalPages = data ? Math.max(1, Math.ceil(data.total / pageSize)) : 1;
  const curPage = Math.floor(offset / pageSize) + 1;

  const filteredRows = useMemo(() => {
    if (!data) return [];
    return data.rows.map((row, idx) => ({ row, idx }));
  }, [data]);

  /**
   * WHERE 智能提示：只提示本表字段（外加少量常用关键字），
   * 按光标前正在输入的那个词做前缀过滤；ORDER BY 也在这条输入框里写。
   */
  const suggestions = useMemo(() => {
    const word = /([A-Za-z0-9_$#\u4e00-\u9fa5]*)$/.exec(whereInput)?.[1] ?? "";
    const cols = (data?.columns ?? []).map((c) => ({
      value: c.name,
      comment: c.comment ?? "",
    }));
    const keywords = [
      "AND", "OR", "NOT", "LIKE", "IN", "IS NULL", "IS NOT NULL",
      "BETWEEN", "ORDER BY", "ASC", "DESC",
    ].map((k) => ({ value: k, comment: "关键字" }));
    const all = [...cols, ...keywords];
    if (!word) return all.slice(0, 40);
    const up = word.toUpperCase();
    return all.filter((s) => s.value.toUpperCase().startsWith(up)).slice(0, 40);
  }, [data, whereInput]);

  const batchDelete = () => {
    if (!data || selectedRows.size === 0) return;
    const targets = Array.from(selectedRows).map((ri) => data.rows[ri]);
    if (pkNames.length === 0) {
      message.warning("该表无主键，无法批量删除");
      return;
    }
    let done = 0;
    targets.forEach((row) => {
      const where: Record<string, unknown> = {};
      pkNames.forEach((pk) => {
        const idx = data.columns.findIndex((c) => c.name === pk);
        if (idx >= 0) where[pk] = row[idx];
      });
      deleteRow(connId, schema, table, where)
        .then(() => {
          done += 1;
          if (done === targets.length) {
            message.success(`已删除 ${done} 行`);
            setSelectedRows(new Set());
            load(offset);
          }
        })
        .catch((e) => toastError(e));
    });
  };

  const beginEdit = (row: number, col: number) => {
    setEditing({ row, col });
    setEditValue(formatDisplay(data!.rows[row][col]));
  };

  const saveEdit = () => {
    if (!editing || !data) return;
    const row = data.rows[editing.row];
    const col = data.columns[editing.col];
    const where: Record<string, unknown> = {};
    pkNames.forEach((pk) => {
      const idx = data.columns.findIndex((c) => c.name === pk);
      if (idx >= 0) where[pk] = row[idx];
    });
    if (Object.keys(where).length === 0) {
      message.warning("该表无主键，无法定位行");
      setEditing(null);
      return;
    }
    updateRow(connId, schema, table, { [col.name]: parseValue(editValue) }, where)
      .then(() => {
        message.success("已更新");
        load(offset);
      })
      .catch((e) => {
        toastError("更新失败", e);
      });
    setEditing(null);
  };

  const removeRow = (rowIdx: number) => {
    if (!data) return;
    const row = data.rows[rowIdx];
    const where: Record<string, unknown> = {};
    pkNames.forEach((pk) => {
      const idx = data.columns.findIndex((c) => c.name === pk);
      if (idx >= 0) where[pk] = row[idx];
    });
    if (Object.keys(where).length === 0) {
      message.warning("该表无主键，无法删除");
      return;
    }
    deleteRow(connId, schema, table, where)
      .then(() => {
        message.success("已删除");
        load(offset);
      })
      .catch((e) => {
        toastError("删除失败", e);
      });
  };

  const openInsert = () => {
    setInsertValues({});
    setInsertVisible(true);
  };

  const doInsert = () => {
    if (!data) return;
    // MySQL / PG 的主键通常是自增列，插入时隐藏；ClickHouse 的排序键没有自增，
    // 省略会写入类型默认值（如 0 / 1970-01-01），必须让用户填写。
    const cols = data.columns
      .filter((c) => connType === "clickhouse" || !c.primaryKey)
      .map((c) => c.name);
    const values = cols.map((c) => parseValue(insertValues[c] ?? ""));
    insertRow(connId, schema, table, cols, values)
      .then(() => {
        message.success("已插入");
        setInsertVisible(false);
        load(offset);
      })
      .catch((e) => {
        toastError("插入失败", e);
      });
  };

  const showDDL = () => {
    tableDDL(connId, schema, table)
      .then(setDdl)
      .catch((e) => {
        toastError("获取建表语句失败", e);
      });
    setDdlVisible(true);
  };

  const copyInsert = () => {
    if (!data || selectedRows.size === 0) {
      message.warning("请先勾选行");
      return;
    }
    // 标识符引用按方言：MySQL / ClickHouse 反引号，PG / 达梦 双引号
    const qi = (n: string) => quoteIdent(n, connType);
    const target = schema ? `${qi(schema)}.${qi(table)}` : qi(table);
    const cols = data.columns.map((c) => qi(c.name)).join(", ");
    const lines = Array.from(selectedRows).map((idx) => {
      const row = data.rows[idx];
      const vals = row
        .map((v, i) => sqlVal(v, connType, data.columns[i]?.dataType ?? ""))
        .join(", ");
      return `INSERT INTO ${target} (${cols}) VALUES (${vals});`;
    });
    navigator.clipboard
      .writeText(lines.join("\n"))
      .then(() => message.success("已复制 INSERT 语句"))
      .catch((e) => toastError(e));
  };

  return (
    <div className="flex h-full flex-col bg-surface">
      {/* 工具栏（表名已在 tab 上显示，此处不再重复） */}
      <div className="flex items-center gap-2 border-b border-line px-2 py-1">
        {/* WHERE 条件：自己写 WHERE 之后的部分，占满可用宽度 */}
        <div className="flex min-w-0 flex-1 items-center gap-1">
          <span className="shrink-0 font-mono text-[11px] text-content-faint">WHERE</span>
          <AutoComplete
            size="small"
            value={whereInput}
            options={suggestions.map((s) => ({
              value: s.value,
              label: (
                <div className="flex w-full min-w-0 items-center justify-between gap-2 overflow-hidden">
                  <span className="truncate font-mono text-xs">{s.value}</span>
                  {s.comment && (
                    <span className="max-w-[45%] shrink-0 truncate text-[11px] text-content-muted">
                      {s.comment}
                    </span>
                  )}
                </div>
              ),
            }))}
            filterOption={false}
            popupMatchSelectWidth={280}
            onChange={setWhereInput}
            onSelect={(val) =>
              // 用选中的词替换光标前正在输入的那个词
              setWhereInput((prev) =>
                prev.replace(/[A-Za-z0-9_$#\u4e00-\u9fa5]*$/, String(val))
              )
            }
            onKeyDown={(e) => {
              if (e.key === "Enter") applyWhere();
            }}
            placeholder="state = 1 AND name LIKE 'x%' ORDER BY created_time DESC"
            className="font-mono text-xs"
            allowClear
            onClear={() => {
              setWhereInput("");
              setAppliedWhere("");
              setOffset(0);
              load(0, "");
            }}
          />
          <button
            type="button"
            onClick={applyWhere}
            disabled={whereInput.trim() === appliedWhere}
            className="flex shrink-0 cursor-pointer items-center rounded px-1.5 py-1 text-primary-light transition-colors hover:bg-primary-subtle disabled:cursor-default disabled:text-content-faint disabled:hover:bg-transparent"
            title="执行（Enter）"
            aria-label="执行"
          >
            <Play className="h-3.5 w-3.5" />
          </button>
          {appliedWhere && (
            <span className="shrink-0 rounded bg-primary-subtle px-1.5 py-0.5 text-[10px] text-primary-light">
              已筛选
            </span>
          )}
        </div>

        {/* 右侧操作：全部图标化 */}
        <div className="ml-auto flex shrink-0 items-center gap-0.5">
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
                { key: "ddl", label: "导出为 DDL", icon: MI.ddl },
              ],
              onClick: ({ key }) => {
                if (key === "ddl") showDDL();
              },
            }}
          >
            <IconBtn title="导出建表语句">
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

          {actions && (
            <span className="ml-1.5 flex items-center gap-0.5 border-l border-line pl-2">
              {actions}
            </span>
          )}
        </div>
      </div>

      {/* 表格（右键提供结构导出与复制 INSERT） */}
      <Dropdown
        trigger={["contextMenu"]}
        menu={{
          items: [
            { key: "ddl", label: "导出为 DDL", icon: MI.ddl },
            { type: "divider" as const },
            {
              key: "copyInsert",
              label: `复制 INSERT${selectedRows.size ? `（${selectedRows.size} 行）` : ""}`,
              icon: MI.copy,
              disabled: selectedRows.size === 0,
            },
          ],
          onClick: ({ key }) => {
            if (key === "ddl") showDDL();
            else if (key === "copyInsert") copyInsert();
          },
        }}
      >
        <div ref={bodyRef} className="min-h-0 flex-1 overflow-hidden">
          <AntTable<RowData>
            size="small"
            rowKey="__idx"
            loading={!data}
            dataSource={filteredRows.map(({ row, idx }) => ({ __idx: idx, values: row }))}
            pagination={false}
            scroll={{ x: "max-content", y: Math.max(120, bodyHeight - 56) }}
            rowSelection={{
              selectedRowKeys: [...selectedRows],
              onSelect: (record, selected) =>
                setSelectedRows((s) => {
                  const next = new Set(s);
                  if (selected) next.add(record.__idx);
                  else next.delete(record.__idx);
                  return next;
                }),
              onSelectAll: (_sel, rows) =>
                setSelectedRows(new Set(rows.map((r) => r.__idx))),
            }}
            columns={[
              {
                title: "#",
                width: 70,
                align: "right",
                render: (_v, _r, i) => (
                  <span className="font-mono text-xs text-content-faint">{offset + i + 1}</span>
                ),
              },
              ...visibleColumns.map((c) => ({
                key: c.name,
                // 列头：字段名 + 注释（注释是达梦/MySQL 里最实用的信息），
                // 超宽省略，悬停用原生 title 显示完整「字段名 — 注释」
                title: (
                  <div
                    className="flex min-w-0 items-center gap-1"
                    title={c.comment ? `${c.name} — ${c.comment}` : c.name}
                  >
                    {c.primaryKey && <KeyRound className="h-3 w-3 shrink-0 text-warning" />}
                    <span className="shrink-0 truncate font-mono">{c.name}</span>
                    {c.comment && (
                      <span className="min-w-0 truncate text-[10px] font-normal text-content-faint">
                        {c.comment}
                      </span>
                    )}
                  </div>
                ),
                render: (_v: unknown, r: RowData) => {
                  const idx = r.__idx;
                  // 列可能被隐藏，需按列名回到原始索引取值
                  const ci = (data?.columns ?? []).findIndex((x) => x.name === c.name);
                  const value = r.values[ci];
                  const isEditing = editing?.row === idx && editing?.col === ci;
                  if (isEditing) {
                    return (
                      <Input
                        autoFocus
                        size="small"
                        type={isNumericType(c.dataType) ? "number" : "text"}
                        value={editValue}
                        onChange={(e) => setEditValue(e.target.value)}
                        onBlur={saveEdit}
                        onKeyDown={(e) => {
                          if (e.key === "Enter") saveEdit();
                          if (e.key === "Escape") setEditing(null);
                        }}
                        className="font-mono"
                      />
                    );
                  }
                  return (
                    <span
                      onDoubleClick={() => beginEdit(idx, ci)}
                      className={`block max-w-[320px] truncate font-mono ${
                        value === null || value === undefined
                          ? "text-content-faint italic"
                          : "text-content"
                      }`}
                    >
                      {value === null || value === undefined
                        ? nullDisplay
                        : formatDisplay(value)}
                    </span>
                  );
                },
              })),
              {
                title: "",
                width: 60,
                align: "center" as const,
                render: (_v, r) => (
                  <button
                    type="button"
                    onClick={() => removeRow(r.__idx)}
                    className="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-danger/10 hover:text-danger"
                    aria-label="删除行"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                ),
              },
            ]}
          />
        </div>
      </Dropdown>

      {/* 分页 */}
      <div className="flex items-center justify-between border-t border-line px-3 py-1.5">
        <span className="text-xs text-content-muted">
          共 <span className="font-mono text-content">{data?.total ?? 0}</span> 行
          <span className="mx-1.5 text-content-faint">·</span>
          第 {curPage} / {totalPages} 页
        </span>
        <div className="flex items-center gap-1">
          <Button
            size="small"
            type="text"
            disabled={offset === 0}
            icon={<ChevronLeft className="h-4 w-4" />}
            onClick={() => {
              const o = Math.max(0, offset - pageSize);
              setOffset(o);
              load(o);
            }}
          />
          <Button
            size="small"
            type="text"
            disabled={offset + pageSize >= (data?.total ?? 0)}
            icon={<ChevronRight className="h-4 w-4" />}
            onClick={() => {
              const o = offset + pageSize;
              setOffset(o);
              load(o);
            }}
          />
        </div>
      </div>

      {/* 新增行对话框 */}
      <Modal
        open={insertVisible}
        title={`插入行 - ${table}`}
        onCancel={() => setInsertVisible(false)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setInsertVisible(false)}>取消</Button>
            <Button type="primary" onClick={doInsert}>插入</Button>
          </div>
        }
      >
        <div className="max-h-96 space-y-2 overflow-auto">
          {data?.columns
            .filter((c) => connType === "clickhouse" || !c.primaryKey)
            .map((c) => (
              <div key={c.name} className="flex items-center gap-2">
                <label className="w-32 shrink-0 text-right font-mono text-sm text-content-secondary">
                  {c.name}
                </label>
                <Input
                  placeholder={c.dataType}
                  value={insertValues[c.name] ?? ""}
                  onChange={(e) =>
                    setInsertValues((s) => ({ ...s, [c.name]: e.target.value }))
                  }
                />
              </div>
            ))}
        </div>
      </Modal>

      {/* DDL 对话框 */}
      <Modal
        open={ddlVisible}
        title={`建表语句 - ${table}`}
        onCancel={() => setDdlVisible(false)}
        footer={null}
        width={720}
      >
        <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded bg-surface p-3 font-mono text-xs text-content">
          {ddl}
        </pre>
      </Modal>
    </div>
  );
}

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
