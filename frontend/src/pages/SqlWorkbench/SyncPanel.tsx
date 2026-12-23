import { useCallback, useEffect, useState } from "react";
import { App, Button, Checkbox, Input, Modal, Select, Table, Tabs, Tag } from "antd";
import { ArrowLeftRight, GitCompare, Play, ScanEye } from "lucide-react";
import {
  alterTable,
  compareTables,
  listTables,
  syncTableData,
  type CompareResult,
  type DiffItem,
  type SyncDataResult,
} from "../../api/database";
import type { ConnConfig } from "../../types";

interface Props {
  connId: string;
  conn?: ConnConfig;
  open: boolean;
  onClose: () => void;
  /** 当前库（MySQL 用作 schema） */
  database?: string;
  /** 当前模式（PG/达梦） */
  schema?: string;
  /** 从表右键进入时的默认源表 */
  source?: { schema: string; table: string };
  /** 结构变更后刷新 */
  onChanged?: () => void;
}

const ACTION_COLOR: Record<string, string> = {
  add: "green",
  modify: "orange",
  drop: "red",
};
const KIND_LABEL: Record<string, string> = {
  column: "字段",
  index: "索引",
  foreignKey: "外键",
};

/**
 * 结构同步 / 数据同步。
 * 结构：对比两张表 → 差异清单 + ALTER 预览 → 在目标表执行。
 * 数据：按主键 upsert（或纯 insert），支持预检（只生成语句不落库）。
 */
