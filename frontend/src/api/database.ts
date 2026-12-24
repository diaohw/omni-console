import { API_BASE, http } from "./client";
import { isDesktopShell, pickSavePath } from "../lib/nativeExport";

export interface ResultColumn {
  name: string;
  type: string;
}

export interface ResultSet {
  columns: ResultColumn[];
  rows: unknown[][];
  rowCount: number;
  elapsedMs: number;
  /** 流式查询会话 ID：存在且 done=false 时可继续增量拉取 */
  queryId?: string;
  /** 结果集是否已到末尾 */
  done?: boolean;
  /** 累计已加载行数（分块拉取时用于展示） */
  fetched?: number;
}

export interface ExecResult {
  affected: number;
  elapsedMs: number;
}

export interface TableMeta {
  schema: string;
  name: string;
  type: string;
  comment?: string;
  rows?: number;
}

export interface ColumnMeta {
  name: string;
  dataType: string;
  nullable: boolean;
  primaryKey: boolean;
  default?: string;
  comment?: string;
  /** 字符/数字类型的长度（character_maximum_length / numeric_precision） */
  length?: number;
  /** 小数位数（numeric_scale） */
  scale?: number;
  /** 自增列（MySQL AUTO_INCREMENT / PG IDENTITY 或 nextval） */
  autoIncrement?: boolean;
  /** 生成列表达式 */
  generated?: string;
}

export async function queryDatabase(
  id: string,
  sql: string,
  limit = 1000,
  database?: string,
  /** PostgreSQL 模式：后端执行前 SET search_path */
  schema?: string
): Promise<ResultSet> {
  const { data } = await http.post<ResultSet>(
    `/database/${id}/query`,
    { sql, limit, database },
    { params: schema ? { schema } : undefined }
  );
  return data;
}

/** 流式查询的数据块（引擎持游标，前端按需拉取） */
export interface StreamChunk {
  queryId: string;
  columns?: ResultColumn[];
  rows: unknown[][];
  /** 本块行数 */
  rowCount: number;
  /** 累计已返回行数 */
  fetched: number;
  /** 是否已到末尾 */
  done: boolean;
  elapsedMs: number;
}

/**
 * 开局一次流式查询，返回首块数据与会话 ID。
 * limit 为累计行数上限（0 = 不限），chunk 为首块行数。
 */
export async function startQueryStream(
  id: string,
  sql: string,
  opts: {
    limit?: number;
    chunk?: number;
    database?: string;
    schema?: string;
    /** 取消执行：abort 后浏览器断开请求，服务端 request context 随之取消 */
    signal?: AbortSignal;
  } = {}
): Promise<StreamChunk> {
  const { limit = 0, chunk = 500, database, schema, signal } = opts;
  const { data } = await http.post<StreamChunk>(
    `/database/${id}/query/stream`,
    { sql, limit, chunk, database },
    { params: schema ? { schema } : undefined, timeout: 120000, signal }
  );
  return data;
}

/** 从已有会话继续拉取一块数据。 */
export async function fetchQueryStream(
  id: string,
  queryId: string,
  max = 500
): Promise<StreamChunk> {
  const { data } = await http.get<StreamChunk>(
    `/database/${id}/query/${encodeURIComponent(queryId)}`,
    { params: { max }, timeout: 120000 }
  );
  return data;
}

/** 关闭会话（不再需要剩余数据时调用，及时释放连接）。 */
export async function closeQueryStream(id: string, queryId: string): Promise<void> {
  try {
    await http.delete(`/database/${id}/query/${encodeURIComponent(queryId)}`);
  } catch {
    // 会话可能已被引擎超时回收，忽略
  }
}

/** 结构变更执行结果（alter / rename / duplicate 通用） */
export interface TableAlterResult {
  statements: string[];
  affected: number;
}

export async function renameTable(
  id: string,
  body: { schema: string; table: string; newName: string },
  database?: string
): Promise<TableAlterResult> {
  const { data } = await http.post<TableAlterResult>(
    `/database/${id}/table/rename`,
    body,
    { params: database ? { database } : undefined }
  );
  return data;
}

export async function duplicateTable(
  id: string,
  body: { schema: string; table: string; newName: string; withData: boolean },
  database?: string
): Promise<TableAlterResult> {
  const { data } = await http.post<TableAlterResult>(
    `/database/${id}/table/duplicate`,
    body,
    { params: database ? { database } : undefined }
  );
  return data;
}

export async function execDatabase(
  id: string,
  sql: string,
  database?: string,
  /** PostgreSQL 模式：后端执行前 SET search_path */
  schema?: string,
  signal?: AbortSignal
): Promise<ExecResult> {
  const { data } = await http.post<ExecResult>(
    `/database/${id}/exec`,
    { sql, database },
    { params: schema ? { schema } : undefined, signal }
  );
  return data;
}

/**
 * 已由界面统一确认框确认过的高危语句。
 *
 * 表右键里的删除/清空/截断都走这里：用户只看到一道确认（带后果说明），
 * 服务端若按策略再要求 428 二次确认，由安全拦截器直接兑换令牌重放，不再问第二遍。
 */
export async function execPreConfirmed(
  id: string,
  sql: string,
  database?: string
): Promise<ExecResult> {
  const { data } = await http.post<ExecResult>(
    `/database/${id}/exec`,
    { sql, database },
    { omniPreConfirmed: true }
  );
  return data;
}

export interface DatabaseStat {
  name: string;
  tables: number;
  dataSize: number;
  indexSize: number;
  totalSize: number;
  charset?: string;
  collation?: string;
}

export interface ServerInfo {
  version: string;
  versionComment?: string;
  hostname?: string;
  port?: string;
  socket?: string;
  uptimeSeconds?: number;
  threadsConnected?: number;
  maxConnections?: number;
  questions?: number;
  slowQueries?: number;
  bufferPoolSize?: number;
  charset?: string;
  collation?: string;
  databases: DatabaseStat[];
}

export async function getDatabaseStats(id: string): Promise<ServerInfo> {
  const { data } = await http.get<ServerInfo>(`/database/${id}/stats`);
  return data;
}

export async function listDatabases(id: string): Promise<string[]> {
  const { data } = await http.get<string[]>(`/database/${id}/databases`);
  return data;
}

export async function listSchemas(id: string, database?: string): Promise<string[]> {
  const { data } = await http.get<string[]>(`/database/${id}/schemas`, {
    params: database ? { database } : undefined,
  });
  return data;
}

export async function listTables(
  id: string,
  schema?: string,
  database?: string
): Promise<TableMeta[]> {
  const { data } = await http.get<TableMeta[]>(`/database/${id}/tables`, {
    params: {
      schema: schema || "",
      ...(database !== undefined ? { database } : {}),
    },
  });
  return data;
}

