import { useEffect, useMemo, useState } from "react";
import {
  Alert,
  App,
  Button,
  Checkbox,
  Input,
  InputNumber,
  Modal,
  Select,
  Spin,
  Table,
  Tabs,
  Tag,
  Tooltip,
} from "antd";
import { ArrowLeftRight, GitCompare, Play, ScanEye } from "lucide-react";
import { listConnections } from "../../api/connections";
import {
  dataCompare,
  dataCompareApply,
  listTables,
  schemaCompare,
  schemaCompareApply,
  type CompareSide,
  type DataApplyResult,
  type DataCompareResult,
  type DataCompareRow,
  type SchemaApplyResult,
  type SchemaCompareResult,
  type SchemaObjectDiff,
} from "../../api/database";
import type { ConnConfig } from "../../types";

interface Props {
  open: boolean;
  onClose: () => void;
  connId: string;
  conn?: ConnConfig;
  database?: string;
  schema?: string;
  source?: { schema: string; table: string };
  onChanged?: () => void;
}

interface SideState {
  connId: string;
  database: string;
  schema: string;
  table: string;
}

interface SchemaCompareReq {
  source: CompareSide;
  target: CompareSide;
  table?: string;
  dropExtra: boolean;
}

interface DataCompareReq {
  source: CompareSide;
  target: CompareSide;
  keyColumns?: string[];
  maxRows?: number;
}

const DB_TYPES = new Set(["mysql", "postgresql", "dm", "clickhouse"]);

const KIND_LABELS: Record<string, string> = {
  table: "表",
  view: "视图",
  routine: "例程",
  trigger: "触发器",
  sequence: "序列",
};

const ACTION_META: Record<string, { label: string; color: string }> = {
  add: { label: "新增", color: "green" },
  modify: { label: "修改", color: "orange" },
  drop: { label: "删除", color: "red" },
};

const ROW_ACTION_META: Record<string, { label: string; color: string }> = {
  insert: { label: "新增", color: "green" },
  update: { label: "更新", color: "orange" },
  delete: { label: "删除", color: "red" },
};

function isFlatDb(c?: ConnConfig) {
  return c?.type === "mysql" || c?.type === "clickhouse";
}

function splitList(s: string): string[] {
  return s
    .split(/[,\n]/)
    .map((x) => x.trim())
    .filter(Boolean);
}

function keyText(key: Record<string, unknown> | undefined) {
  if (!key) return "—";
  return Object.entries(key)
    .map(([k, v]) => `${k}=${v === null || v === undefined ? "NULL" : typeof v === "object" ? JSON.stringify(v) : String(v)}`)
    .join(", ");
}

/**
 * A7：跨连接 / 跨方言结构对比与数据差异同步。
 * - 结构对比：全对象（表/视图/例程/触发器/序列）差异、列重命名候选、依赖/影响、部署与回滚脚本、不可回滚审阅。
 * - 数据对比：按键比较行差异，可勾选差异行生成 INSERT/UPDATE/DELETE SQL，事务型目标单事务应用。
 */
