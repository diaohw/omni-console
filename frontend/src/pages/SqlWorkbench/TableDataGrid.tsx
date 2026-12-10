import { toastError } from "../../lib/toast";
import { useEffect, useMemo, useState } from "react";
import {
  Copy,
  Plus,
  Trash2,
  ChevronLeft,
  ChevronRight,
  RefreshCw,
  KeyRound,
  Download,
  Upload,
  FileCode,
  MoreHorizontal,
  Columns3,
} from "lucide-react";
import {
  App,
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
  execDatabase,
} from "../../api/database";
import type { TableData } from "../../api/database";
import { useSettingsStore } from "../../stores/settingsStore";

type ExportFormat = "csv" | "json" | "xml" | "html" | "sql" | "xlsx";

/** 表格行：__idx 为原始行索引（用于编辑/删除定位），values 为单元格值。 */
interface RowData {
  __idx: number;
  values: unknown[];
}

interface Props {
  connId: string;
  /** 连接类型：mysql 用反引号，其余用双引号 */
  connType?: string;
  schema: string;
  table: string;
}

export default function TableDataGrid({ connId, connType, schema, table }: Props) {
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
  const [filters, setFilters] = useState<Record<string, string>>({});
  // 隐藏的列（列显示控制）
  const [hiddenCols, setHiddenCols] = useState<Set<string>>(new Set());
  const visibleColumns = (data?.columns ?? []).filter((c) => !hiddenCols.has(c.name));
  // 已提交到后端的筛选条件（点「全表筛选」后生效）
  const [appliedFilters, setAppliedFilters] = useState<Record<string, string>>({});
  // 原始 WHERE 条件（WHERE 之后的部分）
  const [whereInput, setWhereInput] = useState("");
  const [appliedWhere, setAppliedWhere] = useState("");
  const [autoCommit, setAutoCommit] = useState(true);
  // 导出/导入向导
  const [exportVisible, setExportVisible] = useState(false);
  const [exportFormat, setExportFormat] = useState<ExportFormat>("csv");
  const [importVisible, setImportVisible] = useState(false);
  const [importing, setImporting] = useState(false);
  const { message } = App.useApp();

  const load = (
    o: number,
    f: Record<string, string> = appliedFilters,
    w: string = appliedWhere
  ) => {
    pageTable(connId, schema, table, o, pageSize, f, w)
      .then(setData)
      .catch((e) => toastError("加载数据失败", e));
  };

  /** 应用手写的 WHERE 条件 */
  const applyWhere = () => {
    const w = whereInput.trim();
    setAppliedWhere(w);
    setOffset(0);
    load(0, appliedFilters, w);
  };

  useEffect(() => {
    setOffset(0);
    load(0, {});
  }, [connId, schema, table]);

  const hasFilterInput = Object.values(filters).some((v) => v !== "");

  // 后端全表筛选
  const applyFilters = () => {
    setAppliedFilters(filters);
    setOffset(0);
    load(0, filters);
  };

  const clearFilters = () => {
    setFilters({});
    setAppliedFilters({});
    setOffset(0);
    load(0, {});
  };

  const pkNames = useMemo(() => {
    if (!data) return [];
    return data.columns.filter((c) => c.primaryKey).map((c) => c.name);
  }, [data]);

  const totalPages = data ? Math.max(1, Math.ceil(data.total / pageSize)) : 1;
  const curPage = Math.floor(offset / pageSize) + 1;

  const filteredRows = useMemo(() => {
    if (!data) return [];
    return data.rows
      .map((row, idx) => ({ row, idx }))
      .filter(({ row }) => {
        return data.columns.every((c, ci) => {
          const f = filters[c.name];
          if (!f) return true;
          return formatDisplay(row[ci]).toLowerCase().includes(f.toLowerCase());
        });
      });
  }, [data, filters]);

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
    const cols = data.columns
      .filter((c) => !c.primaryKey)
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

  const doExport = async () => {
    if (!data) return;
    const base = `table_${table}`;
    const headers = data.columns.map((c) => c.name);
    const objects = data.rows.map((row) => {
      const obj: Record<string, unknown> = {};
      data.columns.forEach((c, ci) => {
        obj[c.name] = row[ci];
      });
      return obj;
    });
    try {
      switch (exportFormat) {
        case "csv":
          downloadFile(
            `${base}.csv`,
            [headers.join(","), ...data.rows.map((r) => r.map(csvCell).join(","))].join("\n")
          );
          break;
        case "json":
          downloadFile(`${base}.json`, JSON.stringify(objects, null, 2));
          break;
        case "sql": {
          const cols = headers.join(", ");
          const lines = data.rows.map(
            (r) => `INSERT INTO \`${table}\` (${cols}) VALUES (${r.map(sqlVal).join(", ")});`
          );
          downloadFile(`${base}.sql`, lines.join("\n"));
          break;
        }
        case "xml": {
          const body = objects
            .map(
              (o) =>
                "  <row>\n" +
                Object.entries(o)
                  .map(
                    ([k, v]) =>
                      `    <${k}>${escapeXml(formatDisplay(v))}</${k}>`
                  )
                  .join("\n") +
                "\n  </row>"
            )
            .join("\n");
          downloadFile(`${base}.xml`, `<?xml version="1.0" encoding="UTF-8"?>\n<rows>\n${body}\n</rows>`);
          break;
        }
        case "html": {
          downloadFile(`${base}.html`, buildHtmlTable(headers, data.rows, table));
          break;
        }
        case "xlsx": {
          const XLSX = await import("xlsx");
          const ws = XLSX.utils.aoa_to_sheet([
            headers,
            ...data.rows.map((r) => r.map((v) => (v === null || v === undefined ? "" : formatDisplay(v)))),
          ]);
          const wb = XLSX.utils.book_new();
          XLSX.utils.book_append_sheet(wb, ws, table.slice(0, 31));
          XLSX.writeFile(wb, `${base}.xlsx`);
          break;
        }
      }
      message.success(`已导出 ${exportFormat.toUpperCase()}`);
      setExportVisible(false);
    } catch (e) {
      toastError("导出失败", e);
    }
  };

  const copyInsert = () => {
    if (!data || selectedRows.size === 0) {
      message.warning("请先勾选行");
      return;
    }
    // 标识符引用按方言：MySQL 反引号，PG / 达梦 双引号
    const qi = (n: string) => (connType === "mysql" ? `\`${n}\`` : `"${n}"`);
    const target = schema ? `${qi(schema)}.${qi(table)}` : qi(table);
    const cols = data.columns.map((c) => qi(c.name)).join(", ");
    const lines = Array.from(selectedRows).map((idx) => {
      const row = data.rows[idx];
      const vals = row.map(sqlVal).join(", ");
      return `INSERT INTO ${target} (${cols}) VALUES (${vals});`;
    });
    navigator.clipboard
      .writeText(lines.join("\n"))
      .then(() => message.success("已复制 INSERT 语句"))
      .catch((e) => toastError(e));
  };

  /** 导入文件（csv / json / sql / xlsx） */
  const doImport = async (file: File) => {
    if (!data) return;
    setImporting(true);
    const ext = file.name.split(".").pop()?.toLowerCase() ?? "";
    const cols = data.columns.filter((c) => !c.primaryKey).map((c) => c.name);
    try {
      if (ext === "sql") {
        const sqlText = await file.text();
        const statements = sqlText
          .split(/;\s*(?:\r?\n|$)/)
          .map((s) => s.trim())
          .filter(Boolean);
        for (const stmt of statements) {
          await execDatabase(connId, stmt);
        }
        message.success(`已执行 ${statements.length} 条 SQL`);
      } else if (ext === "xlsx" || ext === "xls") {
        const XLSX = await import("xlsx");
        const wb = XLSX.read(await file.arrayBuffer());
        const ws = wb.Sheets[wb.SheetNames[0]];
        const rows = XLSX.utils.sheet_to_json<unknown[]>(ws, { header: 1 });
        if (rows.length < 2) {
          message.warning("文件内容为空");
          return;
        }
        const header = (rows[0] as unknown[]).map((h) => String(h ?? ""));
        const map = cols.map((c) => header.indexOf(c));
        let n = 0;
        for (const r of rows.slice(1)) {
          const arr = r as unknown[];
          const values = map.map((i) => (i >= 0 ? parseValue(String(arr[i] ?? "")) : null));
          await insertRow(connId, schema, table, cols, values);
          n += 1;
        }
        message.success(`已导入 ${n} 行`);
      } else if (ext === "json") {
        const parsed = JSON.parse(await file.text()) as Record<string, unknown>[];
        if (!Array.isArray(parsed)) {
          message.error("JSON 需为对象数组");
          return;
        }
        let n = 0;
        for (const obj of parsed) {
          const values = cols.map((c) => parseValue(String(obj[c] ?? "")));
          await insertRow(connId, schema, table, cols, values);
          n += 1;
        }
        message.success(`已导入 ${n} 行`);
      } else {
        const text = await file.text();
        const lines = text.split(/\r?\n/).filter(Boolean);
        if (lines.length < 2) {
          message.warning("CSV 内容为空");
          return;
        }
        let n = 0;
        for (const line of lines.slice(1)) {
          const values = line
            .split(",")
            .map((v) => parseValue(v.replace(/^"|"$/g, "")));
          await insertRow(connId, schema, table, cols, values);
          n += 1;
        }
        message.success(`已导入 ${n} 行`);
      }
      setImportVisible(false);
      setTimeout(() => load(offset), 500);
    } catch (e) {
      toastError("导入失败", e);
    } finally {
      setImporting(false);
    }
  };

  return (
    <div className="flex h-full flex-col bg-surface">
      {/* 工具栏（表名已在 tab 上显示，此处不再重复） */}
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

      {/* 表格（右键提供导入/导出） */}
      <Dropdown
        trigger={["contextMenu"]}
        menu={{
          items: [
            { key: "ddl", label: "导出为 DDL", icon: <FileCode className="h-3.5 w-3.5" /> },
            { key: "export", label: "导出向导…", icon: <Download className="h-3.5 w-3.5" /> },
            { key: "import", label: "导入向导…", icon: <Upload className="h-3.5 w-3.5" /> },
            { type: "divider" as const },
            {
              key: "copyInsert",
              label: `复制 INSERT${selectedRows.size ? `（${selectedRows.size} 行）` : ""}`,
              disabled: selectedRows.size === 0,
            },
          ],
          onClick: ({ key }) => {
            if (key === "ddl") showDDL();
            else if (key === "export") setExportVisible(true);
            else if (key === "import") setImportVisible(true);
            else if (key === "copyInsert") copyInsert();
          },
        }}
      >
        <div className="min-h-0 flex-1 overflow-auto">
          <AntTable<RowData>
            size="small"
            rowKey="__idx"
            loading={!data}
            dataSource={filteredRows.map(({ row, idx }) => ({ __idx: idx, values: row }))}
            pagination={false}
            scroll={{ x: "max-content" }}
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
                title: (
                  <div className="min-w-[100px]">
                    <div className="flex items-center gap-1 whitespace-nowrap">
                      {c.primaryKey && <KeyRound className="h-3 w-3 shrink-0 text-warning" />}
                      <span>{c.name}</span>
                    </div>
                    <Input
                      size="small"
                      value={filters[c.name] ?? ""}
                      onChange={(e) => setFilters((s) => ({ ...s, [c.name]: e.target.value }))}
                      placeholder="筛选"
                      className="mt-1"
                    />
                  </div>
                ),
                key: c.name,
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
            .filter((c) => !c.primaryKey)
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

      {/* 导出向导 */}
      <Modal
        open={exportVisible}
        title={`导出向导 · ${table}`}
        onCancel={() => setExportVisible(false)}
        onOk={doExport}
        okText="导出"
        destroyOnHidden
      >
        <div className="space-y-4 pt-2">
          <div>
            <label className="mb-1.5 block text-sm text-content-secondary">导出格式</label>
            <Select
              value={exportFormat}
              onChange={(v) => setExportFormat(v as ExportFormat)}
              style={{ width: "100%" }}
              options={[
                { label: "CSV（逗号分隔）", value: "csv" },
                { label: "JSON（对象数组）", value: "json" },
                { label: "XML", value: "xml" },
                { label: "HTML（网页表格）", value: "html" },
                { label: "SQL（INSERT 语句）", value: "sql" },
                { label: "Excel（.xlsx）", value: "xlsx" },
              ]}
            />
          </div>
          <p className="text-xs text-content-faint">
            将导出当前页 {data?.rows.length ?? 0} 行（共 {data?.total ?? 0} 行）。
          </p>
        </div>
      </Modal>

      {/* 导入向导 */}
      <Modal
        open={importVisible}
        title={`导入向导 · ${table}`}
        onCancel={() => setImportVisible(false)}
        footer={null}
        destroyOnHidden
      >
        <div className="space-y-4 pt-2">
          <p className="text-sm text-content-secondary">
            支持 CSV / JSON / SQL / Excel(.xlsx)。CSV 与 Excel 首行需为列名。
          </p>
          <input
            type="file"
            accept=".csv,.json,.sql,.xlsx,.xls"
            disabled={importing}
            onChange={(e) => {
              const file = e.target.files?.[0];
              if (file) void doImport(file);
              e.target.value = "";
            }}
            className="block w-full cursor-pointer rounded-lg border border-line bg-surface px-3 py-2 text-sm text-content file:mr-3 file:cursor-pointer file:rounded file:border-0 file:bg-primary file:px-3 file:py-1 file:text-white"
          />
          {importing && <p className="text-xs text-primary">正在导入…</p>}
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

function formatDisplay(v: unknown): string {
  if (v === null || v === undefined) return "NULL";
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
}

function isNumericType(dataType: string): boolean {
  return /int|float|double|decimal|numeric|real|bigint|smallint|tinyint|number/i.test(
    dataType
  );
}

function parseValue(v: string): unknown {
  if (v === "" || v.toLowerCase() === "null") return null;
  return v;
}

function csvCell(v: unknown): string {
  const s = formatDisplay(v);
  if (s.includes(",") || s.includes('"') || s.includes("\n")) {
    return '"' + s.replace(/"/g, '""') + '"';
  }
  return s;
}

function sqlVal(v: unknown): string {
  if (v === null || v === undefined) return "NULL";
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  return "'" + String(v).replace(/'/g, "''") + "'";
}

function escapeXml(s: string): string {
  return s
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&apos;");
}

function buildHtmlTable(headers: string[], rows: unknown[][], title: string): string {
  const esc = (v: unknown) =>
    formatDisplay(v)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;");
  const head = headers.map((h) => `<th>${esc(h)}</th>`).join("");
  const body = rows
    .map((r) => `<tr>${r.map((v) => `<td>${esc(v)}</td>`).join("")}</tr>`)
    .join("\n");
  return `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<title>${esc(title)}</title>
<style>
  body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;padding:24px;color:#1e293b}
  h1{font-size:18px;margin:0 0 16px}
  table{border-collapse:collapse;width:100%;font-size:13px}
  th,td{border:1px solid #e2e8f0;padding:6px 10px;text-align:left;white-space:nowrap}
  th{background:#f1f5f9;font-weight:600}
  tr:nth-child(even){background:#f8fafc}
</style>
</head>
<body>
<h1>${esc(title)}</h1>
<table>
<thead><tr>${head}</tr></thead>
<tbody>
${body}
</tbody>
</table>
</body>
</html>`;
}

function downloadFile(filename: string, content: string) {
  const blob = new Blob(["\ufeff" + content], { type: "text/plain;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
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