export async function listColumns(
  id: string,
  schema: string,
  table: string
): Promise<ColumnMeta[]> {
  const { data } = await http.get<ColumnMeta[]>(`/database/${id}/columns`, {
    params: { schema, table },
  });
  return data;
}

export interface TableData {
  columns: ColumnMeta[];
  rows: unknown[][];
  total: number;
  offset: number;
  limit: number;
}

export async function pageTable(
  id: string,
  schema: string,
  table: string,
  offset: number,
  limit = 100,
  filters?: Record<string, string>,
  /** 原始 WHERE 条件（WHERE 之后的部分），非空时优先于 filters */
  where?: string
): Promise<TableData> {
  const params: Record<string, unknown> = { schema, table, offset, limit };
  if (where && where.trim()) {
    params.where = where.trim();
  }
  const active = Object.fromEntries(
    Object.entries(filters ?? {}).filter(([, v]) => v !== "")
  );
  if (!where && Object.keys(active).length > 0) {
    params.filters = JSON.stringify(active);
  }
  const { data } = await http.get<TableData>(`/database/${id}/table/data`, {
    params,
  });
  return data;
}

/** 精确统计单表行数（按需调用；表列表只展示方言估算值，不自动触发）。 */
export async function tableRowCount(
  id: string,
  schema: string,
  table: string
): Promise<number> {
  const { data } = await http.get<{ count: number }>(`/database/${id}/table/count`, {
    params: { schema, table },
  });
  return data.count;
}

/** 备份表结构（保存前调用），返回备份文件路径。 */
export async function backupTableDDL(
  id: string,
  schema: string,
  table: string
): Promise<string> {
  const { data } = await http.post<{ path: string }>(`/database/${id}/table/ddl/backup`, null, {
    params: { schema, table },
  });
  return data.path;
}

export async function tableDDL(id: string, schema: string, table: string): Promise<string> {
  const { data } = await http.get<{ ddl: string }>(`/database/${id}/table/ddl`, {
    params: { schema, table },
  });
  return data.ddl;
}

export interface IndexMeta {
  name: string;
  columns: string[];
  unique: boolean;
  /** 是否为主键自动创建的索引（PG 的 xxx_pkey / MySQL 的 PRIMARY） */
  primary?: boolean;
  /** 索引类型：btree / hash / gin / gist / brin（PG）；BTREE / HASH / FULLTEXT / SPATIAL（MySQL） */
  method?: string;
  /** 部分索引条件（PG） */
  where?: string;
  /** 原始索引定义（PG：pg_get_indexdef，含表达式/排序/WHERE） */
  rawDef?: string;
}

export interface ProcedureMeta {
  name: string;
  type: string;
}

export interface ForeignKeyMeta {
  name: string;
  column: string;
  refTable: string;
  refColumn: string;
  /** CASCADE / SET NULL / SET DEFAULT / RESTRICT */
  onDelete?: string;
  onUpdate?: string;
}

export interface CheckMeta {
  name: string;
  expression: string;
  /** 约束未校验存量数据（PG: NOT VALID） */
  notValid?: boolean;
}

export interface TriggerMeta {
  name: string;
  timing: string; // BEFORE / AFTER / INSTEAD OF
  event: string; // INSERT / UPDATE / DELETE
}

export async function listMatviews(id: string, schema?: string): Promise<TableMeta[]> {
  const { data } = await http.get<TableMeta[]>(`/database/${id}/matviews`, {
    params: schema ? { schema } : undefined,
  });
  return data;
}

export async function listViews(id: string, schema: string): Promise<TableMeta[]> {
  const { data } = await http.get<TableMeta[]>(`/database/${id}/views`, {
    params: { schema },
  });
  return data;
}

export async function listIndexes(
  id: string,
  schema: string,
  table: string
): Promise<IndexMeta[]> {
  const { data } = await http.get<IndexMeta[]>(`/database/${id}/indexes`, {
    params: { schema, table },
  });
  return data;
}

export async function listProcedures(id: string, schema: string): Promise<ProcedureMeta[]> {
  const { data } = await http.get<ProcedureMeta[]>(`/database/${id}/procedures`, {
    params: { schema },
  });
  return data;
}

export async function listForeignKeys(
  id: string,
  schema: string,
  table: string
): Promise<ForeignKeyMeta[]> {
  const { data } = await http.get<ForeignKeyMeta[]>(`/database/${id}/foreignkeys`, {
    params: { schema, table },
  });
  return data;
}

export async function listChecks(
  id: string,
  schema: string,
  table: string
): Promise<CheckMeta[]> {
  const { data } = await http.get<CheckMeta[]>(`/database/${id}/checks`, {
    params: { schema, table },
  });
  return data;
}

export async function listTriggers(
  id: string,
  schema: string,
  table: string
): Promise<TriggerMeta[]> {
  const { data } = await http.get<TriggerMeta[]>(`/database/${id}/triggers`, {
    params: { schema, table },
  });
  return data;
}

export async function updateRow(
  id: string,
  schema: string,
  table: string,
  set: Record<string, unknown>,
  where: Record<string, unknown>,
  defaults?: string[]
): Promise<ExecResult> {
  const { data } = await http.post<ExecResult>(`/database/${id}/table/update`, {
    schema,
    table,
    set,
    defaults: defaults?.length ? defaults : undefined,
    where,
  });
  return data;
}

export async function insertRow(
  id: string,
  schema: string,
  table: string,
  columns: string[],
  values: unknown[]
): Promise<ExecResult> {
  const { data } = await http.post<ExecResult>(`/database/${id}/table/insert`, {
    schema,
    table,
    columns,
    values,
  });
  return data;
}

export async function deleteRow(
  id: string,
  schema: string,
  table: string,
  where: Record<string, unknown>
): Promise<ExecResult> {
  const { data } = await http.post<ExecResult>(`/database/${id}/table/delete`, {
    schema,
    table,
    where,
  });
  return data;
}

export type RowChangeKind = "insert" | "update" | "delete";

/** 行级待提交变更：与后端 PreviewRowChanges / ApplyRowChanges 请求结构一致。 */
export interface RowChange {
  kind: RowChangeKind;
  set?: Record<string, unknown>;
  /** UPDATE 时设置为 DEFAULT 的列 */
  defaults?: string[];
  where?: Record<string, unknown>;
  columns?: string[];
  values?: unknown[];
}

export interface ChangeStatement {
  index: number;
  kind: RowChangeKind;
  sql: string;
}

export interface ChangePreview {
  statements: ChangeStatement[];
  summary: string;
  counts: Record<string, number>;
  transactional: boolean;
}

