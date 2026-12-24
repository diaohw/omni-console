import { errText, toastError } from "../../lib/toast";
import { isOfflineError } from "../../lib/offline";
import ConnOffline from "../../components/ui/ConnOffline";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import type { OnMount } from "@monaco-editor/react";
import Editor from "../../components/common/LazyEditor";
import { startSqlLanguageClient } from "../../lib/sqlLsp";
import type { SqlLanguageClientHandle } from "../../lib/sqlLsp";
import {
  Archive,
  ArrowLeft,
  ArrowLeftRight,
  Bookmark,
  Home,
  X,
  Clock,
  Eye,
  FileSearch,
  FileDown,
  FileInput,
  FileOutput,
  FunctionSquare,
  History,
  Layers,
  Network,
  Pencil,
  Pin,
  PinOff,
  Play,
  Plus,
  Save,
  Search,
  Square,
  Table,
  Trash2,
  UploadCloud,
  Users,
  Wand2,
} from "lucide-react";
import { App, Button, Dropdown, Input, Modal, Select, Table as AntTable } from "antd";
import { format } from "sql-formatter";
import { useConnectionStore } from "../../stores/connectionStore";
import {
  execDatabase,
  startQueryStream,
  fetchQueryStream,
  closeQueryStream,
  listTables,
  listColumns,
  listDatabases,
  listSchemas,
  getDatabaseStats,
} from "../../api/database";
import type { DatabaseStat, ServerInfo, StreamChunk } from "../../api/database";
import type { ResultSet, ExecResult, TableMeta } from "../../api/database";
import type { ConnConfig } from "../../types";
import { useCapability, useDialectCaps } from "../../api/dialects";
import SchemaTree from "./SchemaTree";
import { ResizableAside } from "../../components/layout/WorkspaceSplit";
import ResultGrid from "./ResultGrid";
import TableDataGrid from "./TableDataGrid";
import ImportExportWizard from "./ImportExportWizard";
import type { TransferMode } from "./ImportExportWizard";
import TableDesigner from "./TableDesigner";
import PrivilegePanel from "./PrivilegePanel";
import SyncPanel from "./SyncPanel";
import BackupPanel from "./BackupPanel";
import SchemaDocDialog from "./SchemaDocDialog";
import { useTableActions } from "./useTableActions";
import { useThemeStore } from "../../stores/themeStore";
import {
  getUnlockInfo,
  lockConnection,
  subscribeUnlock,
  unlockConnection,
} from "../../api/safety";
import {
  extractSqlParams,
  substituteSqlParams,
  type SqlParam,
} from "./sqlParams";
import { buildDmlPreview, type DmlPreviewResult } from "./dmlPreview";
import { splitSqlStatements } from "./dataImport";
import { buildCreateTemplate } from "./ddlTemplates";

const QUERY_PREFIX = /^\s*(select|show|explain|describe|desc|with)\b/i;

/** 流式查询的分块大小：首块与后续「加载更多」一致 */
const STREAM_CHUNK = 500;

/** 把流式数据块转成结果面板使用的 ResultSet（未取完时保留 queryId） */
function chunkToResult(c: StreamChunk): ResultSet {
  return {
    columns: c.columns ?? [],
    rows: c.rows,
    rowCount: c.rows.length,
    elapsedMs: c.elapsedMs,
    queryId: c.done ? undefined : c.queryId,
    done: c.done,
  };
}

const HISTORY_KEY = "omni.sql.history";

function loadHistory(): string[] {
  try {
    return JSON.parse(localStorage.getItem(HISTORY_KEY) || "[]");
  } catch {
    return [];
  }
}

function pushHistory(sqlText: string) {
  const h = loadHistory();
  const next = [sqlText, ...h.filter((x) => x !== sqlText)].slice(0, 50);
  localStorage.setItem(HISTORY_KEY, JSON.stringify(next));
}

interface ResultItem {
  type: "query" | "exec";
  sql: string;
  result: ResultSet | ExecResult;
  error?: string;
}

type RunKind = "query" | "explain" | "preview";

interface RunRecord {
  id: string;
  sql: string;
  kind: RunKind;
  createdAt: number;
  elapsedMs: number;
  items: ResultItem[];
  activeItem: number;
  /** 固定后不会被自动清理，并在记录条上有明显标记 */
  pinned: boolean;
}

interface QueryTab {
  id: string;
  title: string;
  sql: string;
  runs: RunRecord[];
  activeRunId: string | null;
}

function makeRunLabel(sql: string, kind: RunKind): string {
  const clean = sql.replace(/\s+/g, " ").trim();
  const prefix = kind === "explain" ? "计划 · " : kind === "preview" ? "预览 · " : "";
  const text = clean.length > 26 ? `${clean.slice(0, 26)}…` : clean || "空查询";
  return `${prefix}${text}`;
}

// ---- SQL 保存与代码片段（本地持久化） ----
const SAVED_KEY = "omni.sql.saved";

interface SavedQuery {
  id: string;
  title: string;
  sql: string;
  connId?: string;
  database?: string;
  schema?: string;
  /** SQL 库文件夹（可选） */
  folder?: string;
  updatedAt: number;
}

function loadSavedQueries(): SavedQuery[] {
  try {
    const raw = JSON.parse(localStorage.getItem(SAVED_KEY) || "[]");
    return Array.isArray(raw) ? raw : [];
  } catch {
    return [];
  }
}

function persistSaved(list: SavedQuery[]) {
  localStorage.setItem(SAVED_KEY, JSON.stringify(list.slice(0, 200)));
}

const SQL_SNIPPETS: { label: string; hint: string; text: string }[] = [
  {
    label: "SELECT 查询",
    hint: "按条件查询并限制返回行数",
    text: "SELECT *\nFROM table_name\nWHERE 1 = 1\nLIMIT 100;",
  },
  {
    label: "INSERT 插入",
    hint: "插入单行数据",
    text: "INSERT INTO table_name (col1, col2)\nVALUES ('', '');",
  },
  {
    label: "UPDATE 更新",
    hint: "带 WHERE 条件更新",
    text: "UPDATE table_name\nSET col1 = ''\nWHERE id = 0;",
  },
  {
    label: "DELETE 删除",
    hint: "带 WHERE 条件删除",
    text: "DELETE FROM table_name\nWHERE id = 0;",
  },
  {
    label: "JOIN 关联",
    hint: "两表关联查询",
    text: "SELECT a.*, b.*\nFROM table_a a\nJOIN table_b b ON a.id = b.id\nWHERE 1 = 1\nLIMIT 100;",
  },
  {
    label: "CREATE INDEX",
    hint: "创建普通索引",
    text: "CREATE INDEX idx_name\nON table_name (col1);",
  },
  {
    label: "分组统计",
    hint: "GROUP BY 聚合",
    text: "SELECT col1, COUNT(*) AS cnt\nFROM table_name\nGROUP BY col1\nORDER BY cnt DESC;",
  },
];

/**
 * 执行前把编辑器里的脚本拆成单条语句。
 * 不能简单地按分号切：存储过程 / 函数体里的分号会把一条 CREATE 劈成几段，
 * 所以复用脚本导入那套词法扫描规则（跳过字符串、注释、$tag$ 和 BEGIN…END 块内分号）。
 */
function splitSql(sql: string, dbType?: string): string[] {
  return splitSqlStatements(sql, dbType);
}

const CUSTOM_SNIPPETS_KEY = "omni.sql.snippets";

interface CustomSnippet {
  id: string;
  label: string;
  hint: string;
  text: string;
}

function loadCustomSnippets(): CustomSnippet[] {
  try {
    const raw = JSON.parse(localStorage.getItem(CUSTOM_SNIPPETS_KEY) || "[]");
    return Array.isArray(raw) ? raw : [];
  } catch {
    return [];
  }
}

function persistCustomSnippets(list: CustomSnippet[]) {
  localStorage.setItem(CUSTOM_SNIPPETS_KEY, JSON.stringify(list.slice(0, 100)));
}

