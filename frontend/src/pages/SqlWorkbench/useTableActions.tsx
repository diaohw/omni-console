import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { App, Dropdown, Input, Modal, Spin } from "antd";
import { getConnDb } from "../../lib/currentDb";
import { useSettingsStore } from "../../stores/settingsStore";
import {
  ArrowLeftRight,
  Copy,
  CopyPlus,
  Download,
  Eraser,
  FileCode,
  GitBranch,
  Pencil,
  Play,
  Trash,
  Trash2,
  Wand2,
  Wrench,
  Zap,
} from "lucide-react";
import {
  execDatabase,
  execPreConfirmed,
  listColumns,
  listMaintenanceOps,
  maintainTable,
  queryDatabase,
  tableDDL,
  type MaintenanceOp,
} from "../../api/database";
import { askSafetyConfirm } from "../../lib/safetyConfirm";
import { toastError } from "../../lib/toast";
import { MI } from "../../components/ui/menuIcons";
import { useCapability } from "../../api/dialects";
import type { ConnConfig } from "../../types";
import { csvField, sqlVal } from "./exportFormats";
import LineageModal from "./LineageModal";
import GenerateDataModal from "./GenerateDataModal";

/** 维护操作按连接缓存：右键菜单每次渲染都要用，避免重复请求。 */
const opsCache = new Map<string, MaintenanceOp[]>();

interface Options {
  connId: string;
  conn?: ConnConfig;
  /** 打开数据 */
  onOpen?: (schema: string, table: string) => void;
  /** 打开表设计器 */
  onDesign?: (schema: string, table: string) => void;
  /** 表结构/数据变更后回调（用于刷新列表） */
  onChanged?: (schema: string) => void;
  /** 打开「同步」面板（结构同步 / 数据同步） */
  onSync?: (schema: string, table: string) => void;
}

const emptyDlg = { open: false, schema: "", table: "", name: "" };

/**
 * 表右键操作（打开数据 / 设计表 / DDL / 复制 / 重命名 / 复制表 / 截断 / 删除）。
 * 返回 withMenu（包裹节点）与 modals（需挂载到组件树）。
 */