export interface ChangeResult {
  index: number;
  kind: RowChangeKind;
  sql: string;
  status: "pending" | "applied" | "failed" | "skipped" | "rolled_back";
  affected: number;
  error?: string;
}

export interface ApplyChangesResult {
  success: boolean;
  committed: boolean;
  rolledBack: boolean;
  transactional: boolean;
  total: number;
  applied: number;
  failed: number;
  affected: number;
  elapsedMs: number;
  error?: string;
  results: ChangeResult[];
}

/** 生成待提交变更 SQL 预览（后端生成，不执行写入）。 */
export async function previewRowChanges(
  id: string,
  schema: string,
  table: string,
  changes: RowChange[]
): Promise<ChangePreview> {
  const { data } = await http.post<ChangePreview>(`/database/${id}/table/changes/preview`, {
    schema,
    table,
    changes,
  });
  return data;
}

/** 批量应用行级变更：事务型数据库整体提交/回滚，ClickHouse 返回逐项明细。 */
export async function applyRowChanges(
  id: string,
  schema: string,
  table: string,
  changes: RowChange[]
): Promise<ApplyChangesResult> {
  const { data } = await http.post<ApplyChangesResult>(
    `/database/${id}/table/changes/apply`,
    { schema, table, changes },
    { timeout: 0 }
  );
  return data;
}

// ---- 库级导入 / 导出（Navicat 式「转储 SQL 文件」「运行 SQL 文件」）----

export interface ExportSqlOptions {
  /** 目标库；留空用连接默认库 */
  database?: string;
  /** 表所在模式（MySQL / ClickHouse 与库同名，PG 一般是 public） */
  schema?: string;
  /** 要导出的表；留空表示整库 */
  tables?: string[];
  structure?: boolean;
  data?: boolean;
  /** CREATE 前加 DROP TABLE IF EXISTS */
  dropTable?: boolean;
  /** 文件头加 CREATE DATABASE IF NOT EXISTS */
  createDatabase?: boolean;
  /** 每条 INSERT 合并的行数 */
  batchRows?: number;
  /** 每张表最多导出行数，0 = 不限 */
  maxRows?: number;
  /**
   * 数据行写法：
   * - batch（默认）每条 INSERT 合并 batchRows 行，文件小、导入快
   * - row 每条记录一条 INSERT 独占一行（Navicat 默认风格，便于 grep / 断点续传）
   */
  insertMode?: "batch" | "row";
  /** 进度通道标识（带上即可订阅 /transfer/progress） */
  taskId?: string;
}

/**
 * 库级转储（一次性读进内存）：整份文件先落到 Blob 再触发下载。
 * 大文件请用 exportSqlDumpStream，这条路径只作为降级兜底保留。
 */
export async function exportSqlDump(
  id: string,
  opts: ExportSqlOptions
): Promise<{ blob: Blob; filename: string; tables: number }> {
  const res = await http.post(`/database/${id}/export/sql`, opts, {
    responseType: "blob",
    // 整库转储可能很慢，不跟随全局 30s 超时
    timeout: 0,
  });
  const cd = String(res.headers["content-disposition"] ?? "");
  const m = /filename="?([^";]+)"?/.exec(cd);
  const raw = res.data as Blob;
  return {
    blob: raw,
    filename: m?.[1] ?? "dump.sql",
    tables: Number(res.headers["x-export-tables"] ?? 0),
  };
}

/**
 * 是否支持「先选保存位置、再边收边写」。
 * 浏览器看 File System Access API，桌面端（Tauri）走原生保存对话框 + 原生写盘，
 * 所以不能只看 showSaveFilePicker —— WebView2 里它不存在。
 */
export function canStreamToDisk(): boolean {
  if (typeof window === "undefined") return false;
  return isDesktopShell() || "showSaveFilePicker" in window;
}

// ---- 导入 / 导出实时进度（SSE）----

/** 引擎侧一次导入/导出任务的进度快照。 */
export interface TransferProgress {
  taskId: string;
  /** export / import */
  phase: string;
  stage: string;
  table: string;
  tableIndex: number;
  tableTotal: number;
  rows: number;
  statements: number;
  batches: number;
  bytesRead: number;
  /** 0 表示未知总量 */
  totalBytes: number;
  bytesOut: number;
  /** 预计总行数（导出，按方言统计信息估算，仅用于算百分比） */
  totalRows: number;
  failed: number;
  finished: boolean;
  error: string;
  elapsedMs: number;
}

/**
 * 订阅导入/导出的实时进度。
 *
 * 用 fetch + ReadableStream 读 SSE，而不是 EventSource：
 * EventSource 不能带 Authorization 头，集群模式下会 401。
 * 返回值为取消订阅函数（组件卸载 / 弹窗关闭时必须调用）。
 */
export function subscribeTransferProgress(
  id: string,
  taskId: string,
  onEvent: (p: TransferProgress) => void,
  onError?: (e: unknown) => void
): () => void {
  const ctrl = new AbortController();
  const headers: Record<string, string> = {};
  const token = localStorage.getItem("omni.auth.token");
  if (token) headers.Authorization = `Bearer ${token}`;
  const url = `${API_BASE}/database/${id}/transfer/progress?taskId=${encodeURIComponent(taskId)}`;
  // 首帧前的兜底快照：缺字段也能安全读（引擎的 open/missing 控制帧不带完整进度）
  let last: TransferProgress = {
    taskId,
    phase: "",
    stage: "",
    table: "",
    tableIndex: 0,
    tableTotal: 0,
    rows: 0,
    statements: 0,
    batches: 0,
    bytesRead: 0,
    totalBytes: 0,
    bytesOut: 0,
    totalRows: 0,
    failed: 0,
    finished: false,
    error: "",
    elapsedMs: 0,
  };

  void (async () => {
    try {
      const res = await fetch(url, { headers, signal: ctrl.signal });
      if (!res.ok || !res.body) throw new Error(`进度订阅失败（HTTP ${res.status}）`);
      const reader = res.body.getReader();
      const dec = new TextDecoder();
      let buf = "";
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        buf += dec.decode(value, { stream: true });
        let at = buf.indexOf("\n\n");
        while (at >= 0) {
          const frame = buf.slice(0, at);
          buf = buf.slice(at + 2);
          at = buf.indexOf("\n\n");
          let evName = "";
          const dataLines: string[] = [];
          for (const line of frame.split("\n")) {
            if (line.startsWith("event:")) evName = line.slice(6).trim();
            else if (line.startsWith("data:")) dataLines.push(line.slice(5).trim());
          }
          const data = dataLines.join("");
          // open / missing 是控制帧：只表示"订阅上了/任务还没注册"，里面没有进度字段
          if (!data || evName === "open" || evName === "missing") continue;
          try {
            // 与上一帧合并，避免个别字段缺失时下游读到 undefined
            last = { ...last, ...(JSON.parse(data) as Partial<TransferProgress>) };
            onEvent(last);
          } catch {
            /* 坏帧直接忽略，不影响后续 */
          }
        }
      }
    } catch (e) {
      if (!ctrl.signal.aborted) onError?.(e);
    }
  })();

  return () => ctrl.abort();
}

