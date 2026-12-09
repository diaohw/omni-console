import { toastError } from "../../lib/toast";
import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import Editor from "@monaco-editor/react";
import type { OnMount } from "@monaco-editor/react";
import { SqlLspClient } from "../../lib/sqlLsp";
import type { LspCompletionItem } from "../../lib/sqlLsp";
import {
  Archive,
  ArrowLeft,
  Home,
  X,
  Clock,
  Download,
  Eye,
  FileSearch,
  FunctionSquare,
  History,
  Network,
  Play,
  Table,
  Upload,
  Users,
  Wand2,
} from "lucide-react";
import { App, Button, Dropdown, Modal, Select, Table as AntTable } from "antd";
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
import SchemaTree from "./SchemaTree";
import ResultGrid from "./ResultGrid";
import TableDataGrid from "./TableDataGrid";
import TableDesigner from "./TableDesigner";
import { useTableActions } from "./useTableActions";
import { useThemeStore } from "../../stores/themeStore";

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

const SQL_KEYWORDS = [
  "SELECT", "FROM", "WHERE", "INSERT", "INTO", "UPDATE", "SET", "DELETE", "VALUES",
  "JOIN", "LEFT", "RIGHT", "INNER", "OUTER", "ON", "GROUP", "BY", "ORDER", "HAVING",
  "LIMIT", "OFFSET", "AND", "OR", "NOT", "IN", "LIKE", "BETWEEN", "IS", "NULL",
  "CREATE", "TABLE", "DROP", "ALTER", "INDEX", "VIEW", "PRIMARY", "KEY",
  "COUNT", "SUM", "AVG", "MAX", "MIN", "DISTINCT", "AS", "CASE", "WHEN", "THEN", "ELSE", "END",
];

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
}

interface QueryTab {
  id: string;
  title: string;
  sql: string;
  results: ResultItem[];
  activeResult: number;
}

function splitSql(sql: string): string[] {
  return sql
    .split(/;\s*\n|;\s*$|;/)
    .map((s) => s.trim())
    .filter(Boolean);
}

/** LSP 的 CompletionItemKind → Monaco 的 CompletionItemKind */
function toMonacoKind(monaco: any, kind?: number) {
  const K = monaco.languages.CompletionItemKind;
  switch (kind) {
    case 3:
      return K.Function;
    case 5:
      return K.Field;
    case 7:
      return K.Class;
    case 9:
      return K.Module;
    case 14:
      return K.Keyword;
    case 15:
      return K.Snippet;
    default:
      return K.Text;
  }
}

