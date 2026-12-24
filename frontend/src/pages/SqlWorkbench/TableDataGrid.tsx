import { errText, toastError } from "../../lib/toast";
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
  Eye,
  CopyPlus,
  ClipboardPaste,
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
  Switch,
  Table as AntTable,
} from "antd";
import {
  pageTable,
  updateRow,
  insertRow,
  deleteRow,
  tableDDL,
  previewRowChanges,
  applyRowChanges,
} from "../../api/database";
import type {
  TableData,
  RowChange,
  ChangePreview,
  ApplyChangesResult,
} from "../../api/database";
import { useSettingsStore } from "../../stores/settingsStore";
import { useCapability } from "../../api/dialects";
import {
  formatDisplay,
  isNumericType,
  parseValue,
  rowsToCopyText,
  type CopyFormat,
} from "./exportFormats";

/** 待提交变更（autoCommit 关闭时本地暂存，提交前展示 SQL 预览）。 */
interface PendingUpdate {
  rowIdx: number;
  col: string;
  where: Record<string, unknown>;
  set?: Record<string, unknown>;
  /** 使用 DEFAULT 的列 */
  defaults?: string[];
}
interface PendingInsert {
  cols: string[];
  values: unknown[];
}
interface PendingDelete {
  rowIdx: number;
  where: Record<string, unknown>;
}

/** 把本地待提交变更整理为后端的结构化 RowChange 列表（新增 → 更新 → 删除）。 */
function buildPendingRowChanges(
  updates: PendingUpdate[],
  inserts: PendingInsert[],
  deletes: PendingDelete[]
): RowChange[] {
  const changes: RowChange[] = [];
  for (const ins of inserts) {
    changes.push({ kind: "insert", columns: ins.cols, values: ins.values });
  }
  // 同一行的多个字段修改合并为一条 UPDATE，保留 DEFAULT 列
  const grouped = new Map<
    string,
    { where: Record<string, unknown>; set: Record<string, unknown>; defaults: Set<string> }
  >();
  for (const u of updates) {
    const key = `${u.rowIdx}:${JSON.stringify(u.where)}`;
    let cur = grouped.get(key);
    if (!cur) {
      cur = { where: u.where, set: {}, defaults: new Set() };
      grouped.set(key, cur);
    }
    if (u.set) Object.assign(cur.set, u.set);
    u.defaults?.forEach((c) => cur!.defaults.add(c));
  }
  for (const g of grouped.values()) {
    const change: RowChange = { kind: "update", where: g.where };
    if (Object.keys(g.set).length > 0) change.set = g.set;
    if (g.defaults.size > 0) change.defaults = [...g.defaults];
    changes.push(change);
  }
  for (const del of deletes) {
    changes.push({ kind: "delete", where: del.where });
  }
  return changes;
}

/** 解析粘贴板表格文本：TSV 或 CSV（支持 RFC4180 双引号）。 */
function splitClipboardLine(line: string, delimiter: string): string[] {
  if (delimiter === "\t" && !line.includes('"')) return line.split("\t");
  const cells: string[] = [];
  let cur = "";
  let quoted = false;
  for (let i = 0; i < line.length; i += 1) {
    const ch = line[i];
    if (quoted) {
      if (ch === '"') {
        if (line[i + 1] === '"') {
          cur += '"';
          i += 1;
        } else {
          quoted = false;
        }
      } else {
        cur += ch;
      }
    } else if (ch === '"' && cur.trim() === "") {
      quoted = true;
    } else if (ch === delimiter) {
      cells.push(cur);
      cur = "";
    } else {
      cur += ch;
    }
  }
  cells.push(cur);
  return cells;
}

interface ParsedPasteRow {
  cols: string[];
  values: unknown[];
}