export default function SqlWorkbenchPage() {
  const { message, modal } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  const navigate = useNavigate();
  const [sp] = useSearchParams();
  const editorDark = useThemeStore((s) => s.dark);
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  // 页面动作统一由后端能力清单驱动，避免在组件里散落 conn.type 判断
  const dbCap = useDialectCaps(conn?.type);
  const capDDL = useCapability(conn?.type, "ddl");
  const capUserMgr = useCapability(conn?.type, "userMgr");
  const capQuery = useCapability(conn?.type, "query");
  const capTransfer = useCapability(conn?.type, "dataTransfer");
  const capSchemaDoc = useCapability(conn?.type, "schemaDoc");
  const capDiagram = useCapability(conn?.type, "diagram");
  const allConnections = useConnectionStore((s) => s.connections);
  const editorRef = useRef<any>(null);
  // 编辑器的尺寸监听（monaco-vscode-api 接管 layout 后需要手动 layout）
  const layoutObserver = useRef<ResizeObserver | null>(null);
  // 多查询 tab（每个 tab 独立保存 SQL 与多条运行记录）
  const [tabs, setTabs] = useState<QueryTab[]>([
    { id: "q1", title: "查询 1", sql: "", runs: [], activeRunId: null },
  ]);
  const [activeTabId, setActiveTabId] = useState("q1");
  const activeTab = tabs.find((t) => t.id === activeTabId) ?? tabs[0];
  const activeRun =
    activeTab?.runs.find((r) => r.id === activeTab.activeRunId) ??
    activeTab?.runs[activeTab.runs.length - 1] ??
    null;
  const sql = activeTab?.sql ?? "";
  const results = activeRun?.items ?? [];
  const activeResult = activeRun?.activeItem ?? 0;
  const runs = activeTab?.runs ?? [];

  const setSql = (v: string) =>
    setTabs((ts) => ts.map((t) => (t.id === activeTabId ? { ...t, sql: v } : t)));
  const setResults = (
    v: ResultItem[] | ((prev: ResultItem[]) => ResultItem[])
  ) =>
    setTabs((ts) =>
      ts.map((t) => {
        if (t.id !== activeTabId) return t;
        const rid = t.activeRunId ?? t.runs[t.runs.length - 1]?.id;
        if (!rid) return t;
        return {
          ...t,
          runs: t.runs.map((r) =>
            r.id === rid
              ? { ...r, items: typeof v === "function" ? v(r.items) : v }
              : r
          ),
        };
      })
    );
  const setActiveResult = (v: number) =>
    setTabs((ts) =>
      ts.map((t) => {
        if (t.id !== activeTabId) return t;
        const rid = t.activeRunId ?? t.runs[t.runs.length - 1]?.id;
        if (!rid) return t;
        return {
          ...t,
          runs: t.runs.map((r) =>
            r.id === rid ? { ...r, activeItem: v } : r
          ),
        };
      })
    );
  const appendRunRecord = (tabId: string, rec: RunRecord) =>
    setTabs((ts) =>
      ts.map((t) => {
        if (t.id !== tabId) return t;
        const next = [...t.runs, rec];
        // 最多保留 40 条记录；自动淘汰最旧未固定记录，固定记录始终保留
        while (next.length > 40) {
          const dropIdx = next.findIndex((r) => !r.pinned);
          if (dropIdx < 0) break;
          next.splice(dropIdx, 1);
        }
        return { ...t, runs: next, activeRunId: rec.id };
      })
    );
  const selectRunRecord = (runId: string) =>
    setTabs((ts) =>
      ts.map((t) =>
        t.id === activeTabId ? { ...t, activeRunId: runId } : t
      )
    );
  const togglePinRun = (runId: string) =>
    setTabs((ts) =>
      ts.map((t) =>
        t.id === activeTabId
          ? {
              ...t,
              runs: t.runs.map((r) =>
                r.id === runId ? { ...r, pinned: !r.pinned } : r
              ),
            }
          : t
      )
    );
  const closeRunRecord = (runId: string) =>
    setTabs((ts) =>
      ts.map((t) => {
        if (t.id !== activeTabId) return t;
        const closing = t.runs.find((r) => r.id === runId);
        closing?.items.forEach((it) => {
          const rs = it.result as ResultSet;
          if (rs?.queryId) void closeQueryStream(connId || "", rs.queryId);
        });
        const rest = t.runs.filter((r) => r.id !== runId);
        return {
          ...t,
          runs: rest,
          activeRunId:
            t.activeRunId === runId
              ? rest.length
                ? rest[rest.length - 1].id
                : null
              : t.activeRunId,
        };
      })
    );
  const clearRuns = () =>
    setTabs((ts) =>
      ts.map((t) =>
        t.id === activeTabId ? { ...t, runs: [], activeRunId: null } : t
      )
    );

  const newQueryTab = () => {
    const id = `q${Date.now()}`;
    setTabs((ts) => [
      ...ts,
      { id, title: `查询 ${ts.length + 1}`, sql: "", runs: [], activeRunId: null },
    ]);
    setActiveTabId(id);
    setSelectedDb(null);
    setActiveObjId(null);
    setShowEditor(true);
  };

  const closeQueryTab = (id: string) => {
    setTabs((ts) => {
      if (ts.length <= 1) return ts;
      const rest = ts.filter((t) => t.id !== id);
      if (id === activeTabId) setActiveTabId(rest[rest.length - 1].id);
      return rest;
    });
  };
  const [running, setRunning] = useState(false);
  // 当前执行的控制句柄：点击「停止」时 abort HTTP 请求，服务端随 request context 取消
  const abortRef = useRef<AbortController | null>(null);
  // 结果集增量加载中（流式「加载更多」）
  const [loadingMore, setLoadingMore] = useState(false);
  // 补全所需的表/列元数据由引擎侧 LSP 提供，这里不再缓存
  const [history, setHistory] = useState<string[]>(loadHistory());
  // SQL 库（已保存查询）与历史检索弹窗
  const [savedQueries, setSavedQueries] = useState<SavedQuery[]>(loadSavedQueries());
  const [libOpen, setLibOpen] = useState(false);
  const [libTab, setLibTab] = useState<"saved" | "history">("saved");
  const [libQuery, setLibQuery] = useState("");
  const [saveOpen, setSaveOpen] = useState(false);
  const [saveTitle, setSaveTitle] = useState("");
  const [saveFolder, setSaveFolder] = useState("");
  const [libFolder, setLibFolder] = useState("全部");
  const [renameTarget, setRenameTarget] = useState<SavedQuery | null>(null);
  const [renameTitle, setRenameTitle] = useState("");
  const [renameFolder, setRenameFolder] = useState("");
  const [customSnippets, setCustomSnippets] = useState<CustomSnippet[]>(loadCustomSnippets());
  const [snippetMgrOpen, setSnippetMgrOpen] = useState(false);
  const [snippetEditId, setSnippetEditId] = useState<string | null>(null);
  const [snippetLabel, setSnippetLabel] = useState("");
  const [snippetHint, setSnippetHint] = useState("");
  const [snippetText, setSnippetText] = useState("");
  // SQL 参数模板弹窗 / DML 只读预览 / 运行记录对比
  const [paramDialog, setParamDialog] = useState<{
    sql: string;
    mode: RunKind;
    params: SqlParam[];
    values: Record<string, string>;
  } | null>(null);
  const [dmlPreview, setDmlPreview] = useState<{
    result: DmlPreviewResult;
    sourceSql: string;
  } | null>(null);
  const [compareOpen, setCompareOpen] = useState(false);
  const [compareA, setCompareA] = useState<string>("");
  const [compareB, setCompareB] = useState<string>("");
  // 只读连接临时解锁状态（60s 到期自动失效）
  const [unlockInfo, setUnlockInfo] = useState(() => getUnlockInfo(connId));
  useEffect(() => {
    const sync = () => setUnlockInfo(getUnlockInfo(connId));
    sync();
    const unsub = subscribeUnlock(sync);
    const timer = setInterval(sync, 1000);
    return () => {
      unsub();
      clearInterval(timer);
    };
  }, [connId]);

  // 记住最近浏览的表，便于从 SQL 编辑器一键切回（须在下面的切换连接 effect 之前声明）
  const [lastTable, setLastTable] = useState<{ schema: string; table: string } | null>(null);
  // 当前库：连接未设默认库时，执行 SQL 需要它（后端 USE / search_path）
  const [currentDb, setCurrentDb] = useState(
    () => localStorage.getItem("omni.currentDb") || ""
  );
  // 当前模式（PG schema）：只影响补全与树过滤，不改连接 search_path
  const [currentSchema, setCurrentSchema] = useState("");
  const pendingSchemaRef = useRef<string | null>(null);
  /** 目标服务不可达：内容区直接显示离线空态，不展开原因 */
  const [offline, setOffline] = useState(false);

  const probe = useCallback(() => {
    if (!connId) return;
    listDatabases(connId).catch((e) => {
      if (isOfflineError(e)) setOffline(true);
    });
  }, [connId]);

  useEffect(() => {
    setOffline(false);
    probe();
  }, [connId, probe]);

  // ---- 对象 tab（浏览数据 / 设计表），与查询 tab 并列 ----
  interface ObjTab {
    id: string;
    kind: "data" | "design";
    schema: string;
    table: string; // 设计新建时为空
    db: string;
  }
  const [objTabs, setObjTabs] = useState<ObjTab[]>([]);
  const [activeObjId, setActiveObjId] = useState<string | null>(null);
  const activeObj = objTabs.find((t) => t.id === activeObjId) ?? null;

  /** 打开（或激活）一个对象 tab */
  const openObjTab = (kind: "data" | "design", schema: string, table: string) => {
    const db = selectedDb || currentDb || localStorage.getItem("omni.currentDb") || "";
    const id = table ? `${kind}:${schema}.${table}` : `design:new:${Date.now()}`;
    setObjTabs((prev) =>
      prev.some((t) => t.id === id)
        ? prev
        : [...prev, { id, kind, schema, table, db }]
    );
    setActiveObjId(id);
    // 退出「库表列表」视图，否则内容区仍停留在表列表（tab 已切换但看不到内容）
    setSelectedDb(null);
  };

  const closeObjTab = (id: string) => {
    setObjTabs((prev) => {
      const closing = prev.find((t) => t.id === id);
      const rest = prev.filter((t) => t.id !== id);
      if (id === activeObjId) {
        if (rest.length) {
          // 还有其它对象 tab：直接切过去
          setActiveObjId(rest[rest.length - 1].id);
          setSelectedDb(null);
        } else {
          // 最后一个对象 tab 关闭 → 回到该 tab 所属库的「表列表」
          setActiveObjId(null);
          setShowEditor(false);
          if (closing?.db) {
            // handleSelectDb 会同步 currentDb 并重新拉取表清单
            handleSelectDb(closing.db);
          } else {
            setSelectedDb(null);
          }
        }
      }
      return rest;
    });
  };

  // 记录最近访问的连接（顶部「工作台」入口使用）
  useEffect(() => {
    if (connId) localStorage.setItem("omni.lastConnId", connId);
  }, [connId]);

  // 左侧选中数据库 → 右侧显示表列表
  const [selectedDb, setSelectedDb] = useState<string | null>(null);
  /** 选中的模式（PG / 达梦多模式；为空表示整个库） */
  const [selectedSchema, setSelectedSchema] = useState<string | null>(null);
  const [dbTables, setDbTables] = useState<TableMeta[]>([]);
  const [dbTablesLoading, setDbTablesLoading] = useState(false);
  // 导入/导出向导（顶部对象导航的全局入口）
  const [transferOpen, setTransferOpen] = useState(false);
  // 打开向导时预置的模式：导出 / 导入（顶部导航），或由右键菜单指定 dump / runSql
  const [transferMode, setTransferMode] = useState<TransferMode>("exportData");
  // 权限管理 / 同步（结构 + 数据）
  const [privilegeOpen, setPrivilegeOpen] = useState(false);
  const [syncOpen, setSyncOpen] = useState(false);
  const [backupOpen, setBackupOpen] = useState(false);
  const [syncSource, setSyncSource] = useState<{ schema: string; table: string } | undefined>();
  // 设计文档导出（md / html / docx）
  const [docOpen, setDocOpen] = useState(false);

  const handleSelectDb = (db: string, schema?: string) => {
    // 达梦是单实例单库 + 多模式，树里没有「库」这一层：
    // 传下来的 db 其实是库名（DAMENG），当库用只会查出 0 张表，这里一律置空
    const useDb = conn?.type === "dm" ? "" : db;
    // 记录当前库：表级接口会自动带上它（PostgreSQL 跨库）
    localStorage.setItem("omni.currentDb", useDb);
    setActiveObjId(null); // 回到该库的表列表
    setSelectedDb(db || useDb);
    setSelectedSchema(schema || null);
    if (useDb) setCurrentDb(useDb);
    setDbTablesLoading(true);
    // 表清单按整个库拉（切换模式只是前端过滤，不必重复请求）
    listTables(connId || "", useDb)
      .then((d) => setDbTables(d ?? []))
      .catch(() => setDbTables([]))
      .finally(() => setDbTablesLoading(false));
  };

  /** 切换库（不离开编辑器，仅更新 currentDb + 重载补全） */
  const switchDb = (db: string) => {
    localStorage.setItem("omni.currentDb", db);
    setCurrentDb(db);
    setSelectedDb(null);
    // 模式由下方 effect 按数据库类型自动设置（PG 默认 public）
  };

  /** 切换连接：带上当前 SQL 跳到新连接工作台 */
  const switchConn = (nextId: string) => {
    if (!nextId || nextId === connId) return;
    sessionStorage.setItem("omni.pendingSql", sql);
    navigate(`/sql/${nextId}`);
  };

  // 从表设计页返回时带 ?db=xxx：直接定位到该库的表列表
  useEffect(() => {
    const db = sp.get("db");
    if (!db || !connId) return;
    handleSelectDb(db);
    // 清理参数，避免刷新后又被强制拉回表列表
    navigate(`/sql/${connId}`, { replace: true });
    // 仅在进入页面时执行一次
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId]);

  if (!connId || !conn) {
    return (
      <div className="p-8 text-sm text-content-muted">
        连接不存在或未配置，请先在「连接管理」中创建连接
      </div>
    );
  }

  if (offline) {
    return (
      <div className="flex h-full flex-col">
        <ConnOffline onRetry={probe} />
      </div>
    );
  }

  const getSelectedSql = (): string => {
    const editor = editorRef.current;
    if (!editor) return sql;
    const selection = editor.getSelection();
    if (!selection || selection.isEmpty()) return sql;
    const selected = editor.getModel().getValueInRange(selection);
    return selected.trim() || sql;
  };

  /** 统一的 SQL 执行入口：每次执行生成一条运行记录（query / explain / preview）。 */
  const executeSqlText = (targetRaw: string, opts: { mode?: RunKind } = {}) => {
    if (running) return;
    const target = targetRaw.trim();
    if (!target) {
      message.warning("请输入 SQL");
      return;
    }
    const mode = opts.mode ?? "query";
    const tabId = activeTabId;
    const startedAt = Date.now();
    if (mode !== "preview") {
      pushHistory(target);
      setHistory(loadHistory());
    }
    setRunning(true);
    const controller = new AbortController();
    abortRef.current = controller;
    const isCanceled = (e: any) =>
      controller.signal.aborted ||
      e?.code === "ERR_CANCELED" ||
      e?.name === "CanceledError";
    const finish = (items: ResultItem[], kind: RunKind, sqlText: string) => {
      if (abortRef.current === controller) abortRef.current = null;
      setRunning(false);
      if (items.length === 0) return;
      appendRunRecord(tabId, {
        id: `run_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`,
        sql: sqlText,
        kind,
        createdAt: Date.now(),
        elapsedMs: Math.max(0, Date.now() - startedAt),
        items,
        activeItem: items.length - 1,
        pinned: false,
      });
    };
    const targetDb = currentDb || conn?.database || undefined;

    if (mode === "explain") {
      const first = splitSql(target, conn?.type)[0] ?? target;
      const explainSql = /^\s*explain\b/i.test(first) ? first : `EXPLAIN ${first}`;
      startQueryStream(connId, explainSql, {
        limit: 0,
        chunk: STREAM_CHUNK,
        database: targetDb,
        schema: currentSchema || undefined,
        signal: controller.signal,
      })
        .then(chunkToResult)
        .then((rs) => {
          if (controller.signal.aborted) return;
          finish([{ type: "query", sql: explainSql, result: rs }], "explain", target);
        })
        .catch((e) => {
          if (isCanceled(e)) {
            if (abortRef.current === controller) abortRef.current = null;
            setRunning(false);
            return;
          }
          toastError("执行计划失败", e);
          message.error(`执行计划失败: ${(e as any)?.response?.data?.error ?? "请检查 SQL"}`);
          finish(
            [
              {
                type: "query",
                sql: explainSql,
                result: { columns: [], rows: [], rowCount: 0, elapsedMs: 0 } as ResultSet,
                error: errText(e),
              },
            ],
            "explain",
            target
          );
        });
      return;
    }

    const stmts = mode === "preview" ? [target] : splitSql(target, conn?.type);
    if (stmts.length === 0) {
      setRunning(false);
      return;
    }
    const items: ResultItem[] = [];
    const recordKind: RunKind = mode === "preview" ? "preview" : "query";
    const runStmt = (i: number) => {
      if (controller.signal.aborted) {
        if (abortRef.current === controller) abortRef.current = null;
        setRunning(false);
        return;
      }
      if (i >= stmts.length) {
        finish(items, recordKind, target);
        return;
      }
      const stmt = stmts[i];
      const isQuery = mode === "preview" || QUERY_PREFIX.test(stmt);
      const call: Promise<ResultSet | ExecResult> = isQuery
        ? startQueryStream(connId, stmt, {
            limit: 0,
            chunk: STREAM_CHUNK,
            database: targetDb,
            schema: currentSchema || undefined,
            signal: controller.signal,
          }).then(chunkToResult)
        : execDatabase(connId, stmt, targetDb, currentSchema || undefined, controller.signal);
      call
        .then((r) => {
          if (controller.signal.aborted) return;
          items.push({ type: isQuery ? "query" : "exec", sql: stmt, result: r });
          runStmt(i + 1);
        })
        .catch((e) => {
          if (isCanceled(e)) {
            if (abortRef.current === controller) abortRef.current = null;
            setRunning(false);
            return;
          }
          toastError("执行失败", e);
          items.push({
            type: isQuery ? "query" : "exec",
            sql: stmt,
            result: { columns: [], rows: [], rowCount: 0, elapsedMs: 0 } as ResultSet,
            error: errText(e),
          });
          message.error(`执行失败: ${(e as any)?.response?.data?.error ?? "请检查 SQL"}`);
          runStmt(i + 1);
        });
    };
    runStmt(0);
  };

  /** 执行前识别参数模板：有占位符时先弹参数输入，无则直接执行。 */
  const requestExecuteSql = (targetRaw: string, mode: RunKind) => {
    const target = targetRaw.trim();
    if (!target) {
      message.warning(mode === "explain" ? "请输入要分析的 SQL" : "请输入 SQL");
      return;
    }
    const sqlForParams = mode === "explain" ? splitSql(target, conn?.type)[0] ?? target : target;
    const params = extractSqlParams(sqlForParams);
    if (params.length > 0) {
      setParamDialog({
        sql: sqlForParams,
        mode,
        params,
        values: Object.fromEntries(params.map((p) => [p.key, ""])),
      });
      return;
    }
    executeSqlText(sqlForParams, { mode });
  };

  const run = () => requestExecuteSql(getSelectedSql(), "query");

  /** 在新结果记录中执行当前 SQL（不回写/替换已有记录）。 */
  const runInNewResult = () => requestExecuteSql(getSelectedSql(), "query");

  /** 取消正在执行的 SQL：浏览器断开请求，后端基于 request context 终止 */
  const stopRun = () => {
    abortRef.current?.abort();
    abortRef.current = null;
    setRunning(false);
    message.info("已停止执行");
  };

  /** 执行计划：对当前选中/第一条语句执行 EXPLAIN，生成独立运行记录 */
  const runExplain = () => {
    if (running) return;
    const target = getSelectedSql().trim();
    const first = splitSql(target, conn?.type)[0];
    if (!first) {
      message.warning("请输入要分析的 SQL");
      return;
    }
    requestExecuteSql(first, "explain");
  };

  /** DML 只读预览：把选中/当前 INSERT/UPDATE/DELETE 改写为等价 SELECT 展示 */
  const openDmlPreviewFor = (sourceSql: string) => {
    const first = splitSql(sourceSql, conn?.type)[0] ?? sourceSql;
    const result = buildDmlPreview(first, conn?.type);
    setDmlPreview({ result, sourceSql: first });
  };

  const requestDmlPreview = () => {
    const target = getSelectedSql().trim();
    if (!target) {
      message.warning("请输入要预览的 DML 语句");
      return;
    }
    const first = splitSql(target, conn?.type)[0] ?? target;
    const params = extractSqlParams(first);
    if (params.length > 0) {
      setParamDialog({
        sql: first,
        mode: "preview",
        params,
        values: Object.fromEntries(params.map((p) => [p.key, ""])),
      });
      return;
    }
    openDmlPreviewFor(first);
  };

  const confirmParamDialog = () => {
    const cur = paramDialog;
    if (!cur) return;
    const substituted = substituteSqlParams(cur.sql, cur.values);
    setParamDialog(null);
    if (cur.mode === "preview") {
      openDmlPreviewFor(substituted);
      return;
    }
    executeSqlText(substituted, { mode: cur.mode });
  };

  /** 保存当前 SQL 到本地 SQL 库 */
  const openSaveDialog = () => {
    if (!sql.trim()) {
      message.warning("当前没有可保存的 SQL");
      return;
    }
    setSaveTitle(activeTab?.title || "");
    setSaveFolder("");
    setSaveOpen(true);
  };

  const confirmSaveQuery = () => {
    const title = saveTitle.trim() || activeTab?.title || "未命名查询";
    const entry: SavedQuery = {
      id: `s_${Date.now()}`,
      title,
      sql,
      connId,
      database: currentDb || conn?.database || undefined,
      schema: currentSchema || undefined,
      folder: saveFolder.trim() || undefined,
      updatedAt: Date.now(),
    };
    const next = [entry, ...savedQueries];
    persistSaved(next);
    setSavedQueries(next);
    setSaveOpen(false);
    message.success(`已保存「${title}」`);
  };

  const deleteSavedQuery = (id: string) => {
    const next = savedQueries.filter((q) => q.id !== id);
    persistSaved(next);
    setSavedQueries(next);
  };

  const openRenameSaved = (q: SavedQuery) => {
    setRenameTarget(q);
    setRenameTitle(q.title);
    setRenameFolder(q.folder ?? "");
  };

  const confirmRenameSaved = () => {
    if (!renameTarget) return;
    const title = renameTitle.trim();
    if (!title) {
      message.warning("标题不能为空");
      return;
    }
    const next = savedQueries.map((q) =>
      q.id === renameTarget.id
        ? {
            ...q,
            title,
            folder: renameFolder.trim() || undefined,
            updatedAt: Date.now(),
          }
        : q
    );
    persistSaved(next);
    setSavedQueries(next);
    setRenameTarget(null);
    message.success("已更新");
  };

  const loadQueryIntoEditor = (text: string, q?: SavedQuery) => {
    if (q) {
      // 恢复保存时的连接/库/Schema 绑定；跨连接时在当前连接载入并提示
      pendingSchemaRef.current = q.schema || null;
      if (q.database) {
        localStorage.setItem("omni.currentDb", q.database);
        setCurrentDb(q.database);
      }
      if (q.schema) setCurrentSchema(q.schema);
      if (q.connId && q.connId !== connId) {
        message.info("该 SQL 保存于其它连接，已载入当前连接");
      }
    }
    setSql(text);
    setShowEditor(true);
    setSelectedDb(null);
    setActiveObjId(null);
    setLibOpen(false);
  };

  const openLibrary = (tab: "saved" | "history") => {
    setLibTab(tab);
    setLibQuery("");
    setLibFolder("全部");
    setLibOpen(true);
  };

  /** 直接在新建的运行记录中执行某段 SQL（不覆盖编辑器内容）。 */
  const runSqlInNewResult = (text: string) => {
    setLibOpen(false);
    setShowEditor(true);
    requestExecuteSql(text, "query");
  };

  // ---- 自定义代码片段管理 ----
  const openSnippetManager = () => {
    setSnippetMgrOpen(true);
    setSnippetEditId(null);
    setSnippetLabel("");
    setSnippetHint("");
    setSnippetText("");
  };
  const editCustomSnippet = (s: CustomSnippet) => {
    setSnippetEditId(s.id);
    setSnippetLabel(s.label);
    setSnippetHint(s.hint);
    setSnippetText(s.text);
  };
  const saveCustomSnippet = () => {
    const label = snippetLabel.trim();
    const text = snippetText;
    if (!label || !text.trim()) {
      message.warning("请填写片段名称和 SQL 内容");
      return;
    }
    let next: CustomSnippet[];
    if (snippetEditId) {
      next = customSnippets.map((s) =>
        s.id === snippetEditId ? { ...s, label, hint: snippetHint.trim(), text } : s
      );
    } else {
      next = [
        ...customSnippets,
        { id: `sn_${Date.now()}`, label, hint: snippetHint.trim(), text },
      ];
    }
    persistCustomSnippets(next);
    setCustomSnippets(next);
    setSnippetEditId(null);
    setSnippetLabel("");
    setSnippetHint("");
    setSnippetText("");
    message.success("片段已保存");
  };
  const deleteCustomSnippet = (id: string) => {
    const next = customSnippets.filter((s) => s.id !== id);
    persistCustomSnippets(next);
    setCustomSnippets(next);
    if (snippetEditId === id) setSnippetEditId(null);
  };

  /** 在编辑器光标/选区处插入代码片段 */
  const insertSnippet = (text: string) => {
    const editor = editorRef.current;
    if (editor) {
      try {
        const sel = editor.getSelection();
        if (sel) {
          editor.executeEdits("omni.snippet", [{ range: sel, text, forceMoveMarkers: true }]);
          editor.focus();
          return;
        }
      } catch {
        // Monaco API 不可用时退回整段替换
      }
    }
    setSql(sql.trim() ? `${sql.replace(/\s*$/, "")}\n${text}` : text);
  };

  // 结果集未取完时，继续从引擎拉取下一块并追加到当前结果
  const loadMoreResult = async () => {
    const item = results[activeResult];
    if (!item || item.type !== "query") return;
    const rs = item.result as ResultSet;
    if (!rs.queryId || rs.done !== false || loadingMore) return;
    setLoadingMore(true);
    try {
      const chunk = await fetchQueryStream(connId, rs.queryId, STREAM_CHUNK);
      const rows = [...rs.rows, ...chunk.rows];
      setResults(
        results.map((it, i) =>
          i === activeResult
            ? {
                ...it,
                result: {
                  ...rs,
                  rows,
                  rowCount: rows.length,
                  elapsedMs: chunk.elapsedMs,
                  done: chunk.done,
                  queryId: chunk.done ? undefined : chunk.queryId,
                },
              }
            : it
        )
      );
      if (!chunk.done && chunk.rows.length === 0) {
        message.warning("本次未取到新数据，请重试或缩小查询范围");
      }
    } catch (e) {
      toastError("加载更多失败", e);
      message.error("加载更多失败：查询会话可能已超时，请重新执行 SQL");
    } finally {
      setLoadingMore(false);
    }
  };

  const formatSql = () => {
    if (!sql.trim()) return;
    try {
      setSql(format(sql, { language: conn?.type === "clickhouse" ? "clickhouse" : "mysql" }));
    } catch (e) {
      toastError("格式化失败", e);
    }
  };

  /** 左栏右键「新建查询」：开一个查询页，并把工作台绑到该库/该模式 */
  const openQueryOn = (opts?: { db?: string; schema?: string }) => {
    newQueryTab();
    if (opts?.db) {
      localStorage.setItem("omni.currentDb", opts.db);
      setCurrentDb(opts.db);
    }
    if (opts?.schema) setCurrentSchema(opts.schema);
  };
  const [dbOptions, setDbOptions] = useState<string[]>([]);
  const [schemaOptions, setSchemaOptions] = useState<string[]>([]);
  const [connOptions, setConnOptions] = useState<{ id: string; name: string; type: string }[]>([]);
  // 是否显示 SQL 编辑器（首页默认不显示，点导航「查询」或看数据表后进入）
  const [showEditor, setShowEditor] = useState(false);
  // 服务端信息（版本 + 各库容量）
  const [serverInfo, setServerInfo] = useState<ServerInfo | null>(null);
  // 统计拉取失败的原因（非空时概览降级成一行提示）
  const [statsError, setStatsError] = useState<string | null>(null);

  // 切换连接：清空所有与「上个连接」绑定的视图状态
  // 路由是 /sql/:connId，组件不会重新挂载，必须手动重置。
  // 必须放在全部相关 state 声明之后，否则会因 const 的 TDZ 在 effect 里取到未初始化的 setter。
  useEffect(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    setRunning(false);
    setSelectedDb(null);
    setDbTables([]);
    setActiveObjId(null);
    setObjTabs([]);
    setLastTable(null);
    // 切换连接时清空上一连接的运行记录，避免旧 queryId 在新连接上加载更多
    setTabs((ts) => ts.map((t) => ({ ...t, runs: [], activeRunId: null })));
    setServerInfo(null);
    // currentDb / currentSchema 由下方「按连接类型」的 effect 重新推导
    setCurrentDb(localStorage.getItem("omni.currentDb") || "");
    // 查询 tab 保留（用户可能想在新连接跑同一句 SQL）
    // eslint-disable-next-line react-hooks/exhaustive-deps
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
  }, [connId]);

  // 全局快速打开（Ctrl+K）选中保存的 SQL / 历史时，若当前已在该工作台则直接载入编辑器
  useEffect(() => {
    const onLoadSql = (e: Event) => {
      const text = (e as CustomEvent<{ sql?: string }>).detail?.sql;
      if (typeof text !== "string") return;
      sessionStorage.removeItem("omni.pendingSql");
      setSql(text);
      setShowEditor(true);
      setSelectedDb(null);
      setActiveObjId(null);
    };
    window.addEventListener("omni:load-sql", onLoadSql);
    return () => window.removeEventListener("omni:load-sql", onLoadSql);
    // setSql 依赖 activeTabId，切换 tab 后需要重新绑定监听
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeTabId]);

  // SQL 语言服务（LSP over WebSocket）：跟随连接与当前库重建。
  // 协议细节由 monaco-languageclient 处理，这里只负责生命周期。
  // 延到下一个 tick 再启动，避开 React StrictMode 的「挂载 → 卸载 → 再挂载」，
  // 否则一次会起两个客户端，补全候选成对重复。
  useEffect(() => {
    if (!connId) return;
    const db = currentDb || conn?.database || "";
    let cancelled = false;
    let handle: SqlLanguageClientHandle | null = null;
    const timer = setTimeout(() => {
      if (cancelled) return;
      handle = startSqlLanguageClient({
        connId,
        db,
        onError: (err) => console.warn("[lsp] SQL 语言服务不可用", err),
      });
    }, 0);
    return () => {
      cancelled = true;
      clearTimeout(timer);
      void handle?.dispose();
    };
  }, [connId, currentDb, conn?.database]);

  // 连接下拉（同类连接，便于切换）：直接复用查询层镜像进 store 的列表，不再单独请求
  useEffect(() => {
    if (!conn?.type) return;
    setConnOptions(
      allConnections
        .filter((c) => c.category === "database" && c.type === conn.type)
        .map((c) => ({ id: c.id, name: c.name, type: c.type }))
    );
  }, [conn?.type, allConnections]);

  // 库下拉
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
  }, [connId]);

  // 切库 / 切连接后重置默认模式：PostgreSQL 用 public，MySQL / ClickHouse 无模式概念。
  // 达梦不预设：它的模式是业务自己的（SYSDBA/OMNI/…），猜一个不存在的 public
  // 只会在界面上挂个假模式名；留空表示「不限定模式」，用户选中哪个才按哪个执行。
  useEffect(() => {
    const t = conn?.type;
    if (!t) return;
    if (pendingSchemaRef.current !== null) {
      // 恢复已保存查询的 schema 绑定，不让默认 schema 覆盖
      setCurrentSchema(pendingSchemaRef.current);
      pendingSchemaRef.current = null;
      return;
    }
    setCurrentSchema(t === "postgresql" ? "public" : "");
  }, [conn?.type, currentDb, connId]);

  // 模式下拉（PG 才有；MySQL 返回空）
  useEffect(() => {
    if (!connId) return;
    listSchemas(connId, currentDb || undefined)
      .then((ss) => setSchemaOptions(ss ?? []))
      .catch(() => setSchemaOptions([]));
  }, [connId, currentDb]);

  // 服务端统计属于「锦上添花」的信息：拿不到不影响查询，
  // 因此失败时降级成概览里的一行提示 + 重试，不弹红色 toast。
  const reloadStats = useCallback(() => {
    if (!connId) {
      setServerInfo(null);
      setStatsError(null);
      return;
    }
    setStatsError(null);
    getDatabaseStats(connId)
      .then((info) => {
        setServerInfo(info);
        setStatsError(null);
      })
      .catch((e) => {
        setServerInfo(null);
        setStatsError(errText(e));
        console.warn("[stats] 服务端统计不可用", e);
      });
  }, [connId]);

  useEffect(() => {
    reloadStats();
  }, [reloadStats]);

  const handleSelectTable = (schema: string, table: string) => {
    setLastTable({ schema, table });
    setTabs((ts) =>
      ts.map((t) =>
        t.id === activeTabId ? { ...t, runs: [], activeRunId: null } : t
      )
    );
    // 打开（或激活）「浏览数据」对象 tab
    openObjTab("data", schema, table);
  };

  // 设计表：打开（或激活）「设计表」对象 tab
  // schema 必须是「表所在的 schema」（PG 通常是 public），不能用库名
  const openDesigner = (table: string | null, schema?: string) => {
    const s = schema || activeObj?.schema || "";
    openObjTab("design", s, table ?? "");
  };

  const dropTable = () => {
    if (!activeObj) return;
    modal.confirm({
      title: "删除表",
      content: `确定删除表 \`${activeObj.table}\` 吗？此操作不可恢复。`,
      okButtonProps: { danger: true },
      onOk: () => {
        const qualified = activeObj.schema
          ? `\`${activeObj.schema}\`.\`${activeObj.table}\``
          : `\`${activeObj.table}\``;
        execDatabase(connId, `DROP TABLE ${qualified}`)
          .then(() => {
            message.success("已删除表");
            setActiveObjId(null);
          })
          .catch((e) => {
            toastError("删除表失败", e);
          });
      },
    });
  };