export default function SyncPanel({
  connId,
  conn,
  open,
  onClose,
  database,
  schema,
  source,
  onChanged,
}: Props) {
  const { message } = App.useApp();
  // MySQL / ClickHouse：库即顶层，无独立模式层（schema 传空，按当前库）
  const isMySQL = conn?.type === "mysql" || conn?.type === "clickhouse";

  const [tables, setTables] = useState<string[]>([]);
  const [srcSchema, setSrcSchema] = useState(schema ?? "");
  const [srcTable, setSrcTable] = useState("");
  const [dstSchema, setDstSchema] = useState(schema ?? "");
  const [dstTable, setDstTable] = useState("");

  const [dropExtra, setDropExtra] = useState(false);
  const [comparing, setComparing] = useState(false);
  const [diff, setDiff] = useState<CompareResult | null>(null);
  const [applying, setApplying] = useState(false);

  const [mode, setMode] = useState<"upsert" | "insert">("upsert");
  const [keys, setKeys] = useState("");
  const [maxRows, setMaxRows] = useState(5000);
  const [syncing, setSyncing] = useState(false);
  const [syncResult, setSyncResult] = useState<SyncDataResult | null>(null);
  const [tab, setTab] = useState("structure");

  const loadTables = useCallback(
    async (sc: string) => {
      try {
        const list = await listTables(connId, isMySQL ? undefined : sc);
        setTables(list.filter((t) => !t.type || t.type === "table").map((t) => t.name));
      } catch {
        setTables([]);
      }
    },
    [connId, isMySQL]
  );

  useEffect(() => {
    if (!open) return;
    const sc = source?.schema ?? schema ?? "";
    setSrcSchema(sc);
    setDstSchema(sc);
    setSrcTable(source?.table ?? "");
    setDstTable("");
    setDiff(null);
    setSyncResult(null);
    void loadTables(sc);
  }, [open, source?.schema, source?.table, schema, loadTables]);

  const compare = async () => {
    if (!srcTable || !dstTable) {
      message.warning("请先选择源表与目标表");
      return;
    }
    if (srcTable === dstTable && srcSchema === dstSchema) {
      message.warning("源表与目标表相同，无需同步");
      return;
    }
    setComparing(true);
    try {
      const res = await compareTables(
        connId,
        { schema: srcSchema, table: srcTable },
        { schema: dstSchema, table: dstTable },
        dropExtra
      );
      setDiff(res);
      if (!res.items.length) message.success("两张表结构一致");
    } catch {
      message.error("结构对比失败");
      setDiff(null);
    } finally {
      setComparing(false);
    }
  };

  const applyAlter = async () => {
    if (!diff) return;
    setApplying(true);
    try {
      const res = await alterTable(connId, diff.alter, database);
      message.success(`已执行 ${res.statements.length} 条结构变更`);
      setDiff(null);
      onChanged?.();
    } catch {
      message.error("执行结构变更失败");
    } finally {
      setApplying(false);
    }
  };

  const runSync = async (dryRun: boolean) => {
    if (!srcTable || !dstTable) {
      message.warning("请先选择源表与目标表");
      return;
    }
    setSyncing(true);
    try {
      const res = await syncTableData(connId, {
        source: { schema: srcSchema, table: srcTable },
        target: { schema: dstSchema, table: dstTable },
        mode,
        keyColumns: keys
          .split(",")
          .map((k) => k.trim())
          .filter(Boolean),
        maxRows,
        dryRun,
      });
      setSyncResult(res);
      if (dryRun) message.success(`预检完成：读取 ${res.read} 行`);
      else message.success(`同步完成：成功 ${res.applied} 行，失败 ${res.failed} 行`);
      if (!dryRun) onChanged?.();
    } catch {
      message.error(dryRun ? "预检失败" : "数据同步失败");
    } finally {
      setSyncing(false);
    }
  };

  const tableOptions = tables.map((t) => ({ value: t, label: t }));

  const tablePicker = (
    which: "source" | "target"
  ) => {
    const sc = which === "source" ? srcSchema : dstSchema;
    const tb = which === "source" ? srcTable : dstTable;
    return (
      <>
        <span className="w-14 text-content-faint">{which === "source" ? "源表" : "目标表"}</span>
        <Input
          size="small"
          className="w-32"
          placeholder={isMySQL ? "库" : "模式"}
          value={sc}
          onChange={(e) =>
            which === "source" ? setSrcSchema(e.target.value) : setDstSchema(e.target.value)
          }
          disabled={isMySQL}
        />
        <Select
          size="small"
          className="w-52"
          showSearch
          placeholder="选择表"
          value={tb || undefined}
          options={tableOptions}
          onChange={(v) => (which === "source" ? setSrcTable(v) : setDstTable(v))}
        />
      </>
    );
  };

  const structureTab = (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2 text-xs">
        {tablePicker("source")}
        <ArrowLeftRight className="h-3.5 w-3.5 text-content-faint" />
        {tablePicker("target")}
      </div>
      <div className="flex items-center gap-3">
        <Button
          size="small"
          type="primary"
          icon={<GitCompare className="h-3.5 w-3.5" />}
          loading={comparing}
          onClick={compare}
        >
          开始对比
        </Button>
        <Checkbox checked={dropExtra} onChange={(e) => setDropExtra(e.target.checked)}>
          同时删除目标表多余字段/索引（危险）
        </Checkbox>
      </div>

      {diff && (
        <div className="space-y-3">
          <Table<DiffItem>
            size="small"
            rowKey={(r, i) => `${r.kind}-${r.name}-${i}`}
            dataSource={diff.items}
            pagination={false}
            locale={{ emptyText: "结构一致，没有差异" }}
            columns={[
              {
                title: "类型",
                dataIndex: "kind",
                width: 80,
                render: (v: string) => KIND_LABEL[v] ?? v,
              },
              {
                title: "动作",
                dataIndex: "action",
                width: 80,
                render: (v: string) => <Tag color={ACTION_COLOR[v]}>{v}</Tag>,
              },
              { title: "对象", dataIndex: "name", width: 160, ellipsis: true },
              { title: "说明", dataIndex: "detail", ellipsis: true },
            ]}
          />
          {diff.preview.length > 0 && (
            <div>
              <p className="mb-1 text-xs text-content-faint">将执行的语句（在目标表上）</p>
              <pre className="max-h-48 overflow-auto rounded-lg border border-line bg-surface p-2 font-mono text-[11px] text-content">
                {diff.preview.join(";\n") + ";"}
              </pre>
            </div>
          )}
          <Button
            size="small"
            type="primary"
            danger
            icon={<Play className="h-3.5 w-3.5" />}
            loading={applying}
            disabled={!diff.items.length}
            onClick={applyAlter}
          >
            在目标表执行
          </Button>
        </div>
      )}
    </div>
  );

  const dataTab = (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2 text-xs">
        {tablePicker("source")}
        <ArrowLeftRight className="h-3.5 w-3.5 text-content-faint" />
        {tablePicker("target")}
      </div>
      <div className="flex flex-wrap items-center gap-2 text-xs">
        <span className="w-14 text-content-faint">方式</span>
        <Select
          size="small"
          className="w-36"
          value={mode}
          onChange={(v) => setMode(v)}
          options={[
            { value: "upsert", label: "按主键 upsert" },
            { value: "insert", label: "仅插入" },
          ]}
        />
        <Input
          size="small"
          className="w-56"
          placeholder="键列（留空用目标表主键，逗号分隔）"
          value={keys}
          onChange={(e) => setKeys(e.target.value)}
        />
        <Input
          size="small"
          className="w-36"
          value={maxRows}
          onChange={(e) => setMaxRows(Number(e.target.value) || 5000)}
          suffix="行上限"
        />
      </div>
      <div className="flex items-center gap-2">
        <Button
          size="small"
          icon={<ScanEye className="h-3.5 w-3.5" />}
          loading={syncing}
          onClick={() => runSync(true)}
        >
          预检
        </Button>
        <Button
          size="small"
          type="primary"
          danger
          icon={<Play className="h-3.5 w-3.5" />}
          loading={syncing}
          onClick={() => runSync(false)}
        >
          开始同步
        </Button>
        <span className="text-[11px] text-content-faint">
          只同步两边同名字段；大整数按字符串原样写入，不会丢精度。
        </span>
      </div>
      {syncResult && (
        <div className="space-y-2">
          <div className="flex flex-wrap gap-3 text-xs text-content-secondary">
            <span>读取 {syncResult.read} 行</span>
            <span>
              {syncResult.dryRun ? "将写入" : "已写入"} {syncResult.applied} 行
            </span>
            <span className={syncResult.failed ? "text-danger" : ""}>
              失败 {syncResult.failed} 行
            </span>
            <span>键列：{syncResult.keyColumns.join(", ") || "（无）"}</span>
            <span>{syncResult.elapsedMs} ms</span>
          </div>
          {syncResult.preview.length > 0 && (
            <pre className="max-h-48 overflow-auto rounded-lg border border-line bg-surface p-2 font-mono text-[11px] text-content">
              {syncResult.preview.join(";\n") + ";"}
            </pre>
          )}
          {syncResult.errors.length > 0 && (
            <pre className="max-h-32 overflow-auto rounded-lg border border-danger/40 bg-danger-subtle p-2 font-mono text-[11px] text-danger">
              {syncResult.errors.join("\n")}
            </pre>
          )}
        </div>
      )}
    </div>
  );

  return (
    <Modal
      open={open}
      onCancel={onClose}
      footer={null}
      width={920}
      destroyOnHidden
      title={
        <span className="flex items-center gap-2">
          <ArrowLeftRight className="h-4 w-4" />
          同步
        </span>
      }
    >
      <Tabs
        activeKey={tab}
        onChange={setTab}
        items={[
          { key: "structure", label: "结构同步", children: structureTab },
          { key: "data", label: "数据同步", children: dataTab },
        ]}
      />
    </Modal>
  );
}