/** 生成任务号（进度通道标识）。 */
export function newTransferTaskId(): string {
  const c = globalThis.crypto;
  if (c && typeof c.randomUUID === "function") return c.randomUUID();
  return `t${Date.now().toString(36)}${Math.random().toString(36).slice(2, 10)}`;
}

export interface DumpStreamResult {
  /** 用户在保存对话框里取消 */
  canceled: boolean;
  /** 实际落盘字节数 */
  bytes: number;
  filename: string;
  tables: number;
  /** true = 边收边写；false = 浏览器不支持，退回内存 Blob（此时 blob 有值） */
  streamed: boolean;
  blob?: Blob;
  /** 桌面端原生落盘时的绝对路径（引擎直接写盘，内容不经过 WebView） */
  path?: string;
}

/** 桌面端：让引擎把转储直接写进指定路径，返回落盘统计。 */
export async function exportSqlDumpToPath(
  id: string,
  opts: ExportSqlOptions,
  path: string
): Promise<{ path: string; bytes: number; tables: number; rows: number; elapsedMs: number; failed: string[] }> {
  const { data } = await http.post(
    `/database/${id}/export/sql`,
    { ...opts, savePath: path },
    { timeout: 0 }
  );
  return data as { path: string; bytes: number; tables: number; rows: number; elapsedMs: number; failed: string[] };
}

function parseDumpFilename(cd: string | null, fallback: string): string {
  const m = /filename="?([^";]+)"?/.exec(cd ?? "");
  return m?.[1] ?? fallback;
}

/**
 * 库级转储（流式落盘）：fetch 读响应流，边收边写进用户选定的文件。
 * 浏览器内存不随文件体积增长，GB 级 dump 也能导出。
 *
 * 必须先调用（由点击事件直接触发）本函数，让 showSaveFilePicker 处在用户手势里；
 * 否则浏览器会以「需要用户激活」为由拒绝弹出保存对话框。
 */
export async function exportSqlDumpStream(
  id: string,
  opts: ExportSqlOptions,
  handlers: {
    /** 保存对话框里的默认文件名 */
    suggestedName: string;
    /** 已接收字节数（约每 512KB 回调一次） */
    onProgress?: (receivedBytes: number) => void;
  }
): Promise<DumpStreamResult> {
  // 桌面端：原生保存对话框 + 引擎侧直写文件。
  // 好处是整份内容连 WebView 都不经过，GB 级转储的内存占用与文件大小无关。
  if (isDesktopShell()) {
    const path = await pickSavePath(handlers.suggestedName, {
      name: "SQL 转储文件",
      extensions: ["sql"],
    });
    if (!path) {
      return { canceled: true, bytes: 0, filename: handlers.suggestedName, tables: 0, streamed: false };
    }
    const res = await exportSqlDumpToPath(id, opts, path);
    const name = path.split(/[\\/]/).pop() || handlers.suggestedName;
    handlers.onProgress?.(res.bytes);
    return {
      canceled: false,
      bytes: res.bytes,
      filename: name,
      tables: res.tables,
      streamed: true,
      path: res.path,
    };
  }

  let handle: FileSystemFileHandle | null = null;
  const picker = (
    window as unknown as {
      showSaveFilePicker?: (o: {
        suggestedName?: string;
        types?: { description: string; accept: Record<string, string[]> }[];
      }) => Promise<FileSystemFileHandle>;
    }
  ).showSaveFilePicker;
  if (picker) {
    try {
      handle = await picker({
        suggestedName: handlers.suggestedName,
        types: [{ description: "SQL 转储文件", accept: { "application/sql": [".sql"] } }],
      });
    } catch (e) {
      if ((e as DOMException)?.name === "AbortError") {
        return { canceled: true, bytes: 0, filename: handlers.suggestedName, tables: 0, streamed: false };
      }
      // 参数不被接受（旧内核）等情况：降级为内存 Blob 下载
      handle = null;
    }
  }

  const headers: Record<string, string> = { "Content-Type": "application/json" };
  const token = localStorage.getItem("omni.auth.token");
  if (token) headers.Authorization = `Bearer ${token}`;

  const res = await fetch(`${API_BASE}/database/${id}/export/sql`, {
    method: "POST",
    headers,
    body: JSON.stringify(opts),
  });
  if (!res.ok) {
    let detail = `导出失败（HTTP ${res.status}）`;
    try {
      const body = (await res.json()) as { error?: string };
      if (body?.error) detail = body.error;
    } catch {
      /* 响应不是 JSON，用默认文案 */
    }
    throw new Error(detail);
  }
  const filename = parseDumpFilename(res.headers.get("content-disposition"), handlers.suggestedName);
  const tables = Number(res.headers.get("x-export-tables") ?? 0);

  const reader = res.body?.getReader();
  if (!reader) throw new Error("当前浏览器不支持流式响应");

  let bytes = 0;
  let reported = 0;
  const tick = (n: number) => {
    bytes += n;
    if (bytes - reported >= 512 * 1024) {
      reported = bytes;
      handlers.onProgress?.(bytes);
    }
  };

  if (handle) {
    const writable = await handle.createWritable();
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        if (value) {
          await writable.write(value);
          tick(value.byteLength);
        }
      }
      await writable.close();
    } catch (e) {
      await writable.abort().catch(() => undefined);
      throw e;
    }
    handlers.onProgress?.(bytes);
    return { canceled: false, bytes, filename, tables, streamed: true };
  }

  const chunks: BlobPart[] = [];
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    if (value) {
      chunks.push(value);
      tick(value.byteLength);
    }
  }
  handlers.onProgress?.(bytes);
  return {
    canceled: false,
    bytes,
    filename,
    tables,
    streamed: false,
    blob: new Blob(chunks, { type: "application/sql" }),
  };
}

// ---- 表数据导出（多表聚合，引擎侧流式生成）----
//
// 这条路径取代了以前的「前端 pageTable 逐表拉全量 → 拼 Blob」：
// 行数据不再进 JS 堆，内存占用与表大小无关。GB 级 / 多表百万行都能导。