export default function SqlWorkbenchPage() {
  const { message, modal } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  const navigate = useNavigate();
  const [sp] = useSearchParams();
  const editorDark = useThemeStore((s) => s.dark);
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const allConnections = useConnectionStore((s) => s.connections);
  const editorRef = useRef<any>(null);
  // LSP 客户端与补全 provider 的句柄（重复挂载时先销毁，避免候选叠加）
  const lspRef = useRef<SqlLspClient | null>(null);
  const completionDisposable = useRef<{ dispose: () => void } | null>(null);
  // 多查询 tab（每个 tab 独立保存 SQL 与结果）
  const [tabs, setTabs] = useState<QueryTab[]>([
    { id: "q1", title: "查询 1", sql: "", results: [], activeResult: 0 },
  ]);
  const [activeTabId, setActiveTabId] = useState("q1");
  const activeTab = tabs.find((t) => t.id === activeTabId) ?? tabs[0];
  const sql = activeTab?.sql ?? "";
  const results = activeTab?.results ?? [];
  const activeResult = activeTab?.activeResult ?? 0;

  const setSql = (v: string) =>
    setTabs((ts) => ts.map((t) => (t.id === activeTabId ? { ...t, sql: v } : t)));
  const setResults = (v: QueryTab["results"]) =>
    setTabs((ts) => ts.map((t) => (t.id === activeTabId ? { ...t, results: v } : t)));
  const setActiveResult = (v: number) =>
    setTabs((ts) => ts.map((t) => (t.id === activeTabId ? { ...t, activeResult: v } : t)));

  const newQueryTab = () => {
    const id = `q${Date.now()}`;
    setTabs((ts) => [
      ...ts,
      { id, title: `查询 ${ts.length + 1}`, sql: "", results: [], activeResult: 0 },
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
  // 结果集增量加载中（流式「加载更多」）
  const [loadingMore, setLoadingMore] = useState(false);
  // 补全所需的表/列元数据由引擎侧 LSP 提供，这里不再缓存
  const [history, setHistory] = useState<string[]>(loadHistory());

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

  // 切换连接：清空所有与「上个连接」绑定的视图状态
  // 路由是 /sql/:connId，组件不会重新挂载，必须手动重置
  useEffect(() => {
    setSelectedDb(null);
    setDbTables([]);
    setActiveObjId(null);
    setObjTabs([]);
    setLastTable(null);
    setResults([]);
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
  // 左侧选中数据库 → 右侧显示表列表
  const [selectedDb, setSelectedDb] = useState<string | null>(null);
  const [dbTables, setDbTables] = useState<TableMeta[]>([]);
  const [dbTablesLoading, setDbTablesLoading] = useState(false);

  const handleSelectDb = (db: string) => {
    // 记录当前库：表级接口会自动带上它（PostgreSQL 跨库）
    localStorage.setItem("omni.currentDb", db);
    setActiveObjId(null); // 回到该库的表列表
    setSelectedDb(db);
    if (db) setCurrentDb(db);
    setActiveObjId(null);
    setDbTablesLoading(true);
    listTables(connId || "", db)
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

  const getSelectedSql = (): string => {
    const editor = editorRef.current;
    if (!editor) return sql;
    const selection = editor.getSelection();
    if (!selection || selection.isEmpty()) return sql;
    const selected = editor.getModel().getValueInRange(selection);
    return selected.trim() || sql;
  };

  const run = () => {
    const target = getSelectedSql();
    if (!target.trim()) {
      message.warning("请输入 SQL");
      return;
    }
    // 上一批结果里未取完的游标先释放，避免白占数据库连接
    results.forEach((it) => {
      const rs = it.result as ResultSet;
      if (rs?.queryId) void closeQueryStream(connId, rs.queryId);
    });
    pushHistory(target);
    setHistory(loadHistory());
    setRunning(true);

    const stmts = splitSql(target);
    const items: ResultItem[] = [];
    const runStmt = (i: number) => {
      if (i >= stmts.length) {
        setResults(items);
        setActiveResult(items.length - 1);
        setRunning(false);
        return;
      }
      const stmt = stmts[i];
      const isQuery = QUERY_PREFIX.test(stmt);
      // conn.database 为空时，带上当前选中的库，避免 MySQL 报 "No database selected"
      // 与下拉显示保持一致：优先用户选择的库，其次连接默认库
      const targetDb = currentDb || conn?.database || undefined;
      // 查询走流式协议：先拿首块，未取完时由结果面板按需「加载更多」
      const call: Promise<ResultSet | ExecResult> = isQuery
        ? startQueryStream(connId, stmt, {
            limit: 0,
            chunk: STREAM_CHUNK,
            database: targetDb,
            schema: currentSchema || undefined,
          }).then(chunkToResult)
        : execDatabase(connId, stmt, targetDb, currentSchema || undefined);
      call
        .then((r) => {
          items.push({ type: isQuery ? "query" : "exec", sql: stmt, result: r });
          runStmt(i + 1);
        })
        .catch((e) => {
          toastError("执行失败", e);
          items.push({
            type: "query",
            sql: stmt,
            result: { columns: [], rows: [], rowCount: 0, elapsedMs: 0 } as ResultSet,
          });
          message.error(`执行失败: ${(e as any)?.response?.data?.error ?? "请检查 SQL"}`);
          runStmt(i + 1);
        });
    };
    runStmt(0);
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
      setSql(format(sql, { language: "mysql" }));
    } catch (e) {
      toastError("格式化失败", e);
    }
  };

  // 记住最近浏览的表，便于从 SQL 编辑器一键切回
  const [lastTable, setLastTable] = useState<{ schema: string; table: string } | null>(null);
  // 当前库：连接未设默认库时，执行 SQL 需要它（后端 USE / search_path）
  const [currentDb, setCurrentDb] = useState(
    () => localStorage.getItem("omni.currentDb") || ""
  );
  // 当前模式（PG schema）：只影响补全与树过滤，不改连接 search_path
  const [currentSchema, setCurrentSchema] = useState("");
  const [dbOptions, setDbOptions] = useState<string[]>([]);
  const [schemaOptions, setSchemaOptions] = useState<string[]>([]);
  const [connOptions, setConnOptions] = useState<{ id: string; name: string; type: string }[]>([]);
  // 是否显示 SQL 编辑器（首页默认不显示，点导航「查询」或看数据表后进入）
  const [showEditor, setShowEditor] = useState(false);
  // 服务端信息（版本 + 各库容量）
  const [serverInfo, setServerInfo] = useState<ServerInfo | null>(null);

  // SQL 语言服务（LSP over WebSocket）：跟随连接与当前库重建
  useEffect(() => {
    if (!connId) return;
    const db = currentDb || conn?.database || "";
    const client = new SqlLspClient(connId, db, () => {
      const model = editorRef.current?.getModel();
      if (model) client.didOpen(model.getValue());
    });
    lspRef.current?.dispose();
    lspRef.current = client;
    client.connect();
    return () => {
      client.dispose();
      completionDisposable.current?.dispose();
      completionDisposable.current = null;
      if (lspRef.current === client) lspRef.current = null;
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

  // 切库 / 切连接后重置默认模式：PostgreSQL 用 public，MySQL 无模式概念
  useEffect(() => {
    const t = conn?.type;
    if (!t) return;
    setCurrentSchema(t === "postgresql" || t === "dm" ? "public" : "");
  }, [conn?.type, currentDb, connId]);

  // 模式下拉（PG 才有；MySQL 返回空）
  useEffect(() => {
    if (!connId) return;
    listSchemas(connId, currentDb || undefined)
      .then((ss) => setSchemaOptions(ss ?? []))
      .catch(() => setSchemaOptions([]));
  }, [connId, currentDb]);

  useEffect(() => {
    if (!connId) return;
    getDatabaseStats(connId)
      .then(setServerInfo)
      .catch((e) => toastError("加载服务端统计失败", e));
  }, [connId]);

  const handleSelectTable = (schema: string, table: string) => {
    setLastTable({ schema, table });
    setResults([]);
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

/** 编辑器挂载：注册一次 LSP 驱动的补全 provider；重复挂载先销毁旧的，避免候选叠加 */
  const handleEditorMount: OnMount = (editor, monaco) => {
    editorRef.current = editor;
    completionDisposable.current?.dispose();
    completionDisposable.current = monaco.languages.registerCompletionItemProvider("sql", {
      // 输入 . / 空格 / ( 后主动弹；Ctrl+Space 仍可手动触发
      triggerCharacters: [".", " ", "("],
      provideCompletionItems: async (model: any, position: any) => {
        const word = model.getWordUntilPosition(position);
        const range = new monaco.Range(
          position.lineNumber,
          word.startColumn,
          position.lineNumber,
          word.endColumn
        );
        const localize = (items: LspCompletionItem[]) =>
          items.map((it) => ({
            label: it.label,
            kind: toMonacoKind(monaco, it.kind),
            detail: it.detail,
            documentation: it.documentation,
            insertText: it.insertText ?? it.label,
            insertTextRules:
              it.insertTextFormat === 2
                ? monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet
                : undefined,
            sortText: it.sortText,
            range,
          }));

        const client = lspRef.current;
        if (client?.ready) {
          // 全量同步一份当前文本，服务端据此解析别名与作用域
          client.didChange(model.getValue());
          try {
            const items = await client.completion(position.lineNumber - 1, position.column - 1);
            if (items.length) return { suggestions: localize(items) };
          } catch {
            /* 超时或引擎重启 → 退回本地关键字，不让编辑器卡住 */
          }
        }
        return {
          suggestions: SQL_KEYWORDS.map((k) => ({
            label: k,
            kind: monaco.languages.CompletionItemKind.Keyword,
            insertText: k,
            range,
            sortText: `9_${k}`,
          })),
        };
      },
    });
  };

  const active = results[activeResult];
  // 首页概览汇总
  const totalSize = serverInfo?.databases.reduce((s, d) => s + d.totalSize, 0) ?? 0;
  const totalTables = serverInfo?.databases.reduce((s, d) => s + d.tables, 0) ?? 0;

  // 仅数据库类连接显示对象导航（Redis/Mongo/ES 等无此概念）
  const isDbMode =
    conn?.category === "database" || ["mysql", "postgresql", "dm"].includes(conn?.type ?? "");

  // 对象导航（参考 Navicat 的图标工具栏）
  // 注意：导入/导出必须绑定具体表，只在数据页的「⋯」菜单里提供，
  // 这里不再放全局入口（点了也只能提示"请先浏览某张表"，属于假入口）。
  const navItems = [
    { key: "newTable", label: "新建表", icon: Table },
    { key: "view", label: "视图", icon: Eye },
    { key: "function", label: "函数", icon: FunctionSquare },
    { key: "user", label: "用户", icon: Users },
    { key: "query", label: "查询", icon: FileSearch },
    { key: "backup", label: "备份", icon: Archive },
    { key: "auto", label: "自动运行", icon: Clock },
    { key: "model", label: "模型", icon: Network },
  ] as const;

  const onNav = (key: string, label: string) => {
    switch (key) {
      case "newTable":
        openDesigner(null);
        return;
      case "query":
        newQueryTab();
        setTimeout(() => editorRef.current?.focus(), 50);
        return;
      case "import":
      case "export":
        message.info(`请先浏览某张表，再在其数据区右键使用「${label}」`);
        return;
      default:
        message.info(`「${label}」即将支持`);
    }
  };

  return (
    <div className="flex h-full flex-col">


      {/* 主体 */}
      <div className="flex min-h-0 flex-1">
        <aside className="w-64 shrink-0 border-r border-line bg-surface-panel">
          <SchemaTree
            connId={connId}
            database={conn.database}
            activeDb={currentDb}
            onSelectTable={handleSelectTable}
            onSelectDatabase={handleSelectDb}
            onDesignTable={(schema, table) => openDesigner(table, schema)}
          />
        </aside>

        <div className="flex min-w-0 flex-1 flex-col">
          {/* 第 1 行：对象导航（仅数据库模式，右对齐） */}
          {isDbMode && (
            <div className="flex shrink-0 items-center gap-0.5 overflow-x-auto border-b border-line bg-surface-panel px-2 py-1">
              {navItems.map((it) => {
                const Icon = it.icon;
                return (
                  <button
                    key={it.key}
                    type="button"
                    onClick={() => onNav(it.key, it.label)}
                    className="flex shrink-0 cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-content-secondary transition-colors hover:bg-surface-raised hover:text-primary-light"
                    title={it.label}
                  >
                    <Icon className="h-3.5 w-3.5" />
                    <span className="whitespace-nowrap">{it.label}</span>
                  </button>
                );
              })}
            </div>
          )}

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
            </Dropdown>
            {/* 参考 Navicat：连接 / 库 / 模式 三个切换器 */}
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
            </div>
          </div>
          </>
        )}

          {selectedDb ? (
            <DatabaseTablesPanel
              connId={connId || ""}
              conn={conn}
              db={selectedDb}
              tables={dbTables}
              loading={dbTablesLoading}
              onBack={() => {
                // 回到数据库概览（首页统计）
                setSelectedDb(null);
                setShowEditor(false);
              }}
              onOpenTable={(schema, table) => handleSelectTable(schema, table)}
              onDesignTable={(schema, table) => openDesigner(table, schema)}
              onReload={(schema) => handleSelectDb(schema)}
            />
          ) : !showEditor && !activeObj ? (
            <div className="h-full overflow-auto">

                <div className="space-y-4 p-4">
                {/* 概览 */}
                <div className="grid grid-cols-2 gap-2.5 xl:grid-cols-4">
                  <StatCard label="服务端版本" value={serverInfo?.version ?? "—"} mono />
                  <StatCard label="运行时长" value={formatUptime(serverInfo?.uptimeSeconds)} />
                  <StatCard
                    label="连接数"
                    value={
                      serverInfo?.maxConnections
                        ? `${serverInfo.threadsConnected ?? 0} / ${serverInfo.maxConnections}`
                        : "—"
                    }
                  />
                  <StatCard label="总占用" value={formatSize(totalSize)} />
                </div>

                <div className="grid grid-cols-2 gap-2.5 xl:grid-cols-4">
                  <StatCard
                    label="数据库"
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
                  />
                  <StatCard
                    label="慢查询"
                    value={
                      serverInfo?.slowQueries !== undefined
                        ? serverInfo.slowQueries.toLocaleString()
                        : "—"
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
                      onClick: () => handleSelectDb(d.name),
                      style: { cursor: "pointer" },
                    })}
                    columns={[
                      {
                        title: "数据库",
                        dataIndex: "name",
                        render: (v: string) => <span className="font-mono text-content">{v}</span>,
                      },
                      {
                        title: "表数",
                        dataIndex: "tables",
                        align: "right",
                        width: 90,
                        sorter: (a, b) => a.tables - b.tables,
                        render: (v: number) => (
                          <span className="font-mono text-xs text-content-faint">{v || "—"}</span>
                        ),
                      },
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
                      {
                        title: "字符集",
                        dataIndex: "charset",
                        render: (v?: string) => (
                          <span className="font-mono text-xs text-content-faint">{v || "—"}</span>
                        ),
                      },
                    ]}
                  />
                )}

                <p className="text-center text-xs text-content-faint">
                  点击上方数据库名可进入表列表，或点击导航「查询」开始编写 SQL
                </p>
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
              theme={editorDark ? "vs-dark" : "light"}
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
                <div className="flex items-center border-b border-line px-3 py-1">
                  <button
                    type="button"
                    onClick={() => {
                      setActiveObjId(null);
                      // 回到该库的数据表列表（无库信息时退回 SQL 编辑器）
                      const db = currentDb || conn?.database;
                      if (db) setSelectedDb(db);
                    }}
                    className="cursor-pointer text-xs text-content-muted transition-colors hover:text-content"
                  >
                    ← 返回数据表列表
                  </button>
                  <div className="ml-auto flex items-center gap-2">
                    <button
                      type="button"
                      onClick={() => openDesigner(activeObj.table, activeObj.schema)}
                      className="cursor-pointer text-xs text-content-muted transition-colors hover:text-content"
                    >
                      修改结构
                    </button>
                    <button
                      type="button"
                      onClick={dropTable}
                      className="cursor-pointer text-xs text-danger transition-colors hover:text-content"
                    >
                      删表
                    </button>
                  </div>
                </div>
                <div className="min-h-0 flex-1">
                  <TableDataGrid
                    connId={connId}
                    connType={conn?.type}
                    schema={activeObj.schema}
                    table={activeObj.table}
                  />
                </div>
              </div>
              )
            ) : (
              <div className="flex h-full flex-col">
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
                <div className="min-h-0 flex-1">
                  {active?.type === "query" ? (
                    <ResultGrid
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

    </div>
  );
}

/** 概览统计小卡片。 */
function StatCard({
  label,
  value,
  mono,
}: {
  label: string;
  value: string;
  mono?: boolean;
}) {
  return (
    <div className="rounded-lg border border-line bg-surface-panel px-4 py-3">
      <div className="text-xs text-content-muted">{label}</div>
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
  dbStat,
  tables,
  loading,
  onBack,
  onOpenTable,
  onDesignTable,
  onReload,
}: {
  connId: string;
  conn?: ConnConfig;
  db: string;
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
  const [schemaFilter, setSchemaFilter] = useState("");

  // 切库 / 切连接时必须清掉旧模式，否则新库没有该 schema 会显示空列表
  useEffect(() => {
    setSchemaFilter("");
  }, [db, connId]);

  // 模式被清掉后若旧值仍存在（异步渲染间隙），回退到全部
  const effectiveSchema = schemas.includes(schemaFilter) ? schemaFilter : "";
  const shownTables = effectiveSchema
    ? tables.filter((t) => t.schema === effectiveSchema)
    : tables;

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
        <span className="text-sm font-medium text-content">{db}</span>
        <span className="text-xs text-content-faint">{shownTables.length} 张表</span>

        {/* 模式切换（PG 有多个 schema 时显示；MySQL 通常只有库本身） */}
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
            {
              title: "行数",
              dataIndex: "rows",
              align: "right",
              width: 100,
              sorter: (a, b) => (a.rows ?? -1) - (b.rows ?? -1),
              render: (v?: number) => (
                <span className="font-mono text-xs text-content-faint">
                  {(v ?? -1) >= 0 ? v : "—"}
                </span>
              ),
            },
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
