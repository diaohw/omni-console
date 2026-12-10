import { useEffect, useRef, useState } from "react";
import {
  Layers,
  Database,
  Server,
  Table,
  KeyRound,
  Columns3,
  ChevronRight,
  ChevronDown,
  Eye,
  FunctionSquare,
  ListOrdered,
  Link,
  ShieldCheck,
  Zap,
  Copy,
  FileCode,
  Pencil,
  Trash2,
  Folder,
  Database as DbIcon,
  Server as ServerIcon,
  Leaf,
  Search as SearchIcon,
  MessageSquare,
  FolderTree,
  Terminal,
  RefreshCw,
  Info,
  Download,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { App, Dropdown, Input, Modal } from "antd";
import type { MenuProps } from "antd";
import { useNavigate } from "react-router-dom";
import {
  listTables,
  listViews,
  listMatviews,
  listProcedures,
  listColumns,
  listIndexes,
  listDatabases,
  listSchemas,
  listForeignKeys,
  listChecks,
  listTriggers,
  tableDDL,
  execDatabase,
  queryDatabase,
} from "../../api/database";
import type {
  TableMeta,
  ColumnMeta,
  IndexMeta,
  ProcedureMeta,
  ForeignKeyMeta,
  CheckMeta,
  TriggerMeta,
} from "../../api/database";
import { useConnectionStore } from "../../stores/connectionStore";
import { useTableActions } from "./useTableActions";
import { useDialectCaps } from "../../api/dialects";
import { listGroups } from "../../api/groups";
import type { ConnConfig, GroupInfo } from "../../types";

/** 不同数据库类型使用不同图标与品牌色 */
const TYPE_ICON: Record<string, { icon: LucideIcon; className: string }> = {
  mysql: { icon: DbIcon, className: "text-[#00758f]" },
  postgresql: { icon: DbIcon, className: "text-[#336791]" },
  dm: { icon: DbIcon, className: "text-[#c8102e]" },
  redis: { icon: ServerIcon, className: "text-[#d82c20]" },
  mongodb: { icon: Leaf, className: "text-[#47a248]" },
  elasticsearch: { icon: SearchIcon, className: "text-[#fec514]" },
  kafka: { icon: MessageSquare, className: "text-[#231f20]" },
  rabbitmq: { icon: MessageSquare, className: "text-[#ff6600]" },
  zookeeper: { icon: FolderTree, className: "text-[#f5a623]" },
  ssh: { icon: Terminal, className: "text-content-muted" },
};

const CONN_ROUTE: Record<string, string> = {
  database: "sql",
  mysql: "sql",
  postgresql: "sql",
  dm: "sql",
  redis: "redis",
  mongodb: "mongo",
  elasticsearch: "es",
  kafka: "kafka",
  rabbitmq: "rabbitmq",
  zookeeper: "zk",
  ssh: "terminal",
};

const TYPE_LABEL: Record<string, string> = {
  mysql: "MySQL",
  postgresql: "PostgreSQL",
  dm: "达梦 DM",
  redis: "Redis",
  mongodb: "MongoDB",
  elasticsearch: "Elasticsearch",
  kafka: "Kafka",
  rabbitmq: "RabbitMQ",
  zookeeper: "ZooKeeper",
  ssh: "SSH",
};

interface SchemaTreeProps {
  connId: string;
  database?: string;
  /** 当前库（用于高亮） */
  activeDb?: string;
  onSelectTable?: (schema: string, table: string) => void;
  onSelectDatabase?: (db: string) => void;
  onDesignTable?: (schema: string, table: string) => void;
  /** 在指定库/模式上开一个新的查询页（工作台会把查询绑定到该库/模式） */
  onNewQuery?: (opts: { db?: string; schema?: string }) => void;
  /** 在指定库/模式上新建表（打开空的表设计器） */
  onNewTable?: (opts: { db?: string; schema?: string }) => void;
}

interface TableState {
  columns?: ColumnMeta[];
  indexes?: IndexMeta[];
  foreignKeys?: ForeignKeyMeta[];
  checks?: CheckMeta[];
  triggers?: TriggerMeta[];
  open?: boolean;
}

interface DbState {
  /** 该库下的模式（PG 多 schema；MySQL 为空 → 不做模式分组） */
  schemas: string[];
  tables: TableMeta[];
  views: TableMeta[];
  /** 物化视图（PG） */
  matviews: TableMeta[];
  procedures: ProcedureMeta[];
  tablesState: Record<string, TableState>;
  loading: boolean;
  loaded: boolean;
}

const emptyDbState = (): DbState => ({
  schemas: [],
  tables: [],
  matviews: [],
  views: [],
  procedures: [],
  tablesState: {},
  loading: false,
  loaded: false,
});

export default function SchemaTree({
  connId,
  activeDb,
  onSelectTable,
  onSelectDatabase,
  onDesignTable,
  onNewQuery,
  onNewTable,
}: SchemaTreeProps) {
  const { message, modal } = App.useApp();
  const navigate = useNavigate();
  const connections = useConnectionStore((s) => s.connections);
  const conn = connections.find((c) => c.id === connId);

  // 用户配置的分组（连接按 groupId 归类，而非按类型）
  const [groups, setGroups] = useState<GroupInfo[]>([]);
  useEffect(() => {
    listGroups()
      .then((g) => setGroups(g ?? []))
      .catch(() => setGroups([]));
  }, []);

  const [dbList, setDbList] = useState<string[]>([]);
  const [expandedConn, setExpandedConn] = useState<Record<string, boolean>>({});
  const [expandedDb, setExpandedDb] = useState<Record<string, boolean>>({});
  /** 模式节点展开状态，key = `${db}.${schema}` */
  const [expandedSchema, setExpandedSchema] = useState<Record<string, boolean>>({});
  const [dbState, setDbState] = useState<Record<string, DbState>>({});

  // 加载数据库列表（统一用 listDatabases，与概览页库容量表保持一致；
  // PostgreSQL 返回 pg_database，MySQL 返回 information_schema.schemata）
  useEffect(() => {
    listDatabases(connId)
      .then((d) => setDbList(d ?? []))
      .catch(() => setDbList([]));
  }, [connId]);

  const loadDb = async (db: string) => {
    if (dbState[db]?.loaded || dbState[db]?.loading) return;
    setDbState((s) => ({ ...s, [db]: { ...(s[db] ?? emptyDbState()), loading: true } }));
    const [schemas, tables, views, matviews, procedures] = await Promise.all([
      listSchemas(connId, db).catch(() => [] as string[]),
      listTables(connId, db).catch(() => [] as TableMeta[]),
      listViews(connId, db).catch(() => [] as TableMeta[]),
      listMatviews(connId, db).catch(() => [] as TableMeta[]),
      listProcedures(connId, db).catch(() => [] as ProcedureMeta[]),
    ]);
    setDbState((s) => ({
      ...s,
      [db]: {
        schemas: schemas ?? [],
        tables: tables ?? [],
        views: views ?? [],
        matviews: matviews ?? [],
        procedures: procedures ?? [],
        tablesState: s[db]?.tablesState ?? {},
        loading: false,
        loaded: true,
      },
    }));
  };

  // 外部切库（查询页工具条的「库」下拉）→ 自动展开并加载该库的表。
  // 首次挂载、以及 activeDb 从空解析出值时都不展开：进工作台先看库列表，由用户自己点开。
  const prevActiveDb = useRef("");
  useEffect(() => {
    const prev = prevActiveDb.current;
    prevActiveDb.current = activeDb || "";
    if (!activeDb) return;
    if (!prev || prev === activeDb) return;
    if (expandedDb[activeDb]) return;
    setDbState({});
    setExpandedDb({ [activeDb]: true });
    void loadDb(activeDb);
    // 仅在 activeDb 变化时响应；不回调 onSelectDatabase（避免跳走）
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeDb]);

  const toggleDb = (db: string) => {
    const willOpen = !expandedDb[db];
    // 记录当前库：表级接口自动带上（PostgreSQL 跨库）
    localStorage.setItem("omni.currentDb", db);
    if (willOpen) {
      // 切换库：先清空列表再加载，避免短暂显示上一个库的表
      setDbState({});
      setExpandedDb({ [db]: true });
      void loadDb(db);
    } else {
      setExpandedDb({});
    }
    onSelectDatabase?.(db);
  };

  /** 多模式库（PG）里给对象名加 schema 前缀，避免同名混淆 */
  const withSchema = (db: string, schema: string | undefined) => {
    const multi = (dbState[db]?.schemas?.length ?? 0) > 1;
    return multi && schema ? `${schema}.` : "";
  };

  /** 渲染「表 / 视图 / 实体化视图 / 函数」四组；schema 非空时只显示该模式 */
  const renderObjectGroups = (db: string, st: DbState, schema?: string) => (
    <>
                            <Group
                              label="表"
                              count={filterBy(st.tables, schema).length}
                              icon={<Table className="h-4 w-4 text-primary-light" />}
                            >
                              {filterBy(st.tables, schema).map((t) => {
                                const ts = st.tablesState[t.name] ?? {};
                                return (
                                  <div
                                    key={t.name}
                                    onContextMenu={(e) => e.stopPropagation()}
                                  >
                                    {withTableMenu(
                                      t.schema || db,
                                      t.name,
                                      <button
                                        type="button"
                                        onClick={() => void toggleTable(db, t)}
                                        onDoubleClick={() =>
                                          onSelectTable?.(t.schema || db, t.name)
                                        }
                                        title={t.comment || undefined}
                                        className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1.5 text-sm text-content transition-colors hover:bg-surface-raised"
                                      >
                                        {ts.open ? (
                                          <ChevronDown className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                                        ) : (
                                          <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                                        )}
                                        <Table className="h-4 w-4 shrink-0 text-primary-light" />
                                        <span className="truncate">
                                          <span className="text-content-faint">
                                            {withSchema(db, t.schema)}
                                          </span>
                                          {t.name}
                                        </span>
                                        {t.rows !== undefined && t.rows >= 0 && (
                                          <span className="ml-auto shrink-0 font-mono text-xs text-content-faint">
                                            {t.rows}
                                          </span>
                                        )}
                                      </button>
                                    )}

                                    {ts.open && (
                                      <div className="ml-3 border-l border-line-subtle pl-2">
                                        <Group
                                          label="字段"
                                          count={(ts.columns ?? []).length}
                                          icon={
                                            <Columns3 className="h-4 w-4 text-primary-light" />
                                          }
                                        >
                                          {(ts.columns ?? []).map((c) => (
                                            <div
                                              key={c.name}
                                              className="flex items-center gap-1.5 rounded-md px-2 py-0.5 text-sm text-content-secondary"
                                              title={`${c.name} ${c.dataType}`}
                                            >
                                              {c.primaryKey ? (
                                                <KeyRound className="h-3.5 w-3.5 shrink-0 text-warning" />
                                              ) : (
                                                <Columns3 className="h-3.5 w-3.5 shrink-0 text-content-faint" />
                                              )}
                                              <span className="truncate">{c.name}</span>
                                              <span className="ml-auto truncate font-mono text-xs text-content-faint">
                                                {c.dataType}
                                              </span>
                                            </div>
                                          ))}
                                        </Group>

                                        <Group
                                          label="索引"
                                          count={(ts.indexes ?? []).length}
                                          icon={
                                            <ListOrdered className="h-4 w-4 text-primary-light" />
                                          }
                                        >
                                          {(ts.indexes ?? []).map((ix) => (
                                            <div
                                              key={ix.name}
                                              className="flex items-center gap-1.5 rounded-md px-2 py-0.5 text-sm text-content-secondary"
                                              title={`${ix.name} (${ix.columns.join(", ")})`}
                                            >
                                              <ListOrdered className="h-3.5 w-3.5 shrink-0 text-warning" />
                                              <span className="truncate">{ix.name}</span>
                                              {ix.unique && (
                                                <span className="ml-auto text-xs text-content-faint">
                                                  唯一
                                                </span>
                                              )}
                                            </div>
                                          ))}
                                        </Group>

                                        <Group
                                          label="外键"
                                          count={(ts.foreignKeys ?? []).length}
                                          icon={<Link className="h-4 w-4 text-primary-light" />}
                                        >
                                          {(ts.foreignKeys ?? []).map((fk) => (
                                            <div
                                              key={fk.name + fk.column}
                                              className="flex items-center gap-1 rounded-md px-2 py-0.5 text-sm text-content-secondary"
                                              title={`外键: ${fk.column} → ${fk.refTable}.${fk.refColumn}`}
                                            >
                                              <Link className="h-3.5 w-3.5 shrink-0 text-primary-light" />
                                              <span className="truncate">{fk.column}</span>
                                              <span className="shrink-0 text-xs text-content-faint">
                                                →
                                              </span>
                                              <span className="truncate">
                                                {fk.refTable}.{fk.refColumn}
                                              </span>
                                            </div>
                                          ))}
                                        </Group>

                                        <Group
                                          label="检查"
                                          count={(ts.checks ?? []).length}
                                          icon={<ShieldCheck className="h-4 w-4 text-warning" />}
                                        >
                                          {(ts.checks ?? []).map((ck) => (
                                            <div
                                              key={ck.name}
                                              className="flex items-center gap-1 rounded-md px-2 py-0.5 text-sm text-content-secondary"
                                              title={ck.expression}
                                            >
                                              <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-warning" />
                                              <span className="truncate">{ck.name}</span>
                                              <span className="ml-auto truncate font-mono text-xs text-content-faint">
                                                {ck.expression}
                                              </span>
                                            </div>
                                          ))}
                                        </Group>

                                        <Group
                                          label="触发器"
                                          count={(ts.triggers ?? []).length}
                                          icon={<Zap className="h-4 w-4 text-warning" />}
                                        >
                                          {(ts.triggers ?? []).map((tg) => (
                                            <div
                                              key={tg.name}
                                              className="flex items-center gap-1.5 rounded-md px-2 py-0.5 text-sm text-content-secondary"
                                              title={`${tg.timing} ${tg.event}`}
                                            >
                                              <Zap className="h-3.5 w-3.5 shrink-0 text-warning" />
                                              <span className="truncate">{tg.name}</span>
                                              <span className="ml-auto text-xs text-content-faint">
                                                {tg.timing} {tg.event}
                                              </span>
                                            </div>
                                          ))}
                                        </Group>
                                      </div>
                                    )}
                                  </div>
                                );
                              })}
                            </Group>

                            {caps.supports.view && (
                              <Group
                                label="视图"
                                count={filterBy(st.views, schema).length}
                                icon={<Eye className="h-4 w-4 text-success" />}
                              >
                                {filterBy(st.views, schema).map((v) => (
                                  <button
                                    key={v.name}
                                    type="button"
                                    onDoubleClick={() => onSelectTable?.(v.schema || db, v.name)}
                                    className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1.5 text-sm text-content transition-colors hover:bg-surface-raised"
                                  >
                                    <Eye className="h-4 w-4 shrink-0 text-success" />
                                    <span className="truncate">{v.name}</span>
                                  </button>
                                ))}
                              </Group>
                            )}

                            {caps.supports.matview && (
                              <Group
                                label="实体化视图"
                                count={filterBy(st.matviews, schema).length}
                                icon={<Eye className="h-4 w-4 text-warning" />}
                              >
                                {filterBy(st.matviews, schema).map((v) => (
                                  <button
                                    key={`${v.schema}.${v.name}`}
                                    type="button"
                                    onDoubleClick={() => onSelectTable?.(v.schema || db, v.name)}
                                    title={v.comment || undefined}
                                    className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1.5 text-sm text-content transition-colors hover:bg-surface-raised"
                                  >
                                    <Eye className="h-4 w-4 shrink-0 text-warning" />
                                    <span className="truncate">
                                      <span className="text-content-faint">
                                        {withSchema(db, v.schema)}
                                      </span>
                                      {v.name}
                                    </span>
                                  </button>
                                ))}
                              </Group>
                            )}

                                                        <Group
                              label={caps.labels?.procedure ?? caps.labels?.function ?? "函数"}
                              count={filterBy(st.procedures, schema).length}
                              icon={<FunctionSquare className="h-4 w-4 text-warning" />}
                            >
                              {filterBy(st.procedures, schema).map((p) => (
                                <div
                                  key={p.name}
                                  className="flex items-center gap-1.5 rounded-md px-2 py-1.5 text-sm text-content"
                                >
                                  <FunctionSquare className="h-4 w-4 shrink-0 text-warning" />
                                  <span className="truncate">{p.name}</span>
                                  <span className="ml-auto text-xs text-content-faint">
                                    {p.type}
                                  </span>
                                </div>
                              ))}
                            </Group>
    </>
  );

  /** 按模式过滤 */
  const filterBy = <T,>(list: T[], schema?: string): T[] => {
    if (!schema) return list;
    return list.filter((x) => ((x as { schema?: string }).schema || "") === schema);
  };

  // 方言能力由后端下发（按 database / middleware / nosql 分类）
  const caps = useDialectCaps(conn?.type);
  const isMySQL = conn?.type === "mysql";
  // 标识符引用风格由后端下发（backtick / double）
  const qi = (name: string) =>
    caps.quote === "backtick" ? `\`${name}\`` : `"${name}"`;
  const qualified = (schema: string, table: string) => `${qi(schema)}.${qi(table)}`;

  const reloadDb = async (db: string) => {
    setDbState((s) => ({
      ...s,
      [db]: { ...(s[db] ?? emptyDbState()), loading: false, loaded: false },
    }));
    const [tables, views, procedures] = await Promise.all([
      listTables(connId, db).catch(() => [] as TableMeta[]),
      listViews(connId, db).catch(() => [] as TableMeta[]),
      listProcedures(connId, db).catch(() => [] as ProcedureMeta[]),
    ]);
    setDbState((s) => ({
      ...s,
      [db]: {
        schemas: s[db]?.schemas ?? [],
        tables: tables ?? [],
        matviews: s[db]?.matviews ?? [],
        views: views ?? [],
        procedures: procedures ?? [],
        tablesState: s[db]?.tablesState ?? {},
        loading: false,
        loaded: true,
      },
    }));
  };

  const copyText = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success("已复制到剪贴板");
    } catch {
      message.error("复制失败，请检查浏览器权限");
    }
  };

  // 表节点右键菜单与主面板表清单共用一套实现（useTableActions），避免两处菜单各写一遍
  const { withMenu: withTableMenu, modals: tableModals } = useTableActions({
    connId,
    conn,
    onOpen: onSelectTable,
    onDesign: onDesignTable,
    onChanged: () => void reloadDb(curDb() || localStorage.getItem("omni.currentDb") || ""),
  });

  /** 通用信息弹窗）：库属性 / 模式统计 / 索引使用情况共用一套键值列表 */
  const [infoState, setInfoState] = useState<{
    open: boolean;
    title: string;
    loading: boolean;
    rows: { label: string; value: string }[];
  }>({ open: false, title: "", loading: false, rows: [] });

  /** 通用输入弹窗：新建模式 / 重命名模式 / 授权 / 危险操作的手输名称确认 */
  const [promptState, setPromptState] = useState<{
    open: boolean;
    title: string;
    label: string;
    value: string;
    hint?: string;
    okText: string;
    danger?: boolean;
    onSubmit: (v: string) => void | Promise<void>;
  }>({ open: false, title: "", label: "", value: "", okText: "确定", onSubmit: () => {} });

  const askPrompt = (cfg: Omit<typeof promptState, "open">) =>
    setPromptState({ ...cfg, open: true });

  const downloadText = (filename: string, content: string, mime = "text/plain") => {
    const blob = new Blob([content], { type: `${mime};charset=utf-8` });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    a.click();
    URL.revokeObjectURL(url);
  };

  const dbType = conn?.type ?? "";
  const isPg = dbType === "postgresql";
  const isMysql = dbType === "mysql";
  /** PostgreSQL / 达梦有多模式概念；MySQL 的库就是 schema */
  const hasSchema = isPg || dbType === "dm";

  /** 统一执行 DDL：只读连接直接拦掉，失败把后端错误贴出来 */
  const runSql = async (sql: string, opts?: { db?: string; schema?: string }) => {
    if (conn?.readOnly) {
      message.warning("该连接是只读连接，禁止执行 DDL");
      return false;
    }
    try {
      await execDatabase(connId, sql, opts?.db, opts?.schema);
      message.success("已执行");
      return true;
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "执行失败");
      return false;
    }
  };

  const showDbProps = async (db: string) => {
    const rows: { label: string; value: string }[] = [
      { label: "库名", value: db },
      { label: "连接", value: conn ? `${conn.name} · ${conn.host}:${conn.port}` : "—" },
      { label: "用户", value: conn?.user || "—" },
    ];
    const st = dbState[db];
    if (st?.loaded) {
      rows.push({ label: "对象", value: `表 ${st.tables.length} · 视图 ${st.views.length}` });
      if (st.schemas.length) rows.push({ label: "模式", value: st.schemas.join("、") });
    }
    setInfoState({ open: true, title: `库属性 · ${db}`, loading: true, rows });

    const sql = isPg
      ? `select pg_encoding_to_char(encoding) as enc, datcollate as coll from pg_database where datname = '${db.replace(/'/g, "''")}'`
      : isMysql
        ? `select default_character_set_name, default_collation_name from information_schema.schemata where schema_name = '${db.replace(/'/g, "''")}'`
        : "";
    if (!sql) {
      setInfoState((s) => ({ ...s, loading: false }));
      return;
    }
    try {
      const rs = await queryDatabase(connId, sql, 1);
      const row = (rs.rows?.[0] ?? []) as unknown[];
      setInfoState((s) => ({
        ...s,
        loading: false,
        rows: [
          ...rows,
          { label: "字符集", value: row[0] ? String(row[0]) : "—" },
          { label: "排序规则", value: row[1] ? String(row[1]) : "—" },
        ],
      }));
    } catch {
      setInfoState((s) => ({ ...s, loading: false }));
    }
  };

  /** 模式统计：现场拉一次三类对象的数量，不依赖树是否展开过 */
  const showSchemaStats = async (db: string, sch: string) => {
    setInfoState({
      open: true,
      title: `模式统计 · ${sch}`,
      loading: true,
      rows: [
        { label: "库", value: db },
        { label: "模式", value: sch },
      ],
    });
    try {
      const [tables, views, procs, matviews] = await Promise.all([
        listTables(connId, db).catch(() => [] as TableMeta[]),
        listViews(connId, db).catch(() => [] as TableMeta[]),
        listProcedures(connId, db).catch(() => [] as ProcedureMeta[]),
        listMatviews(connId, db).catch(() => [] as TableMeta[]),
      ]);
      const mine = <T extends { schema?: string }>(list: T[]) =>
        list.filter((x) => (x.schema || db) === sch).length;
      setInfoState((s) => ({
        ...s,
        loading: false,
        rows: [
          ...s.rows,
          { label: "表", value: String(mine(tables)) },
          { label: "视图", value: String(mine(views)) },
          { label: "实体化视图", value: String(mine(matviews)) },
          // 引擎返回的函数清单不带 schema，只能按整库计数
          { label: "函数（整库）", value: String(procs.length) },
        ],
      }));
    } catch {
      setInfoState((s) => ({ ...s, loading: false }));
    }
  };

  /** 导出整个库的表结构（逐表拉 DDL 拼成一个 .sql，不含数据） */
  const exportSchemaSql = async (db: string) => {
    try {
      message.loading({ content: `正在读取 ${db} 的表结构…`, key: "ddl-export" });
      const tables = await listTables(connId, db);
      const parts: string[] = [`-- ${db} 表结构导出 · ${new Date().toLocaleString()}\n`];
      for (const t of tables) {
        try {
          const ddl = await tableDDL(connId, t.schema || db, t.name);
          parts.push(`${ddl.trim().replace(/;?$/, ";")}\n`);
        } catch {
          parts.push(`-- ${t.schema || db}.${t.name} 读取失败\n`);
        }
      }
      downloadText(`${db}-schema.sql`, parts.join("\n"), "application/sql");
      message.success({ content: `已导出 ${tables.length} 张表的建表语句`, key: "ddl-export" });
    } catch {
      message.error({ content: "导出失败", key: "ddl-export" });
    }
  };

  const toggleTable = async (db: string, t: TableMeta) => {
    const st = dbState[db]?.tablesState[t.name] ?? {};
    const nextOpen = !st.open;
    if (nextOpen && !st.columns) {
      const [cols, idxs, fks, chks, trgs] = await Promise.all([
        listColumns(connId, t.schema || db, t.name).catch(() => [] as ColumnMeta[]),
        listIndexes(connId, t.schema || db, t.name).catch(() => [] as IndexMeta[]),
        listForeignKeys(connId, t.schema || db, t.name).catch(() => [] as ForeignKeyMeta[]),
        listChecks(connId, t.schema || db, t.name).catch(() => [] as CheckMeta[]),
        listTriggers(connId, t.schema || db, t.name).catch(() => [] as TriggerMeta[]),
      ]);
      setDbState((s) => {
        const base = s[db] ?? emptyDbState();
        return {
          ...s,
          [db]: {
            ...base,
            tablesState: {
              ...base.tablesState,
              [t.name]: {
                columns: cols ?? [],
                indexes: idxs ?? [],
                foreignKeys: fks ?? [],
                checks: chks ?? [],
                triggers: trgs ?? [],
                open: nextOpen,
              },
            },
          },
        };
      });
      return;
    }
    setDbState((s) => {
      const base = s[db] ?? emptyDbState();
      return {
        ...s,
        [db]: {
          ...base,
          tablesState: { ...base.tablesState, [t.name]: { ...st, open: nextOpen } },
        },
      };
    });
  };

  /** 库右键菜单：导航 + 只读信息 + 受控的建/删（删除要手输库名） */
  const dbMenu = (db: string): MenuProps => ({
    items: [
      { key: "open", label: "打开表列表", icon: <FolderTree className="h-3.5 w-3.5" /> },
      { key: "newQuery", label: "新建查询", icon: <FileCode className="h-3.5 w-3.5" /> },
      { key: "newTable", label: "新建表", icon: <Table className="h-3.5 w-3.5" /> },
      ...(hasSchema
        ? [{ key: "newSchema", label: "新建模式", icon: <Layers className="h-3.5 w-3.5" /> }]
        : []),
      { type: "divider" as const },
      { key: "props", label: "库属性", icon: <Info className="h-3.5 w-3.5" /> },
      { key: "exportDdl", label: "导出库结构 SQL", icon: <Download className="h-3.5 w-3.5" /> },
      { key: "refresh", label: "刷新", icon: <RefreshCw className="h-3.5 w-3.5" /> },
      { type: "divider" as const },
      { key: "copyName", label: "复制库名", icon: <Copy className="h-3.5 w-3.5" /> },
      { key: "copyDsn", label: "复制连接 DSN", icon: <Copy className="h-3.5 w-3.5" /> },
      { type: "divider" as const },
      { key: "drop", label: "删除数据库", danger: true, icon: <Trash2 className="h-3.5 w-3.5" /> },
    ],
    onClick: ({ key, domEvent }) => {
      domEvent.stopPropagation();
      if (key === "open") onSelectDatabase?.(db);
      else if (key === "newQuery") onNewQuery?.({ db });
      else if (key === "newTable") onNewTable?.({ db });
      else if (key === "newSchema") confirmNewSchema(db);
      else if (key === "props") void showDbProps(db);
      else if (key === "exportDdl") void exportSchemaSql(db);
      else if (key === "refresh") {
        void reloadDb(db);
        message.success(`已刷新 ${db}`);
      } else if (key === "copyName") void copyText(db);
      else if (key === "copyDsn")
        void copyText(`${conn?.host ?? ""}:${conn?.port ?? ""}/${db}`);
      else if (key === "drop") void confirmDropDatabase(db);
    },
  });

  /** 模式右键菜单：MySQL 没有 schema 这一层，菜单不会出现 */
  const schemaMenu = (db: string, sch: string): MenuProps => ({
    items: [
      { key: "newQuery", label: "新建查询", icon: <FileCode className="h-3.5 w-3.5" /> },
      { key: "newTable", label: "新建表", icon: <Table className="h-3.5 w-3.5" /> },
      { type: "divider" as const },
      { key: "stats", label: "模式统计", icon: <ListOrdered className="h-3.5 w-3.5" /> },
      { key: "grant", label: "授予 SELECT 权限", icon: <ShieldCheck className="h-3.5 w-3.5" /> },
      { key: "refresh", label: "刷新", icon: <RefreshCw className="h-3.5 w-3.5" /> },
      { type: "divider" as const },
      ...(isPg
        ? [
            {
              key: "rename",
              label: "重命名模式",
              icon: <Pencil className="h-3.5 w-3.5" />,
            },
          ]
        : []),
      {
        key: "drop",
        label: "删除模式",
        danger: true,
        icon: <Trash2 className="h-3.5 w-3.5" />,
      },
      { type: "divider" as const },
      { key: "copyPrefix", label: "复制模式前缀", icon: <Copy className="h-3.5 w-3.5" /> },
      { key: "copyName", label: "复制模式名", icon: <Copy className="h-3.5 w-3.5" /> },
    ],
    onClick: ({ key, domEvent }) => {
      domEvent.stopPropagation();
      if (key === "newQuery") onNewQuery?.({ db, schema: sch });
      else if (key === "newTable") onNewTable?.({ db, schema: sch });
      else if (key === "stats") void showSchemaStats(db, sch);
      else if (key === "grant") confirmGrant(db, sch);
      else if (key === "refresh") {
        void reloadDb(db);
        message.success(`已刷新 ${sch}`);
      } else if (key === "rename") confirmRenameSchema(db, sch);
      else if (key === "drop") void confirmDropSchema(db, sch);
      else if (key === "copyPrefix") void copyText(`${sch}.`);
      else if (key === "copyName") void copyText(sch);
    },
  });

  /** 新建模式（PG / 达梦） */
  const confirmNewSchema = (db: string) =>
    askPrompt({
      title: `在 ${db} 中新建模式`,
      label: "模式名",
      value: "",
      okText: "创建",
      onSubmit: async (v) => {
        const name = v.trim();
        if (!name) {
          message.warning("模式名不能为空");
          return;
        }
        const ok = await runSql(`CREATE SCHEMA ${qi(name)}`, { db });
        if (ok) void reloadDb(db);
      },
    });

  /** 重命名模式（仅 PG 支持 ALTER SCHEMA ... RENAME TO） */
  const confirmRenameSchema = (db: string, sch: string) =>
    askPrompt({
      title: `重命名模式 ${sch}`,
      label: "新模式名",
      value: sch,
      okText: "重命名",
      onSubmit: async (v) => {
        const name = v.trim();
        if (!name || name === sch) {
          message.warning("模式名未变化");
          return;
        }
        const ok = await runSql(
          `ALTER SCHEMA ${qi(sch)} RENAME TO ${qi(name)}`,
          { db }
        );
        if (ok) void reloadDb(db);
      },
    });

  /** 删除模式：先数清会连带删掉多少对象，再要求手输模式名 */
  const confirmDropSchema = async (db: string, sch: string) => {
    const [tables, views, procs] = await Promise.all([
      listTables(connId, db).catch(() => [] as TableMeta[]),
      listViews(connId, db).catch(() => [] as TableMeta[]),
      listProcedures(connId, db).catch(() => [] as ProcedureMeta[]),
    ]);
    const mine = <T extends { schema?: string }>(list: T[]) =>
      list.filter((x) => (x.schema || db) === sch).length;
    const cnt = { t: mine(tables), v: mine(views), p: procs.length };
    askPrompt({
      title: `删除模式 ${sch}`,
      label: "确认",
      value: "",
      danger: true,
      okText: "删除",
      hint: `CASCADE 会连带删除该模式下 ${cnt.t} 张表、${cnt.v} 个视图（整库共 ${cnt.p} 个函数，只会删本模式的），且无法恢复。输入模式名 ${sch} 确认。`,
      onSubmit: async (v) => {
        if (v.trim() !== sch) {
          message.warning("模式名不匹配，已取消");
          return;
        }
        const ok = await runSql(`DROP SCHEMA ${qi(sch)} CASCADE`, { db });
        if (ok) void reloadDb(db);
      },
    });
  };

  /** 删除库：禁止删连接配置里的默认库，且要手输库名 */
  const confirmDropDatabase = async (db: string) => {
    if (db === conn?.database) {
      message.warning("这是连接配置里的默认库，先改连接再删");
      return;
    }
    const tables = await listTables(connId, db).catch(() => [] as TableMeta[]);
    askPrompt({
      title: `删除数据库 ${db}`,
      label: "确认",
      value: "",
      danger: true,
      okText: "删除",
      hint: `将删除该库及其中 ${tables.length} 张表，无法恢复。输入库名 ${db} 确认。`,
      onSubmit: async (v) => {
        if (v.trim() !== db) {
          message.warning("库名不匹配，已取消");
          return;
        }
        const ok = await runSql(`DROP DATABASE ${qi(db)}`);
        if (ok) void reloadDbList();
      },
    });
  };

  /** 授予 SELECT：对象是整模式的表，够用且不易误伤 */
  const confirmGrant = (db: string, sch: string) =>
    askPrompt({
      title: `授予 SELECT · ${sch}`,
      label: "角色 / 用户名",
      value: "",
      okText: "授予",
      hint: `将执行：GRANT SELECT ON ALL TABLES IN SCHEMA ${sch} TO <角色>`,
      onSubmit: async (v) => {
        const role = v.trim();
        if (!role) {
          message.warning("请填写角色名");
          return;
        }
        await runSql(
          `GRANT SELECT ON ALL TABLES IN SCHEMA ${qi(sch)} TO ${qi(role)}`,
          { db }
        );
      },
    });

  const reloadDbList = async () => {
    try {
      const list = await listDatabases(connId);
      setDbList(list ?? []);
    } catch {
      /* 拉不到就保持原样，别把树清空 */
    }
  };

  const curDb = () => localStorage.getItem("omni.currentDb") || conn?.database || undefined;

  /** 渲染单个连接节点；compact=true 时只渲染库列表（连接已在左栏选中，不再重复一层） */
  const renderConn = (c: ConnConfig, depth: number, compact = false) => {
    const isCurrent = c.id === connId;
    const connOpen = expandedConn[c.id] ?? isCurrent;
    const meta = TYPE_ICON[c.type] ?? { icon: ServerIcon, className: "text-content-muted" };
    const ConnIcon = meta.icon;
    return (
      <div key={c.id}>
        {!compact && (
        <button
          type="button"
          onClick={() => {
            if (!isCurrent) {
              const route = CONN_ROUTE[c.category || c.type] ?? "connections";
              navigate(`/${route}/${c.id}`);
            } else {
              setExpandedConn((s) => ({ ...s, [c.id]: !connOpen }));
            }
          }}
          className={`flex w-full cursor-pointer items-center gap-1.5 rounded-md py-1.5 pr-2 text-sm transition-colors hover:bg-surface-raised ${
            isCurrent ? "font-medium text-content" : "text-content-secondary"
          }`}
          style={{ paddingLeft: depth * 12 + 8 }}
          title={`${TYPE_LABEL[c.type] ?? c.type} · ${c.host}:${c.port}`}
        >
          {connOpen ? (
            <ChevronDown className="h-3.5 w-3.5 shrink-0 text-content-muted" />
          ) : (
            <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-muted" />
          )}
          <ConnIcon className={`h-4 w-4 shrink-0 ${meta.className}`} />
          <span className="truncate">{c.name}</span>
          {!isCurrent && (
            <span className="ml-auto shrink-0 font-mono text-[10px] text-content-faint">
              {c.host}
            </span>
          )}
        </button>
        )}

        {/* compact 模式直接展开当前连接的库列表 */}
        {(compact || (connOpen && isCurrent)) && (
          <div className="ml-3 border-l border-line-subtle pl-2">
            {dbList.length === 0 && (
              <p className="px-2 py-3 text-center text-xs text-content-faint">暂无数据库</p>
            )}
            {dbList.map((db) => {
              const open = !!expandedDb[db];
              const st = dbState[db];
              return (
                <div key={db} onContextMenu={(e) => e.stopPropagation()}>
                  <Dropdown trigger={["contextMenu"]} menu={dbMenu(db)}>
                    <button
                      type="button"
                      onClick={() => toggleDb(db)}
                      className={`flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1.5 text-sm transition-colors hover:bg-surface-raised ${
                        activeDb === db
                          ? "bg-primary-subtle font-medium text-primary"
                          : "text-content"
                      }`}
                    >
                      {open ? (
                        <ChevronDown className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                      ) : (
                        <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                      )}
                      <Database className="h-4 w-4 shrink-0 text-primary-light" />
                      <span className="truncate">{db}</span>
                      {st?.loaded && (
                        <span className="ml-auto shrink-0 font-mono text-xs text-content-faint">
                          {st.tables.length}
                        </span>
                      )}
                    </button>
                  </Dropdown>

                  {open && (
                    <div className="ml-3 border-l border-line-subtle pl-2">
                      {(!st || st.loading) && (
                        <p className="px-2 py-1.5 text-xs text-content-faint">加载中…</p>
                      )}

                      {st?.loaded &&
                        ((st.schemas?.length ?? 0) > 0 ? (
                          // 库 → 模式（可展开）→ 表/视图/实体化视图/函数
                          st.schemas.map((sch) => {
                            const key = `${db}.${sch}`;
                            const sopen = !!expandedSchema[key] || st.schemas.length === 1;
                            const cnt = st.tables.filter(
                              (t) => (t.schema || db) === sch
                            ).length;
                            return (
                              <div key={sch} onContextMenu={(e) => e.stopPropagation()}>
                                <Dropdown trigger={["contextMenu"]} menu={schemaMenu(db, sch)}>
                                  <button
                                    type="button"
                                    onClick={() => {
                                      // 只有一个模式时不允许折叠
                                      if (st.schemas.length === 1) return;
                                      setExpandedSchema((m) => ({ ...m, [key]: !m[key] }));
                                    }}
                                    className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1.5 text-sm text-content transition-colors hover:bg-surface-raised"
                                    title={`模式 ${sch}`}
                                  >
                                    {sopen ? (
                                      <ChevronDown className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                                    ) : (
                                      <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                                    )}
                                    <Layers className="h-4 w-4 shrink-0 text-primary-light" />
                                    <span className="truncate">{sch}</span>
                                    <span className="ml-auto shrink-0 font-mono text-xs text-content-faint">
                                      {cnt}
                                    </span>
                                  </button>
                                </Dropdown>
                                {sopen && (
                                  <div className="ml-3 border-l border-line-subtle pl-2">
                                    {renderObjectGroups(db, st, sch)}
                                  </div>
                                )}
                              </div>
                            );
                          })
                        ) : (
                          // MySQL 等无模式概念：对象直接挂在库下
                          renderObjectGroups(db, st)
                        ))}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>
    );
  };

  /** 递归渲染分组（用户配置的分组树） */
  const renderGroups = (parentId: string, depth: number): React.ReactNode => {
    const subs = groups.filter((g) => (g.parentId ?? "") === parentId);
    return subs.map((g) => {
      const list = connections.filter((c) => c.groupId === g.id);
      return (
        <div key={g.id}>
          <div
            className="flex items-center gap-1 py-1 pr-2 text-[11px] font-semibold uppercase tracking-wider text-content-faint"
            style={{ paddingLeft: depth * 12 + 8 }}
          >
            <Folder className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">{g.name}</span>
            <span className="ml-auto shrink-0 font-mono">{list.length}</span>
          </div>
          {list.map((c) => renderConn(c, depth + 1))}
          {renderGroups(g.id, depth + 1)}
        </div>
      );
    });
  };

  // 未归入任何分组的连接（容错）
  const ungrouped = connections.filter(
    (c) => !c.groupId || c.groupId === "default" || !groups.some((g) => g.id === c.groupId)
  );

  return (
    <div className="flex h-full flex-col">
      {/* 不再单占一行标题：库内的表数每个库行右侧都有，库总数在概览页的统计卡里，
          这一行只是把树往下推了 33px，还和右侧导航行错位。 */}
      <div className="flex-1 overflow-auto py-1">
        {/* 只渲染当前连接的库/模式/对象：连接层归左栏，避免两列都列一遍连接 */}
        {conn ? (
          renderConn(conn, 0, true)
        ) : (
          <p className="px-2 py-4 text-center text-xs text-content-faint">请选择一个连接</p>
        )}
      </div>

      {/* 通用信息弹窗：库属性 / 模式统计 / 索引使用情况 */}
      <Modal
        open={infoState.open}
        title={infoState.title}
        onCancel={() => setInfoState({ open: false, title: "", loading: false, rows: [] })}
        footer={null}
        width={520}
        destroyOnHidden
      >
        <div className="divide-y divide-line-subtle pt-1">
          {infoState.rows.map((r, i) => (
            <div key={`${r.label}-${i}`} className="flex items-start gap-3 py-2 text-sm">
              <span className="w-20 shrink-0 text-content-faint">{r.label}</span>
              <span className="min-w-0 flex-1 break-all font-mono text-xs text-content">
                {r.value}
              </span>
            </div>
          ))}
          {infoState.loading && (
            <div className="py-2 text-xs text-content-faint">正在读取…</div>
          )}
        </div>
      </Modal>

      {/* 通用输入弹窗：新建模式 / 重命名模式 / 授权 / 危险操作的手输确认 */}
      <Modal
        open={promptState.open}
        title={promptState.title}
        okText={promptState.okText}
        okButtonProps={promptState.danger ? { danger: true } : undefined}
        onCancel={() =>
          setPromptState((s) => ({ ...s, open: false }))
        }
        onOk={() => {
          const v = promptState.value;
          setPromptState((s) => ({ ...s, open: false }));
          void promptState.onSubmit(v);
        }}
        destroyOnHidden
      >
        <div className="space-y-2 pt-1">
          <label className="block text-sm text-content-secondary">{promptState.label}</label>
          <Input
            value={promptState.value}
            onChange={(e) => setPromptState((s) => ({ ...s, value: e.target.value }))}
            onPressEnter={() => {
              const v = promptState.value;
              setPromptState((s) => ({ ...s, open: false }));
              void promptState.onSubmit(v);
            }}
            autoFocus
          />
          {promptState.hint && (
            <p className={`text-xs ${promptState.danger ? "text-danger" : "text-content-faint"}`}>
              {promptState.hint}
            </p>
          )}
        </div>
      </Modal>

      {/* 表级弹窗（建表语句 / 重命名 / 复制表 / UPDATE 模板 / 索引统计）来自 useTableActions */}
      {tableModals}
    </div>
  );
}

function Group({
  label,
  count,
  icon,
  children,
}: {
  label: string;
  count: number;
  icon: React.ReactNode;
  children: React.ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <div className="mb-1">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1 text-sm text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
      >
        {open ? (
          <ChevronDown className="h-3.5 w-3.5 shrink-0 text-content-muted" />
        ) : (
          <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-muted" />
        )}
        {icon}
        <span className="truncate">{label}</span>
        <span className="ml-auto shrink-0 font-mono text-xs text-content-faint">{count}</span>
      </button>
      {open && <div className="ml-3 border-l border-line-subtle pl-2">{children}</div>}
    </div>
  );
}