export type ExportDataFormat = "csv" | "xlsx" | "json" | "xml" | "html" | "sql";

export interface ExportDataOptions {
  database?: string;
  schema?: string;
  /** 要导出的表，顺序即输出顺序 */
  tables: string[];
  format: ExportDataFormat;
  /** 每表最多导出多少行；0 / 不传 = 不限 */
  maxRows?: number;
  /** 进度通道标识（配合 subscribeTransferProgress 拿实时进度） */
  taskId?: string;
}

export interface ExportDataResult {
  /** 用户在保存对话框里取消 */
  canceled: boolean;
  bytes: number;
  filename: string;
  tables: number;
  rows: number;
  /** true = 边收边写；false = 浏览器不支持，退回内存 Blob（此时 blob 有值） */
  streamed: boolean;
  blob?: Blob;
  /** 桌面端原生落盘 / 引擎直写时的绝对路径 */
  path?: string;
  /** 引擎侧失败的表 */
  failed?: string[];
}

const EXPORT_DATA_MIME: Record<ExportDataFormat, string> = {
  csv: "text/csv;charset=utf-8",
  json: "application/json;charset=utf-8",
  xml: "application/xml;charset=utf-8",
  html: "text/html;charset=utf-8",
  sql: "text/plain;charset=utf-8",
  xlsx: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
};

const EXPORT_DATA_LABEL: Record<ExportDataFormat, string> = {
  csv: "CSV 文件",
  json: "JSON 文件",
  xml: "XML 文件",
  html: "HTML 网页",
  sql: "SQL 脚本",
  xlsx: "Excel 工作簿",
};

const ZIP_LABEL = "ZIP 压缩包";

function safeFileName(s: string): string {
  return (s || "export").replace(/[\\/:*?"<>|\r\n\t]/g, "_").trim() || "export";
}

function nameStamp(now = new Date()): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return (
    `${now.getFullYear()}${p(now.getMonth() + 1)}${p(now.getDate())}_` +
    `${p(now.getHours())}${p(now.getMinutes())}${p(now.getSeconds())}`
  );
}

/** csv 多表会打成 zip，扩展名和类型名都要跟着变。 */
function exportExt(format: ExportDataFormat, tableCount: number): { ext: string; mime: string; label: string } {
  if (format === "csv" && tableCount > 1) {
    return { ext: "zip", mime: "application/zip", label: ZIP_LABEL };
  }
  return { ext: format, mime: EXPORT_DATA_MIME[format], label: EXPORT_DATA_LABEL[format] };
}

/**
 * 建议文件名：与引擎侧命名保持一致。
 * 单表 → table_<表>.<ext>；多表 → <库>_<时间>.<ext>（csv 多表 → <库>_csv_<时间>.zip）。
 */
export function suggestedExportDataName(
  database: string | undefined,
  format: ExportDataFormat,
  tables: string[]
): string {
  const { ext } = exportExt(format, tables.length);
  if (tables.length === 1) return `table_${safeFileName(tables[0])}.${ext}`;
  const base = safeFileName(database || "export");
  if (format === "csv") return `${base}_csv_${nameStamp()}.zip`;
  return `${base}_${nameStamp()}.${ext}`;
}

/** 桌面端：让引擎把文件直接写进指定路径，返回落盘统计。 */
export async function exportDataToPath(
  id: string,
  opts: ExportDataOptions,
  path: string
): Promise<{ path: string; bytes: number; tables: number; rows: number; elapsedMs: number; failed: string[] }> {
  const { data } = await http.post(
    `/database/${id}/export/data`,
    { ...opts, savePath: path },
    { timeout: 0 }
  );
  return data as { path: string; bytes: number; tables: number; rows: number; elapsedMs: number; failed: string[] };
}

/**
 * 表数据导出（流式落盘）。
 *
 * 桌面端走原生保存对话框 + 引擎直写（内容连 WebView 都不经过）；
 * 浏览器走 File System Access 边收边写；都不支持才退回内存 Blob。
 */
export async function exportDataStream(
  id: string,
  opts: ExportDataOptions,
  handlers: {
    /** 保存对话框里的默认文件名 */
    suggestedName: string;
    /** 已接收字节数（约每 512KB 回调一次） */
    onProgress?: (receivedBytes: number) => void;
  }
): Promise<ExportDataResult> {
  const { ext, mime, label } = exportExt(opts.format, opts.tables.length);
  const fileName = handlers.suggestedName;

  if (isDesktopShell()) {
    const path = await pickSavePath(fileName, { name: label, extensions: [ext] });
    if (!path) return { canceled: true, bytes: 0, filename: fileName, tables: 0, rows: 0, streamed: false };
    const res = await exportDataToPath(id, opts, path);
    handlers.onProgress?.(res.bytes);
    const name = path.split(/[\\/]/).pop() || fileName;
    return {
      canceled: false,
      bytes: res.bytes,
      filename: name,
      tables: res.tables,
      rows: res.rows,
      streamed: true,
      path: res.path,
      failed: res.failed ?? [],
    };
  }

  let handle: FileSystemFileHandle | null = null;
  const picker = (
    window as unknown as {
      showSaveFilePicker?: (o: {
        suggestedName?: string;
        types?: { description: string; accept: Record<string, string[]> }[];
      }) => Promise<FileSystemFileHandle>;
    }
  ).showSaveFilePicker;
  if (picker) {
    try {
      handle = await picker({
        suggestedName: fileName,
        types: [{ description: label, accept: { [mime.split(";")[0]]: [`.${ext}`] } }],
      });
    } catch (e) {
      if ((e as DOMException)?.name === "AbortError") {
        return { canceled: true, bytes: 0, filename: fileName, tables: 0, rows: 0, streamed: false };
      }
      handle = null;
    }
  }

  const headers: Record<string, string> = { "Content-Type": "application/json" };
  const token = localStorage.getItem("omni.auth.token");
  if (token) headers.Authorization = `Bearer ${token}`;

  const res = await fetch(`${API_BASE}/database/${id}/export/data`, {
    method: "POST",
    headers,
    body: JSON.stringify(opts),
  });
  if (!res.ok) {
    let detail = `导出失败（HTTP ${res.status}）`;
    try {
      const body = (await res.json()) as { error?: string };
      if (body?.error) detail = body.error;
    } catch {
      /* 响应不是 JSON，用默认文案 */
    }
    throw new Error(detail);
  }
  const tables = Number(res.headers.get("x-export-tables") ?? opts.tables.length);
  const reader = res.body?.getReader();
  if (!reader) throw new Error("当前浏览器不支持流式响应");

  let bytes = 0;
  let reported = 0;
  const tick = (n: number) => {
    bytes += n;
    if (bytes - reported >= 512 * 1024) {
      reported = bytes;
      handlers.onProgress?.(bytes);
    }
  };

  if (handle) {
    const writable = await handle.createWritable();
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        if (value) {
          await writable.write(value);
          tick(value.byteLength);
        }
      }
      await writable.close();
    } catch (e) {
      await writable.abort().catch(() => undefined);
      throw e;
    }
    handlers.onProgress?.(bytes);
    return { canceled: false, bytes, filename: fileName, tables, rows: 0, streamed: true };
  }

  const chunks: BlobPart[] = [];
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    if (value) {
      chunks.push(value);
      tick(value.byteLength);
    }
  }
  handlers.onProgress?.(bytes);
  return {
    canceled: false,
    bytes,
    filename: fileName,
    tables,
    rows: 0,
    streamed: false,
    blob: new Blob(chunks, { type: mime }),
  };
}