/** 编辑器挂载：只记录实例与尺寸监听。补全由 monaco-languageclient 注册，不再手写 provider */
  const handleEditorMount: OnMount = (editor) => {
    editorRef.current = editor;
    // monaco-vscode-api 的 layout 服务接管后，editor 的 automaticLayout 不再跟随容器尺寸，
    // 首次创建会得到 5×5 的极小尺寸。这里用 ResizeObserver 手动 layout。
    const container = editor.getContainerDomNode();
    const ro = new ResizeObserver(() => editor.layout());
    ro.observe(container);
    layoutObserver.current?.disconnect();
    layoutObserver.current = ro;
    editor.layout();
    // 开发期调试句柄：新版 Monaco 用 EditContext 收输入，合成 KeyboardEvent 打不进去，
    // 联调补全只能通过 editor API 触发。
    if (import.meta.env.DEV) (window as any).__omniEditor = editor;
  };

  const active = results[activeResult];
  const savedFolders = Array.from(
    new Set(savedQueries.map((q) => q.folder).filter((f): f is string => !!f))
  );
  const filteredSavedQueries = savedQueries.filter((q) => {
    const kw = libQuery.trim().toLowerCase();
    const kwOk =
      !kw || q.title.toLowerCase().includes(kw) || q.sql.toLowerCase().includes(kw);
    const folderOk =
      libFolder === "全部" ||
      (libFolder === "(未分类)" ? !q.folder : (q.folder ?? "") === libFolder);
    return kwOk && folderOk;
  });
  const compareRunA = runs.find((r) => r.id === compareA) ?? null;
  const compareRunB = runs.find((r) => r.id === compareB) ?? null;
  const openCompareRuns = () => {
    if (runs.length === 0) return;
    const a = activeRun?.id ?? runs[runs.length - 1].id;
    const b = [...runs].reverse().find((r) => r.id !== a)?.id ?? a;
    setCompareA(a);
    setCompareB(b);
    setCompareOpen(true);
  };
  // 首页概览汇总
  const totalSize = serverInfo?.databases.reduce((s, d) => s + d.totalSize, 0) ?? 0;
  const totalTables = serverInfo?.databases.reduce((s, d) => s + d.tables, 0) ?? 0;
  // 达梦是「单实例单库 + 多模式」，统计里的每一行其实是模式不是库，
  // 沿用「数据库」这个标题会让人以为实例里真有十几个库
  const isDM = conn?.type === "dm";
  const scopeLabel = isDM ? "模式" : "数据库";
  // 各库字符集是否一致：一致就没必要在每行重复列一遍
  const charsetVariants = new Set(
    (serverInfo?.databases ?? []).map((d) => d.charset || "")
  ).size;

  // 仅数据库类连接显示对象导航（Redis/Mongo/ES 等无此概念）
  const isDbMode = dbCap.category === "database";

  /** 新建视图 / 存储过程：把模板落进一个新的查询标签，不打断当前正在写的 SQL */
  const openCreateTemplate = (kind: "view" | "procedure") => {
    const id = `q${Date.now()}`;
    setTabs((ts) => [
      ...ts,
      {
        id,
        title: kind === "view" ? "新建视图" : "新建存储过程",
        sql: buildCreateTemplate(kind, {
          type: conn?.type,
          db: currentDb || selectedDb || conn?.database || "",
          schema: currentSchema,
        }),
        runs: [],
        activeRunId: null,
      },
    ]);
    setActiveTabId(id);
    setSelectedDb(null);
    setActiveObjId(null);
    setShowEditor(true);
    setTimeout(() => editorRef.current?.focus(), 120);
  };

  // 对象导航（参考 Navicat 的图标工具栏）
  // 导入/导出是全局入口（向导内再选表），紧跟在「备份」后面。
  // ready=false 的项要么未实现（计划中），要么当前连接能力不支持。
  const navItems = [
    { key: "newTable", label: "新建表", icon: Table, ready: capDDL },
    { key: "view", label: "视图", icon: Eye, ready: capDDL },
    { key: "function", label: "存储过程", icon: FunctionSquare, ready: capDDL && dbCap.supports.procedure },
    { key: "user", label: "用户", icon: Users, ready: capUserMgr },
    { key: "query", label: "查询", icon: FileSearch, ready: capQuery },
    { key: "backup", label: "备份", icon: Archive, ready: capTransfer },
    // 导入导出用「文件进出」图标而不是上下箭头：Download/Upload 以本地为主角，
    // 在这里容易读成反向（从库出去到底是↓还是↑），文件图标没有这层歧义
    { key: "exportData", label: "导出", icon: FileOutput, ready: capTransfer },
    { key: "importData", label: "导入", icon: FileInput, ready: capTransfer },
    { key: "runSql", label: "运行 SQL", icon: UploadCloud, ready: capTransfer },
    { key: "doc", label: "设计文档", icon: FileDown, ready: capSchemaDoc },
    { key: "sync", label: "同步", icon: ArrowLeftRight, ready: capTransfer && capDDL },
    { key: "auto", label: "自动运行", icon: Clock, ready: false },
    { key: "model", label: "模型", icon: Network, ready: capDiagram },
  ] as const;

  const onNav = (key: string) => {
    switch (key) {
      case "newTable":
        openDesigner(null);
        return;
      case "query":
        newQueryTab();
        setTimeout(() => editorRef.current?.focus(), 50);
        return;
      case "view":
        openCreateTemplate("view");
        return;
      case "function":
        openCreateTemplate("procedure");
        return;
      case "exportData":
        setTransferMode("exportData");
        setTransferOpen(true);
        return;
      case "importData":
        setTransferMode("importData");
        setTransferOpen(true);
        return;
      case "backup":
        setBackupOpen(true);
        return;
      case "runSql":
        setTransferMode("runSql");
        setTransferOpen(true);
        return;
      case "user":
        setPrivilegeOpen(true);
        return;
      case "sync":
        setSyncSource(undefined);
        setSyncOpen(true);
        return;
      case "doc":
        setDocOpen(true);
        return;
      case "model":
        navigate(
          `/sql/${connId}/er${selectedSchema ? `?schema=${encodeURIComponent(selectedSchema)}` : ""}`
        );
        return;
      default:
        return;
    }
  };

  return (
    <div className="flex h-full flex-col">
      {/* 对象导航：整行通栏（原来左侧「数据库 / N 个库」标题占掉的那段也归它），
          左栏收起时也不会跟着消失 */}
      {isDbMode && (
        <div className="flex shrink-0 items-center gap-0.5 overflow-x-auto border-b border-line bg-surface-panel px-2 py-1">
          {navItems.map((it) => {
            const Icon = it.icon;
            return (
              <span
                key={it.key}
                title={it.ready ? it.label : `${it.label}（${dbCap.category === "database" ? "当前数据源不支持" : "计划中"}）`}
                className="inline-flex shrink-0"
              >
                <button
                  type="button"
                  disabled={!it.ready}
                  onClick={() => onNav(it.key)}
                  className={
                    it.ready
                      ? "flex shrink-0 cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-primary-light"
                      : "flex shrink-0 cursor-not-allowed items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-content-faint/45"
                  }
                >
                  <Icon className="h-3.5 w-3.5" />
                  <span className="whitespace-nowrap">{it.label}</span>
                </button>
              </span>
            );
          })}
        </div>
      )}

      {/* 主体 */}
      <div className="flex min-h-0 flex-1">
        <ResizableAside defaultWidth={256} persistKey="omni.pane.sql">
          <SchemaTree
            connId={connId}
            database={conn.database}
            activeDb={currentDb}
            activeSchema={selectedSchema ?? undefined}
            onSelectTable={handleSelectTable}
            onSelectDatabase={(db) => handleSelectDb(db)}
            onSelectSchema={(db, schema) => handleSelectDb(db, schema)}
            onDesignTable={(schema, table) => openDesigner(table, schema)}
            onNewQuery={openQueryOn}
            onNewTable={({ schema }) => openDesigner(null, schema)}
            onSyncTable={(schema, table) => {
              setSyncSource({ schema, table });
              setSyncOpen(true);
            }}
            onTransfer={(mode, db) => {
              if (db && db !== currentDb) switchDb(db);
              setTransferMode(mode);
              setTransferOpen(true);
            }}
          />
        </ResizableAside>

        <div className="flex min-w-0 flex-1 flex-col">
          {/* 第 2 行：首页按钮 + 对象 tab（左对齐） */}
          <div className="flex shrink-0 items-center gap-1 overflow-x-auto border-b border-line bg-surface-panel px-2 py-1">
            {/* 首页：回到该连接的概览（信息详情） */}
            <button
              type="button"
              onClick={() => {
                setSelectedDb(null);
                setActiveObjId(null);
                setShowEditor(false);
              }}
              className={`flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-xs transition-colors ${
                !activeObj && !selectedDb && !showEditor
                  ? "bg-surface font-medium text-content"
                  : "text-content-muted hover:bg-surface-raised hover:text-content"
              }`}
              title="首页 · 数据库概览"
              aria-label="首页"
            >
              <Home className="h-3.5 w-3.5" />
            </button>

            {objTabs.map((t) => (
              <button
                key={t.id}
                type="button"
                onClick={() => setActiveObjId(t.id)}
                className={`flex shrink-0 cursor-pointer items-center gap-1 rounded-t-md px-3 py-1 text-xs transition-colors ${
                  t.id === activeObjId
                    ? "bg-surface text-content"
                    : "text-content-muted hover:bg-surface-raised hover:text-content"
                }`}
                title={`${t.kind === "data" ? "浏览数据" : "设计表"} · ${t.schema}.${t.table}`}
              >
                <span className="text-content-faint">{t.kind === "data" ? "▦" : "✎"}</span>
                <span className="max-w-[220px] truncate">
                  {t.table ? `${t.table} @${t.schema}` : "新建表"}
                </span>
                <span
                  onClick={(e) => {
                    e.stopPropagation();
                    closeObjTab(t.id);
                  }}
                  className="ml-1 cursor-pointer text-content-faint hover:text-danger"
                >
                  ×
                </span>
              </button>
            ))}
          </div>

        {/* 编辑器工具条：仅在 SQL 编辑器视图出现 */}
        {showEditor && !selectedDb && !activeObj && (
          <>
            <div className="flex items-center gap-1 border-b border-line px-2 py-1">
            <button
              type="button"
              onClick={running ? stopRun : run}
              className={`flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] font-medium transition-colors ${
                running
                  ? "text-danger hover:bg-danger/10"
                  : "text-primary-light hover:bg-primary-subtle"
              }`}
              title={running ? "停止执行" : "Ctrl+Enter 执行（生成独立运行记录）"}
            >
              {running ? <Square className="h-3.5 w-3.5" /> : <Play className="h-3.5 w-3.5" />}
              {running ? "停止" : "执行"}
            </button>
            <button
              type="button"
              onClick={runInNewResult}
              disabled={running}
              className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content disabled:cursor-wait disabled:opacity-50"
              title="在新结果记录中执行当前 SQL（保留已有运行记录）"
            >
              <Layers className="h-3.5 w-3.5" />
              新结果执行
            </button>
            <button
              type="button"
              onClick={runExplain}
              disabled={running}
              className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content disabled:cursor-wait disabled:opacity-50"
              title="执行计划（EXPLAIN）"
            >
              <FileSearch className="h-3.5 w-3.5" />
              执行计划
            </button>
            <button
              type="button"
              onClick={requestDmlPreview}
              disabled={running}
              className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content disabled:cursor-wait disabled:opacity-50"
              title="DML 只读预览：把 INSERT / UPDATE / DELETE 改写为 SELECT"
            >
              <Eye className="h-3.5 w-3.5" />
              DML 预览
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
                items: [
                  ...SQL_SNIPPETS.map((s, i) => ({
                    key: `b:${i}`,
                    label: (
                      <div className="max-w-[260px]">
                        <div className="text-xs">{s.label}</div>
                        <div className="text-[10px] text-content-faint">{s.hint}</div>
                      </div>
                    ),
                  })),
                  ...(customSnippets.length > 0
                    ? [
                        { type: "divider" as const },
                        ...customSnippets.map((s) => ({
                          key: `c:${s.id}`,
                          label: (
                            <div className="max-w-[260px]">
                              <div className="text-xs">{s.label}</div>
                              <div className="text-[10px] text-content-faint">
                                {s.hint || "自定义片段"}
                              </div>
                            </div>
                          ),
                        })),
                      ]
                    : []),
                  { type: "divider" as const },
                  { key: "manage", label: "管理自定义片段…" },
                ],
                onClick: ({ key }) => {
                  if (key === "manage") {
                    openSnippetManager();
                    return;
                  }
                  if (key.startsWith("b:")) {
                    insertSnippet(SQL_SNIPPETS[Number(key.slice(2))]?.text ?? "");
                    return;
                  }
                  if (key.startsWith("c:")) {
                    const found = customSnippets.find((s) => s.id === key.slice(2));
                    if (found) insertSnippet(found.text);
                  }
                },
              }}
            >
              <button
                type="button"
                className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
                title="插入 SQL 代码片段"
              >
                <Pencil className="h-3.5 w-3.5" />
                片段
              </button>
            </Dropdown>
            <button
              type="button"
              onClick={openSaveDialog}
              className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
              title="保存当前 SQL"
            >
              <Save className="h-3.5 w-3.5" />
              保存
            </button>
            <button
              type="button"
              onClick={() => openLibrary("saved")}
              className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
              title="SQL 库（已保存查询 / 历史记录，支持搜索）"
            >
              <Bookmark className="h-3.5 w-3.5" />
              SQL 库
            </button>
            <button
              type="button"
              onClick={() => openLibrary("history")}
              className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
              title="搜索执行历史"
            >
              <History className="h-3.5 w-3.5" />
              历史
            </button>
            {/* 参考 Navicat：连接 / 库 / 模式 三个切换器 */}
            <div className="ml-auto flex items-center gap-1.5">
              {conn?.readOnly && (
                <button
                  type="button"
                  onClick={async () => {
                    try {
                      if (unlockInfo) {
                        await lockConnection(connId);
                        message.success("已重新锁定为只读");
                      } else {
                        await unlockConnection(connId, 60);
                        message.success("已临时解锁 60 秒");
                      }
                    } catch (e) {
                      toastError("只读解锁操作失败", e);
                    }
                  }}
                  className={`flex shrink-0 cursor-pointer items-center gap-1 rounded px-2 py-1 text-[11px] transition-colors ${
                    unlockInfo
                      ? "bg-warning/15 text-warning hover:bg-warning/25"
                      : "text-content-secondary hover:bg-surface-raised hover:text-content"
                  }`}
                  title={
                    unlockInfo
                      ? "只读连接已临时解锁，点击立即重新锁定"
                      : "临时解锁只读连接 60 秒（仅当前连接生效）"
                  }
                >
                  {unlockInfo
                    ? `只读已解锁 ${Math.max(0, unlockInfo.expiresAt - Math.floor(Date.now() / 1000))}s · 锁定`
                    : "只读 · 临时解锁"}
                </button>
              )}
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
            </div>
          </div>
          </>
        )}

          {selectedDb ? (
            <DatabaseTablesPanel
              connId={connId || ""}
              conn={conn}
              db={selectedDb}
              hideDbName={isDM}
              initialSchema={selectedSchema ?? ""}
              tables={dbTables}
              loading={dbTablesLoading}
              onBack={() => {
                // 回到数据库概览（首页统计）
                setSelectedDb(null);
                setSelectedSchema(null);
                setShowEditor(false);
              }}
              onOpenTable={(schema, table) => handleSelectTable(schema, table)}
              onDesignTable={(schema, table) => openDesigner(table, schema)}
              onReload={() => handleSelectDb(selectedDb, selectedSchema ?? undefined)}
            />
          ) : !showEditor && !activeObj ? (
            <div className="h-full overflow-auto">

                <div className="space-y-4 p-4">
                {/* 统计不可用：连接层故障时不要用红色报错打断工作台，
                    这里给一行原因 + 重试入口，其余功能照常可用 */}
                {statsError && (
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-line bg-surface-panel px-4 py-2 text-xs text-content-faint">
                    {/* 驱动原文经常很长（connectex/wsarecv 之类），这里截断，完整原因见 title */}
                    <span title={statsError}>
                      服务端统计不可用：
                      {statsError.length > 110 ? `${statsError.slice(0, 110)}…` : statsError}
                    </span>
                    <button
                      type="button"
                      className="text-primary hover:underline"
                      onClick={reloadStats}
                    >
                      重试
                    </button>
                  </div>
                )}
                {/* 概览 */}
                <div className="grid grid-cols-2 gap-2.5 xl:grid-cols-4">
                  <StatCard label="服务端版本" value={serverInfo?.version ?? "—"} mono />
                  <StatCard
                    label="运行时长"
                    value={formatUptime(serverInfo?.uptimeSeconds)}
                    hint={isDM ? "取自 V$INSTANCE 的启动时间（DATEDIFF 到当前）" : undefined}
                  />
                  <StatCard
                    label="连接数"
                    value={
                      serverInfo?.maxConnections
                        ? `${serverInfo.threadsConnected ?? 0} / ${serverInfo.maxConnections}`
                        : "—"
                    }
                    hint={
                      isDM
                        ? "当前会话数取自 V$SESSIONS，上限取自参数 MAX_SESSIONS"
                        : undefined
                    }
                  />
                  <StatCard label="总占用" value={formatSize(totalSize)} />
                </div>

                <div className="grid grid-cols-2 gap-2.5 xl:grid-cols-4">
                  <StatCard
                    label={scopeLabel}
                    value={serverInfo ? `${serverInfo.databases.length} 个` : "—"}
                  />
                  <StatCard label="表总数" value={totalTables > 0 ? `${totalTables}` : "—"} />
                  <StatCard
                    label="查询总量"
                    value={
                      serverInfo?.questions !== undefined
                        ? serverInfo.questions.toLocaleString()
                        : "—"
                    }
                    hint={
                      isDM
                        ? "V$SYSSTAT 的 sql executed count：实例启动以来累计执行次数"
                        : undefined
                    }
                  />
                  <StatCard
                    label="慢查询"
                    value={
                      serverInfo?.slowQueries !== undefined
                        ? serverInfo.slowQueries.toLocaleString()
                        : "—"
                    }
                    hint={
                      isDM
                        ? "V$SQL_HISTORY 中耗时 ≥ 1 秒的语句条数；该视图只滚动保留最近约 1 万条"
                        : undefined
                    }
                  />
                </div>

                {/* 实例明细 */}
                {serverInfo && (
                  <div className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-lg border border-line bg-surface-panel px-4 py-2 font-mono text-xs text-content-faint">
                    {serverInfo.versionComment && <span>{serverInfo.versionComment}</span>}
                    {serverInfo.hostname && (
                      <span>
                        {serverInfo.hostname}
                        {serverInfo.port ? `:${serverInfo.port}` : ""}
                      </span>
                    )}
                    {serverInfo.socket && <span>socket: {serverInfo.socket}</span>}
                    {(serverInfo.charset || serverInfo.collation) && (
                      <span>
                        服务端字符集: {serverInfo.charset || "—"}
                        {serverInfo.collation ? ` / ${serverInfo.collation}` : ""}
                      </span>
                    )}
                    {serverInfo.bufferPoolSize ? (
                      <span>缓冲池: {formatSize(serverInfo.bufferPoolSize)}</span>
                    ) : null}
                  </div>
                )}

                {/* 各库容量 */}
                {serverInfo && serverInfo.databases.length > 0 && (
                  <AntTable<DatabaseStat>
                    size="small"
                    rowKey="name"
                    dataSource={serverInfo.databases}
                    pagination={false}
                    scroll={{ x: "max-content" }}
                    onRow={(d) => ({
                      // 达梦/PG 的这张表列的是「模式」，点进去要带上库名，
                      // 否则模式名会被当成库名（左树跟着折叠、表清单为空）
                      onClick: () =>
                        isDM
                          ? handleSelectDb(currentDb || dbOptions[0] || "", d.name)
                          : handleSelectDb(d.name),
                      style: { cursor: "pointer" },
                    })}
                    columns={[
                      {
                        title: scopeLabel,
                        dataIndex: "name",
                        render: (v: string) => <span className="font-mono text-content">{v}</span>,
                      },
                      // 「表数」列去掉了：左树的库行右侧就是表数，展开即见，
                      // 概览只留左树给不了的体积维度（数据/索引/占用）
                      {
                        title: "数据",
                        dataIndex: "dataSize",
                        align: "right",
                        width: 100,
                        sorter: (a, b) => a.dataSize - b.dataSize,
                        render: (v: number) => (
                          <span className="font-mono text-xs text-content-faint">
                            {formatSize(v)}
                          </span>
                        ),
                      },
                      {
                        title: "索引",
                        dataIndex: "indexSize",
                        align: "right",
                        width: 100,
                        sorter: (a, b) => a.indexSize - b.indexSize,
                        render: (v: number) => (
                          <span className="font-mono text-xs text-content-faint">
                            {formatSize(v)}
                          </span>
                        ),
                      },
                      {
                        title: "占用",
                        dataIndex: "totalSize",
                        align: "right",
                        width: 100,
                        defaultSortOrder: "descend",
                        sorter: (a, b) => a.totalSize - b.totalSize,
                        render: (v: number) => (
                          <span className="font-mono text-xs text-content">{formatSize(v)}</span>
                        ),
                      },
                      // 字符集列只在各库不一致时才有信息量；PG 下每行都是 UTF8，
                      // 与上方「服务端字符集」那行完全重复，索性不渲染
                      ...(charsetVariants > 1
                        ? [
                            {
                              title: "字符集",
                              dataIndex: "charset",
                              render: (v?: string) => (
                                <span className="font-mono text-xs text-content-faint">{v || "—"}</span>
                              ),
                            },
                          ]
                        : []),
                    ]}
                  />
                )}
                </div>
            </div>
          ) : (
            <>
          {/* SQL 编辑器（首页不显示；浏览数据时隐藏，让数据网格占满） */}
          <div
            className={`${activeObj || !showEditor ? "hidden" : "h-[45%] shrink-0"} border-b border-line`}
          >
            <Editor
              height="100%"
              language="sql"
              theme={editorDark ? "vs-dark" : "vs"}
              value={sql}
              onChange={(v) => setSql(v ?? "")}
              onMount={handleEditorMount}
              options={{
                minimap: { enabled: false },
                fontSize: 14,
                fontFamily: "JetBrains Mono, Consolas, monospace",
                scrollBeyondLastLine: false,
                // 主动弹出补全（SQL 关键字 / 表名 / 字段名）
                quickSuggestions: { other: true, comments: false, strings: false },
                suggestOnTriggerCharacters: true,
              }}
            />
          </div>

          {/* 结果区 / 数据表格 */}
          <div className="min-h-0 flex-1">
            {activeObj ? (
              activeObj.kind === "design" ? (
                <div className="flex h-full flex-col">
                  {/* 标题与关闭按钮由上方 tab 承担，此处不再重复 */}
                  <div className="min-h-0 flex-1 overflow-hidden p-3">
                    <TableDesigner
                      connId={connId}
                      schema={activeObj.schema}
                      editTable={activeObj.table || undefined}
                      onSaved={(name) =>
                        setObjTabs((prev) =>
                          prev.map((t) => (t.id === activeObj.id ? { ...t, table: name } : t))
                        )
                      }
                    />
                  </div>
                </div>
              ) : (
              <div className="flex h-full flex-col">
                {/* 表名与「返回列表」由上方对象标签承担，这里直接进数据表格 */}
                <div className="min-h-0 flex-1">
                  <TableDataGrid
                    connId={connId}
                    connType={conn?.type}
                    schema={activeObj.schema}
                    table={activeObj.table}
                    actions={
                      <>
                        <button
                          type="button"
                          title="修改结构"
                          aria-label="修改结构"
                          onClick={() => openDesigner(activeObj.table, activeObj.schema)}
                          className="flex h-5 w-5 cursor-pointer items-center justify-center rounded text-content-muted transition-colors hover:bg-surface-raised hover:text-content"
                        >
                          <Pencil className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          title="删除表"
                          aria-label="删除表"
                          onClick={dropTable}
                          className="flex h-5 w-5 cursor-pointer items-center justify-center rounded text-danger transition-colors hover:bg-danger/10"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </>
                    }
                  />
                </div>
              </div>
              )
            ) : (
              <div className="flex h-full flex-col">
                {runs.length > 0 && (
                  <div className="flex items-center gap-1 border-b border-line px-2 py-1">
                    <span className="shrink-0 text-[11px] text-content-faint">运行记录</span>
                    <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
                      {runs.map((run, idx) => {
                        const isActiveRun = run.id === (activeRun?.id ?? "");
                        const firstResult = run.items[0]?.result as ResultSet | undefined;
                        return (
                          <div
                            key={run.id}
                            className={`flex shrink-0 items-center gap-0.5 rounded text-xs transition-colors ${
                              isActiveRun
                                ? "bg-primary/15 text-primary"
                                : "text-content-muted hover:bg-surface-raised"
                            }`}
                          >
                            <button
                              type="button"
                              onClick={() => selectRunRecord(run.id)}
                              className="flex min-w-0 cursor-pointer items-center gap-1 py-0.5 pl-2 pr-1 text-left"
                              title={`${makeRunLabel(run.sql, run.kind)}\n${new Date(run.createdAt).toLocaleTimeString()}\n${run.sql}`}
                            >
                              {run.pinned && <Pin className="h-3 w-3 shrink-0 text-warning" />}
                              <span className="max-w-[150px] truncate">
                                {idx + 1}. {makeRunLabel(run.sql, run.kind)}
                              </span>
                              <span className="shrink-0 font-mono text-[10px] opacity-70">
                                {firstResult && "rowCount" in firstResult
                                  ? `${firstResult.rowCount}行`
                                  : run.items[0]?.type === "exec"
                                    ? `${(run.items[0].result as ExecResult).affected}行`
                                    : ""}
                              </span>
                            </button>
                            <button
                              type="button"
                              onClick={() => togglePinRun(run.id)}
                              className={`cursor-pointer p-0.5 ${
                                run.pinned
                                  ? "text-warning"
                                  : "text-content-faint hover:text-content"
                              }`}
                              title={run.pinned ? "取消固定" : "固定运行记录"}
                            >
                              {run.pinned ? (
                                <PinOff className="h-3 w-3" />
                              ) : (
                                <Pin className="h-3 w-3" />
                              )}
                            </button>
                            <button
                              type="button"
                              onClick={() => closeRunRecord(run.id)}
                              className="cursor-pointer px-1 py-0.5 text-content-faint hover:text-danger"
                              title="关闭运行记录"
                            >
                              ×
                            </button>
                          </div>
                        );
                      })}
                    </div>
                    {runs.length > 1 && (
                      <button
                        type="button"
                        onClick={openCompareRuns}
                        className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
                        title="对比两条运行记录"
                      >
                        <ArrowLeftRight className="h-3.5 w-3.5" />
                        对比
                      </button>
                    )}
                  </div>
                )}
                {results.length > 1 && (
                  <div className="flex items-center gap-1 border-b border-line px-2 py-1">
                    {results.map((r, i) => (
                      <button
                        key={i}
                        type="button"
                        onClick={() => setActiveResult(i)}
                        className={`cursor-pointer rounded px-2 py-0.5 text-xs transition-colors ${
                          activeResult === i
                            ? "bg-primary/15 text-primary"
                            : "text-content-muted hover:bg-surface-raised"
                        }`}
                      >
                        结果 {i + 1}
                      </button>
                    ))}
                  </div>
                )}
                {active?.error && (
                  <div className="border-b border-danger/20 bg-danger/5 px-3 py-1.5 text-xs text-danger">
                    执行失败：{active.error}
                  </div>
                )}
                <div className="min-h-0 flex-1">
                  {active?.type === "query" ? (
                    <ResultGrid
                      key={`${activeRun?.id ?? "none"}-${activeResult}`}
                      result={active.result as ResultSet}
                      onLoadMore={loadMoreResult}
                      loadingMore={loadingMore}
                    />
                  ) : active?.type === "exec" ? (
                    <div className="p-4 text-sm text-content">
                      执行成功：影响{" "}
                      <span className="font-medium text-success">
                        {(active.result as ExecResult).affected}
                      </span>{" "}
                      行，耗时 {(active.result as ExecResult).elapsedMs} ms
                    </div>
                  ) : (
                    <div className="flex h-full flex-col items-center justify-center gap-3 text-sm text-content-faint">
                      <span>执行 SQL 后在此显示结果集，或从左侧表树浏览数据</span>
                      {lastTable && (
                        <Button
                          icon={<Table className="h-4 w-4" />}
                          onClick={() => openObjTab("data", lastTable.schema, lastTable.table)}
                        >
                          继续浏览「{lastTable.table}」
                        </Button>
                      )}
                    </div>
                  )}
                </div>
              </div>
            )}
          </div>
            </>
          )}
        </div>
      </div>

      {/* 状态栏 */}
      <div className="flex items-center gap-4 border-t border-line px-4 py-1.5 text-xs text-content-muted">
        {active?.type === "query" && (
          <>
            <span className="text-success">
              返回 {(active.result as ResultSet).rowCount} 行
            </span>
            {(active.result as ResultSet).done === false && (
              <span className="text-content-faint">结果集未取完，可在上方「加载更多」继续</span>
            )}
            <span>耗时 {(active.result as ResultSet).elapsedMs} ms</span>
          </>
        )}
        {active?.type === "exec" && (
          <>
            <span className="text-success">
              影响 {(active.result as ExecResult).affected} 行
            </span>
            <span>耗时 {(active.result as ExecResult).elapsedMs} ms</span>
          </>
        )}
        <span className="ml-auto">SQL IDE · 选中片段执行 / Ctrl+Enter 执行全部</span>
      </div>

      <ImportExportWizard
        open={transferOpen}
        onClose={() => setTransferOpen(false)}
        connId={connId}
        dbType={conn?.type}
        db={currentDb ?? ""}
        defaultSchema={selectedSchema ?? undefined}
        initialMode={transferMode}
      />

      <PrivilegePanel
        open={privilegeOpen}
        onClose={() => setPrivilegeOpen(false)}
        connId={connId}
        dbType={conn?.type ?? ""}
        database={currentDb ?? undefined}
        schema={selectedSchema ?? undefined}
      />

      <SchemaDocDialog
        open={docOpen}
        onClose={() => setDocOpen(false)}
        connId={connId}
        connName={conn?.name}
        database={currentDb ?? undefined}
        schema={selectedSchema ?? undefined}
      />

      <BackupPanel
        open={backupOpen}
        onClose={() => setBackupOpen(false)}
        connId={connId}
        conn={conn ?? undefined}
        database={currentDb ?? undefined}
        schema={selectedSchema ?? undefined}
        onRestored={() => {
          if (selectedDb) handleSelectDb(selectedDb, selectedSchema ?? undefined);
        }}
      />

      <SyncPanel
        open={syncOpen}
        onClose={() => setSyncOpen(false)}
        connId={connId}
        conn={conn}
        database={currentDb ?? undefined}
        schema={selectedSchema ?? undefined}
        source={syncSource}
        onChanged={() => {
          if (selectedDb) handleSelectDb(selectedDb, selectedSchema ?? undefined);
        }}
      />

      <Modal
        open={saveOpen}
        title="保存当前 SQL"
        okText="保存"
        cancelText="取消"
        onOk={confirmSaveQuery}
        onCancel={() => setSaveOpen(false)}
        destroyOnHidden
      >
        <div className="space-y-2 py-2">
          <div className="text-xs text-content-muted">名称</div>
          <Input
            autoFocus
            value={saveTitle}
            onChange={(e) => setSaveTitle(e.target.value)}
            onPressEnter={confirmSaveQuery}
            placeholder="例如：近 7 天订单统计"
            maxLength={80}
          />
          <div className="text-xs text-content-muted">文件夹（可选）</div>
          <Input
            value={saveFolder}
            onChange={(e) => setSaveFolder(e.target.value)}
            placeholder="例如：报表 / 运维排查"
            maxLength={60}
            list="omni-sql-folders"
          />
          <datalist id="omni-sql-folders">
            {savedFolders.map((f) => (
              <option key={f} value={f} />
            ))}
          </datalist>
          <div className="text-xs text-content-faint">
            将保存到浏览器本地 SQL 库，可随时载入编辑器；绑定当前连接 / 库 / Schema。
          </div>
        </div>
      </Modal>

      <Modal
        open={libOpen}
        title="SQL 库"
        footer={null}
        width={680}
        onCancel={() => setLibOpen(false)}
        destroyOnHidden
      >
        <div className="mb-3 flex items-center gap-2">
          <div className="flex rounded-md border border-line p-0.5">
            <button
              type="button"
              onClick={() => setLibTab("saved")}
              className={`cursor-pointer rounded px-2 py-1 text-xs transition-colors ${
                libTab === "saved"
                  ? "bg-primary-subtle text-primary-light"
                  : "text-content-secondary hover:text-content"
              }`}
            >
              已保存 ({savedQueries.length})
            </button>
            <button
              type="button"
              onClick={() => setLibTab("history")}
              className={`cursor-pointer rounded px-2 py-1 text-xs transition-colors ${
                libTab === "history"
                  ? "bg-primary-subtle text-primary-light"
                  : "text-content-secondary hover:text-content"
              }`}
            >
              历史 ({history.length})
            </button>
          </div>
          <Input
            size="small"
            allowClear
            prefix={<Search className="h-3.5 w-3.5 text-content-faint" />}
            value={libQuery}
            onChange={(e) => setLibQuery(e.target.value)}
            placeholder={libTab === "saved" ? "搜索已保存的 SQL" : "搜索执行历史"}
            className="flex-1"
          />
        </div>
        {libTab === "saved" && savedQueries.length > 0 && (
          <div className="mb-2 flex items-center gap-1.5 overflow-x-auto">
            <span className="shrink-0 text-[11px] text-content-faint">文件夹</span>
            {[
              "全部",
              ...savedFolders,
              ...(savedQueries.some((q) => !q.folder) ? ["(未分类)"] : []),
            ].map((f) => (
              <button
                key={f}
                type="button"
                onClick={() => setLibFolder(f)}
                className={`shrink-0 cursor-pointer rounded px-2 py-0.5 text-[11px] transition-colors ${
                  libFolder === f
                    ? "bg-primary-subtle text-primary-light"
                    : "text-content-muted hover:bg-surface-raised hover:text-content"
                }`}
              >
                {f}
              </button>
            ))}
          </div>
        )}
        <div className="max-h-[420px] min-h-[120px] space-y-2 overflow-auto pr-1">
          {libTab === "saved" ? (
            filteredSavedQueries.length === 0 ? (
              <div className="py-10 text-center text-xs text-content-faint">
                {savedQueries.length === 0 ? "还没有保存的 SQL，点击工具栏「保存」即可收藏" : "没有匹配的已保存 SQL"}
              </div>
            ) : (
              filteredSavedQueries.map((q) => (
                  <div
                    key={q.id}
                    className="rounded-md border border-line bg-surface-panel p-2 transition-colors hover:border-primary/40"
                  >
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        onClick={() => loadQueryIntoEditor(q.sql, q)}
                        className="min-w-0 flex-1 cursor-pointer truncate text-left text-xs font-medium text-primary-light hover:underline"
                        title={q.title}
                      >
                        {q.title}
                      </button>
                      {q.folder && (
                        <span className="shrink-0 rounded bg-surface-raised px-1.5 py-0.5 text-[10px] text-content-muted">
                          {q.folder}
                        </span>
                      )}
                      <span className="shrink-0 text-[10px] text-content-faint">
                        {new Date(q.updatedAt).toLocaleString()}
                      </span>
                      <button
                        type="button"
                        onClick={() => runSqlInNewResult(q.sql)}
                        className="shrink-0 cursor-pointer rounded p-1 text-content-faint transition-colors hover:bg-primary-subtle hover:text-primary-light"
                        title="在新结果中执行"
                      >
                        <Play className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => openRenameSaved(q)}
                        className="shrink-0 cursor-pointer rounded p-1 text-content-faint transition-colors hover:bg-surface-raised hover:text-content"
                        title="重命名 / 移动文件夹"
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => deleteSavedQuery(q.id)}
                        className="shrink-0 cursor-pointer rounded p-1 text-content-faint transition-colors hover:bg-danger/10 hover:text-danger"
                        title="删除"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                    {(q.connId || q.database || q.schema) && (
                      <div className="mt-0.5 text-[10px] text-content-faint">
                        绑定：
                        {[
                          q.connId === connId ? "当前连接" : q.connId ? "其它连接" : "",
                          q.database ? `库 ${q.database}` : "",
                          q.schema ? `Schema ${q.schema}` : "",
                        ]
                          .filter(Boolean)
                          .join(" · ") || "当前连接"}
                      </div>
                    )}
                    <pre className="mt-1 max-h-16 overflow-hidden whitespace-pre-wrap break-all font-mono text-[11px] text-content-muted">
                      {q.sql.length > 240 ? `${q.sql.slice(0, 240)}…` : q.sql}
                    </pre>
                  </div>
                ))
            )
          ) : history.filter((h) => !libQuery.trim() || h.toLowerCase().includes(libQuery.trim().toLowerCase())).length === 0 ? (
            <div className="py-10 text-center text-xs text-content-faint">
              {history.length === 0 ? "暂无执行历史" : "没有匹配的历史 SQL"}
            </div>
          ) : (
            history
              .map((h, i) => ({ sql: h, idx: i }))
              .filter(({ sql: h }) => !libQuery.trim() || h.toLowerCase().includes(libQuery.trim().toLowerCase()))
              .map(({ sql: h, idx }) => (
                <div
                  key={idx}
                  className="group flex items-start gap-1 rounded-md border border-line bg-surface-panel p-2 transition-colors hover:border-primary/40 hover:bg-surface-raised"
                >
                  <button
                    type="button"
                    onClick={() => loadQueryIntoEditor(h)}
                    className="min-w-0 flex-1 cursor-pointer text-left"
                  >
                    <pre className="max-h-24 overflow-hidden whitespace-pre-wrap break-all font-mono text-[11px] text-content-secondary">
                      {h.length > 400 ? `${h.slice(0, 400)}…` : h}
                    </pre>
                  </button>
                  <button
                    type="button"
                    onClick={() => runSqlInNewResult(h)}
                    className="shrink-0 cursor-pointer rounded p-1 text-content-faint hover:bg-primary-subtle hover:text-primary-light"
                    title="在新结果中执行"
                  >
                    <Play className="h-3.5 w-3.5" />
                  </button>
                </div>
              ))
          )}
        </div>
      </Modal>

      {/* 重命名 / 移动保存的 SQL */}
      <Modal
        open={!!renameTarget}
        title="重命名 / 移动 SQL"
        okText="保存"
        cancelText="取消"
        onOk={confirmRenameSaved}
        onCancel={() => setRenameTarget(null)}
      >
        <div className="space-y-2 py-2">
          <div className="text-xs text-content-muted">名称</div>
          <Input
            autoFocus
            value={renameTitle}
            onChange={(e) => setRenameTitle(e.target.value)}
            onPressEnter={confirmRenameSaved}
            maxLength={80}
          />
          <div className="text-xs text-content-muted">文件夹</div>
          <Input
            value={renameFolder}
            onChange={(e) => setRenameFolder(e.target.value)}
            placeholder="留空表示未分类"
            maxLength={60}
            list="omni-sql-folders"
          />
        </div>
      </Modal>

      {/* 自定义片段管理 */}
      <Modal
        open={snippetMgrOpen}
        title="管理自定义片段"
        footer={null}
        width={720}
        onCancel={() => setSnippetMgrOpen(false)}
      >
        <div className="grid grid-cols-2 gap-4">
          <div className="space-y-2">
            <div className="text-xs text-content-muted">
              {snippetEditId ? "编辑片段" : "新建片段"}
            </div>
            <Input
              placeholder="片段名称"
              value={snippetLabel}
              onChange={(e) => setSnippetLabel(e.target.value)}
              maxLength={40}
            />
            <Input
              placeholder="说明（可选）"
              value={snippetHint}
              onChange={(e) => setSnippetHint(e.target.value)}
              maxLength={80}
            />
            <Input.TextArea
              rows={9}
              placeholder="SQL 内容"
              value={snippetText}
              onChange={(e) => setSnippetText(e.target.value)}
              className="font-mono text-xs"
            />
            <div className="flex justify-end gap-2">
              {snippetEditId && (
                <Button
                  size="small"
                  onClick={() => {
                    setSnippetEditId(null);
                    setSnippetLabel("");
                    setSnippetHint("");
                    setSnippetText("");
                  }}
                >
                  取消编辑
                </Button>
              )}
              <Button size="small" type="primary" onClick={saveCustomSnippet}>
                {snippetEditId ? "保存修改" : "添加片段"}
              </Button>
            </div>
          </div>
          <div className="space-y-2">
            <div className="text-xs text-content-muted">
              已自定义（{customSnippets.length}）
            </div>
            <div className="max-h-[300px] space-y-2 overflow-auto">
              {customSnippets.length === 0 ? (
                <div className="rounded border border-dashed border-line p-6 text-center text-xs text-content-faint">
                  暂无自定义片段
                </div>
              ) : (
                customSnippets.map((s) => (
                  <div key={s.id} className="rounded border border-line p-2">
                    <div className="flex items-center gap-2">
                      <span className="min-w-0 flex-1 truncate text-xs font-medium">
                        {s.label}
                      </span>
                      <button
                        type="button"
                        onClick={() => editCustomSnippet(s)}
                        className="cursor-pointer rounded p-1 text-content-faint hover:bg-surface-raised hover:text-content"
                        title="编辑"
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => deleteCustomSnippet(s.id)}
                        className="cursor-pointer rounded p-1 text-content-faint hover:bg-danger/10 hover:text-danger"
                        title="删除"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                    {s.hint && (
                      <div className="text-[10px] text-content-faint">{s.hint}</div>
                    )}
                    <pre className="mt-1 max-h-16 overflow-hidden whitespace-pre-wrap break-all font-mono text-[10px] text-content-muted">
                      {s.text.slice(0, 180)}
                    </pre>
                  </div>
                ))
              )}
            </div>
          </div>
        </div>
      </Modal>

      {/* SQL 参数输入 */}
      <Modal
        open={!!paramDialog}
        title="SQL 参数"
        width={620}
        okText="确认执行"
        cancelText="取消"
        onOk={confirmParamDialog}
        onCancel={() => setParamDialog(null)}
      >
        {paramDialog && (
          <div className="space-y-3">
            <div className="rounded border border-warning/30 bg-warning/5 p-2 text-xs text-warning">
              参数按原始 SQL 文本直接替换，不会自动加引号或转义；字符串请自行加引号（例如 'abc'），
              NULL / 数字 / 表达式请直接填写对应文本。
            </div>
            <div className="max-h-80 space-y-2 overflow-auto">
              {paramDialog.params.map((p) => (
                <div key={p.key} className="flex items-center gap-2">
                  <span
                    className="w-36 shrink-0 truncate font-mono text-xs text-content-secondary"
                    title={`${p.label} ${p.token}`}
                  >
                    {p.label}
                    <span className="ml-1 text-[10px] text-content-faint">{p.token}</span>
                  </span>
                  <Input
                    autoFocus={p === paramDialog.params[0]}
                    value={paramDialog.values[p.key] ?? ""}
                    onChange={(e) =>
                      setParamDialog((cur) =>
                        cur
                          ? {
                              ...cur,
                              values: { ...cur.values, [p.key]: e.target.value },
                            }
                          : cur
                      )
                    }
                    onPressEnter={confirmParamDialog}
                    placeholder={`输入 ${p.label} 的值`}
                    className="font-mono text-xs"
                  />
                </div>
              ))}
            </div>
            <pre className="max-h-32 overflow-auto whitespace-pre-wrap break-all rounded bg-surface p-2 font-mono text-[11px] text-content-muted">
              {paramDialog.sql}
            </pre>
          </div>
        )}
      </Modal>

      {/* DML 只读预览 */}
      <Modal
        open={!!dmlPreview}
        title="DML 只读预览"
        width={760}
        onCancel={() => setDmlPreview(null)}
        footer={
          dmlPreview?.result.ok ? (
            <div className="flex justify-end gap-2">
              <Button onClick={() => setDmlPreview(null)}>关闭</Button>
              <Button
                type="primary"
                onClick={() => {
                  const sqlText = dmlPreview.result.ok ? dmlPreview.result.previewSql : "";
                  setDmlPreview(null);
                  if (sqlText) executeSqlText(sqlText, { mode: "preview" });
                }}
              >
                在新结果中执行预览 SELECT
              </Button>
            </div>
          ) : (
            <div className="flex justify-end">
              <Button type="primary" onClick={() => setDmlPreview(null)}>
                关闭
              </Button>
            </div>
          )
        }
      >
        {dmlPreview && (
          <div className="space-y-3">
            {dmlPreview.result.ok ? (
              <>
                <div className="text-xs text-content-muted">{dmlPreview.result.note}</div>
                <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-all rounded bg-surface p-3 font-mono text-xs text-content">
                  {dmlPreview.result.previewSql}
                </pre>
              </>
            ) : (
              <div className="rounded border border-warning/30 bg-warning/5 p-3 text-xs text-warning">
                无法生成只读预览：{dmlPreview.result.reason}
              </div>
            )}
            <div className="text-[11px] text-content-faint">原始语句：</div>
            <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-all rounded bg-surface p-2 font-mono text-[11px] text-content-muted">
              {dmlPreview.sourceSql}
            </pre>
          </div>
        )}
      </Modal>

      {/* 运行记录对比 */}
      <Modal
        open={compareOpen}
        title="对比运行记录"
        width={900}
        onCancel={() => setCompareOpen(false)}
        footer={
          <div className="flex justify-end">
            <Button type="primary" onClick={() => setCompareOpen(false)}>
              关闭
            </Button>
          </div>
        }
      >
        <div className="space-y-3">
          <div className="grid grid-cols-2 gap-3">
            <Select
              value={compareA}
              onChange={setCompareA}
              options={runs.map((r, i) => ({
                value: r.id,
                label: `${i + 1}. ${makeRunLabel(r.sql, r.kind)}`,
              }))}
            />
            <Select
              value={compareB}
              onChange={setCompareB}
              options={runs.map((r, i) => ({
                value: r.id,
                label: `${i + 1}. ${makeRunLabel(r.sql, r.kind)}`,
              }))}
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            {[compareRunA, compareRunB].map((run, idx) => {
              const first = run?.items[0];
              const rs = first?.result as ResultSet | undefined;
              const exec = first?.result as ExecResult | undefined;
              return (
                <div key={idx} className="rounded border border-line p-2">
                  <div className="mb-1 text-xs font-medium text-content-secondary">
                    {idx === 0 ? "A" : "B"} · {run ? makeRunLabel(run.sql, run.kind) : "未选择"}
                  </div>
                  {run ? (
                    <>
                      <div className="mb-1 flex flex-wrap gap-x-3 gap-y-0.5 text-[11px] text-content-muted">
                        <span>{new Date(run.createdAt).toLocaleTimeString()}</span>
                        <span>耗时 {run.elapsedMs} ms</span>
                        <span>结果 {run.items.length} 项</span>
                        {rs && "rowCount" in rs && <span>{rs.rowCount} 行</span>}
                        {exec && "affected" in exec && <span>影响 {exec.affected} 行</span>}
                      </div>
                      <pre className="mb-2 max-h-32 overflow-auto whitespace-pre-wrap break-all rounded bg-surface p-2 font-mono text-[11px] text-content">
                        {run.sql}
                      </pre>
                      {rs?.columns?.length ? (
                        <div className="text-[11px] text-content-muted">
                          列：{rs.columns.map((c) => c.name).join(", ")}
                        </div>
                      ) : null}
                      {rs?.rows?.length ? (
                        <pre className="mt-1 max-h-44 overflow-auto whitespace-pre-wrap break-all rounded bg-surface p-2 font-mono text-[10px] text-content-muted">
                          {rs.rows
                            .slice(0, 10)
                            .map((r) => r.map((v) => (v === null ? "NULL" : String(v))).join(" | "))
                            .join("\n")}
                        </pre>
                      ) : null}
                    </>
                  ) : (
                    <div className="text-xs text-content-faint">无记录</div>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      </Modal>
    </div>
  );
}

/** 概览统计小卡片。 */
function StatCard({
  label,
  value,
  mono,
  hint,
}: {
  label: string;
  value: string;
  mono?: boolean;
  /** 指标口径说明：不同数据库取数来源不同，悬停 label 能看到 */
  hint?: string;
}) {
  return (
    <div className="rounded-lg border border-line bg-surface-panel px-4 py-3">
      <div className="text-xs text-content-muted" title={hint}>
        {label}
      </div>
      <div
        className={`mt-1 truncate text-base font-medium text-content ${mono ? "font-mono text-sm" : ""}`}
        title={value}
      >
        {value}
      </div>
    </div>
  );
}

/** 秒数格式化为可读运行时长。 */
function formatUptime(seconds?: number): string {
  if (!seconds || seconds <= 0) return "—";
  const d = Math.floor(seconds / 86400);
  const h = Math.floor((seconds % 86400) / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  if (d > 0) return `${d} 天 ${h} 小时`;
  if (h > 0) return `${h} 小时 ${m} 分`;
  return `${m} 分`;
}

/** 字节数格式化为可读大小。 */
function formatSize(bytes?: number): string {
  if (!bytes || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = bytes;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i += 1;
  }
  return `${v.toFixed(v >= 100 ? 0 : 1)} ${units[i]}`;
}

/** 数据库表列表（左侧选中数据库后在右侧展示）。 */
function DatabaseTablesPanel({
  connId,
  conn,
  db,
  initialSchema = "",
  dbStat,
  tables,
  loading,
  onBack,
  onOpenTable,
  onDesignTable,
  onReload,
  hideDbName = false,
}: {
  connId: string;
  conn?: ConnConfig;
  db: string;
  /** 单库多模式的库（如达梦）：标题不重复显示库名 */
  hideDbName?: boolean;
  /** 进入时预选的模式（从左树点模式进来时带上） */
  initialSchema?: string;
  dbStat?: DatabaseStat;
  tables: TableMeta[];
  loading: boolean;
  onBack: () => void;
  onOpenTable: (schema: string, table: string) => void;
  onDesignTable: (schema: string, table: string) => void;
  onReload: (schema: string) => void;
}) {
  const { withMenu, modals } = useTableActions({
    connId,
    conn,
    onOpen: onOpenTable,
    onDesign: onDesignTable,
    onChanged: onReload,
  });

  // 模式（PG 的 schema）：从表清单里提取，支持页面内切换
  const schemas = useMemo(
    () => Array.from(new Set<string>(tables.map((t) => t.schema).filter(Boolean))).sort(),
    [tables]
  );
  const [schemaFilter, setSchemaFilter] = useState(initialSchema);

  // 切库 / 切连接时必须清掉旧模式，否则新库没有该 schema 会显示空列表
  useEffect(() => {
    setSchemaFilter("");
  }, [db, connId]);

  // 从左树点模式进来时，把面板的过滤切到该模式
  useEffect(() => {
    setSchemaFilter(initialSchema);
  }, [initialSchema]);

  // 模式被清掉后若旧值仍存在（异步渲染间隙），回退到全部
  const effectiveSchema = schemas.includes(schemaFilter) ? schemaFilter : "";
  const shownTables = effectiveSchema
    ? tables.filter((t) => t.schema === effectiveSchema)
    : tables;

  // 行数：只展示方言元数据自带的估算值（MySQL table_rows / PG reltuples / 达梦 NUM_ROWS），
  // 不发起 COUNT(*) 精确统计；没有估算值时后端返回 -1，这里原样显示。
  const rowCountColumn = {
    title: "行数",
    dataIndex: "rows",
    align: "right" as const,
    width: 110,
    sorter: (a: TableMeta, b: TableMeta) => (a.rows ?? -1) - (b.rows ?? -1),
    render: (v: number | undefined) => (
      <span className="font-mono text-xs text-content-secondary">
        {v ?? -1}
      </span>
    ),
  };

  return (
    <div className="flex h-full flex-col">
      <div className="flex items-center gap-3 border-b border-line px-3 py-2">
        <button
          type="button"
          onClick={onBack}
          className="flex h-7 w-7 cursor-pointer items-center justify-center rounded-md text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
          title="返回数据库概览"
          aria-label="返回数据库概览"
        >
          <ArrowLeft className="h-4 w-4" />
        </button>
        <span className="text-sm font-medium text-content">
          {effectiveSchema ? (
            <>
              {!hideDbName && <span className="text-content-faint">{db} · </span>}
              {effectiveSchema}
            </>
          ) : hideDbName ? (
            "全部模式"
          ) : (
            db
          )}
        </span>
        <span className="text-xs text-content-faint">{shownTables.length} 张表</span>

        {/* 模式切换（PG / 达梦有多个 schema 时显示；MySQL 通常只有库本身） */}
        {schemas.length > 1 && (
          <div className="ml-auto flex items-center gap-1">
            <span className="text-xs text-content-muted">模式</span>
            <Select
              size="small"
              value={schemaFilter}
              onChange={setSchemaFilter}
              style={{ width: 180 }}
              options={[
                { label: `全部模式 (${tables.length})`, value: "" },
                ...schemas.map((s) => ({
                  label: `${s} (${tables.filter((t) => t.schema === s).length})`,
                  value: s,
                })),
              ]}
            />
          </div>
        )}
      </div>

      <div className="min-h-0 flex-1 overflow-auto">
        <AntTable<TableMeta>
          size="small"
          rowKey={(t) => `${t.schema || ""}.${t.name}`}
          loading={loading}
          dataSource={shownTables}
          pagination={false}
          scroll={{ x: "max-content" }}
          components={{
            body: {
              row: (props: React.HTMLAttributes<HTMLTableRowElement>) => {
                const key = String(
                  (props as Record<string, unknown>)["data-row-key"] ?? ""
                );
                const t = tables.find((x) => `${x.schema || ""}.${x.name}` === key);
                return withMenu(
                  t?.schema || db,
                  t?.name || key,
                  <tr {...props} />
                ) as React.ReactElement;
              },
            },
          }}
          onRow={(t) => ({
            onDoubleClick: () => onOpenTable(t.schema || db, t.name),
          })}
          columns={[
            {
              title: "#",
              width: 60,
              align: "right",
              render: (_v, _r, i) => (
                <span className="font-mono text-xs text-content-faint">{i + 1}</span>
              ),
            },
            {
              title: "表名",
              dataIndex: "name",
              sorter: (a, b) => a.name.localeCompare(b.name),
              render: (v: string, t) => (
                <button
                  type="button"
                  onClick={() => onOpenTable(t.schema || db, t.name)}
                  className="cursor-pointer font-mono text-content transition-colors hover:text-primary-light"
                >
                  {v}
                </button>
              ),
            },
            {
              title: "注释",
              dataIndex: "comment",
              render: (v?: string) => (
                <span className="text-xs text-content-secondary">{v || "—"}</span>
              ),
            },
            rowCountColumn,
            {
              title: "操作",
              width: 80,
              render: (_v, t) => (
                <button
                  type="button"
                  onClick={() => onOpenTable(t.schema || db, t.name)}
                  className="cursor-pointer text-xs text-primary-light transition-colors hover:text-primary"
                >
                  打开
                </button>
              ),
            },
          ]}
        />
      </div>

      {modals}
    </div>
  );
}