function parseClipboardPaste(
  text: string,
  columns: { name: string; autoIncrement?: boolean; generated?: string }[],
  hasHeader: boolean
): { ok: true; rows: ParsedPasteRow[]; header: string[] } | { ok: false; reason: string } {
  const lines = text
    .replace(/\r\n?/g, "\n")
    .split("\n")
    .filter((l) => l.trim() !== "");
  if (lines.length === 0) return { ok: false, reason: "粘贴内容为空" };
  const delimiter = lines.some((l) => l.includes("\t")) ? "\t" : ",";
  const matrix = lines.map((l) => splitClipboardLine(l, delimiter));

  if (hasHeader) {
    const headerCells = matrix[0].map((c) => c.trim());
    const colByLower = new Map(columns.map((c) => [c.name.toLowerCase(), c.name]));
    const header: string[] = [];
    for (const h of headerCells) {
      if (!h) return { ok: false, reason: "表头存在空列名" };
      const real = colByLower.get(h.toLowerCase());
      if (!real) return { ok: false, reason: `未知列名：${h}` };
      if (header.includes(real)) return { ok: false, reason: `表头列重复：${h}` };
      header.push(real);
    }
    if (header.length === 0) return { ok: false, reason: "表头为空" };
    const rows: ParsedPasteRow[] = [];
    for (let i = 1; i < matrix.length; i += 1) {
      const cells = matrix[i];
      if (cells.length !== header.length) {
        return {
          ok: false,
          reason: `第 ${i + 1} 行有 ${cells.length} 列，与表头（${header.length} 列）不一致`,
        };
      }
      rows.push({ cols: header, values: cells.map((c) => parseValue(c.trim())) });
    }
    if (rows.length === 0) return { ok: false, reason: "没有可粘贴的数据行" };
    return { ok: true, rows, header };
  }

  const targetCols = columns
    .filter((c) => !c.autoIncrement && !c.generated)
    .map((c) => c.name);
  if (targetCols.length === 0) return { ok: false, reason: "没有可写入的列" };
  const rows: ParsedPasteRow[] = [];
  for (let i = 0; i < matrix.length; i += 1) {
    const cells = matrix[i];
    if (cells.length > targetCols.length) {
      return {
        ok: false,
        reason: `第 ${i + 1} 行有 ${cells.length} 列，超出可写入列数（${targetCols.length}）`,
      };
    }
    const values = targetCols.map((_, ci) =>
      ci < cells.length ? parseValue(cells[ci].trim()) : null
    );
    rows.push({ cols: targetCols, values });
  }
  return { ok: true, rows, header: targetCols };
}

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
  // 表数据增删改由能力清单统一控制；不支持的类型保持只读浏览
  const canEdit = useCapability(connType, "tableDataEdit");
  const [data, setData] = useState<TableData | null>(null);
  const [offset, setOffset] = useState(0);
  const [editing, setEditing] = useState<{ row: number; col: number } | null>(null);
  const [editValue, setEditValue] = useState("");
  const [insertVisible, setInsertVisible] = useState(false);
  const [insertValues, setInsertValues] = useState<Record<string, string>>({});
  const [insertDefaults, setInsertDefaults] = useState<Set<string>>(new Set());
  const [pasteOpen, setPasteOpen] = useState(false);
  const [pasteText, setPasteText] = useState("");
  const [pasteHeader, setPasteHeader] = useState(true);
  const [pasteError, setPasteError] = useState("");
  const [pasteApplying, setPasteApplying] = useState(false);
  const [ddlVisible, setDdlVisible] = useState(false);
  const [ddl, setDdl] = useState("");
  const [selectedRows, setSelectedRows] = useState<Set<number>>(new Set());
  // 隐藏的列（列显示控制，按 连接 + 表 持久化）
  const [hiddenCols, setHiddenCols] = useState<Set<string>>(new Set());
  const [colQuery, setColQuery] = useState("");
  const [freezeFirst, setFreezeFirst] = useState(false);
  const colLayoutKey = `omni.tableCols:${connId}:${schema}.${table}`;
  const visibleColumns = (data?.columns ?? []).filter((c) => !hiddenCols.has(c.name));
  // 当前选中的单元格（用于右键详情/复制）
  const [activeCell, setActiveCell] = useState<{ row: number; col: number } | null>(null);
  const [detailCell, setDetailCell] = useState<{ row: number; col: number } | null>(null);
  // 原始 WHERE 条件（WHERE 之后的部分）
  const [whereInput, setWhereInput] = useState("");
  const [appliedWhere, setAppliedWhere] = useState("");
  const [autoCommit, setAutoCommit] = useState(true);
  // 待提交变更（新增/修改/删除）与 SQL 预览
  const [pendingUpdates, setPendingUpdates] = useState<PendingUpdate[]>([]);
  const [pendingInserts, setPendingInserts] = useState<PendingInsert[]>([]);
  const [pendingDeletes, setPendingDeletes] = useState<PendingDelete[]>([]);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [applying, setApplying] = useState(false);
  const [changePreview, setChangePreview] = useState<ChangePreview | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState("");
  const [applyResult, setApplyResult] = useState<ApplyChangesResult | null>(null);
  const [applyResultOpen, setApplyResultOpen] = useState(false);
  const pendingCount = pendingUpdates.length + pendingInserts.length + pendingDeletes.length;
  const pendingChanges = useMemo(
    () => buildPendingRowChanges(pendingUpdates, pendingInserts, pendingDeletes),
    [pendingUpdates, pendingInserts, pendingDeletes]
  );
  const clearPending = () => {
    setPendingUpdates([]);
    setPendingInserts([]);
    setPendingDeletes([]);
    setChangePreview(null);
    setPreviewError("");
  };
  const discardPending = () => {
    clearPending();
    setPreviewOpen(false);
    load(offset);
  };
  const openPreview = () => {
    if (!data || pendingCount === 0) return;
    setPreviewOpen(true);
    setChangePreview(null);
    setPreviewError("");
    setPreviewLoading(true);
    previewRowChanges(connId, schema, table, pendingChanges)
      .then((res) => setChangePreview(res))
      .catch((e) => setPreviewError(errText(e)))
      .finally(() => setPreviewLoading(false));
  };
  const clearPreferences = () => {
    setInsertDefaults(new Set());
    setPasteOpen(false);
    setPasteText("");
    setPasteHeader(true);
    setPasteError("");
    setApplyResult(null);
    setApplyResultOpen(false);
  };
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
    setHiddenCols(new Set());
    setColQuery("");
    setFreezeFirst(false);
    setActiveCell(null);
    setDetailCell(null);
    setPendingUpdates([]);
    setPendingInserts([]);
    setPendingDeletes([]);
    setPreviewOpen(false);
    setChangePreview(null);
    setPreviewError("");
    clearPreferences();
    try {
      const raw = localStorage.getItem(colLayoutKey);
      if (raw) {
        const saved = JSON.parse(raw) as { hidden?: string[]; freezeFirst?: boolean };
        setHiddenCols(new Set(Array.isArray(saved.hidden) ? saved.hidden : []));
        setFreezeFirst(!!saved.freezeFirst);
      }
    } catch {
      // 本地布局损坏/不可用时回退默认
    }
    load(0, "");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId, schema, table]);

  useEffect(() => {
    try {
      localStorage.setItem(
        colLayoutKey,
        JSON.stringify({ hidden: [...hiddenCols], freezeFirst })
      );
    } catch {
      // 本地存储不可用时忽略
    }
  }, [colLayoutKey, hiddenCols, freezeFirst]);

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
    const deleted = new Set(pendingDeletes.map((d) => d.rowIdx));
    return data.rows
      .map((row, idx) => ({ row, idx }))
      .filter(({ idx }) => !deleted.has(idx));
  }, [data, pendingDeletes]);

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

  const beginEdit = (row: number, col: number) => {
    if (!canEdit || !data) return;
    setEditing({ row, col });
    setEditValue(formatDisplay(data.rows[row][col]));
  };

  const saveEdit = () => {
    if (!canEdit || !editing || !data) return;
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
    const nextVal = parseValue(editValue);
    if (!autoCommit) {
      // 本地暂存：先更新界面显示，提交前统一预览 SQL 并执行
      setData((d) => {
        if (!d) return d;
        const rows = d.rows.map((r, i) =>
          i === editing.row ? r.map((v, j) => (j === editing.col ? nextVal : v)) : r
        );
        return { ...d, rows };
      });
      setPendingUpdates((prev) => [
        ...prev.filter((u) => !(u.rowIdx === editing.row && u.col === col.name)),
        { rowIdx: editing.row, col: col.name, where, set: { [col.name]: nextVal } },
      ]);
      setEditing(null);
      return;
    }
    updateRow(connId, schema, table, { [col.name]: nextVal }, where)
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
    if (!canEdit) {
      message.warning("当前数据源不支持表数据编辑");
      return;
    }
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
    if (!autoCommit) {
      setPendingDeletes((prev) => [
        ...prev.filter((d) => d.rowIdx !== rowIdx),
        { rowIdx, where },
      ]);
      setPendingUpdates((prev) => prev.filter((u) => u.rowIdx !== rowIdx));
      setSelectedRows((s) => {
        const n = new Set(s);
        n.delete(rowIdx);
        return n;
      });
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

  const insertableColumns = useMemo(
    () =>
      (data?.columns ?? []).filter(
        (c) => !c.generated && (connType === "clickhouse" || !c.primaryKey)
      ),
    [data, connType]
  );

  const openInsert = () => {
    if (!canEdit) {
      message.warning("当前数据源不支持表数据编辑");
      return;
    }
    setInsertValues({});
    setInsertDefaults(new Set());
    setInsertVisible(true);
  };

  /** 克隆一行为新增行：预填当前行可插入列的值，允许修改后插入。 */
  const cloneRow = (rowIdx: number) => {
    if (!canEdit || !data) {
      message.warning("当前数据源不支持表数据编辑");
      return;
    }
    const row = data.rows[rowIdx];
    if (!row) return;
    const vals: Record<string, string> = {};
    insertableColumns.forEach((c) => {
      const ci = data.columns.findIndex((x) => x.name === c.name);
      const v = ci >= 0 ? row[ci] : null;
      vals[c.name] = v === null || v === undefined ? "" : formatDisplay(v);
    });
    setInsertValues(vals);
    setInsertDefaults(new Set());
    setInsertVisible(true);
  };

  const doInsert = () => {
    if (!canEdit || !data) return;
    // MySQL / PG 的主键通常是自增列，插入时隐藏；ClickHouse 的排序键没有自增，
    // 省略会写入类型默认值（如 0 / 1970-01-01），必须让用户填写。
    const cols = insertableColumns
      .filter((c) => !insertDefaults.has(c.name))
      .map((c) => c.name);
    if (cols.length === 0) {
      message.warning("至少填写一个列（全部使用默认值无法生成 INSERT）");
      return;
    }
    const values = cols.map((c) => parseValue(insertValues[c] ?? ""));
    if (!autoCommit) {
      setPendingInserts((prev) => [...prev, { cols, values }]);
      setInsertVisible(false);
      message.info("已加入待提交变更");
      return;
    }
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

  /** 单元格快捷操作：设为 NULL / 使用默认值。 */
  const cellWhere = (rowIdx: number): Record<string, unknown> | null => {
    if (!data) return null;
    const row = data.rows[rowIdx];
    if (!row) return null;
    const where: Record<string, unknown> = {};
    pkNames.forEach((pk) => {
      const idx = data.columns.findIndex((c) => c.name === pk);
      if (idx >= 0) where[pk] = row[idx];
    });
    return Object.keys(where).length > 0 ? where : null;
  };

  const quickSetCell = (mode: "null" | "default") => {
    if (!canEdit || !data || !activeCell) return;
    const col = data.columns[activeCell.col];
    if (!col) return;
    if (col.generated) {
      message.warning("生成列不可直接修改");
      return;
    }
    if (mode === "null" && !col.nullable) {
      message.warning(`列 ${col.name} 不允许为 NULL`);
      return;
    }
    if (mode === "default") {
      if (connType === "clickhouse") {
        message.warning("ClickHouse 暂不支持将列设置为 DEFAULT");
        return;
      }
      if (!col.default && !col.autoIncrement) {
        message.warning(`列 ${col.name} 未定义默认值`);
        return;
      }
    }
    const where = cellWhere(activeCell.row);
    if (!where) {
      message.warning("该表无主键，无法定位行");
      return;
    }
    if (!autoCommit) {
      setPendingUpdates((prev) => [
        ...prev.filter((u) => !(u.rowIdx === activeCell.row && u.col === col.name)),
        mode === "null"
          ? { rowIdx: activeCell.row, col: col.name, where, set: { [col.name]: null } }
          : { rowIdx: activeCell.row, col: col.name, where, defaults: [col.name] },
      ]);
      if (mode === "null") {
        setData((d) => {
          if (!d) return d;
          const rows = d.rows.map((r, i) =>
            i === activeCell.row ? r.map((v, j) => (j === activeCell.col ? null : v)) : r
          );
          return { ...d, rows };
        });
      }
      message.info(mode === "null" ? "已暂存：设为 NULL" : "已暂存：恢复默认值");
      return;
    }
    const req =
      mode === "null"
        ? updateRow(connId, schema, table, { [col.name]: null }, where)
        : updateRow(connId, schema, table, {}, where, [col.name]);
    req
      .then(() => {
        message.success(mode === "null" ? "已设为 NULL" : "已恢复默认值");
        load(offset);
      })
      .catch((e) => toastError(mode === "null" ? "设为 NULL 失败" : "恢复默认值失败", e));
  };

  /** 打开批量粘贴新增行对话框。 */
  const openPaste = () => {
    if (!canEdit) {
      message.warning("当前数据源不支持表数据编辑");
      return;
    }
    setPasteText("");
    setPasteHeader(true);
    setPasteError("");
    setPasteOpen(true);
  };

  const pastePreview = useMemo(() => {
    if (!pasteOpen || !data || !pasteText.trim()) return null;
    return parseClipboardPaste(pasteText, data.columns, pasteHeader);
  }, [pasteOpen, data, pasteText, pasteHeader]);

  const doPasteInsert = async () => {
    if (!data || pasteApplying) return;
    const parsed = parseClipboardPaste(pasteText, data.columns, pasteHeader);
    if (!parsed.ok) {
      setPasteError(parsed.reason);
      return;
    }
    if (!autoCommit) {
      setPendingInserts((prev) => [
        ...prev,
        ...parsed.rows.map((r) => ({ cols: r.cols, values: r.values })),
      ]);
      setPasteOpen(false);
      message.info(`已加入 ${parsed.rows.length} 行待提交新增`);
      return;
    }
    setPasteApplying(true);
    setPasteError("");
    try {
      const changes: RowChange[] = parsed.rows.map((r) => ({
        kind: "insert",
        columns: r.cols,
        values: r.values,
      }));
      const res = await applyRowChanges(connId, schema, table, changes);
      setApplyResult(res);
      setApplyResultOpen(true);
      if (res.success) {
        message.success(`已批量插入 ${res.applied} 行`);
        setPasteOpen(false);
      } else {
        message.error(res.error || "批量插入部分失败");
        if (res.transactional && res.rolledBack) {
          // 事务回滚：保留弹窗便于用户修正后重试
        } else {
          setPasteOpen(false);
        }
      }
      load(offset);
    } catch (e) {
      setPasteError(errText(e));
      toastError("批量插入失败", e);
    } finally {
      setPasteApplying(false);
    }
  };

  /** 批量删除：走事务批量接口，失败整体回滚并展示明细。 */
  const batchDelete = async () => {
    if (!canEdit) {
      message.warning("当前数据源不支持表数据编辑");
      return;
    }
    if (!data || selectedRows.size === 0) return;
    if (pkNames.length === 0) {
      message.warning("该表无主键，无法批量删除");
      return;
    }
    const changes: RowChange[] = [];
    Array.from(selectedRows).forEach((ri) => {
      const where = cellWhere(ri);
      if (where) changes.push({ kind: "delete", where });
    });
    if (changes.length === 0) return;
    try {
      const res = await applyRowChanges(connId, schema, table, changes);
      if (res.success) {
        message.success(`已删除 ${res.applied} 行${res.transactional ? "（事务已提交）" : ""}`);
        setSelectedRows(new Set());
        load(offset);
      } else {
        setApplyResult(res);
        setApplyResultOpen(true);
        message.error(res.error || "批量删除失败");
        if (res.rolledBack) load(offset);
        else setSelectedRows(new Set());
      }
    } catch (e) {
      toastError("批量删除失败", e);
    }
  };

  const applyPending = async () => {
    if (!canEdit) {
      message.warning("当前数据源不支持表数据编辑");
      return;
    }
    if (!data || pendingCount === 0 || applying || pendingChanges.length === 0) return;
    setApplying(true);
    try {
      const res = await applyRowChanges(connId, schema, table, pendingChanges);
      if (res.success) {
        message.success(
          `提交成功：${res.applied} 项变更，影响 ${res.affected} 行` +
            (res.transactional ? "（事务已提交）" : "（逐项执行）")
        );
        clearPending();
        setPreviewOpen(false);
        load(offset);
      } else {
        setApplyResult(res);
        setApplyResultOpen(true);
        setPreviewOpen(false);
        if (res.rolledBack) {
          // 事务已回滚：保留待提交变更，用户修正后可直接重试
          toastError("提交失败，事务已回滚", res.error || "全部变更未生效");
        } else {
          // 非事务型（ClickHouse）：保留部分成功结果，清理本地待提交状态并刷新
          clearPending();
          load(offset);
          toastError("部分变更失败", res.error || "请查看执行明细");
        }
      }
    } catch (e) {
      toastError("提交失败", e);
    } finally {
      setApplying(false);
    }
  };

  const showDDL = () => {
    tableDDL(connId, schema, table)
      .then(setDdl)
      .catch((e) => {
        toastError("获取建表语句失败", e);
      });
    setDdlVisible(true);
  };

  const copySelected = (format: CopyFormat) => {
    if (!data || selectedRows.size === 0) {
      message.warning("请先勾选行");
      return;
    }
    const rawRows = Array.from(selectedRows)
      .map((idx) => data.rows[idx])
      .filter(Boolean);
    if (rawRows.length === 0) {
      message.warning("没有可复制的行");
      return;
    }
    let cols = data.columns;
    let rows = rawRows;
    if (format === "tsv" || format === "csv" || format === "json" || format === "markdown") {
      // 文本复制按当前可见列，所见即所得
      cols = visibleColumns;
      const indexes = cols.map((c) => data.columns.findIndex((x) => x.name === c.name));
      rows = rawRows.map((r) => indexes.map((i) => r[i]));
    }
    if (format === "sqlUpdate" && !data.columns.some((c) => c.primaryKey)) {
      message.warning("该表无主键，无法生成带 WHERE 的 UPDATE 语句");
      return;
    }
    const text = rowsToCopyText(
      cols.map((c) => ({ name: c.name, dataType: c.dataType, primaryKey: c.primaryKey })),
      rows,
      format,
      { dbType: connType, schema, table }
    );
    if (!text) {
      message.warning("没有可复制的 SQL");
      return;
    }
    copyText(text).then((ok) => {
      if (ok) {
        const label =
          format === "sqlInsert" ? "INSERT" : format === "sqlUpdate" ? "UPDATE" : format.toUpperCase();
        message.success(`已复制 ${rows.length} 行（${label}）`);
      } else {
        message.error("复制失败");
      }
    });
  };

  const detailValue = useMemo(() => {
    if (!data || !detailCell) return { raw: "", pretty: "" };
    const col = data.columns[detailCell.col];
    const v = data.rows[detailCell.row]?.[detailCell.col];
    const raw = v === null || v === undefined ? "NULL" : formatDisplay(v);
    let pretty = raw;
    if (typeof v === "object" && v !== null) {
      try {
        pretty = JSON.stringify(v, null, 2);
      } catch {
        pretty = raw;
      }
    } else if (typeof v === "string") {
      const trimmed = v.trim();
      if ((trimmed.startsWith("{") && trimmed.endsWith("}")) || (trimmed.startsWith("[") && trimmed.endsWith("]"))) {
        try {
          pretty = JSON.stringify(JSON.parse(trimmed), null, 2);
        } catch {
          pretty = raw;
        }
      }
    }
    return { raw: col ? raw : "", pretty };
  }, [data, detailCell]);

  const selectionSummary = useMemo(() => {
    if (!data || selectedRows.size === 0) return null;
    const rows = Array.from(selectedRows).map((i) => data.rows[i]).filter(Boolean);
    const parts: string[] = [];
    for (const c of visibleColumns) {
      if (!isNumericType(c.dataType)) continue;
      const ci = data.columns.findIndex((x) => x.name === c.name);
      const nums = rows
        .map((r) => r[ci])
        .filter((v) => v !== null && v !== undefined && v !== "" && Number.isFinite(Number(v)))
        .map(Number);
      if (nums.length === 0) continue;
      const sum = nums.reduce((a, b) => a + b, 0);
      const min = Math.min(...nums);
      const max = Math.max(...nums);
      const fmt = (n: number) => (Number.isInteger(n) ? String(n) : n.toFixed(4).replace(/\.?0+$/, ""));
      parts.push(`${c.name}: 合计 ${fmt(sum)} / 最小 ${fmt(min)} / 最大 ${fmt(max)}`);
    }
    return { count: rows.length, text: parts.join(" · ") };
  }, [data, selectedRows, visibleColumns]);

  const activeColMeta =
    data && activeCell ? data.columns[activeCell.col] ?? null : null;
  const canSetNull =
    canEdit &&
    !!activeColMeta &&
    !activeColMeta.generated &&
    activeColMeta.nullable;
  const canSetDefault =
    canEdit &&
    !!activeColMeta &&
    !activeColMeta.generated &&
    connType !== "clickhouse" &&
    (!!activeColMeta.default || !!activeColMeta.autoIncrement);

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
          {canEdit && selectedRows.size > 0 && (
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

          {canEdit && (
            <>
              <IconBtn title="新增行" onClick={openInsert}>
                <Plus className="h-3.5 w-3.5" />
              </IconBtn>
              <IconBtn title="批量粘贴新增行（TSV / CSV）" onClick={openPaste}>
                <ClipboardPaste className="h-3.5 w-3.5" />
              </IconBtn>
            </>
          )}

          <Dropdown
            trigger={["click"]}
            placement="bottomRight"
            menu={{
              items: [
                { key: "sqlInsert", label: "复制为 INSERT" },
                { key: "sqlUpdate", label: "复制为 UPDATE" },
                { type: "divider" as const },
                { key: "tsv", label: "复制为 TSV" },
                { key: "csv", label: "复制为 CSV" },
                { key: "json", label: "复制为 JSON" },
                { key: "markdown", label: "复制为 Markdown" },
              ],
              onClick: ({ key }) => copySelected(key as CopyFormat),
            }}
          >
            <button
              type="button"
              disabled={selectedRows.size === 0}
              className="flex cursor-pointer items-center gap-1 rounded px-1.5 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
              title="复制选中行"
            >
              <Copy className="h-3.5 w-3.5" />
              {selectedRows.size > 0 && <span className="font-mono text-[10px]">{selectedRows.size}</span>}
            </button>
          </Dropdown>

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
              <div className="w-60">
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
                <Input
                  size="small"
                  allowClear
                  value={colQuery}
                  onChange={(e) => setColQuery(e.target.value)}
                  placeholder="搜索列名或注释"
                  className="mb-2"
                />
                <div className="mb-2 border-b border-line-subtle pb-2">
                  <Checkbox
                    checked={freezeFirst}
                    onChange={(e) => setFreezeFirst(e.target.checked)}
                  >
                    <span className="text-xs">冻结首列</span>
                  </Checkbox>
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
                    {(data?.columns ?? [])
                      .filter(
                        (c) =>
                          !colQuery ||
                          c.name.toLowerCase().includes(colQuery.toLowerCase()) ||
                          (c.comment ?? "").toLowerCase().includes(colQuery.toLowerCase())
                      )
                      .map((c) => (
                        <Checkbox key={c.name} value={c.name}>
                          <span className="font-mono text-xs">{c.name}</span>
                          {c.comment && (
                            <span className="ml-1 text-[10px] text-content-faint">{c.comment}</span>
                          )}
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

          {canEdit && (
            <span className="ml-1.5 flex items-center gap-1 border-l border-line pl-2 text-[11px] text-content-muted">
              自动提交
              <Switch size="small" checked={autoCommit} onChange={(v) => setAutoCommit(v)} />
            </span>
          )}

          {canEdit && !autoCommit && pendingCount > 0 && (
            <span className="flex items-center gap-1">
              <Button
                size="small"
                type="primary"
                onClick={openPreview}
              >
                待提交变更（{pendingCount}）
              </Button>
              <Button size="small" onClick={discardPending}>
                放弃
              </Button>
            </span>
          )}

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
            {
              key: "cellDetail",
              label: "查看单元格详情",
              icon: <Eye className="h-3.5 w-3.5" />,
              disabled: !activeCell,
            },
            {
              key: "setNull",
              label: "设为 NULL",
              disabled: !canSetNull || !activeCell,
            },
            {
              key: "setDefault",
              label: "使用默认值",
              disabled: !canSetDefault || !activeCell,
            },
            {
              key: "cloneRow",
              label: "克隆此行为新增行",
              icon: <CopyPlus className="h-3.5 w-3.5" />,
              disabled: !canEdit || !activeCell,
            },
            {
              key: "copyCell",
              label: "复制单元格值",
              icon: MI.copy,
              disabled: !activeCell,
            },
            { type: "divider" as const },
            {
              key: "copyGroup",
              label: `复制选中${selectedRows.size ? `（${selectedRows.size} 行）` : ""}`,
              icon: MI.copy,
              disabled: selectedRows.size === 0,
              children: [
                { key: "sqlInsert", label: "INSERT 语句" },
                { key: "sqlUpdate", label: "UPDATE 语句" },
                { key: "tsv", label: "TSV" },
                { key: "csv", label: "CSV" },
                { key: "json", label: "JSON" },
                { key: "markdown", label: "Markdown" },
              ],
            },
            { type: "divider" as const },
            { key: "ddl", label: "导出为 DDL", icon: MI.ddl },
          ],
          onClick: ({ key }) => {
            if (key === "ddl") showDDL();
            else if (key === "cellDetail" && activeCell) setDetailCell(activeCell);
            else if (key === "setNull") quickSetCell("null");
            else if (key === "setDefault") quickSetCell("default");
            else if (key === "cloneRow" && activeCell) cloneRow(activeCell.row);
            else if (key === "copyCell" && activeCell && data) {
              const v = data.rows[activeCell.row]?.[activeCell.col];
              copyText(formatDisplay(v)).then((ok) =>
                ok ? message.success("已复制单元格值") : message.error("复制失败")
              );
            } else if (key !== "copyGroup") copySelected(key as CopyFormat);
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
              ...visibleColumns.map((c, vi) => ({
                key: c.name,
                fixed: freezeFirst && vi === 0 ? ("left" as const) : undefined,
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
                      onClick={() => setActiveCell({ row: idx, col: ci })}
                      onContextMenu={() => setActiveCell({ row: idx, col: ci })}
                      onDoubleClick={() => beginEdit(idx, ci)}
                      title={`${c.name} (${c.dataType}) · ${canEdit ? "双击编辑 / 右键查看详情" : "当前数据源不支持编辑 / 右键查看详情"}`}
                      className={`block max-w-[320px] truncate font-mono ${
                        value === null || value === undefined
                          ? "text-content-faint italic"
                          : "text-content"
                      } ${
                        activeCell?.row === idx && activeCell?.col === ci
                          ? "rounded bg-primary-subtle px-1 outline outline-1 outline-primary/30"
                          : ""
                      }`}
                    >
                      {value === null || value === undefined
                        ? nullDisplay
                        : formatDisplay(value)}
                    </span>
                  );
                },
              })),
              ...(canEdit
                ? [
                    {
                      title: "",
                      width: 84,
                      align: "center" as const,
                      render: (_v: unknown, r: RowData) => (
                        <span className="inline-flex items-center gap-0.5">
                          <button
                            type="button"
                            onClick={() => cloneRow(r.__idx)}
                            className="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-primary-subtle hover:text-primary-light"
                            aria-label="克隆行"
                            title="克隆此行为新增行"
                          >
                            <CopyPlus className="h-3.5 w-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() => removeRow(r.__idx)}
                            className="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-danger/10 hover:text-danger"
                            aria-label="删除行"
                            title="删除行"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </span>
                      ),
                    },
                  ]
                : []),
            ]}
          />
        </div>
      </Dropdown>

      {/* 分页与选择汇总 */}
      <div className="flex items-center justify-between gap-3 border-t border-line px-3 py-1.5">
        <span className="flex min-w-0 items-center gap-1.5 truncate text-xs text-content-muted">
          <span className="shrink-0">
            共 <span className="font-mono text-content">{data?.total ?? 0}</span> 行
            <span className="mx-1.5 text-content-faint">·</span>
            第 {curPage} / {totalPages} 页
          </span>
          {selectionSummary && (
            <span
              className="truncate text-[11px] text-primary-light"
              title={selectionSummary.text || "选中行中没有数值列"}
            >
              · 已选 {selectionSummary.count} 行
              {selectionSummary.text ? ` · ${selectionSummary.text}` : ""}
            </span>
          )}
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
          {insertableColumns.map((c) => {
            const useDefault = insertDefaults.has(c.name);
            return (
              <div key={c.name} className="flex items-center gap-2">
                <label
                  className="w-32 shrink-0 text-right font-mono text-sm text-content-secondary"
                  title={c.comment || c.dataType}
                >
                  {c.name}
                </label>
                <Input
                  placeholder={useDefault ? "DEFAULT" : c.dataType}
                  disabled={useDefault}
                  value={useDefault ? "" : insertValues[c.name] ?? ""}
                  onChange={(e) =>
                    setInsertValues((s) => ({ ...s, [c.name]: e.target.value }))
                  }
                />
                <button
                  type="button"
                  onClick={() =>
                    setInsertDefaults((prev) => {
                      const next = new Set(prev);
                      if (next.has(c.name)) next.delete(c.name);
                      else next.add(c.name);
                      return next;
                    })
                  }
                  className={`shrink-0 cursor-pointer rounded px-1.5 py-0.5 text-[11px] transition-colors ${
                    useDefault
                      ? "bg-primary-subtle text-primary-light"
                      : "text-content-faint hover:bg-surface-raised hover:text-content"
                  }`}
                  title="使用列默认值（不写入该列）"
                >
                  {useDefault ? "已用默认" : "默认值"}
                </button>
              </div>
            );
          })}
        </div>
      </Modal>

      {/* 单元格详情（长文本 / JSON / 二进制等） */}
      <Modal
        open={!!detailCell && !!data}
        title={
          detailCell && data
            ? `单元格详情 - ${data.columns[detailCell.col]?.name ?? ""}`
            : "单元格详情"
        }
        onCancel={() => setDetailCell(null)}
        footer={
          <div className="flex justify-end gap-2">
            <Button
              onClick={() => {
                copyText(detailValue.raw).then((ok) =>
                  ok ? message.success("已复制原始值") : message.error("复制失败")
                );
              }}
            >
              复制原始值
            </Button>
            <Button
              onClick={() => {
                copyText(detailValue.pretty).then((ok) =>
                  ok ? message.success("已复制格式化值") : message.error("复制失败")
                );
              }}
            >
              复制格式化值
            </Button>
            <Button type="primary" onClick={() => setDetailCell(null)}>关闭</Button>
          </div>
        }
        width={720}
      >
        {detailCell && data && (
          <div className="space-y-2">
            <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-content-muted">
              <span>
                列：<span className="font-mono text-content">{data.columns[detailCell.col]?.name}</span>
              </span>
              <span>
                类型：<span className="font-mono text-content">{data.columns[detailCell.col]?.dataType}</span>
              </span>
              <span>行：#{offset + detailCell.row + 1}</span>
              {data.columns[detailCell.col]?.comment && (
                <span>注释：{data.columns[detailCell.col]?.comment}</span>
              )}
            </div>
            <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-all rounded bg-surface p-3 font-mono text-xs text-content">
              {detailValue.pretty}
            </pre>
          </div>
        )}
      </Modal>

      {/* 待提交变更 SQL 预览 */}
      <Modal
        open={previewOpen}
        title="待提交变更预览"
        onCancel={() => setPreviewOpen(false)}
        width={760}
        footer={
          <div className="flex items-center justify-between">
            <span className="text-xs text-content-muted">
              {previewLoading
                ? "正在生成 SQL 预览…"
                : changePreview?.summary ?? `${pendingCount} 项待提交变更`}
            </span>
            <div className="flex gap-2">
              <Button onClick={discardPending} disabled={applying}>
                放弃全部
              </Button>
              <Button
                type="primary"
                loading={applying}
                disabled={previewLoading || !changePreview || !!previewError}
                onClick={applyPending}
              >
                确认提交（{pendingCount}）
              </Button>
            </div>
          </div>
        }
      >
        <div className="space-y-2">
          <div className="text-xs text-content-faint">
            {changePreview
              ? changePreview.transactional
                ? "以下 SQL 将在同一事务内按 新增 → 更新 → 删除 顺序执行；任意一项失败会整体回滚。生产环境/高危操作会触发二次确认。"
                : "ClickHouse 不支持多语句事务，以下变更将逐项执行并返回每项结果明细。生产环境/高危操作会触发二次确认。"
              : "SQL 预览由后端根据结构化变更生成。"}
          </div>
          {previewError ? (
            <div className="rounded border border-danger/30 bg-danger/5 p-3 text-xs text-danger">
              生成预览失败：{previewError}
            </div>
          ) : previewLoading ? (
            <div className="rounded bg-surface p-3 text-xs text-content-faint">
              正在生成 SQL 预览…
            </div>
          ) : (
            <pre className="max-h-[420px] overflow-auto whitespace-pre-wrap break-all rounded bg-surface p-3 font-mono text-xs text-content">
              {changePreview?.statements.length
                ? changePreview.statements
                    .map((s) => `-- #${s.index + 1} ${s.kind.toUpperCase()}\n${s.sql};`)
                    .join("\n\n")
                : "-- 无变更"}
            </pre>
          )}
        </div>
      </Modal>

      {/* 批量粘贴新增行 */}
      <Modal
        open={pasteOpen}
        title={`批量粘贴新增行 - ${table}`}
        onCancel={() => setPasteOpen(false)}
        width={720}
        footer={
          <div className="flex items-center justify-between">
            <span className="text-xs text-content-muted">
              {pastePreview?.ok
                ? `识别到 ${pastePreview.rows.length} 行，列：${pastePreview.header.join(", ")}`
                : pastePreview && !pastePreview.ok
                  ? pastePreview.reason
                  : "从表格/Excel 复制后粘贴到下方（TSV 或 CSV）"}
            </span>
            <div className="flex gap-2">
              <Button onClick={() => setPasteOpen(false)} disabled={pasteApplying}>
                取消
              </Button>
              <Button
                type="primary"
                loading={pasteApplying}
                disabled={!pastePreview?.ok}
                onClick={doPasteInsert}
              >
                插入 {pastePreview?.ok ? pastePreview.rows.length : ""} 行
              </Button>
            </div>
          </div>
        }
      >
        <div className="space-y-2">
          <Checkbox
            checked={pasteHeader}
            onChange={(e) => {
              setPasteHeader(e.target.checked);
              setPasteError("");
            }}
          >
            <span className="text-xs">首行是列名（不勾选则按表列顺序映射）</span>
          </Checkbox>
          <Input.TextArea
            rows={10}
            value={pasteText}
            onChange={(e) => {
              setPasteText(e.target.value);
              setPasteError("");
            }}
            placeholder={
              pasteHeader
                ? "name\tage\nAlice\t18\nBob\t20"
                : "Alice\t18\nBob\t20"
            }
            className="font-mono text-xs"
          />
          {(pasteError || (pastePreview && !pastePreview.ok)) && (
            <div className="rounded border border-danger/30 bg-danger/5 p-2 text-xs text-danger">
              {pasteError || (pastePreview && !pastePreview.ok ? pastePreview.reason : "")}
            </div>
          )}
        </div>
      </Modal>

      {/* 批量执行明细 */}
      <Modal
        open={applyResultOpen}
        title={applyResult?.success ? "执行成功" : "批量执行明细"}
        onCancel={() => setApplyResultOpen(false)}
        width={820}
        footer={
          <div className="flex justify-end">
            <Button type="primary" onClick={() => setApplyResultOpen(false)}>
              关闭
            </Button>
          </div>
        }
      >
        {applyResult && (
          <div className="space-y-3">
            <div
              className={`rounded p-2 text-xs ${
                applyResult.success
                  ? "bg-primary-subtle text-primary-light"
                  : applyResult.rolledBack
                    ? "border border-danger/30 bg-danger/5 text-danger"
                    : "border border-warning/30 bg-warning/5 text-warning"
              }`}
            >
              <div>
                共 {applyResult.total} 项 · 成功 {applyResult.applied} · 失败{" "}
                {applyResult.failed} · 影响 {applyResult.affected} 行
                {applyResult.transactional ? " · 事务模式" : " · 非事务逐项执行"}
                {applyResult.rolledBack ? " · 已整体回滚" : ""}
                {applyResult.elapsedMs != null ? ` · ${applyResult.elapsedMs}ms` : ""}
              </div>
              {applyResult.error && <div className="mt-1">{applyResult.error}</div>}
            </div>
            <div className="max-h-96 space-y-2 overflow-auto">
              {applyResult.results.map((r) => (
                <div
                  key={r.index}
                  className="rounded border border-line p-2 text-xs"
                >
                  <div className="mb-1 flex items-center gap-2">
                    <span className="font-mono text-content-faint">#{r.index + 1}</span>
                    <span className="font-mono text-content-secondary">{r.kind}</span>
                    <span
                      className={
                        r.status === "applied"
                          ? "text-primary-light"
                          : r.status === "failed" || r.status === "rolled_back"
                            ? "text-danger"
                            : "text-content-faint"
                      }
                    >
                      {r.status === "applied"
                        ? `成功（${r.affected} 行）`
                        : r.status === "rolled_back"
                          ? "已回滚"
                          : r.status === "failed"
                            ? "失败"
                            : "未执行"}
                    </span>
                  </div>
                  <pre className="whitespace-pre-wrap break-all font-mono text-[11px] text-content-muted">
                    {r.sql}
                  </pre>
                  {r.error && <div className="mt-1 text-danger">{r.error}</div>}
                </div>
              ))}
            </div>
          </div>
        )}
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

async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    let ok = false;
    try {
      ok = document.execCommand("copy");
    } catch {
      ok = false;
    }
    ta.remove();
    return ok;
  }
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