export interface ImportSqlError {
  index: number;
  statement: string;
  error: string;
}

export interface ImportSqlResult {
  statements: number;
  executed: number;
  failed: number;
  /** 实际下发的语句条数（连续单行 INSERT 会被后端合并，通常远小于 statements） */
  batches?: number;
  /** 合并通道写入的数据行数 */
  rows?: number;
  elapsedMs: number;
  errors: ImportSqlError[];
}

/** 运行 SQL 脚本到指定库（按分号切分，可遇错继续）。 */
export async function importSqlScript(
  id: string,
  req: { database?: string; schema?: string; sql: string; stopOnError?: boolean; mergeRows?: number }
): Promise<ImportSqlResult> {
  const { data } = await http.post<ImportSqlResult>(`/database/${id}/import/sql`, req, {
    timeout: 0,
  });
  return data;
}

/**
 * 运行 SQL 文件（流式上传）。
 * 文件字节直接作为请求体发给引擎，不经过 JSON 转义、也不读进 JS 内存，
 * 几百 MB 的转储文件同样能跑；引擎边收边切分边执行。
 */
export function importSqlFile(
  id: string,
  file: Blob,
  opts: {
    database?: string;
    schema?: string;
    stopOnError?: boolean;
    /** 连续单行 INSERT 合并行数，默认 200；负数 = 不合并 */
    mergeRows?: number;
    /** 进度通道标识 */
    taskId?: string;
    onProgress?: (sentBytes: number, totalBytes: number) => void;
  } = {}
): Promise<ImportSqlResult> {
  const qs = new URLSearchParams();
  if (opts.database) qs.set("database", opts.database);
  if (opts.schema) qs.set("schema", opts.schema);
  qs.set("stopOnError", opts.stopOnError ? "true" : "false");
  if (typeof opts.mergeRows === "number") qs.set("mergeRows", String(opts.mergeRows));
  if (opts.taskId) {
    qs.set("taskId", opts.taskId);
    // 总字节数由前端提供，引擎据此算「已读 / 总量」百分比
    qs.set("totalBytes", String(file.size));
  }
  const url = `${API_BASE}/database/${id}/import/sql?${qs.toString()}`;

  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", url, true);
    xhr.setRequestHeader("Content-Type", "application/sql");
    const token = localStorage.getItem("omni.auth.token");
    if (token) xhr.setRequestHeader("Authorization", `Bearer ${token}`);
    xhr.upload.onprogress = (ev) => {
      if (ev.lengthComputable) opts.onProgress?.(ev.loaded, ev.total);
    };
    xhr.onerror = () => reject(new Error("网络中断，文件上传失败"));
    xhr.onabort = () => reject(new Error("上传已取消"));
    xhr.onload = () => {
      let payload: ImportSqlResult & { error?: string } | null = null;
      try {
        payload = JSON.parse(xhr.responseText || "{}");
      } catch {
        payload = null;
      }
      if (xhr.status >= 200 && xhr.status < 300 && payload) {
        resolve(payload);
        return;
      }
      reject(new Error(payload?.error || `导入失败（HTTP ${xhr.status}）`));
    };
    xhr.send(file);
  });
}

export interface InsertBatchResult {
  inserted: number;
  failed: number;
  errors: string[];
  elapsedMs: number;
}

/** 批量插入（导入向导用，后端按 chunk 合并成多行 INSERT）。 */
export async function insertRowsBatch(
  id: string,
  req: {
    schema?: string;
    table: string;
    columns: string[];
    rows: unknown[][];
    chunk?: number;
    /** 进度旁路 taskId，配合 subscribeTransferProgress 显示实时进度 */
    taskId?: string;
  }
): Promise<InsertBatchResult> {
  const { data } = await http.post<InsertBatchResult>(
    `/database/${id}/table/insert-batch`,
    req,
    { timeout: 0, params: req.taskId ? { taskId: req.taskId } : undefined }
  );
  // 后端在无错误时返回 errors: null，统一补成空数组，避免调用方直接 .map/.slice
  return { ...data, errors: data.errors ?? [] };
}

// ---- 表结构变更（结构化，SQL 由后端生成）----

export interface ColumnSpec {
  name: string;
  type?: string;
  length?: number;
  scale?: number;
  nullable?: boolean;
  primaryKey?: boolean;
  default?: string | null;
  comment?: string;
}

/** 字段变更：action 决定新增 / 修改 / 删除。 */
export interface ColumnChange extends ColumnSpec {
  /** 顺序号（前端表格行序，用于稳定排序与去重时后者覆盖前者） */
  index: number;
  action: "add" | "modify" | "drop";
  /** modify 时可改名（旧名） */
  oldName?: string;
}

export interface IndexChange {
  index: number;
  action: "add" | "drop";
  name: string;
  columns?: string[];
  unique?: boolean;
}

export interface ForeignKeyChange {
  index: number;
  action: "add" | "drop";
  name: string;
  column?: string;
  refTable?: string;
  refColumn?: string;
  onDelete?: string;
  onUpdate?: string;
}

export interface CheckChange {
  index: number;
  action: "add" | "drop";
  name: string;
  expression?: string;
}

export interface TriggerChange {
  index: number;
  action: "drop";
  name: string;
}

export interface TableAlterReq {
  schema: string;
  table: string;
  /** true 表示新建表（生成 CREATE TABLE） */
  create?: boolean;
  comment?: string | null;
  columns?: ColumnChange[];
  indexes?: IndexChange[];
  foreignKeys?: ForeignKeyChange[];
  checks?: CheckChange[];
  triggers?: TriggerChange[];
}

/** 提交表结构变更（后端按数据库类型生成并执行 SQL）。 */
export async function alterTable(
  id: string,
  req: TableAlterReq,
  database?: string
): Promise<{ statements: string[]; affected: number }> {
  const { data } = await http.post<{ statements: string[]; affected: number }>(
    `/database/${id}/table/alter`,
    req,
    { params: database ? { database } : undefined }
  );
  return data;
}

