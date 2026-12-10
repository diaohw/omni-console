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
  CopyPlus,
  Eraser,
  Trash2,
  Play,
  ClipboardPaste,
  Trash,
  Folder,
  Database as DbIcon,
  Server as ServerIcon,
  Leaf,
  Search as SearchIcon,
  MessageSquare,
  FolderTree,
  Terminal,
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
  renameTable,
  duplicateTable,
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

  const [ddlState, setDdlState] = useState<{ open: boolean; title: string; content: string }>({
    open: false,
    title: "",
    content: "",
  });
  const [renameState, setRenameState] = useState<{
    open: boolean;
    schema: string;
    table: string;
    newName: string;
  }>({ open: false, schema: "", table: "", newName: "" });
  const [copyState, setCopyState] = useState<{
    open: boolean;
    schema: string;
    table: string;
    newName: string;
  }>({ open: false, schema: "", table: "", newName: "" });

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
                                    <Dropdown
                                      trigger={["contextMenu"]}
                                      menu={tableMenu(t.schema || db, t.name)}
                                    >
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
                                    </Dropdown>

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

  const showDDL = async (schema: string, table: string) => {
    try {
      const ddl = await tableDDL(connId, schema, table);
      setDdlState({ open: true, title: `${schema}.${table}`, content: ddl });
    } catch {
      message.error("获取建表语句失败");
    }
  };

  /** 查询前 100 行并生成 INSERT 语句复制到剪贴板 */
  const copyInsert = async (schema: string, table: string) => {
    try {
      const res = await queryDatabase(
        connId,
        `SELECT * FROM ${qualified(schema, table)} LIMIT 100`
      );
      if (!res.rows.length) {
        message.warning("该表暂无数据");
        return;
      }
      const cols = res.columns.map((c) => qi(c.name)).join(", ");
      const quote = (v: unknown): string => {
        if (v === null || v === undefined) return "NULL";
        if (typeof v === "number" || typeof v === "bigint") return String(v);
        if (typeof v === "boolean") return v ? "1" : "0";
        return `'${String(v).replace(/'/g, "''")}'`;
      };
      const values = res.rows.map((row) => `(${row.map(quote).join(", ")})`).join(",\n");
      const sql = `INSERT INTO ${qualified(schema, table)} (${cols}) VALUES\n${values};`;
      await navigator.clipboard.writeText(sql);
      message.success(`已复制 ${res.rows.length} 行 INSERT 语句`);
    } catch {
      message.error("生成 INSERT 语句失败");
    }
  };

  const confirmClear = (schema: string, table: string) => {
    modal.confirm({
      title: `清空表「${table}」`,
      content: "将删除所有数据行（保留表结构、自增计数器与触发器，事务内可回滚）。",
      okText: "清空",
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          const res = await execDatabase(connId, `DELETE FROM ${qualified(schema, table)}`);
          message.success(`已清空 ${res.affected} 行`);
          void reloadDb(localStorage.getItem("omni.currentDb") || schema);
        } catch {
          message.error("清空失败");
        }
      },
    });
  };

  const confirmTruncate = (schema: string, table: string) => {
    modal.confirm({
      title: `截断表「${table}」`,
      content: "将清空所有数据并重置自增，此操作不可恢复。",
      okText: "截断",
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await execDatabase(connId, `TRUNCATE TABLE ${qualified(schema, table)}`);
          message.success("已截断");
          void reloadDb(localStorage.getItem("omni.currentDb") || schema);
        } catch {
          message.error("截断失败");
        }
      },
    });
  };

  const confirmDrop = (schema: string, table: string) => {
    modal.confirm({
      title: `删除表「${table}」`,
      content: "表结构和数据都将被删除，此操作不可恢复。",
      okText: "删除",
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await execDatabase(connId, `DROP TABLE ${qualified(schema, table)}`);
          message.success("已删除");
          void reloadDb(localStorage.getItem("omni.currentDb") || schema);
        } catch {
          message.error("删除失败");
        }
      },
    });
  };

  const doRename = async () => {
    const name = renameState.newName.trim();
    if (!name || name === renameState.table) {
      setRenameState({ open: false, schema: "", table: "", newName: "" });
      return;
    }
    const { schema, table } = renameState;
    try {
      await renameTable(connId, { schema, table, newName: name }, localStorage.getItem("omni.currentDb") || undefined);
      message.success("已重命名");
      setRenameState({ open: false, schema: "", table: "", newName: "" });
      void reloadDb(localStorage.getItem("omni.currentDb") || schema);
    } catch {
      message.error("重命名失败");
    }
  };

  const doDuplicate = async () => {
    const name = copyState.newName.trim();
    if (!name) {
      message.warning("请输入新表名");
      return;
    }
    const { schema, table } = copyState;
    try {
      // 结构与数据都由后端按方言生成（MySQL: CREATE TABLE ... LIKE）
      await duplicateTable(
        connId,
        { schema, table, newName: name, withData: true },
        localStorage.getItem("omni.currentDb") || undefined
      );
      if (false) {
        await execDatabase(
          connId,
          `CREATE TABLE ${qualified(schema, name)} LIKE ${qualified(schema, table)}`
        );
        await execDatabase(
          connId,
          `INSERT INTO ${qualified(schema, name)} SELECT * FROM ${qualified(schema, table)}`
        );
      } else {
        await execDatabase(
          connId,
          `CREATE TABLE ${qualified(schema, name)} AS SELECT * FROM ${qualified(schema, table)}`
        );
      }
      message.success("已复制表");
      setCopyState({ open: false, schema: "", table: "", newName: "" });
      void reloadDb(localStorage.getItem("omni.currentDb") || schema);
    } catch {
      message.error("复制表失败");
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

  /** 表右键菜单 */
  const tableMenu = (schema: string, table: string): MenuProps => ({
    items: [
      { key: "open", label: "浏览数据", icon: <Play className="h-3.5 w-3.5" /> },
      { key: "design", label: "设计表", icon: <Pencil className="h-3.5 w-3.5" /> },
      { key: "ddl", label: "查看建表语句", icon: <FileCode className="h-3.5 w-3.5" /> },
      { type: "divider" as const },
      { key: "copyName", label: "复制表名", icon: <Copy className="h-3.5 w-3.5" /> },
      { key: "copySelect", label: "复制为 SELECT", icon: <Copy className="h-3.5 w-3.5" /> },
      {
        key: "copyInsert",
        label: "复制为 INSERT",
        icon: <ClipboardPaste className="h-3.5 w-3.5" />,
      },
      { type: "divider" as const },
      { key: "rename", label: "重命名表", icon: <Pencil className="h-3.5 w-3.5" /> },
      { key: "duplicate", label: "复制表", icon: <CopyPlus className="h-3.5 w-3.5" /> },
      { type: "divider" as const },
      { key: "clear", label: "清空表", danger: true, icon: <Trash className="h-3.5 w-3.5" /> },
      { key: "truncate", label: "截断表", danger: true, icon: <Eraser className="h-3.5 w-3.5" /> },
      { key: "drop", label: "删除表", danger: true, icon: <Trash2 className="h-3.5 w-3.5" /> },
    ],
    onClick: ({ key, domEvent }) => {
      domEvent.stopPropagation();
      if (key === "open") onSelectTable?.(schema, table);
      else if (key === "design") onDesignTable?.(schema, table);
      else if (key === "ddl") void showDDL(schema, table);
      else if (key === "copyName") void copyText(table);
      else if (key === "copySelect")
        void copyText(`SELECT * FROM ${qualified(schema, table)} LIMIT 100;`);
      else if (key === "copyInsert") void copyInsert(schema, table);
      else if (key === "rename")
        setRenameState({ open: true, schema, table, newName: table });
      else if (key === "duplicate")
        setCopyState({ open: true, schema, table, newName: `${table}_copy` });
      else if (key === "clear") confirmClear(schema, table);
      else if (key === "truncate") confirmTruncate(schema, table);
      else if (key === "drop") confirmDrop(schema, table);
    },
  });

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
                <div key={db}>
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
                              <div key={sch}>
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
      <div className="flex items-center gap-2 border-b border-line px-2 py-1.5">
        <span className="text-xs font-semibold uppercase tracking-wider text-content-muted">
          数据库
        </span>
        <span className="ml-auto font-mono text-[11px] text-content-faint">
          {dbList.length} 个库
        </span>
      </div>

      <div className="flex-1 overflow-auto py-1">
        {/* 只渲染当前连接的库/模式/对象：连接层归左栏，避免两列都列一遍连接 */}
        {conn ? (
          renderConn(conn, 0, true)
        ) : (
          <p className="px-2 py-4 text-center text-xs text-content-faint">请选择一个连接</p>
        )}
      </div>

      {/* 建表语句 */}
      <Modal
        open={ddlState.open}
        title={`建表语句 · ${ddlState.title}`}
        onCancel={() => setDdlState({ open: false, title: "", content: "" })}
        footer={null}
        width={720}
        destroyOnHidden
      >
        <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap rounded-lg border border-line bg-surface p-3 font-mono text-xs text-content">
          {ddlState.content}
        </pre>
      </Modal>

      {/* 重命名表 */}
      <Modal
        open={renameState.open}
        title={`重命名表「${renameState.table}」`}
        onCancel={() => setRenameState({ open: false, schema: "", table: "", newName: "" })}
        onOk={doRename}
        okText="重命名"
        destroyOnHidden
      >
        <div className="space-y-3 pt-2">
          <label className="block text-sm text-content-secondary">新表名</label>
          <Input
            value={renameState.newName}
            onChange={(e) => setRenameState((s) => ({ ...s, newName: e.target.value }))}
            onPressEnter={doRename}
          />
        </div>
      </Modal>

      {/* 复制表 */}
      <Modal
        open={copyState.open}
        title={`复制表「${copyState.table}」`}
        onCancel={() => setCopyState({ open: false, schema: "", table: "", newName: "" })}
        onOk={doDuplicate}
        okText="复制"
        destroyOnHidden
      >
        <div className="space-y-3 pt-2">
          <label className="block text-sm text-content-secondary">新表名</label>
          <Input
            value={copyState.newName}
            onChange={(e) => setCopyState((s) => ({ ...s, newName: e.target.value }))}
            onPressEnter={doDuplicate}
          />
          <p className="text-xs text-content-faint">
            {isMySQL
              ? "将复制表结构与数据（索引、外键等随 LIKE 一同复制）"
              : "将复制表结构与数据（不含索引与约束）"}
          </p>
        </div>
      </Modal>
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
