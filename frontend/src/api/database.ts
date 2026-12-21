import { http } from "./client";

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
  } = {}
): Promise<StreamChunk> {
  const { limit = 0, chunk = 500, database, schema } = opts;
  const { data } = await http.post<StreamChunk>(
    `/database/${id}/query/stream`,
    { sql, limit, chunk, database },
    { params: schema ? { schema } : undefined, timeout: 120000 }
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
  schema?: string
): Promise<ExecResult> {
  const { data } = await http.post<ExecResult>(
    `/database/${id}/exec`,
    { sql, database },
    { params: schema ? { schema } : undefined }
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

export async function listTables(id: string, schema?: string): Promise<TableMeta[]> {
  const { data } = await http.get<TableMeta[]>(`/database/${id}/tables`, {
    params: { schema: schema || "" },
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
  where: Record<string, unknown>
): Promise<ExecResult> {
  const { data } = await http.post<ExecResult>(`/database/${id}/table/update`, {
    schema,
    table,
    set,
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