// ---- 表维护（优化 / 分析 / 检查 / 修复）----

export interface MaintenanceOp {
  key: string;
  label: string;
  /** 菜单上的补充说明 */
  hint?: string;
}

export interface MaintenanceStatementResult {
  sql: string;
  columns: string[];
  rows: unknown[][];
  affected: number;
  elapsedMs: number;
  error?: string;
}

export interface MaintenanceResult {
  statements: MaintenanceStatementResult[];
  elapsedMs: number;
}

/** 当前连接支持的表维护操作（按方言能力返回，不支持的方言返回空数组）。 */
export async function listMaintenanceOps(id: string): Promise<MaintenanceOp[]> {
  const { data } = await http.get<{ ops: MaintenanceOp[] }>(
    `/database/${id}/table/maintenance`
  );
  return data.ops ?? [];
}

/** 执行表维护操作。 */
export async function maintainTable(
  id: string,
  schema: string,
  table: string,
  op: string
): Promise<MaintenanceResult> {
  const { data } = await http.post<MaintenanceResult>(`/database/${id}/table/maintain`, {
    schema,
    table,
    op,
  });
  return data;
}

// ---- 权限管理 ----

export interface Grantee {
  name: string;
  host?: string;
  role?: boolean;
  note?: string;
}

export interface Grant {
  object: string;
  privilege: string;
  grantable: string;
  grantor?: string;
}

export interface PrivilegeInfo {
  grantees: Grantee[];
  grants: Grant[];
}

/** 不传 grantee 时返回可授权的用户/角色列表；传了返回该对象的权限清单。 */
export async function listPrivileges(
  id: string,
  grantee?: string,
  host?: string
): Promise<PrivilegeInfo> {
  const { data } = await http.get<PrivilegeInfo>(`/database/${id}/privileges`, {
    params: grantee ? { grantee, host } : undefined,
  });
  return { grantees: data.grantees ?? [], grants: data.grants ?? [] };
}

export interface GrantChangeReq {
  grantee: string;
  host?: string;
  privilege: string;
  database?: string;
  schema?: string;
  table?: string;
  withGrant?: boolean;
  revoke?: boolean;
}

/** 授予或回收权限（SQL 由后端生成并执行）。 */
export async function changePrivilege(id: string, req: GrantChangeReq): Promise<string> {
  const { data } = await http.post<{ sql: string }>(`/database/${id}/privileges`, req);
  return data.sql;
}

// ---- ER 图 ----

export interface ERColumn {
  name: string;
  dataType: string;
  pk: boolean;
  nullable: boolean;
  comment?: string;
}

export interface ERTable {
  schema: string;
  name: string;
  rows: number;
  columns: ERColumn[];
  empty?: boolean;
}

export interface ERRelation {
  name: string;
  fromTable: string;
  fromColumn: string;
  toTable: string;
  toColumn: string;
}

export interface ERDiagram {
  schema: string;
  dbType: string;
  tables: ERTable[];
  relations: ERRelation[];
  truncated: boolean;
}

export async function getERDiagram(id: string, schema?: string): Promise<ERDiagram> {
  const { data } = await http.get<ERDiagram>(`/database/${id}/er`, {
    params: { schema: schema || "" },
  });
  return data;
}

// ---- 结构 / 数据同步 ----

export interface TableRef {
  schema: string;
  table: string;
}

export interface DiffItem {
  kind: "column" | "index" | "foreignKey";
  action: "add" | "modify" | "drop";
  name: string;
  detail: string;
}

export interface CompareResult {
  source: TableRef;
  target: TableRef;
  items: DiffItem[];
  alter: TableAlterReq;
  preview: string[];
}

export async function compareTables(
  id: string,
  source: TableRef,
  target: TableRef,
  dropExtra: boolean
): Promise<CompareResult> {
  const { data } = await http.post<CompareResult>(`/database/${id}/table/compare`, {
    source,
    target,
    dropExtra,
  });
  return data;
}

export interface SyncDataResult {
  read: number;
  applied: number;
  failed: number;
  keyColumns: string[];
  columns: string[];
  elapsedMs: number;
  dryRun: boolean;
  preview: string[];
  errors: string[];
}

export async function syncTableData(
  id: string,
  body: {
    source: TableRef;
    target: TableRef;
    mode?: "upsert" | "insert";
    keyColumns?: string[];
    batchSize?: number;
    maxRows?: number;
    dryRun?: boolean;
  }
): Promise<SyncDataResult> {
  const { data } = await http.post<SyncDataResult>(
    `/database/${id}/table/sync-data`,
    body,
    { params: body.dryRun ? { dryRun: 1 } : undefined }
  );
  return data;
}

// ---- ER 图布局（存元数据库，按 连接 + 库.模式 唯一）----
export interface ERLayoutPayload {
  pos: Record<string, { x: number; y: number }>;
  scale: number;
  offset: { x: number; y: number };
  savedAt?: string;
}

export interface ERLayoutResp {
  schema: string;
  layout: ERLayoutPayload | null;
  updatedAt?: string;
}

export async function getERLayout(id: string, schema?: string): Promise<ERLayoutResp> {
  const { data } = await http.get<ERLayoutResp>(`/database/${id}/er/layout`, {
    params: schema ? { schema } : undefined,
  });
  return data;
}

export async function saveERLayout(
  id: string,
  layout: ERLayoutPayload,
  schema?: string
): Promise<{ schema: string; updatedAt: string }> {
  const { data } = await http.put(`/database/${id}/er/layout`, { layout }, {
    params: schema ? { schema } : undefined,
  });
  return data;
}

export async function resetERLayout(id: string, schema?: string): Promise<void> {
  await http.delete(`/database/${id}/er/layout`, {
    params: schema ? { schema } : undefined,
  });
}

// ---- 数据库设计文档导出（md / html / docx）----
export type SchemaDocFormat = "md" | "html" | "docx";

export interface SchemaDocOptions {
  format: SchemaDocFormat;
  /** 不传表示整个库 */
  schema?: string;
  database?: string;
}