export default function SyncPanel({ open, onClose, connId, conn, database, schema, source, onChanged }: Props) {
  const { message } = App.useApp();
  const [tab, setTab] = useState("structure");
  const [connections, setConnections] = useState<ConnConfig[]>([]);

  const [src, setSrc] = useState<SideState>({ connId, database: "", schema: "", table: "" });
  const [dst, setDst] = useState<SideState>({ connId, database: "", schema: "", table: "" });
  const [srcTables, setSrcTables] = useState<string[]>([]);
  const [dstTables, setDstTables] = useState<string[]>([]);
  const [srcTablesLoading, setSrcTablesLoading] = useState(false);
  const [dstTablesLoading, setDstTablesLoading] = useState(false);

  const [tableFilter, setTableFilter] = useState("");
  const [dropExtra, setDropExtra] = useState(true);
  const [schemaLoading, setSchemaLoading] = useState(false);
  const [cmp, setCmp] = useState<SchemaCompareResult | null>(null);
  const [schemaReq, setSchemaReq] = useState<SchemaCompareReq | null>(null);
  const [selectedKey, setSelectedKey] = useState("");
  const [applyingSchema, setApplyingSchema] = useState(false);
  const [schemaApplyRes, setSchemaApplyRes] = useState<SchemaApplyResult | null>(null);

  const [keyColumnsText, setKeyColumnsText] = useState("");
  const [maxRows, setMaxRows] = useState(500);
  const [dataLoading, setDataLoading] = useState(false);
  const [dataRes, setDataRes] = useState<DataCompareResult | null>(null);
  const [dataReq, setDataReq] = useState<DataCompareReq | null>(null);
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);
  const [applyingData, setApplyingData] = useState(false);
  const [dataApplyRes, setDataApplyRes] = useState<DataApplyResult | null>(null);

  const knownConns = useMemo(() => {
    const map = new Map<string, ConnConfig>();
    for (const c of connections) map.set(c.id, c);
    if (conn) map.set(conn.id, conn);
    return Array.from(map.values()).filter(
      (c) => c.category === "database" || DB_TYPES.has(c.type)
    );
  }, [connections, conn]);

  // 打开时初始化源/目标与连接列表
  useEffect(() => {
    if (!open) return;
    const initDb = database ?? conn?.database ?? "";
    const initSchema = schema ?? "";
    const initSrc: SideState = {
      connId,
      database: initDb,
      schema: initSchema,
      table: source?.table ?? "",
    };
    const initDst: SideState = {
      connId,
      database: initDb,
      schema: initSchema,
      table: "",
    };
    setSrc(initSrc);
    setDst(initDst);
    setTableFilter(source?.table ?? "");
    setDropExtra(true);
    setCmp(null);
    setSchemaReq(null);
    setSelectedKey("");
    setSchemaApplyRes(null);
    setDataRes(null);
    setDataReq(null);
    setSelectedKeys([]);
    setDataApplyRes(null);
    setKeyColumnsText("");
    setMaxRows(500);
    setTab(source?.table ? "data" : "structure");
    void listConnections()
      .then((all) => setConnections(all))
      .catch(() => setConnections([]));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  // 分别加载两侧可选表（输入库/模式后 350ms 防抖）
  const loadSideTables = (side: SideState, setter: (v: string[]) => void, setLoad: (v: boolean) => void, alive: () => boolean) => {
    if (!side.connId) {
      setter([]);
      return;
    }
    const c = knownConns.find((x) => x.id === side.connId);
    const flat = isFlatDb(c);
    const effSchema = flat ? side.database.trim() || undefined : side.schema.trim() || undefined;
    setLoad(true);
    void listTables(side.connId, effSchema, side.database.trim() || undefined)
      .then((list) => {
        if (alive()) setter(list.map((t) => t.name));
      })
      .catch(() => {
        if (alive()) setter([]);
      })
      .finally(() => {
        if (alive()) setLoad(false);
      });
  };

  useEffect(
    () => {
      if (!open) return;
      let on = true;
      const timer = window.setTimeout(() => {
        loadSideTables(src, setSrcTables, setSrcTablesLoading, () => on);
      }, 350);
      return () => {
        on = false;
        window.clearTimeout(timer);
      };
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [open, src.connId, src.database, src.schema, knownConns]
  );

  useEffect(
    () => {
      if (!open) return;
      let on = true;
      const timer = window.setTimeout(() => {
        loadSideTables(dst, setDstTables, setDstTablesLoading, () => on);
      }, 350);
      return () => {
        on = false;
        window.clearTimeout(timer);
      };
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [open, dst.connId, dst.database, dst.schema, knownConns]
  );

  const payloadOf = (side: SideState, withTable: boolean): CompareSide => {
    const c = knownConns.find((x) => x.id === side.connId);
    const flat = isFlatDb(c);
    return {
      connId: side.connId,
      database: side.database.trim(),
      schema: flat ? "" : side.schema.trim(),
      table: withTable ? side.table.trim() : "",
    };
  };

  const setSide = (which: "src" | "dst", patch: Partial<SideState>) => {
    const setter = which === "src" ? setSrc : setDst;
    setter((s) => ({ ...s, ...patch }));
  };

  const changeConnection = (which: "src" | "dst", nextId: string) => {
    const c = knownConns.find((x) => x.id === nextId);
    setSide(which, {
      connId: nextId,
      database: c?.database ?? "",
      schema: "",
      table: "",
    });
  };

  const swapSides = () => {
    setSrc(dst);
    setDst(src);
    setCmp(null);
    setSchemaReq(null);
    setSelectedKey("");
    setSchemaApplyRes(null);
    setDataRes(null);
    setDataReq(null);
    setSelectedKeys([]);
    setDataApplyRes(null);
  };

  const runSchemaCompare = async (req: SchemaCompareReq) => {
    if (!req.source.connId || !req.target.connId) {
      message.warning("请选择源连接和目标连接");
      return;
    }
    setSchemaLoading(true);
    setSchemaApplyRes(null);
    try {
      const res = await schemaCompare(connId, req);
      setCmp(res);
      setSchemaReq(req);
      setSelectedKey(res.objects[0]?.key ?? "");
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "结构对比失败");
      setCmp(null);
    } finally {
      setSchemaLoading(false);
    }
  };

  const onCompareSchema = () => {
    const req: SchemaCompareReq = {
      source: payloadOf(src, false),
      target: payloadOf(dst, false),
      table: tableFilter.trim(),
      dropExtra,
    };
    void runSchemaCompare(req);
  };

  const onApplySchema = async () => {
    if (!schemaReq || !cmp) return;
    setApplyingSchema(true);
    setSchemaApplyRes(null);
    try {
      const res = await schemaCompareApply(connId, schemaReq);
      setSchemaApplyRes(res);
      if (res.success) {
        message.success(`结构部署完成：执行 ${res.applied}/${res.total} 条语句`);
        onChanged?.();
        void runSchemaCompare(schemaReq);
      } else {
        message.error(res.error ?? "结构部署失败");
      }
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "结构部署失败");
    } finally {
      setApplyingSchema(false);
    }
  };

  const runDataCompare = async (req: DataCompareReq, preserveApply = false) => {
    if (!req.source.table || !req.target.table) {
      message.warning("请选择源表和目标表");
      return;
    }
    setDataLoading(true);
    if (!preserveApply) setDataApplyRes(null);
    try {
      const res = await dataCompare(connId, req);
      setDataRes(res);
      setDataReq(req);
      setSelectedKeys(res.rows.map((r) => r.keyId));
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "数据对比失败");
      setDataRes(null);
    } finally {
      setDataLoading(false);
    }
  };

  const onCompareData = () => {
    const req: DataCompareReq = {
      source: payloadOf(src, true),
      target: payloadOf(dst, true),
      keyColumns: splitList(keyColumnsText),
      maxRows: Number(maxRows) || 500,
    };
    void runDataCompare(req);
  };

  const onApplyData = async () => {
    if (!dataReq || !dataRes) return;
    if (selectedKeys.length === 0) {
      message.warning("请至少勾选一条差异");
      return;
    }
    setApplyingData(true);
    setDataApplyRes(null);
    try {
      const res = await dataCompareApply(connId, { ...dataReq, keys: selectedKeys });
      setDataApplyRes(res.apply);
      if (res.apply.success) {
        message.success(`数据同步完成：执行 ${res.apply.applied}/${res.apply.total} 条语句`);
        onChanged?.();
        void runDataCompare(dataReq, true);
      } else {
        message.error(
          res.apply.rolledBack
            ? "同步失败，事务已回滚"
            : `同步完成但有 ${res.apply.failed} 条语句失败`
        );
      }
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "数据同步失败");
    } finally {
      setApplyingData(false);
    }
  };

  const renderSide = (which: "src" | "dst", withTable: boolean) => {
    const side = which === "src" ? src : dst;
    const cfg = knownConns.find((c) => c.id === side.connId);
    const flat = isFlatDb(cfg);
    const tables = which === "src" ? srcTables : dstTables;
    const tablesLoading = which === "src" ? srcTablesLoading : dstTablesLoading;
    const tableValue = side.table && tables.includes(side.table) ? side.table : side.table || undefined;
    return (
      <div className="min-w-0 flex-1 rounded-lg border border-line bg-surface px-3 py-2">
        <div className="mb-1.5 flex items-center gap-2 text-[11px] text-content-faint">
          <span className={which === "src" ? "text-primary" : "text-orange-500"}>
            {which === "src" ? "源（基准）" : "目标（变更将写入）"}
          </span>
          {cfg && (
            <Tag className="!mr-0" color={which === "src" ? "blue" : "orange"}>
              {cfg.type}
            </Tag>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Select
            size="small"
            className="w-44"
            showSearch
            optionFilterProp="label"
            placeholder="选择连接"
            value={side.connId || undefined}
            options={knownConns.map((c) => ({ value: c.id, label: `${c.name}（${c.type}）` }))}
            onChange={(v) => changeConnection(which, v)}
          />
          <Input
            size="small"
            className="w-32"
            value={side.database}
            placeholder={flat ? "数据库" : "数据库（可跨库）"}
            onChange={(e) => setSide(which, { database: e.target.value, table: "" })}
          />
          {!flat && (
            <Input
              size="small"
              className="w-32"
              value={side.schema}
              placeholder="模式 / Schema"
              onChange={(e) => setSide(which, { schema: e.target.value, table: "" })}
            />
          )}
          {withTable && (
            <Select
              size="small"
              className="w-48"
              showSearch
              optionFilterProp="label"
              loading={tablesLoading}
              placeholder="选择表"
              allowClear
              value={tableValue}
              options={tables.map((t) => ({ value: t, label: t }))}
              onChange={(v) => setSide(which, { table: v ?? "" })}
            />
          )}
        </div>
      </div>
    );
  };

  const renderSideRow = (withTable: boolean) => (
    <div className="flex flex-wrap items-stretch gap-2">
      {renderSide("src", withTable)}
      <div className="flex items-center">
        <Tooltip title="交换源与目标">
          <Button size="small" type="text" icon={<ArrowLeftRight className="h-3.5 w-3.5" />} onClick={swapSides} />
        </Tooltip>
      </div>
      {renderSide("dst", withTable)}
    </div>
  );

  const selectedObj: SchemaObjectDiff | undefined = cmp?.objects.find((o) => o.key === selectedKey);

  const schemaColumns = [
    {
      title: "类型",
      dataIndex: "kind",
      width: 68,
      render: (v: string) => <Tag>{KIND_LABELS[v] ?? v}</Tag>,
    },
    {
      title: "对象",
      dataIndex: "name",
      ellipsis: true,
      render: (v: string, r: SchemaObjectDiff) => (
        <span className="font-mono text-[11px]" title={r.detail || v}>
          {v}
        </span>
      ),
    },
    {
      title: "变更",
      dataIndex: "action",
      width: 64,
      render: (v: string) => {
        const meta = ACTION_META[v] ?? { label: v, color: "default" };
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      title: "兼容",
      dataIndex: "compatible",
      width: 64,
      render: (v: boolean) =>
        v ? <Tag color="green">可部署</Tag> : <Tag color="red">不兼容</Tag>,
    },
  ];

  const structureTab = (
    <div className="space-y-3">
      {renderSideRow(false)}
      <div className="flex flex-wrap items-center gap-3 text-xs">
        <span className="flex items-center gap-1.5 text-content-faint">
          仅对比指定表/视图
          <Input
            size="small"
            className="w-52"
            value={tableFilter}
            placeholder="留空 = 对比整个模式全部对象"
            onChange={(e) => setTableFilter(e.target.value)}
          />
        </span>
        <Checkbox checked={dropExtra} onChange={(e) => setDropExtra(e.target.checked)}>
          生成删除目标多余对象的 SQL
        </Checkbox>
        <Button
          size="small"
          type="primary"
          icon={<ScanEye className="h-3.5 w-3.5" />}
          loading={schemaLoading}
          onClick={onCompareSchema}
        >
          开始结构对比
        </Button>
        <span className="ml-auto text-[11px] text-content-faint">
          跨方言对比会做类型映射；无法映射的对象会标记为不兼容，不参与部署
        </span>
      </div>

      {schemaLoading && (
        <div className="flex items-center justify-center gap-2 py-10 text-sm text-content-secondary">
          <Spin size="small" />
          正在采集两侧结构快照并生成部署/回滚脚本…
        </div>
      )}

      {!schemaLoading && cmp && (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <span className="text-content-secondary">
              {cmp.source.connName} / {cmp.source.database || "默认库"} / {cmp.source.schema || "默认模式"}
              <span className="mx-1 text-content-faint">→</span>
              {cmp.target.connName} / {cmp.target.database || "默认库"} / {cmp.target.schema || "默认模式"}
            </span>
            <Tag>共 {cmp.summary.total}</Tag>
            {cmp.summary.added > 0 && <Tag color="green">新增 {cmp.summary.added}</Tag>}
            {cmp.summary.modified > 0 && <Tag color="orange">修改 {cmp.summary.modified}</Tag>}
            {cmp.summary.dropped > 0 && <Tag color="red">删除 {cmp.summary.dropped}</Tag>}
            {cmp.summary.renameCandidates > 0 && (
              <Tag color="cyan">重命名候选 {cmp.summary.renameCandidates}</Tag>
            )}
            {cmp.summary.incompatible > 0 && (
              <Tag color="red">不兼容 {cmp.summary.incompatible}</Tag>
            )}
          </div>

          {cmp.warnings.length > 0 && (
            <Alert
              type="warning"
              showIcon
              message="对比提示"
              description={
                <ul className="list-disc pl-4 text-xs">
                  {cmp.warnings.map((w, i) => (
                    <li key={i}>{w}</li>
                  ))}
                </ul>
              }
            />
          )}

          {cmp.objects.length === 0 ? (
            <Alert
              type="success"
              showIcon
              message="两侧结构一致，无需部署"
              description="未发现表、视图、例程、触发器或序列的结构差异。"
            />
          ) : (
            <>
              <div className="grid grid-cols-1 gap-3 lg:grid-cols-[340px_1fr]">
                <div className="overflow-hidden rounded-lg border border-line">
                  <Table<SchemaObjectDiff>
                    size="small"
                    rowKey="key"
                    dataSource={cmp.objects}
                    columns={schemaColumns}
                    pagination={false}
                    scroll={{ y: 320 }}
                    onRow={(r) => ({
                      onClick: () => setSelectedKey(r.key),
                      className: `cursor-pointer ${r.key === selectedKey ? "bg-primary/10" : ""}`,
                    })}
                  />
                </div>

                <div className="min-h-[260px] rounded-lg border border-line bg-surface p-3 text-xs">
                  {!selectedObj ? (
                    <div className="py-10 text-center text-content-faint">点击左侧对象查看详情</div>
                  ) : (
                    <div className="space-y-2">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Tag>{KIND_LABELS[selectedObj.kind] ?? selectedObj.kind}</Tag>
                        <span className="font-mono text-sm font-medium text-content">
                          {selectedObj.name}
                        </span>
                        <Tag color={ACTION_META[selectedObj.action]?.color ?? "default"}>
                          {ACTION_META[selectedObj.action]?.label ?? selectedObj.action}
                        </Tag>
                        {selectedObj.compatible ? (
                          <Tag color="green">可部署</Tag>
                        ) : (
                          <Tag color="red">不兼容</Tag>
                        )}
                        {selectedObj.sourceName && selectedObj.targetName && (
                          <span className="text-content-faint">
                            目标对象：{selectedObj.targetName} · 源对象：{selectedObj.sourceName}
                          </span>
                        )}
                      </div>
                      {selectedObj.detail && (
                        <div className="whitespace-pre-wrap text-content-secondary">
                          {selectedObj.detail}
                        </div>
                      )}
                      {!selectedObj.compatible && selectedObj.incompatibleReason && (
                        <Alert
                          type="error"
                          showIcon
                          message={selectedObj.incompatibleReason}
                        />
                      )}
                      {selectedObj.details.length > 0 && (
                        <ul className="list-disc space-y-0.5 pl-4 text-content-secondary">
                          {selectedObj.details.map((d, i) => (
                            <li key={i}>{d}</li>
                          ))}
                        </ul>
                      )}
                      {selectedObj.renameCandidates && selectedObj.renameCandidates.length > 0 && (
                        <div>
                          <span className="text-content-faint">重命名候选：</span>
                          {selectedObj.renameCandidates.map((n) => (
                            <Tag key={n} color="cyan">
                              {n}
                            </Tag>
                          ))}
                        </div>
                      )}
                      {selectedObj.dependencies.length > 0 && (
                        <div>
                          <div className="text-content-faint">依赖：</div>
                          <div className="font-mono text-[11px] text-content-secondary">
                            {selectedObj.dependencies.join("、")}
                          </div>
                        </div>
                      )}
                      {selectedObj.impacts.length > 0 && (
                        <div>
                          <div className="text-content-faint">影响与注意：</div>
                          <ul className="list-disc pl-4 text-orange-600">
                            {selectedObj.impacts.map((x, i) => (
                              <li key={i}>{x}</li>
                            ))}
                          </ul>
                        </div>
                      )}
                      {(selectedObj.sourceDdl || selectedObj.targetDdl) && (
                        <div className="grid grid-cols-2 gap-2">
                          <div>
                            <div className="mb-1 text-content-faint">源定义</div>
                            <pre className="max-h-36 overflow-auto rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">
                              {selectedObj.sourceDdl || "（空）"}
                            </pre>
                          </div>
                          <div>
                            <div className="mb-1 text-content-faint">目标定义</div>
                            <pre className="max-h-36 overflow-auto rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">
                              {selectedObj.targetDdl || "（空）"}
                            </pre>
                          </div>
                        </div>
                      )}
                      {selectedObj.deploySql.length > 0 && (
                        <div>
                          <div className="mb-1 text-content-faint">该对象部署 SQL</div>
                          <pre className="max-h-36 overflow-auto rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">
                            {selectedObj.deploySql.map((s) => s.replace(/;\s*$/, "") + ";").join("\n")}
                          </pre>
                        </div>
                      )}
                      {selectedObj.rollbackSql.length > 0 && (
                        <div>
                          <div className="mb-1 text-content-faint">该对象回滚 SQL</div>
                          <pre className="max-h-32 overflow-auto rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">
                            {selectedObj.rollbackSql.map((s) => s.replace(/;\s*$/, "") + ";").join("\n")}
                          </pre>
                        </div>
                      )}
                    </div>
                  )}
                </div>
              </div>

              <div className="rounded-lg border border-line bg-surface p-3 text-xs">
                <div className="mb-2 flex flex-wrap items-center gap-2">
                  <span className="text-sm font-medium text-content">部署审阅</span>
                  <Tag>
                    目标：{cmp.deployment.targetConnName} / {cmp.deployment.targetDatabase || "默认库"} /{" "}
                    {cmp.deployment.targetSchema || "默认模式"}
                  </Tag>
                  <Tag color={cmp.deployment.transactional ? "green" : "orange"}>
                    {cmp.deployment.transactional ? "支持事务回滚" : "DDL 可能隐式提交，无法整体回滚"}
                  </Tag>
                  {cmp.deployment.highRisk && <Tag color="red">高危</Tag>}
                  <Tag>{cmp.deployment.statementCount} 条语句</Tag>
                  <Button
                    size="small"
                    type="primary"
                    danger
                    icon={<Play className="h-3.5 w-3.5" />}
                    className="ml-auto"
                    loading={applyingSchema}
                    disabled={cmp.summary.incompatible > 0 || cmp.deployment.statementCount === 0}
                    onClick={() => void onApplySchema()}
                  >
                    部署到目标
                  </Button>
                </div>

                {cmp.summary.incompatible > 0 && (
                  <Alert
                    type="warning"
                    showIcon
                    className="mb-2"
                    message={`存在 ${cmp.summary.incompatible} 个不兼容对象，部署已禁用；请手工处理或调整源结构后重新对比。`}
                  />
                )}
                {cmp.deployment.warnings.length > 0 && (
                  <Alert
                    type="warning"
                    showIcon
                    className="mb-2"
                    message="部署警告"
                    description={
                      <ul className="list-disc pl-4">
                        {cmp.deployment.warnings.map((w, i) => (
                          <li key={i}>{w}</li>
                        ))}
                      </ul>
                    }
                  />
                )}
                {schemaApplyRes && (
                  <Alert
                    type={schemaApplyRes.success ? "success" : "error"}
                    showIcon
                    className="mb-2"
                    message={
                      schemaApplyRes.success
                        ? `部署成功：已执行 ${schemaApplyRes.applied}/${schemaApplyRes.total} 条语句`
                        : `部署失败（已执行 ${schemaApplyRes.applied}/${schemaApplyRes.total}）：${schemaApplyRes.error ?? "未知错误"}`
                    }
                  />
                )}

                <div className="mb-2">
                  <div className="mb-1 text-content-faint">部署 SQL（按顺序执行，首错停止）</div>
                  <pre className="max-h-48 overflow-auto rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">
                    {cmp.deployment.statements.map((s, i) => `${i + 1}. ${s.replace(/;\s*$/, "")};`).join("\n") || "（无）"}
                  </pre>
                </div>
                <details>
                  <summary className="cursor-pointer text-content-secondary">
                    回滚脚本（{cmp.deployment.rollbackStatements.length} 条）
                  </summary>
                  <pre className="mt-1 max-h-40 overflow-auto rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">
                    {cmp.deployment.rollbackStatements
                      .map((s, i) => `${i + 1}. ${s.replace(/;\s*$/, "")};`)
                      .join("\n") || "（无回滚脚本）"}
                  </pre>
                  {cmp.deployment.highRisk && (
                    <div className="mt-1 text-[11px] text-orange-600">
                      注意：删除表/列的数据无法通过结构回滚恢复；回滚脚本仅恢复结构定义。
                    </div>
                  )}
                </details>
              </div>
            </>
          )}
        </div>
      )}

      {!schemaLoading && !cmp && (
        <div className="rounded-lg border border-dashed border-line py-10 text-center text-xs text-content-faint">
          <GitCompare className="mx-auto mb-2 h-5 w-5 opacity-60" />
          选择源（基准）与目标（待变更）连接、库和模式后，点击「开始结构对比」查看全对象差异与部署审阅。
        </div>
      )}
    </div>
  );

  const dataColumns = [
    {
      title: "差异",
      dataIndex: "action",
      width: 74,
      render: (v: string) => {
        const meta = ROW_ACTION_META[v] ?? { label: v, color: "default" };
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      title: "主键 / 键值",
      key: "key",
      width: 210,
      ellipsis: true,
      render: (_: unknown, r: DataCompareRow) => (
        <span className="font-mono text-[11px]" title={keyText(r.key)}>
          {keyText(r.key)}
        </span>
      ),
    },
    {
      title: "变更列",
      dataIndex: "changed",
      width: 180,
      ellipsis: true,
      render: (v: string[]) => (v && v.length ? v.join(", ") : "—"),
    },
    {
      title: "同步 SQL",
      dataIndex: "sql",
      ellipsis: true,
      render: (v: string) => <span className="font-mono text-[11px]">{v}</span>,
    },
  ];

  const dataTab = (
    <div className="space-y-3">
      {renderSideRow(true)}
      <div className="flex flex-wrap items-center gap-3 text-xs">
        <span className="flex items-center gap-1.5 text-content-faint">
          比较键列
          <Input
            size="small"
            className="w-56"
            value={keyColumnsText}
            placeholder="留空自动使用主键；可填 a,b"
            onChange={(e) => setKeyColumnsText(e.target.value)}
          />
        </span>
        <span className="flex items-center gap-1.5 text-content-faint">
          最多读取行数
          <InputNumber
            size="small"
            min={1}
            max={5000}
            value={maxRows}
            onChange={(v) => setMaxRows(Number(v) || 500)}
            className="w-24"
          />
        </span>
        <Button
          size="small"
          type="primary"
          icon={<ScanEye className="h-3.5 w-3.5" />}
          loading={dataLoading}
          onClick={onCompareData}
        >
          开始数据对比
        </Button>
        <span className="ml-auto text-[11px] text-content-faint">
          按主键/唯一键逐行比较；同步 SQL 始终写入目标表
        </span>
      </div>

      {dataLoading && (
        <div className="flex items-center justify-center gap-2 py-10 text-sm text-content-secondary">
          <Spin size="small" />
          正在读取两侧数据并逐行比较…
        </div>
      )}

      {!dataLoading && dataRes && (
        <div className="space-y-3">
          {(dataRes.sourceTruncated || dataRes.targetTruncated) && (
            <Alert
              type="warning"
              showIcon
              message={`读取行数达到上限 ${maxRows}，${dataRes.sourceTruncated ? "源表" : ""}${
                dataRes.targetTruncated ? `${dataRes.sourceTruncated ? "和" : ""}目标表` : ""
              }数据已被截断，差异结果可能不完整`}
            />
          )}
          {dataRes.warnings && dataRes.warnings.length > 0 && (
            <Alert type="warning" showIcon message={dataRes.warnings.join("；")} />
          )}
          <div className="grid grid-cols-3 gap-2 sm:grid-cols-6">
            {[
              ["源表行数", dataRes.counts.sourceRows, ""],
              ["目标表行数", dataRes.counts.targetRows, ""],
              ["新增", dataRes.counts.insert, "text-green-600"],
              ["更新", dataRes.counts.update, "text-orange-600"],
              ["删除", dataRes.counts.delete, "text-danger"],
              ["相同", dataRes.counts.same, ""],
            ].map(([label, value, cls]) => (
              <div key={String(label)} className="rounded-lg border border-line bg-surface px-3 py-2">
                <div className="text-[11px] text-content-faint">{label}</div>
                <div className={`text-base font-semibold ${cls || "text-content"}`}>{value}</div>
              </div>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2 text-xs text-content-secondary">
            <Tag>键列：{dataRes.keyColumns.join(", ") || "（无）"}</Tag>
            <Tag>{dataRes.columns.length} 列</Tag>
            <Tag>差异 {dataRes.rows.length} 行</Tag>
            <Button
              size="small"
              type="primary"
              danger
              icon={<Play className="h-3.5 w-3.5" />}
              className="ml-auto"
              loading={applyingData}
              disabled={selectedKeys.length === 0 || dataRes.rows.length === 0}
              onClick={() => void onApplyData()}
            >
              应用所选变更（{selectedKeys.length} 条）
            </Button>
          </div>

          {dataApplyRes && (
            <Alert
              type={dataApplyRes.success ? "success" : dataApplyRes.rolledBack ? "warning" : "error"}
              showIcon
              message={
                dataApplyRes.success
                  ? `同步成功：${dataApplyRes.applied}/${dataApplyRes.total} 条语句已在${dataApplyRes.transactional ? "同一事务" : "目标端"}执行`
                  : dataApplyRes.rolledBack
                    ? `同步失败，事务已整体回滚（${dataApplyRes.applied}/${dataApplyRes.total}）`
                    : `同步结束：成功 ${dataApplyRes.applied} 条，失败 ${dataApplyRes.failed} 条（${dataApplyRes.total} 条）`
              }
              description={
                dataApplyRes.results?.some((r) => r.error) ? (
                  <pre className="max-h-32 overflow-auto font-mono text-[11px]">
                    {dataApplyRes.results
                      .filter((r) => r.error)
                      .map((r) => `#${r.index + 1} ${r.error}`)
                      .join("\n")}
                  </pre>
                ) : undefined
              }
            />
          )}

          {dataRes.rows.length === 0 ? (
            <Alert type="success" showIcon message="两表数据一致，无差异行" />
          ) : (
            <Table<DataCompareRow>
              size="small"
              rowKey="keyId"
              dataSource={dataRes.rows}
              columns={dataColumns}
              scroll={{ x: 820 }}
              rowSelection={{
                selectedRowKeys: selectedKeys,
                onChange: (keys) => setSelectedKeys(keys.map(String)),
              }}
              pagination={{ pageSize: 10, showSizeChanger: false, hideOnSinglePage: true }}
              expandable={{
                expandedRowRender: (r) => (
                  <div className="space-y-2">
                    {r.action === "update" && r.changed?.length > 0 && (
                      <table className="text-[11px]">
                        <thead>
                          <tr className="text-left text-content-faint">
                            <th className="pr-4">字段</th>
                            <th className="pr-4">源值</th>
                            <th>目标值</th>
                          </tr>
                        </thead>
                        <tbody>
                          {r.changed.map((col) => (
                            <tr key={col}>
                              <td className="pr-4 font-mono">{col}</td>
                              <td className="max-w-[320px] break-all pr-4 font-mono">
                                {JSON.stringify(r.source?.[col])}
                              </td>
                              <td className="max-w-[320px] break-all font-mono">
                                {JSON.stringify(r.target?.[col])}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    )}
                    {r.action !== "update" && (
                      <div className="grid grid-cols-2 gap-2">
                        <div>
                          <div className="mb-1 text-[11px] text-content-faint">源行</div>
                          <pre className="max-h-32 overflow-auto rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">
                            {r.source ? JSON.stringify(r.source, null, 2) : "（无）"}
                          </pre>
                        </div>
                        <div>
                          <div className="mb-1 text-[11px] text-content-faint">目标行</div>
                          <pre className="max-h-32 overflow-auto rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">
                            {r.target ? JSON.stringify(r.target, null, 2) : "（无）"}
                          </pre>
                        </div>
                      </div>
                    )}
                    <div>
                      <div className="mb-1 text-[11px] text-content-faint">同步 SQL</div>
                      <pre className="max-h-32 overflow-auto rounded border border-line bg-surface-panel p-2 font-mono text-[11px]">
                        {r.sql}
                      </pre>
                    </div>
                  </div>
                ),
              }}
            />
          )}
        </div>
      )}

      {!dataLoading && !dataRes && (
        <div className="rounded-lg border border-dashed border-line py-10 text-center text-xs text-content-faint">
          选择源表与目标表后点击「开始数据对比」，可勾选差异行后生成并应用 INSERT / UPDATE / DELETE 同步 SQL。
        </div>
      )}
    </div>
  );

  return (
    <Modal
      open={open}
      onCancel={onClose}
      footer={null}
      width={1180}
      destroyOnHidden
      title={
        <span className="flex items-center gap-2">
          <GitCompare className="h-4 w-4" />
          结构对比与数据同步
        </span>
      }
    >
      <Tabs
        activeKey={tab}
        onChange={setTab}
        items={[
          {
            key: "structure",
            label: "结构对比与部署",
            children: structureTab,
          },
          {
            key: "data",
            label: "数据差异同步",
            children: dataTab,
          },
        ]}
      />
    </Modal>
  );
}