export function useTableActions({ connId, conn, onOpen, onDesign, onChanged, onSync }: Options) {
  const { message, modal } = App.useApp();
  const limit = useSettingsStore((s) => s.copyInsertLimit);
  // 动作开关统一取自后端能力清单
  const capDDL = useCapability(conn?.type, "ddl");
  const capQuery = useCapability(conn?.type, "query");
  const capDataTransfer = useCapability(conn?.type, "dataTransfer");

  // 操作后刷新：用「当前库」而不是 schema（PostgreSQL 的 schema 与库不同）
  const refreshScope = () => getConnDb(connId || "") || conn?.database || "";
  const [ddl, setDdl] = useState({ open: false, label: "建表语句", title: "", content: "" });
  const [renameDlg, setRenameDlg] = useState(emptyDlg);
  const [copyDlg, setCopyDlg] = useState(emptyDlg);
  const [lineageDlg, setLineageDlg] = useState({ open: false, schema: "", table: "" });
  const [genDlg, setGenDlg] = useState({ open: false, schema: "", table: "" });
  const [usage, setUsage] = useState({
    open: false,
    title: "",
    cols: [] as string[],
    rows: [] as string[][],
  });
  const [ops, setOps] = useState<MaintenanceOp[]>(() => opsCache.get(connId) ?? []);
  const [maint, setMaint] = useState({
    open: false,
    title: "",
    loading: false,
    elapsedMs: 0,
    statements: [] as {
      sql: string;
      columns: string[];
      rows: unknown[][];
      affected: number;
      elapsedMs: number;
      error?: string;
    }[],
  });

  // 维护操作列表按方言由后端给出（Redis 等不支持的类型返回空）
  useEffect(() => {
    if (opsCache.has(connId)) return;
    let alive = true;
    listMaintenanceOps(connId)
      .then((list) => {
        opsCache.set(connId, list);
        if (alive) setOps(list);
      })
      .catch(() => {
        /* 取不到就不显示维护菜单，不打扰用户 */
      });
    return () => {
      alive = false;
    };
  }, [connId]);

  // ClickHouse 与 MySQL 一样是无 schema 的平面库：反引号标识符、RENAME TABLE 改名
  const isClickHouse = conn?.type === "clickhouse";
  const isMySQL = conn?.type === "mysql" || isClickHouse;
  const isPg = conn?.type === "postgresql";
  const qi = (name: string) => (isMySQL ? `\`${name}\`` : `"${name}"`);
  const qn = (schema: string, table: string) => `${qi(schema)}.${qi(table)}`;

  const copyText = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success("已复制到剪贴板");
    } catch {
      message.error("复制失败，请检查浏览器权限");
    }
  };

  /** 查询前 100 行并生成 INSERT 语句复制到剪贴板 */
  const copyInsert = async (schema: string, table: string) => {
    try {
      const res = await queryDatabase(
        connId,
        `SELECT * FROM ${qn(schema, table)} LIMIT ${limit}`
      );
      if (!res.rows.length) {
        message.warning("该表暂无数据");
        return;
      }
      const cols = res.columns.map((c) => qi(c.name)).join(", ");
      const values = res.rows
        .map(
          (row) =>
            `(${row
              .map((v, i) => sqlVal(v, conn?.type, res.columns[i]?.type ?? ""))
              .join(", ")})`
        )
        .join(",\n");
      const sql = `INSERT INTO ${qn(schema, table)} (${cols}) VALUES\n${values};`;
      await navigator.clipboard.writeText(sql);
      message.success(`已复制 ${res.rows.length} 行 INSERT 语句`);
    } catch {
      message.error("生成 INSERT 语句失败");
    }
  };

  const showDDL = async (schema: string, table: string) => {
    try {
      const content = await tableDDL(connId, schema, table);
      setDdl({ open: true, label: "建表语句", title: `${schema}.${table}`, content });
    } catch {
      message.error("获取建表语句失败");
    }
  };

  /** 文本文件下载（CSV 用 BOM 保证 Excel 中文不乱码） */
  const downloadText = (filename: string, content: string, mime: string) => {
    const url = URL.createObjectURL(new Blob([content], { type: mime }));
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  };

  /** 导出整表数据为 CSV（最多 5000 行） */
  const exportCsv = async (schema: string, table: string) => {
    try {
      const res = await queryDatabase(connId, `SELECT * FROM ${qn(schema, table)}`, 5000);
      if (!res.rows.length) {
        message.warning("该表暂无数据");
        return;
      }
      const head = res.columns.map((c) => csvField(c.name)).join(",");
      const body = res.rows.map((r) => r.map(csvField).join(",")).join("\r\n");
      downloadText(`${table}.csv`, `\uFEFF${head}\r\n${body}`, "text/csv;charset=utf-8");
      message.success(`已导出 ${res.rows.length} 行到 ${table}.csv`);
    } catch {
      message.error("导出 CSV 失败");
    }
  };

  /** 生成带主键条件的 UPDATE 模板 */
  const copyUpdateTemplate = async (schema: string, table: string) => {
    try {
      const cols = await listColumns(connId, schema, table);
      if (!cols.length) {
        message.error("未读取到列信息");
        return;
      }
      const pk = cols.filter((c) => c.primaryKey);
      const sets = cols
        .filter((c) => !c.primaryKey)
        .map((c) => `  ${qi(c.name)} = ?`)
        .join(",\n");
      const where = pk.map((c) => `  ${qi(c.name)} = ?`).join("\n  AND ");
      let text: string;
      if (isClickHouse) {
        text = pk.length
          ? `ALTER TABLE ${qn(schema, table)}\nUPDATE\n${sets || "  -- 除排序键外无其他列"}\nWHERE\n  ${where}\nSETTINGS mutations_sync = 1;`
          : `-- ${schema}.${table} 没有排序键，请自行补 WHERE 条件，避免全表更新\nALTER TABLE ${qn(
              schema,
              table
            )}\nUPDATE\n${sets}\nWHERE\n  1 = 0\nSETTINGS mutations_sync = 1;`;
      } else {
        text = pk.length
          ? `UPDATE ${qn(schema, table)}\nSET\n${sets || "  -- 除主键外无其他列"}\nWHERE\n  ${where};`
          : `-- ${schema}.${table} 没有主键，请自行补 WHERE 条件，避免全表更新\nUPDATE ${qn(
              schema,
              table
            )}\nSET\n${sets}\nWHERE\n  1 = 0;`;
      }
      try {
        await navigator.clipboard.writeText(text);
        message.success(
          pk.length
            ? `已复制 UPDATE 模板（主键：${pk.map((c) => c.name).join(", ")}）`
            : "已复制 UPDATE 模板（无主键，已用 WHERE 1 = 0 占位）"
        );
      } catch {
        // 剪贴板被拒时退回弹窗展示，模板仍可手动选中复制
        setDdl({
          open: true,
          label: "UPDATE 模板",
          title: `${schema}.${table}`,
          content: text,
        });
        message.warning("剪贴板不可用，已改为弹窗展示");
      }
    } catch {
      message.error("生成 UPDATE 模板失败");
    }
  };

  /** 索引使用情况（pg_stat_user_indexes，按扫描次数升序，未命中索引一眼看到） */
  const showIndexUsage = async (schema: string, table: string) => {
    const esc = (s: string) => s.replace(/'/g, "''");
    try {
      const res = await queryDatabase(
        connId,
        `SELECT indexrelname AS index_name,
                idx_scan,
                idx_tup_read,
                idx_tup_fetch,
                pg_size_pretty(pg_relation_size(indexrelid)) AS size
           FROM pg_stat_user_indexes
          WHERE schemaname = '${esc(schema)}' AND relname = '${esc(table)}'
          ORDER BY idx_scan ASC, index_name ASC`
      );
      setUsage({
        open: true,
        title: `${schema}.${table}`,
        cols: ["索引", "扫描次数", "读元组", "回表行", "大小"],
        rows: res.rows.map((r) => r.map((v) => (v === null || v === undefined ? "—" : String(v)))),
      });
    } catch {
      message.error("读取索引统计失败");
    }
  };

  /** 执行表维护（优化/分析/检查/修复），结果以表格弹窗展示 */
  const runMaintain = async (schema: string, table: string, op: MaintenanceOp) => {
    const exec = async () => {
      setMaint({
        open: true,
        title: `${op.label} · ${schema ? schema + "." : ""}${table}`,
        loading: true,
        elapsedMs: 0,
        statements: [],
      });
      try {
        const res = await maintainTable(connId, schema, table, op.key);
        setMaint((s) => ({
          ...s,
          loading: false,
          elapsedMs: res.elapsedMs,
          statements: res.statements,
        }));
        const failed = res.statements.filter((st) => st.error).length;
        if (failed) message.warning(`${op.label}完成，但有 ${failed} 条语句失败`);
      } catch (e: any) {
        setMaint((s) => ({ ...s, loading: false }));
        const detail = e?.response?.data?.error;
        message.error(detail ? `${op.label}失败：${detail}` : `${op.label}失败`);
      }
    };

    // 锁表类操作先确认
    if (op.hint && op.hint.includes("锁表")) {
      modal.confirm({
        title: `${op.label}「${table}」`,
        content: `${op.hint}。执行期间该表会被锁定，读写会阻塞，确认继续？`,
        okText: "执行",
        onOk: exec,
      });
      return;
    }
    void exec();
  };

  /**
   * 高危表操作统一走一道确认：确认框就是安全网关那个（带风险徽标、连接、执行语句），
   * 后果说明放在 note 里，不再叠加一层 antd 业务确认。
   */
  const confirmDangerous = async (opts: {
    title: string;
    actionLabel: string;
    sql: string;
    note: string;
    okText: string;
  }): Promise<boolean> =>
    askSafetyConfirm({
      kind: "confirm",
      title: opts.title,
      actionLabel: opts.actionLabel,
      risk: "high",
      connId,
      connName: conn?.name,
      detail: opts.sql,
      detailLabel: "执行语句",
      note: opts.note,
      danger: true,
      okText: opts.okText,
    });

  const confirmClear = async (schema: string, table: string) => {
    const sql = isClickHouse
      ? `TRUNCATE TABLE ${qn(schema, table)}`
      : `DELETE FROM ${qn(schema, table)}`;
    const ok = await confirmDangerous({
      title: `清空表「${table}」`,
      actionLabel: "清空表",
      sql,
      note: isClickHouse
        ? "将通过 TRUNCATE TABLE 清空所有数据（保留表结构），此操作不可恢复。"
        : "将删除所有数据行（保留表结构、自增计数器与触发器，事务内可回滚）。",
      okText: "清空",
    });
    if (!ok) return;
    try {
      const res = await execPreConfirmed(connId, sql, conn?.database);
      message.success(res.affected ? `已清空 ${res.affected} 行` : "已清空");
      onChanged?.(refreshScope());
    } catch (e) {
      toastError("清空失败", e);
    }
  };

  const confirmTruncate = async (schema: string, table: string) => {
    const sql = `TRUNCATE TABLE ${qn(schema, table)}`;
    const ok = await confirmDangerous({
      title: `截断表「${table}」`,
      actionLabel: "截断表",
      sql,
      note: "将清空所有数据并重置自增，此操作不可恢复。",
      okText: "截断",
    });
    if (!ok) return;
    try {
      await execPreConfirmed(connId, sql, conn?.database);
      message.success("已截断");
      onChanged?.(refreshScope());
    } catch (e) {
      toastError("截断失败", e);
    }
  };

  const confirmDrop = async (schema: string, table: string) => {
    const sql = `DROP TABLE ${qn(schema, table)}`;
    const ok = await confirmDangerous({
      title: `删除表「${table}」`,
      actionLabel: "删除表",
      sql,
      note: "表结构和数据都将被删除，此操作不可恢复。",
      okText: "删除",
    });
    if (!ok) return;
    try {
      await execPreConfirmed(connId, sql, conn?.database);
      message.success("已删除");
      onChanged?.(refreshScope());
    } catch (e) {
      toastError("删除失败", e);
    }
  };

  const doRename = async () => {
    const name = renameDlg.name.trim();
    if (!name || name === renameDlg.table) {
      setRenameDlg(emptyDlg);
      return;
    }
    const { schema, table } = renameDlg;
    const sql = isMySQL
      ? `RENAME TABLE ${qn(schema, table)} TO ${qn(schema, name)}`
      : `ALTER TABLE ${qn(schema, table)} RENAME TO ${qi(name)}`;
    try {
      await execDatabase(connId, sql);
      message.success("已重命名");
      setRenameDlg(emptyDlg);
      onChanged?.(refreshScope());
    } catch {
      message.error("重命名失败");
    }
  };

  const doDuplicate = async () => {
    const name = copyDlg.name.trim();
    if (!name) {
      message.warning("请输入新表名");
      return;
    }
    const { schema, table } = copyDlg;
    try {
      if (isClickHouse) {
        await execDatabase(connId, `CREATE TABLE ${qn(schema, name)} AS ${qn(schema, table)}`);
        await execDatabase(
          connId,
          `INSERT INTO ${qn(schema, name)} SELECT * FROM ${qn(schema, table)}`
        );
      } else if (isMySQL) {
        await execDatabase(connId, `CREATE TABLE ${qn(schema, name)} LIKE ${qn(schema, table)}`);
        await execDatabase(
          connId,
          `INSERT INTO ${qn(schema, name)} SELECT * FROM ${qn(schema, table)}`
        );
      } else {
        await execDatabase(
          connId,
          `CREATE TABLE ${qn(schema, name)} AS SELECT * FROM ${qn(schema, table)}`
        );
      }
      message.success("已复制表");
      setCopyDlg(emptyDlg);
      onChanged?.(refreshScope());
    } catch {
      message.error("复制表失败");
    }
  };

  /** 用右键菜单包裹任意节点 */
  const withMenu = (schema: string, table: string, children: ReactNode) => (
    <Dropdown
      key={`${schema}.${table}`}
      trigger={["contextMenu"]}
      menu={{
        items: [
          { key: "open", label: "浏览数据", icon: <Play className="h-3.5 w-3.5" /> },
          { key: "design", label: "设计表", icon: MI.design, disabled: !capDDL },
          { key: "ddl", label: "查看建表语句", icon: <FileCode className="h-3.5 w-3.5" /> },
          { type: "divider" as const },
          { key: "copyName", label: "复制表名", icon: <Copy className="h-3.5 w-3.5" /> },
          {
            key: "copyAs",
            label: "复制为",
            icon: <Copy className="h-3.5 w-3.5" />,
            children: [
              { key: "copySelect", label: "SELECT" },
              { key: "copyInsert", label: "INSERT", disabled: !capQuery },
              { key: "updateTpl", label: "UPDATE 模板" },
            ],
          },
          { type: "divider" as const },
          { key: "rename", label: "重命名表", icon: <Pencil className="h-3.5 w-3.5" />, disabled: !capDDL },
          { key: "duplicate", label: "复制表", icon: <CopyPlus className="h-3.5 w-3.5" />, disabled: !capDDL },
          ...(onSync && capDataTransfer
            ? [
                {
                  key: "sync",
                  label: "同步到其他表…",
                  icon: <ArrowLeftRight className="h-3.5 w-3.5" />,
                },
              ]
            : []),
          ...(capQuery
            ? [
                {
                  key: "lineage",
                  label: "字段血缘分析",
                  icon: <GitBranch className="h-3.5 w-3.5" />,
                },
                {
                  key: "generateData",
                  label: "生成测试数据…",
                  icon: <Wand2 className="h-3.5 w-3.5" />,
                },
              ]
            : []),
          { type: "divider" as const },
          ...(isPg
            ? [{ key: "indexUsage", label: "索引使用情况", icon: <Zap className="h-3.5 w-3.5" /> }]
            : []),
          {
            key: "ioGroup",
            label: "导入/导出",
            icon: <Download className="h-3.5 w-3.5" />,
            children: [{ key: "exportCsv", label: "导出为 CSV" }],
          },
          ...(ops.length
            ? [
                {
                  key: "maintain",
                  label: "表维护",
                  icon: <Wrench className="h-3.5 w-3.5" />,
                  disabled: !capDDL,
                  children: ops.map((op) => ({
                    key: `maintain:${op.key}`,
                    label: op.label,
                  })),
                },
              ]
            : []),
          { type: "divider" as const },
          {
            key: "clear",
            label: "清空表",
            danger: true,
            icon: <Trash className="h-3.5 w-3.5" />,
            disabled: !capDDL,
          },
          {
            key: "truncate",
            label: "截断表",
            danger: true,
            icon: <Eraser className="h-3.5 w-3.5" />,
            disabled: !capDDL,
          },
          { key: "drop", label: "删除表", danger: true, icon: <Trash2 className="h-3.5 w-3.5" />, disabled: !capDDL },
        ],
        onClick: ({ key, domEvent }) => {
          domEvent.stopPropagation();
          if (
            !capDDL &&
            ["design", "rename", "duplicate", "clear", "truncate", "drop"].includes(key)
          ) {
            message.warning("当前数据源不支持结构变更");
            return;
          }
          if (key.startsWith("maintain:") && !capDDL) {
            message.warning("当前数据源不支持表维护");
            return;
          }
          if (key === "open") onOpen?.(schema, table);
          else if (key === "design") onDesign?.(schema, table);
          else if (key === "ddl") void showDDL(schema, table);
          else if (key === "copyName") void copyText(table);
          else if (key === "copySelect")
            void copyText(`SELECT * FROM ${qn(schema, table)} LIMIT ${limit};`);
          else if (key === "copyInsert") void copyInsert(schema, table);
          else if (key === "rename")
            setRenameDlg({ open: true, schema, table, name: table });
          else if (key === "duplicate")
            setCopyDlg({ open: true, schema, table, name: `${table}_copy` });
          else if (key === "sync") onSync?.(schema, table);
          else if (key === "lineage") setLineageDlg({ open: true, schema, table });
          else if (key === "generateData") setGenDlg({ open: true, schema, table });
          else if (key === "exportCsv") void exportCsv(schema, table);
          else if (key === "updateTpl") void copyUpdateTemplate(schema, table);
          else if (key === "indexUsage") void showIndexUsage(schema, table);
          else if (key.startsWith("maintain:")) {
            const opKey = key.slice("maintain:".length);
            const op = ops.find((o) => o.key === opKey);
            if (op) void runMaintain(schema, table, op);
          }
          else if (key === "clear") confirmClear(schema, table);
          else if (key === "truncate") confirmTruncate(schema, table);
          else if (key === "drop") confirmDrop(schema, table);
        },
      }}
    >
      {children}
    </Dropdown>
  );

  const modals = (
    <>
      <LineageModal
        connId={connId}
        conn={conn}
        open={lineageDlg.open}
        onClose={() => setLineageDlg((s) => ({ ...s, open: false }))}
        database={isMySQL ? lineageDlg.schema : conn?.database}
        schema={lineageDlg.schema}
        focusTable={lineageDlg.table}
      />
      <GenerateDataModal
        connId={connId}
        conn={conn}
        open={genDlg.open}
        onClose={() => setGenDlg((s) => ({ ...s, open: false }))}
        database={isMySQL ? genDlg.schema : conn?.database}
        schema={genDlg.schema}
        table={genDlg.table}
        onApplied={() => onChanged?.(refreshScope())}
      />

      <Modal
        open={ddl.open}
        title={`${ddl.label} · ${ddl.title}`}
        onCancel={() => setDdl({ open: false, label: "建表语句", title: "", content: "" })}
        footer={null}
        width={720}
        destroyOnHidden
      >
        <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap rounded-lg border border-line bg-surface p-3 font-mono text-xs text-content">
          {ddl.content}
        </pre>
      </Modal>

      <Modal
        open={renameDlg.open}
        title={`重命名表「${renameDlg.table}」`}
        onCancel={() => setRenameDlg(emptyDlg)}
        onOk={doRename}
        okText="重命名"
        destroyOnHidden
      >
        <div className="space-y-3 pt-2">
          <label className="block text-sm text-content-secondary">新表名</label>
          <Input
            value={renameDlg.name}
            onChange={(e) => setRenameDlg((s) => ({ ...s, name: e.target.value }))}
            onPressEnter={doRename}
          />
        </div>
      </Modal>

      <Modal
        open={copyDlg.open}
        title={`复制表「${copyDlg.table}」`}
        onCancel={() => setCopyDlg(emptyDlg)}
        onOk={doDuplicate}
        okText="复制"
        destroyOnHidden
      >
        <div className="space-y-3 pt-2">
          <label className="block text-sm text-content-secondary">新表名</label>
          <Input
            value={copyDlg.name}
            onChange={(e) => setCopyDlg((s) => ({ ...s, name: e.target.value }))}
            onPressEnter={doDuplicate}
          />
          <p className="text-xs text-content-faint">
            {isClickHouse
              ? "将复制表结构与数据（引擎、排序键等随 LIKE 一同复制）"
              : isMySQL
                ? "将复制表结构与数据（索引、外键等随 LIKE 一同复制）"
                : "将复制表结构与数据（不含索引与约束）"}
          </p>
        </div>
      </Modal>

      <Modal
        open={usage.open}
        title={`索引使用情况 · ${usage.title}`}
        onCancel={() => setUsage({ open: false, title: "", cols: [], rows: [] })}
        footer={null}
        width={640}
        destroyOnHidden
      >
        {usage.rows.length === 0 ? (
          <p className="pt-2 text-sm text-content-faint">该表没有索引，或统计信息尚未收集。</p>
        ) : (
          <div className="max-h-[60vh] overflow-auto pt-2">
            <table className="w-full border-collapse text-xs">
              <thead>
                <tr className="text-left text-content-faint">
                  {usage.cols.map((c) => (
                    <th key={c} className="border-b border-line py-1.5 pr-3 font-medium">
                      {c}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {usage.rows.map((r, i) => (
                  <tr key={i} className="text-content">
                    {r.map((v, j) => (
                      <td key={j} className="border-b border-line-subtle py-1.5 pr-3 font-mono">
                        {v}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
            <p className="pt-2 text-xs text-content-faint">
              扫描次数为 0 的索引通常是冗余索引，可按需清理。
            </p>
          </div>
        )}
      </Modal>

      <Modal
        open={maint.open}
        title={`表维护 · ${maint.title}`}
        onCancel={() =>
          setMaint({ open: false, title: "", loading: false, elapsedMs: 0, statements: [] })
        }
        footer={null}
        width={720}
        destroyOnHidden
      >
        {maint.loading ? (
          <div className="flex items-center gap-3 py-8 text-sm text-content-secondary">
            <Spin size="small" />
            正在执行，请稍候（大表可能较久）…
          </div>
        ) : (
          <div className="space-y-4 pt-2">
            {maint.statements.map((st, i) => (
              <div key={i} className="rounded-lg border border-line">
                <div className="flex items-center justify-between gap-3 border-b border-line bg-surface px-3 py-2">
                  <code className="truncate font-mono text-xs text-content">{st.sql}</code>
                  <span className="shrink-0 text-xs text-content-faint">{st.elapsedMs} ms</span>
                </div>
                {st.error ? (
                  <p className="px-3 py-2 text-xs text-danger">{st.error}</p>
                ) : st.columns.length ? (
                  <div className="max-h-60 overflow-auto">
                    <table className="w-full border-collapse text-xs">
                      <thead>
                        <tr className="text-left text-content-faint">
                          {st.columns.map((c) => (
                            <th key={c} className="border-b border-line py-1.5 pr-3 font-medium">
                              {c}
                            </th>
                          ))}
                        </tr>
                      </thead>
                      <tbody>
                        {st.rows.map((row, ri) => (
                          <tr key={ri} className="text-content">
                            {row.map((v, ci) => (
                              <td
                                key={ci}
                                className="border-b border-line-subtle py-1.5 pr-3 font-mono"
                              >
                                {v === null || v === undefined ? "—" : String(v)}
                              </td>
                            ))}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ) : (
                  <p className="px-3 py-2 text-xs text-content-secondary">
                    执行成功{st.affected ? `，影响 ${st.affected} 行` : ""}
                  </p>
                )}
              </div>
            ))}
            <p className="text-xs text-content-faint">总耗时 {maint.elapsedMs} ms</p>
          </div>
        )}
      </Modal>
    </>
  );

  return { withMenu, modals };
}