/** 下载设计文档：直接走 axios blob，文件名取后端 Content-Disposition。 */
export async function downloadSchemaDoc(id: string, opts: SchemaDocOptions): Promise<string> {
  const params: Record<string, string> = { format: opts.format };
  if (opts.schema) params.schema = opts.schema;
  if (opts.database) params.database = opts.database;
  const res = await http.get<Blob>(`/database/${id}/schema-doc`, {
    params,
    responseType: "blob",
    // 整库导出要逐表抓字段/索引/外键（达梦上百张表约 10~40s），
    // 默认 30s 会超时，这里单独放宽到 5 分钟。
    timeout: 300_000,
  });
  const cd = String(res.headers["content-disposition"] ?? "");
  const m = /filename\*=UTF-8''([^;]+)/i.exec(cd);
  const filename = m ? decodeURIComponent(m[1]) : `schema-doc.${opts.format}`;
  const url = URL.createObjectURL(res.data);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1500);
  const tables = Number(res.headers["x-export-tables"] ?? 0);
  return tables > 0 ? `${filename}（${tables} 张表）` : filename;
}

// ---- A7：跨连接 / 跨方言结构对比与数据差异同步 ----

export interface CompareSide {
  connId?: string;
  database?: string;
  schema?: string;
  table?: string;
}

export interface SchemaSide {
  connId: string;
  connName: string;
  dbType: string;
  database: string;
  schema: string;
}

export interface SchemaObjectDiff {
  key: string;
  kind: "table" | "view" | "routine" | "trigger" | "sequence" | string;
  name: string;
  sourceName?: string;
  targetName?: string;
  action: "add" | "drop" | "modify" | string;
  detail: string;
  details: string[];
  sourceDdl?: string;
  targetDdl?: string;
  deploySql: string[];
  rollbackSql: string[];
  renameCandidates?: string[];
  dependencies: string[];
  impacts: string[];
  compatible: boolean;
  incompatibleReason?: string;
}

export interface SchemaDeploymentReview {
  targetConnId: string;
  targetConnName: string;
  targetDatabase: string;
  targetSchema: string;
  statementCount: number;
  transactional: boolean;
  highRisk: boolean;
  warnings: string[];
  statements: string[];
  rollbackStatements: string[];
}

export interface SchemaCompareSummary {
  total: number;
  added: number;
  modified: number;
  dropped: number;
  renameCandidates: number;
  incompatible: number;
}

export interface SchemaCompareResult {
  source: SchemaSide;
  target: SchemaSide;
  objects: SchemaObjectDiff[];
  summary: SchemaCompareSummary;
  deployment: SchemaDeploymentReview;
  warnings: string[];
}

export async function schemaCompare(
  id: string,
  body: { source: CompareSide; target: CompareSide; table?: string; dropExtra: boolean }
): Promise<SchemaCompareResult> {
  const { data } = await http.post<SchemaCompareResult>(`/database/${id}/schema-compare`, body);
  return data;
}

export interface SchemaApplyResult {
  success: boolean;
  applied: number;
  total: number;
  rolledBack: boolean;
  error?: string;
  results: Array<Record<string, unknown>>;
}

export async function schemaCompareApply(
  id: string,
  body: { source: CompareSide; target: CompareSide; table?: string; dropExtra: boolean }
): Promise<SchemaApplyResult> {
  const { data } = await http.post<SchemaApplyResult>(`/database/${id}/schema-compare/apply`, body);
  return data;
}

export interface DataCompareCounts {
  sourceRows: number;
  targetRows: number;
  insert: number;
  update: number;
  delete: number;
  same: number;
}

export interface DataCompareRow {
  keyId: string;
  key: Record<string, unknown>;
  action: "insert" | "update" | "delete" | string;
  changed: string[];
  source?: Record<string, unknown>;
  target?: Record<string, unknown>;
  sql: string;
}

export interface DataCompareResult {
  source: SchemaSide;
  target: SchemaSide;
  keyColumns: string[];
  columns: string[];
  sourceTruncated: boolean;
  targetTruncated: boolean;
  counts: DataCompareCounts;
  rows: DataCompareRow[];
  statements: string[];
  warnings?: string[];
}

export async function dataCompare(
  id: string,
  body: {
    source: CompareSide;
    target: CompareSide;
    keyColumns?: string[];
    maxRows?: number;
  }
): Promise<DataCompareResult> {
  const { data } = await http.post<DataCompareResult>(`/database/${id}/data-compare`, body);
  return data;
}

export interface DataApplyStatementResult {
  index: number;
  sql: string;
  status: "applied" | "failed" | "skipped" | "rolled_back" | string;
  error?: string;
}

export interface DataApplyResult {
  success: boolean;
  transactional: boolean;
  rolledBack: boolean;
  total: number;
  applied: number;
  failed: number;
  results: DataApplyStatementResult[];
}

export interface DataCompareApplyResult {
  source: SchemaSide;
  target: SchemaSide;
  selected: number;
  compare?: DataCompareResult;
  apply: DataApplyResult;
}

export async function dataCompareApply(
  id: string,
  body: {
    source: CompareSide;
    target: CompareSide;
    keyColumns?: string[];
    maxRows?: number;
    keys?: string[];
  }
): Promise<DataCompareApplyResult> {
  const { data } = await http.post<DataCompareApplyResult>(`/database/${id}/data-compare/apply`, body);
  return data;
}

// ---- A11：字段血缘与测试数据生成 ----

export interface ColumnLineageNode {
  id: string;
  schema: string;
  table: string;
  column: string;
  dataType: string;
  primaryKey: boolean;
  tableKind: "table" | "view" | string;
}

export interface ColumnLineageEdge {
  id: string;
  from: string;
  to: string;
  kind: "fk" | "view" | "name" | string;
  confidence: "high" | "medium" | "low" | string;
  score: number;
  evidence: string;
}

export interface ColumnLineageResult {
  schema: string;
  nodes: ColumnLineageNode[];
  edges: ColumnLineageEdge[];
  summary: {
    tables: number;
    views: number;
    columns: number;
    edges: number;
    foreignKeyEdges: number;
    viewEdges: number;
    nameEdges: number;
  };
  warnings?: string[];
}

export async function getColumnLineage(
  id: string,
  database?: string,
  schema?: string
): Promise<ColumnLineageResult> {
  const { data } = await http.get<ColumnLineageResult>(`/database/${id}/lineage`, {
    params: { database: database ?? "", schema: schema ?? "" },
  });
  return data;
}

export interface GeneratedDataResult {
  table: string;
  schema: string;
  columns: string[];
  columnTypes: string[];
  rows: unknown[][];
  sql: string[];
  seed: number;
  applied: boolean;
  inserted: number;
  result?: unknown;
  warnings?: string[];
}

export async function generateTableData(
  id: string,
  body: {
    database?: string;
    schema?: string;
    table: string;
    rows: number;
    seed?: number;
    apply?: boolean;
  }
): Promise<GeneratedDataResult> {
  const { data } = await http.post<GeneratedDataResult>(
    `/database/${id}/table/generate-data`,
    body
  );
  return data;
}
