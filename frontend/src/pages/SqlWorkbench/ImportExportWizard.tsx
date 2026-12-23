import { useEffect, useMemo, useState } from "react";
import { App, Modal, Input, InputNumber, Select, Button, Checkbox, Radio, Segmented, Alert, Tag, Progress } from "antd";
import { toastError } from "../../lib/toast";
import { revealFile, isDesktopShell } from "../../lib/nativeExport";
import {
  listColumns,
  listDatabases,
  listTables,
  exportSqlDumpStream,
  exportDataStream,
  suggestedExportDataName,
  canStreamToDisk,
  importSqlFile,
  insertRowsBatch,
  subscribeTransferProgress,
  newTransferTaskId,
} from "../../api/database";
import type { TableMeta, ColumnMeta, ImportSqlResult, TransferProgress } from "../../api/database";
import { saveBlob, type ExportFormat } from "./exportFormats";
import {
  buildImportPlan,
  coerceImportValue,
  parseCsv,
  parseJsonDatasets,
  parseXmlDatasets,
  readExcelDatasets,
  readZipDatasets,
  splitSqlStatements,
} from "./dataImport";
import type { ImportPlan, ParsedDataset } from "./dataImport";

/**
 * 导入 / 导出中心（对齐 Navicat 的四条主线，不再局限于「单表」）：
 *
 *  1. 转储 SQL 文件   —— 库级：整库或多选表，结构 / 数据 / 两者，可带 DROP TABLE、CREATE DATABASE，
 *                       后端流式生成 .sql（与 Navicat 右键库 → 转储 SQL 文件一致）。
 *  2. 导出表数据      —— 表级：多选表逐个导出 CSV / JSON / XML / HTML / SQL / Excel。
 *  3. 运行 SQL 文件   —— 库级：上传 .sql，按分号切分执行，可遇错继续（Navicat「运行 SQL 文件」）。
 *  4. 导入表数据      —— 表级：CSV / JSON / XML / Excel → 目标表，列名自动映射 + 批量写入。
 */

export type TransferMode = "dump" | "exportData" | "runSql" | "importData";

interface Props {
  open: boolean;
  onClose: () => void;
  connId: string;
  /** 连接类型（mysql / postgresql / clickhouse / dm），决定 SQL 字面量与引号 */
  dbType?: string;
  /** 当前库 */
  db: string;
  defaultSchema?: string;
  defaultTable?: string;
  /** 打开时预置的模式（右键菜单会带过来） */
  initialMode?: TransferMode;
}

export default function ImportExportWizard({
  open,
  onClose,
  connId,
  dbType,
  db,
  defaultSchema,
  defaultTable,
  initialMode,
}: Props) {
  const { message } = App.useApp();

  const [mode, setMode] = useState<TransferMode>(initialMode ?? "dump");
  const [dbs, setDbs] = useState<string[]>([]);
  const [database, setDatabase] = useState(db);
  const [schema, setSchema] = useState(defaultSchema ?? "");
  const [tables, setTables] = useState<TableMeta[]>([]);
  const [loading, setLoading] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const [scope, setScope] = useState<"all" | "pick">("all");
  const [busy, setBusy] = useState(false);

  // 转储
  const [structure, setStructure] = useState(true);
  const [data, setData] = useState(true);
  const [dropTable, setDropTable] = useState(true);
  const [createDatabase, setCreateDatabase] = useState(false);
  const [batchRows, setBatchRows] = useState(100);
  /** true = 每条记录一条 INSERT 独占一行（Navicat 默认风格，默认开启） */
  const [oneRowPerInsert, setOneRowPerInsert] = useState(true);
  /** 转储过程中已接收的字节数（流式落盘的进度） */
  const [dumpBytes, setDumpBytes] = useState(0);
  /** 引擎推送的转储进度 */
  const [dumpProg, setDumpProg] = useState<TransferProgress | null>(null);
  /** 导出表数据：引擎推送的导出进度（行数据在引擎侧流式写，前端只看进度） */
  const [expProg, setExpProg] = useState<TransferProgress | null>(null);
  /** 导出过程中已接收 / 已写出的字节数（流式落盘时前端自己也能看到增量） */
  const [expBytes, setExpBytes] = useState(0);
  /** 运行 SQL：引擎推送的执行进度 */
  const [runProg, setRunProg] = useState<TransferProgress | null>(null);
  /** 导入表数据：引擎推送的写入进度 */
  const [impProg, setImpProg] = useState<TransferProgress | null>(null);
  /** 多数据集导入时正在写第几张表 */
  const [impIndex, setImpIndex] = useState<{ i: number; total: number; table: string } | null>(null);

  // 导出表数据
  const [format, setFormat] = useState<ExportFormat>("csv");
  const [limit, setLimit] = useState("1000");

  // 运行 SQL 文件
  const [sqlFile, setSqlFile] = useState<{
    name: string;
    size: number;
    file: File;
    /** 小文件才在本地切分做预览；大文件交给引擎流式处理 */
    text?: string;
    stmts?: string[];
  } | null>(null);
  const [stopOnError, setStopOnError] = useState(false);
  /** 合并连续单行 INSERT 的行数（0 = 不合并） */
  const [mergeRows, setMergeRows] = useState(200);
  const [sentPct, setSentPct] = useState(0);
  const [sqlResult, setSqlResult] = useState<ImportSqlResult | null>(null);

  // 导入表数据：一个文件可能拆出多个数据集（多 sheet Excel / CSV 包 zip / 多表 JSON、XML）
  const [datasets, setDatasets] = useState<ParsedDataset[] | null>(null);
  /** 与 datasets 对齐的目标表（空串 = 未选） */
  const [targets, setTargets] = useState<string[]>([]);
  /** 与 datasets 对齐的列映射结果 */
  const [plans, setPlans] = useState<(ImportPlan | null)[]>([]);
  const [fileName, setFileName] = useState("");
  const [chunk, setChunk] = useState(200);
  const [importResult, setImportResult] = useState<{
    inserted: number;
    failed: number;
    errors: string[];
    parts: Array<{ table: string; inserted: number; failed: number }>;
  } | null>(null);

  /* ---------------- 打开时初始化 ---------------- */
  useEffect(() => {
    if (!open) return;
    setMode(initialMode ?? "dump");
    setDatabase(db || "");
    setSchema(defaultSchema ?? "");
    setSelected(defaultTable ? [defaultTable] : []);
    setScope(defaultTable ? "pick" : "all");
    setSqlFile(null);
    setSqlResult(null);
    setDatasets(null);
    setTargets([]);
    setPlans([]);
    setImportResult(null);
    setFileName("");
    listDatabases(connId)
      .then((list) => setDbs(list ?? []))
      .catch(() => setDbs([]));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, connId, db]);

  /* ---------------- 拉表清单 ---------------- */
  useEffect(() => {
    if (!open) return;
    setLoading(true);
    listTables(connId, database || undefined)
      .then((list) => {
        setTables(list ?? []);
        if (!defaultSchema) {
          const modes = Array.from(new Set((list ?? []).map((x) => x.schema).filter(Boolean)));
          if (modes.length === 1) setSchema(modes[0]);
        }
      })
      .catch(() => setTables([]))
      .finally(() => setLoading(false));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, connId, database]);

  const schemas = useMemo(
    () => Array.from(new Set(tables.map((t) => t.schema).filter(Boolean))).sort(),
    [tables]
  );
  const schemaTables = useMemo(
    () => (schema ? tables.filter((t) => t.schema === schema) : tables),
    [tables, schema]
  );
  /** 表所在模式：PG 用 public / 选中模式；MySQL / ClickHouse / 达梦 用库名 */
  const tableSchema =
    schema || (dbType === "postgresql" ? "public" : dbType === "dm" ? "" : database);
  const columns = schemaTables.map((t) => t.name);

  const needPick = mode === "dump" || mode === "exportData";
  const targetTableList = schemaTables.map((t) => ({
    label: t.schema ? `${t.schema}.${t.name}` : t.name,
    value: t.name,
  }));

  /* ---------------- 1. 转储 SQL 文件 ---------------- */
  const doDump = async () => {
    if (scope === "pick" && selected.length === 0) {
      message.warning("请先选择要导出的表");
      return;
    }
    if (!structure && !data) {
      message.warning("请至少选择「表结构」或「表数据」");
      return;
    }
    setBusy(true);
    setDumpBytes(0);
    setDumpProg(null);
    const taskId = newTransferTaskId();
    // 先订阅再发请求：订阅端点会等任务注册（最多 10s），不会漏掉开头那几帧
    const stopProgress = subscribeTransferProgress(connId, taskId, setDumpProg);
    try {
      const stamp = new Date();
      const pad = (n: number) => String(n).padStart(2, "0");
      const suggestedName = `${database || "dump"}_${stamp.getFullYear()}${pad(stamp.getMonth() + 1)}${pad(
        stamp.getDate()
      )}_${pad(stamp.getHours())}${pad(stamp.getMinutes())}${pad(stamp.getSeconds())}.sql`;
      const res = await exportSqlDumpStream(
        connId,
        {
          database: database || undefined,
          schema: tableSchema,
          tables: scope === "all" ? [] : selected,
          structure,
          data,
          dropTable,
          createDatabase,
          batchRows,
          maxRows: 0,
          insertMode: oneRowPerInsert ? "row" : "batch",
          taskId,
        },
        { suggestedName, onProgress: setDumpBytes }
      );
      if (res.canceled) {
        message.info("已取消导出");
        return;
      }
      if (!res.streamed) {
        if (!res.blob) throw new Error("导出结果为空");
        saveBlob(res.filename, res.blob);
      }
      const n = res.tables || (scope === "all" ? tables.length : selected.length);
      const where = res.path ? `已保存到 ${res.path}` : `→ ${res.filename}`;
      message.success({
        content: `已导出 ${n} 张表 ${where}（${fmtBytes(res.bytes)}${res.streamed ? "" : "，内存下载"}）${
          res.path ? "（点击定位文件）" : ""
        }`,
        onClick: res.path ? () => void revealFile(res.path!) : undefined,
      });
      // 让进度条停在 100% 一小会儿再关窗，避免「刚看到进度就消失」
      await new Promise((r) => setTimeout(r, 600));
      onClose();
    } catch (e) {
      toastError("转储失败", e);
    } finally {
      stopProgress();
      setBusy(false);
    }
  };

  /* ---------------- 2. 导出表数据 ---------------- */
  const doExportData = async () => {
    const list = scope === "all" ? columns : selected;
    if (list.length === 0) {
      message.warning("请先选择要导出的表");
      return;
    }
    const n = Math.max(1, Math.min(1000000, Number(limit) || 1000));
    setBusy(true);
    setExpProg(null);
    setExpBytes(0);
    const taskId = newTransferTaskId();
    // 先订阅进度再发请求：引擎会等任务注册，开头几帧不会丢
    const stopProgress = subscribeTransferProgress(connId, taskId, setExpProg);
    try {
      // 由引擎逐表游标读、边读边写文件：行数据不再进 JS 内存。
      // 桌面端走原生保存框 + 引擎直写；浏览器走 File System Access 边收边落盘。
      const res = await exportDataStream(
        connId,
        {
          database: database || undefined,
          schema: tableSchema,
          tables: list,
          format,
          maxRows: n,
          taskId,
        },
        {
          suggestedName: suggestedExportDataName(database, format, list),
          onProgress: setExpBytes,
        }
      );
      if (res.canceled) {
        message.info("已取消导出");
        return;
      }
      if (!res.streamed) {
        if (!res.blob) throw new Error("导出结果为空");
        saveBlob(res.filename, res.blob);
      }
      const where = res.path ? `已保存到 ${res.path}` : `→ ${res.filename}`;
      const rowsPart = res.rows > 0 ? ` / ${res.rows.toLocaleString()} 行` : "";
      const failedPart =
        res.failed && res.failed.length > 0
          ? `，${res.failed.length} 张表失败：${res.failed.join("、")}`
          : "";
      message.success({
        content: `已导出 ${res.tables || list.length} 张表${rowsPart} ${where}（${fmtBytes(res.bytes)}${
          res.streamed ? "" : "，内存下载"
        }）${failedPart}${res.path ? "（点击定位文件）" : ""}`,
        onClick: res.path ? () => void revealFile(res.path!) : undefined,
      });
      await new Promise((r) => setTimeout(r, 600));
      onClose();
    } catch (e) {
      toastError("导出失败", e);
    } finally {
      stopProgress();
      setBusy(false);
      setExpProg(null);
    }
  };

  /* ---------------- 3. 运行 SQL 文件 ---------------- */
  const pickSqlFile = async (f: File) => {
    try {
      // 8MB 以内本地切分，能给出「切分出 N 条语句」的预览；
      // 更大的文件不读进浏览器内存，整份直接流式上传，由引擎边收边切边执行。
      if (f.size > 8 * 1024 * 1024) {
        setSqlFile({ name: f.name, size: f.size, file: f });
      } else {
        const text = await f.text();
        const stmts = splitSqlStatements(text, dbType);
        setSqlFile({ name: f.name, size: f.size, file: f, text, stmts });
        if (stmts.length === 0) message.warning("文件里没有可执行的 SQL 语句");
      }
      setSqlResult(null);
      setSentPct(0);
    } catch (e) {
      toastError("读取 SQL 文件失败", e);
    }
  };

  const doRunSql = async () => {
    if (!sqlFile) {
      message.warning("请先选择 .sql 文件");
      return;
    }
    setBusy(true);
    setSentPct(0);
    setRunProg(null);
    const taskId = newTransferTaskId();
    const stopProgress = subscribeTransferProgress(connId, taskId, setRunProg);
    try {
      const res = await importSqlFile(connId, sqlFile.file, {
        database: database || undefined,
        schema: schema || undefined,
        stopOnError,
        mergeRows,
        taskId,
        onProgress: (sent, total) => setSentPct(total ? Math.round((sent / total) * 100) : 0),
      });
      setSqlResult(res);
      if (res.failed === 0) {
        const merged = res.batches && res.batches < res.statements ? `，合并下发 ${res.batches} 条` : "";
        message.success(`已执行 ${res.executed} 条语句${merged}（${res.elapsedMs} ms）`);
      } else message.warning(`执行 ${res.executed} 条，失败 ${res.failed} 条`);
    } catch (e) {
      toastError("执行失败", e);
    } finally {
      stopProgress();
      setBusy(false);
    }
  };

  /* ---------------- 4. 导入表数据 ---------------- */
  const pickDataFile = async (f: File) => {
    try {
      const ext = f.name.split(".").pop()?.toLowerCase() ?? "";
      const base = f.name.replace(/\.[^.]+$/, "");
      const found: ParsedDataset[] =
        ext === "zip"
          ? await readZipDatasets(await f.arrayBuffer())
          : ext === "xlsx" || ext === "xls"
            ? await readExcelDatasets(await f.arrayBuffer())
            : ext === "json"
              ? parseJsonDatasets(await f.text())
              : ext === "xml"
                ? parseXmlDatasets(await f.text())
                : [{ source: f.name, table: base, rows: parseCsv(await f.text()) }];
      setFileName(f.name);
      setDatasets(found);
      setImportResult(null);
      // 目标表初值：清单/文件名里的表名能对上就用它，否则留空等用户选
      const next = found.map((d) => {
        if (d.table && tables.some((t) => t.name === d.table)) return d.table;
        return found.length === 1 ? defaultTable ?? "" : "";
      });
      setTargets(next);
      await refreshPlans(found, next);
      if (found.length > 1) {
        const auto = next.filter(Boolean).length;
        message.success(`识别到 ${found.length} 张表，已自动匹配 ${auto} 张目标表`);
      }
    } catch (e) {
      toastError("解析文件失败", e);
    }
  };

  /** 按「数据集 + 目标表」重算列映射；解析不出来就置 null（导入时会再试一次） */
  const refreshPlans = async (ds: ParsedDataset[], tg: string[]) => {
    const out = await Promise.all(
      ds.map(async (d, i) => {
        const t = tg[i];
        if (!t) return null;
        try {
          const cols = await listColumns(connId, tableSchema, t);
          return buildImportPlan(cols as ColumnMeta[], d.rows.headers);
        } catch {
          return null;
        }
      })
    );
    setPlans(out);
  };

  const setTargetAt = (i: number, table: string) => {
    const next = [...targets];
    next[i] = table;
    setTargets(next);
    if (datasets) void refreshPlans(datasets, next);
  };

  const doImportData = async () => {
    if (!datasets || datasets.length === 0) {
      message.warning("请先选择数据文件");
      return;
    }
    const missing = datasets.filter((_, i) => !targets[i]);
    if (missing.length > 0) {
      message.warning(`还有 ${missing.length} 个数据集没选目标表`);
      return;
    }
    setBusy(true);
    setImportResult(null);
    let inserted = 0;
    let failed = 0;
    const errors: string[] = [];
    const parts: Array<{ table: string; inserted: number; failed: number }> = [];
    try {
      for (let i = 0; i < datasets.length; i++) {
        const d = datasets[i];
        const table = targets[i];
        setImpIndex({ i, total: datasets.length, table });
        let p = plans[i];
        if (!p) {
          try {
            const cols = await listColumns(connId, tableSchema, table);
            p = buildImportPlan(cols as ColumnMeta[], d.rows.headers);
          } catch (e) {
            errors.push(`${d.source} → ${table}：读取表结构失败（${e instanceof Error ? e.message : String(e)}）`);
            continue;
          }
        }
        if (p.columns.length === 0) {
          errors.push(`${d.source} → ${table}：文件表头与该表列名不匹配`);
          continue;
        }
        setImpProg(null);
        const taskId = newTransferTaskId();
        const stopProgress = subscribeTransferProgress(connId, taskId, setImpProg);
        try {
          const res = await insertRowsBatch(connId, {
            schema: tableSchema,
            table,
            columns: p.columns.map((m) => m.column.name),
            rows: d.rows.rows.map((row) =>
              p!.columns.map((m) => coerceImportValue(row[m.fileIndex], m.column, dbType))
            ),
            chunk,
            taskId,
          });
          inserted += res.inserted;
          failed += res.failed;
          // 先记成功，再记错误明细，避免明细字段异常时把整表结果丢掉
          parts.push({ table, inserted: res.inserted, failed: res.failed });
          (res.errors ?? []).slice(0, 5).forEach((e) => errors.push(`${table}: ${e}`));
        } catch (e) {
          errors.push(`${d.source} → ${table}：${e instanceof Error ? e.message : String(e)}`);
        } finally {
          stopProgress();
        }
      }
      setImportResult({ inserted, failed, errors, parts });
      if (failed === 0 && errors.length === 0) {
        message.success(`已导入 ${parts.length} 张表 / ${inserted} 行`);
      } else if (inserted > 0) {
        message.warning(`导入 ${inserted} 行，失败或跳过 ${Math.max(failed, errors.length)} 处`);
      } else {
        message.error("导入失败，请看下方明细");
      }
    } catch (e) {
      toastError("导入失败", e);
    } finally {
      setBusy(false);
      setImpIndex(null);
    }
  };

  /** 导入表数据：已写行 / 全部数据集总行（多表时按整体算） */
  const impPercent = (() => {
    if (!datasets || datasets.length === 0) return undefined;
    if (!impProg && !impIndex) return undefined;
    const totalRows = datasets.reduce((s, d) => s + d.rows.rows.length, 0);
    if (totalRows === 0) return undefined;
    const doneRows = impIndex
      ? datasets.slice(0, impIndex.i).reduce((s, d) => s + d.rows.rows.length, 0)
      : 0;
    const cur = impProg && impProg.totalRows > 0 ? Math.min(impProg.rows, impProg.totalRows) : 0;
    return Math.min(100, ((doneRows + cur) / totalRows) * 100);
  })();

  /* ---------------- 进度条数值 ---------------- */
  /** 转储进度：优先按「已导出行 / 预计总行」算，没有行数估算时退化成按表计 */
  const dumpPercent = (() => {
    const p = dumpProg;
    if (!p) return undefined;
    if (p.totalRows > 0) return Math.min(100, (p.rows / p.totalRows) * 100);
    if (p.tableTotal > 0) {
      const slot = p.finished ? p.tableTotal : Math.max(0, p.tableIndex - 1);
      return Math.min(100, (slot / p.tableTotal) * 100);
    }
    return undefined;
  })();

  /** 执行脚本进度：按「已读字节 / 文件总字节」算（总量由前端传给引擎） */
  const runPercent = (() => {
    const p = runProg;
    if (!p) {
      return sentPct > 0 && sentPct < 100 ? sentPct : undefined;
    }
    if (p.totalBytes > 0) return Math.min(100, (p.bytesRead / p.totalBytes) * 100);
    return undefined;
  })();

  const modeHint: Record<TransferMode, string> = {
    dump: "整库或多选表导出为 .sql：结构 + 数据，带 DROP TABLE / CREATE DATABASE 选项（后端流式生成）。",
    exportData:
      "多张表一次性导出成一个文件：Excel 多 sheet（附 _meta 映射）、CSV 打 zip（附 metadata.json）、JSON/XML 每表一个 key、HTML 按库/表分级、SQL 合成一个 .sql。",
    runSql: "把 .sql 脚本执行到目标库：按分号切分，可选择遇错继续或立即停止。",
    importData:
      "CSV / zip / JSON / XML / Excel 导入：一个文件里的多张表会逐个列出来，各自的 sheet 名或清单表名自动匹配目标表，列名自动映射。",
  };

  return (
    <Modal
      open={open}
      title="导入 / 导出"
      onCancel={onClose}
      footer={null}
      destroyOnHidden
      width={720}
    >
      <div className="space-y-3 pt-1">
        <Segmented<TransferMode>
          block
          value={mode}
          onChange={(v) => setMode(v)}
          options={[
            { label: "转储 SQL 文件", value: "dump" },
            { label: "导出表数据", value: "exportData" },
            { label: "运行 SQL 文件", value: "runSql" },
            { label: "导入表数据", value: "importData" },
          ]}
        />
        <p className="text-xs text-content-faint">{modeHint[mode]}</p>

        {/* 库 / 模式：所有模式共用 */}
        <div className="grid grid-cols-2 gap-2">
          <label className="flex items-center gap-2">
            <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">库</span>
            <Select
              showSearch
              value={database || undefined}
              onChange={(v) => {
                setDatabase(v);
                setSelected([]);
                setPlans([]);
                setTargets((prev) => prev.map(() => ""));
              }}
              placeholder="当前连接默认库"
              style={{ width: "100%" }}
              optionFilterProp="label"
              options={dbs.map((d) => ({ label: d, value: d }))}
            />
          </label>
          {(dbType === "postgresql" || schemas.length > 1) && (
            <label className="flex items-center gap-2">
              <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">模式</span>
              <Select
                value={schema || undefined}
                onChange={(v) => {
                  setSchema(v ?? "");
                  setSelected([]);
                  setPlans([]);
                  setTargets((prev) => prev.map(() => ""));
                }}
                placeholder={dbType === "postgresql" ? "public" : "全部模式"}
                style={{ width: "100%" }}
                allowClear
                options={schemas.map((s) => ({ label: s, value: s }))}
              />
            </label>
          )}
        </div>

        {/* 1. 转储 */}
        {mode === "dump" && (
          <>
            <div className="flex items-start gap-2">
              <span className="mt-1 w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">范围</span>
              <div className="flex-1 space-y-2">
                <Radio.Group value={scope} onChange={(e) => setScope(e.target.value)}>
                  <Radio value="all">整库（{loading ? "…" : `${schemaTables.length} 张表`}）</Radio>
                  <Radio value="pick">指定表</Radio>
                </Radio.Group>
                {scope === "pick" && (
                  <Select
                    mode="multiple"
                    showSearch
                    loading={loading}
                    value={selected}
                    onChange={setSelected}
                    placeholder="选择要导出的表（可多选）"
                    style={{ width: "100%" }}
                    optionFilterProp="label"
                    maxTagCount="responsive"
                    options={targetTableList}
                  />
                )}
              </div>
            </div>
            <div className="flex items-center gap-4">
              <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">内容</span>
              <Checkbox checked={structure} onChange={(e) => setStructure(e.target.checked)}>
                表结构
              </Checkbox>
              <Checkbox checked={data} onChange={(e) => setData(e.target.checked)}>
                表数据
              </Checkbox>
            </div>
            <div className="flex items-center gap-4">
              <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">选项</span>
              <Checkbox checked={dropTable} onChange={(e) => setDropTable(e.target.checked)}>
                DROP TABLE IF EXISTS
              </Checkbox>
              <Checkbox checked={createDatabase} onChange={(e) => setCreateDatabase(e.target.checked)}>
                CREATE DATABASE IF NOT EXISTS
              </Checkbox>
            </div>
            <div className="flex items-center gap-2">
              <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">INSERT</span>
              <Segmented
                size="small"
                value={oneRowPerInsert ? "row" : "batch"}
                onChange={(v) => setOneRowPerInsert(v === "row")}
                options={[
                  { label: "批量合并（文件小、导入快）", value: "batch" },
                  { label: "一条记录一行（Navicat 风格）", value: "row" },
                ]}
              />
            </div>
            {!oneRowPerInsert && (
              <div className="flex items-center gap-2">
                <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">批量</span>
                <InputNumber
                  min={1}
                  max={5000}
                  value={batchRows}
                  onChange={(v) => setBatchRows(Number(v) || 100)}
                  style={{ width: 120 }}
                />
                <span className="text-xs text-content-faint">每条 INSERT 合并的行数</span>
              </div>
            )}
            {busy && (
              <ProgressRow
                percent={dumpPercent}
                text={
                  dumpProg
                    ? `${dumpProg.stage || "导出中"}${dumpProg.table ? ` · ${dumpProg.table}` : ""}${
                        dumpProg.tableTotal ? `（${dumpProg.tableIndex}/${dumpProg.tableTotal} 张表）` : ""
                      }`
                    : "正在准备导出…"
                }
                hint={[
                  dumpProg && dumpProg.rows > 0 ? `已导出 ${dumpProg.rows.toLocaleString()} 行` : "",
                  dumpProg && dumpProg.totalRows > 0 && !dumpProg.finished
                    ? `共预计 ${dumpProg.totalRows.toLocaleString()} 行`
                    : "",
                  dumpProg && dumpProg.bytesOut > 0
                    ? `已写 ${fmtBytes(dumpProg.bytesOut)}`
                    : dumpBytes > 0
                      ? `已接收 ${fmtBytes(dumpBytes)}`
                      : "",
                  dumpProg ? fmtRate(dumpProg.rows, dumpProg.elapsedMs) : "",
                  dumpProg ? fmtEta(dumpProg.rows, dumpProg.totalRows, dumpProg.elapsedMs) : "",
                  isDesktopShell()
                    ? "引擎直写磁盘"
                    : canStreamToDisk()
                      ? "边收边落盘"
                      : "当前浏览器不支持流式落盘",
                ]
                  .filter(Boolean)
                  .join(" · ")}
                status={dumpProg?.finished ? (dumpProg.error ? "exception" : "success") : "active"}
              />
            )}
            <div className="flex justify-end gap-2 pt-1">
              <Button onClick={onClose} disabled={busy}>
                取消
              </Button>
              <Button type="primary" loading={busy} onClick={() => void doDump()}>
                导出 .sql
              </Button>
            </div>
          </>
        )}

        {/* 2. 导出表数据 */}
        {mode === "exportData" && (
          <>
            <div className="flex items-start gap-2">
              <span className="mt-1 w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">范围</span>
              <div className="flex-1 space-y-2">
                <Radio.Group value={scope} onChange={(e) => setScope(e.target.value)}>
                  <Radio value="all">全部表（{loading ? "…" : `${schemaTables.length} 张`}）</Radio>
                  <Radio value="pick">指定表</Radio>
                </Radio.Group>
                {scope === "pick" && (
                  <Select
                    mode="multiple"
                    showSearch
                    loading={loading}
                    value={selected}
                    onChange={setSelected}
                    placeholder="选择要导出的表（可多选）"
                    style={{ width: "100%" }}
                    optionFilterProp="label"
                    maxTagCount="responsive"
                    options={targetTableList}
                  />
                )}
              </div>
            </div>
            <div className="flex items-center gap-2">
              <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">格式</span>
              <Select
                value={format}
                onChange={(v) => setFormat(v as ExportFormat)}
                style={{ width: 260 }}
                options={[
                  { label: "CSV（逗号分隔）", value: "csv" },
                  { label: "JSON（对象数组）", value: "json" },
                  { label: "XML", value: "xml" },
                  { label: "HTML（网页表格）", value: "html" },
                  { label: "SQL（INSERT 语句）", value: "sql" },
                  { label: "Excel（.xlsx）", value: "xlsx" },
                ]}
              />
              <span className="text-sm text-content-secondary">每表行数</span>
              <Input
                value={limit}
                onChange={(e) => setLimit(e.target.value)}
                style={{ width: 120 }}
              />
            </div>
            {busy && (
              <ProgressRow
                percent={
                  expProg && expProg.totalRows > 0
                    ? (expProg.rows / expProg.totalRows) * 100
                    : expProg && expProg.tableTotal > 0
                      ? (expProg.tableIndex / expProg.tableTotal) * 100
                      : undefined
                }
                text={
                  expProg
                    ? `${expProg.stage || "导出中"}${expProg.table ? ` · ${expProg.table}` : ""}${
                        expProg.tableTotal ? `（${expProg.tableIndex}/${expProg.tableTotal} 张表）` : ""
                      }`
                    : "正在准备导出…"
                }
                hint={[
                  expProg && expProg.rows > 0 ? `已导出 ${expProg.rows.toLocaleString()} 行` : "",
                  expProg && expProg.totalRows > 0 && !expProg.finished
                    ? `共预计 ${expProg.totalRows.toLocaleString()} 行`
                    : "",
                  expProg && expProg.bytesOut > 0
                    ? `已写 ${fmtBytes(expProg.bytesOut)}`
                    : expBytes > 0
                      ? `已接收 ${fmtBytes(expBytes)}`
                      : "",
                  expProg ? fmtRate(expProg.rows, expProg.elapsedMs) : "",
                  expProg ? fmtEta(expProg.rows, expProg.totalRows, expProg.elapsedMs) : "",
                  isDesktopShell()
                    ? "引擎直写磁盘"
                    : canStreamToDisk()
                      ? "边收边落盘"
                      : "当前浏览器不支持流式落盘",
                ]
                  .filter(Boolean)
                  .join(" · ")}
                status={expProg?.finished ? (expProg.error ? "exception" : "success") : "active"}
              />
            )}
            <div className="flex justify-end gap-2 pt-1">
              <Button onClick={onClose}>取消</Button>
              <Button type="primary" loading={busy} onClick={() => void doExportData()}>
                导出
              </Button>
            </div>
          </>
        )}

        {/* 3. 运行 SQL 文件 */}
        {mode === "runSql" && (
          <>
            <div className="flex items-center gap-2">
              <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">脚本</span>
              <input
                type="file"
                accept=".sql,.txt"
                disabled={busy}
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  if (f) void pickSqlFile(f);
                  e.target.value = "";
                }}
                className="block w-full cursor-pointer rounded-lg border border-line bg-surface px-3 py-2 text-sm text-content file:mr-3 file:cursor-pointer file:rounded file:border-0 file:bg-primary file:px-3 file:py-1 file:text-white"
              />
            </div>
            {sqlFile && (
              <div className="flex flex-wrap items-center gap-2 text-xs text-content-secondary">
                <Tag color="blue">{sqlFile.name}</Tag>
                <span>
                  {sqlFile.size > 1024 * 1024
                    ? `${(sqlFile.size / 1024 / 1024).toFixed(1)} MB`
                    : `${(sqlFile.size / 1024).toFixed(1)} KB`}
                </span>
                <span>·</span>
                {sqlFile.stmts ? (
                  <span>切分出 {sqlFile.stmts.length} 条语句</span>
                ) : (
                  <span>大文件流式上传，由引擎边收边执行</span>
                )}
              </div>
            )}
            <div className="flex items-center gap-2">
              <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">合并</span>
              <InputNumber
                min={0}
                max={5000}
                value={mergeRows}
                onChange={(v) => setMergeRows(Number(v) || 0)}
                style={{ width: 120 }}
              />
              <span className="text-xs text-content-faint">
                连续的「一条记录一条 INSERT」会按此行数合并下发，0 = 逐条执行
              </span>
            </div>
            {busy && (
              <ProgressRow
                percent={runPercent}
                text={
                  runProg
                    ? `${runProg.stage || "执行中"}${runProg.totalBytes > 0 && sentPct >= 100 ? " · 脚本已接收完" : ""}`
                    : sentPct >= 100
                      ? "脚本已上传，等待引擎执行…"
                      : "正在上传脚本…"
                }
                hint={
                  runProg
                    ? [
                        `已执行 ${runProg.statements.toLocaleString()} 条`,
                        runProg.batches ? `下发 ${runProg.batches.toLocaleString()} 条` : "",
                        runProg.rows ? `写入 ${runProg.rows.toLocaleString()} 行` : "",
                        runProg.totalBytes > 0
                          ? `读取 ${fmtBytes(runProg.bytesRead)} / ${fmtBytes(runProg.totalBytes)}`
                          : runProg.bytesRead > 0
                            ? `读取 ${fmtBytes(runProg.bytesRead)}`
                            : "",
                        fmtByteRate(runProg.bytesRead, runProg.elapsedMs),
                        fmtEta(runProg.bytesRead, runProg.totalBytes, runProg.elapsedMs),
                        runProg.failed ? `失败 ${runProg.failed}` : "",
                      ]
                        .filter(Boolean)
                        .join(" · ")
                    : `上传 ${sentPct}%`
                }
                status={runProg?.finished ? (runProg.error ? "exception" : "success") : "active"}
              />
            )}
            <Checkbox checked={stopOnError} onChange={(e) => setStopOnError(e.target.checked)}>
              遇错立即停止（默认继续执行后续语句）
            </Checkbox>
            {sqlResult && (
              <Alert
                type={sqlResult.failed ? "warning" : "success"}
                showIcon
                message={`执行完成：成功 ${sqlResult.executed} / 共 ${sqlResult.statements} 条，失败 ${sqlResult.failed} 条，耗时 ${sqlResult.elapsedMs} ms${
                  sqlResult.batches && sqlResult.batches < sqlResult.statements
                    ? `（合并为 ${sqlResult.batches} 条下发）`
                    : ""
                }`}
                description={
                  sqlResult.errors.length > 0 && (
                    <div className="max-h-32 space-y-1 overflow-auto text-xs">
                      {sqlResult.errors.map((e) => (
                        <div key={e.index}>
                          <span className="text-danger">#{e.index}</span> {e.statement}
                          <div className="text-content-faint">{e.error}</div>
                        </div>
                      ))}
                    </div>
                  )
                }
              />
            )}
            <div className="flex justify-end gap-2 pt-1">
              <Button onClick={onClose}>关闭</Button>
              <Button type="primary" loading={busy} disabled={!sqlFile} onClick={() => void doRunSql()}>
                执行脚本
              </Button>
            </div>
          </>
        )}

        {/* 4. 导入表数据 */}
        {mode === "importData" && (
          <>
            <div className="flex items-center gap-2">
              <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">文件</span>
              <input
                type="file"
                accept=".csv,.json,.xml,.xlsx,.xls,.zip"
                disabled={busy}
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  if (f) void pickDataFile(f);
                  e.target.value = "";
                }}
                className="block w-full cursor-pointer rounded-lg border border-line bg-surface px-3 py-2 text-sm text-content file:mr-3 file:cursor-pointer file:rounded file:border-0 file:bg-primary file:px-3 file:py-1 file:text-white"
              />
            </div>
            {datasets && datasets.length > 0 && (
              <div className="rounded-lg border border-line bg-surface-2 p-3 text-xs text-content-secondary">
                <div className="flex flex-wrap items-center gap-2">
                  <Tag color="blue">{fileName}</Tag>
                  <span>
                    {datasets.length > 1 ? `${datasets.length} 张表 · ` : ""}共{" "}
                    {datasets.reduce((s, d) => s + d.rows.rows.length, 0).toLocaleString()} 行
                  </span>
                </div>
                {datasets.length > 1 && (
                  <p className="mt-1 text-content-faint">
                    多表文件已按清单 / sheet 名自动匹配目标表，可逐个改成别的表再导入。
                  </p>
                )}
              </div>
            )}
            {datasets && datasets.length > 0 && (
              <div className="max-h-64 overflow-auto rounded-lg border border-line">
                <table className="w-full text-xs">
                  <thead className="sticky top-0 bg-surface-2 text-content-secondary">
                    <tr>
                      <th className="px-2 py-1.5 text-left font-medium">数据来源</th>
                      <th className="px-2 py-1.5 text-right font-medium">行</th>
                      <th className="px-2 py-1.5 text-right font-medium">列</th>
                      <th className="px-2 py-1.5 text-left font-medium">目标表</th>
                      <th className="px-2 py-1.5 text-left font-medium">映射</th>
                    </tr>
                  </thead>
                  <tbody>
                    {datasets.map((d, i) => {
                      const p = plans[i];
                      const matched = p ? p.columns.length : 0;
                      return (
                        <tr key={`${d.source}-${i}`} className="border-t border-line">
                          <td className="px-2 py-1.5">
                            <span className="text-content">{d.source}</span>
                            {d.schema && <span className="ml-1 text-content-faint">({d.schema})</span>}
                          </td>
                          <td className="px-2 py-1.5 text-right tabular-nums text-content-secondary">
                            {d.rows.rows.length.toLocaleString()}
                          </td>
                          <td className="px-2 py-1.5 text-right tabular-nums text-content-secondary">
                            {d.rows.headers.length}
                          </td>
                          <td className="px-2 py-1.5">
                            <Select
                              showSearch
                              size="small"
                              loading={loading}
                              value={targets[i] || undefined}
                              onChange={(v) => setTargetAt(i, v)}
                              placeholder="选择目标表"
                              style={{ width: 180 }}
                              optionFilterProp="label"
                              options={targetTableList}
                            />
                          </td>
                          <td className="px-2 py-1.5">
                            {!targets[i] ? (
                              <span className="text-content-faint">待选</span>
                            ) : matched === 0 ? (
                              <span className="text-warning">列名不匹配</span>
                            ) : (
                              <span className="text-success">
                                匹配 {matched}/{d.rows.headers.length} 列
                              </span>
                            )}
                            {p && p.ignoredHeaders.length > 0 && (
                              <div className="text-content-faint">忽略：{p.ignoredHeaders.join("、")}</div>
                            )}
                            {p && p.skippedColumns.length > 0 && (
                              <div className="text-content-faint">跳过自增：{p.skippedColumns.join("、")}</div>
                            )}
                            {p && p.missingColumns.length > 0 && (
                              <div className="text-content-faint">默认值：{p.missingColumns.join("、")}</div>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
            <div className="flex items-center gap-2">
              <span className="w-14 shrink-0 whitespace-nowrap text-sm text-content-secondary">批量</span>
              <InputNumber
                min={1}
                max={2000}
                value={chunk}
                onChange={(v) => setChunk(Number(v) || 200)}
                style={{ width: 120 }}
              />
              <span className="text-xs text-content-faint">每个 INSERT 合并的行数</span>
            </div>
            {importResult && (
              <Alert
                type={importResult.failed || importResult.errors.length ? "warning" : "success"}
                showIcon
                message={`导入完成：${importResult.parts.length} 张表，成功 ${importResult.inserted.toLocaleString()} 行${
                  importResult.failed ? `，失败 ${importResult.failed.toLocaleString()} 行` : ""
                }`}
                description={
                  <div className="max-h-28 overflow-auto text-xs text-content-faint">
                    {importResult.parts.map((p) => (
                      <div key={p.table}>
                        {p.table}：{p.inserted.toLocaleString()} 行
                        {p.failed ? ` · 失败 ${p.failed}` : ""}
                      </div>
                    ))}
                    {importResult.errors.slice(0, 10).map((e, i) => (
                      <div key={`e-${i}`} className="text-warning">
                        {e}
                      </div>
                    ))}
                  </div>
                }
              />
            )}
            {busy && (
              <ProgressRow
                percent={impPercent}
                text={`正在写入 ${impIndex?.table || ""}…${
                  impProg?.stage && impProg.stage !== "写入表数据" ? ` · ${impProg.stage}` : ""
                }`}
                hint={[
                  impIndex && impIndex.total > 1 ? `第 ${impIndex.i + 1}/${impIndex.total} 张表` : "",
                  impProg && impProg.rows > 0 ? `本表已写入 ${impProg.rows.toLocaleString()} 行` : "",
                  impProg && impProg.totalRows > 0 ? `本表共 ${impProg.totalRows.toLocaleString()} 行` : "",
                  impProg ? fmtRate(impProg.rows, impProg.elapsedMs) : "",
                  impProg ? fmtEta(impProg.rows, impProg.totalRows, impProg.elapsedMs) : "",
                  impProg && impProg.failed > 0 ? `失败 ${impProg.failed}` : "",
                  !impProg && datasets ? `按每批 ${chunk} 行合并下发` : "",
                ]
                  .filter(Boolean)
                  .join(" · ")}
                status={impProg?.finished ? (impProg.error ? "exception" : "success") : "active"}
              />
            )}
            <div className="flex justify-end gap-2 pt-1">
              <Button onClick={onClose}>关闭</Button>
              <Button
                type="primary"
                loading={busy}
                disabled={!datasets || datasets.length === 0 || targets.some((t) => !t)}
                onClick={() => void doImportData()}
              >
                开始导入
              </Button>
            </div>
          </>
        )}

        {needPick && scope === "pick" && selected.length === 0 && (
          <p className="text-xs text-content-faint">提示：整库模式默认冲突更少；指定表模式只导出勾选的表。</p>
        )}
      </div>
    </Modal>
  );
}

/** 统一风格的进度块：一行说明 + 一条进度条 + 一行明细。percent 缺省时走不确定态动画。 */
function ProgressRow({
  percent,
  text,
  hint,
  status = "active",
}: {
  percent?: number;
  text: string;
  hint?: string;
  status?: "active" | "success" | "exception";
}) {
  const known = typeof percent === "number" && Number.isFinite(percent);
  return (
    <div className="rounded-lg border border-line bg-surface-2/60 px-3 py-2">
      <div className="mb-1 flex items-center justify-between gap-3 text-xs">
        <span className="truncate text-content-secondary">{text}</span>
        {known && (
          <span className="shrink-0 font-mono tabular-nums text-content-faint">
            {Math.round(Math.min(100, Math.max(0, percent as number)))}%
          </span>
        )}
      </div>
      <Progress
        percent={known ? Math.min(100, Math.max(0, percent as number)) : undefined}
        showInfo={false}
        size="small"
        status={status}
      />
      {hint && <div className="mt-1 text-[11px] leading-4 text-content-faint">{hint}</div>}
    </div>
  );
}

/** 字节数转可读文本（转储进度用） */
function fmtBytes(n: number): string {
  if (n < 1024) return `${Math.round(n)} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MB`;
  return `${(n / 1024 / 1024 / 1024).toFixed(2)} GB`;
}

/** 行处理速率，例如「1.2 万行/秒」「860 行/秒」；采样不足时返回空串 */
function fmtRate(rows: number, elapsedMs: number): string {
  if (!(rows > 0) || !(elapsedMs > 300)) return "";
  const r = rows / (elapsedMs / 1000);
  if (!Number.isFinite(r) || r <= 0) return "";
  if (r >= 10000) return `${(r / 10000).toFixed(1)} 万行/秒`;
  return `${Math.round(r).toLocaleString()} 行/秒`;
}

/** 字节吞吐速率，例如「18.4 MB/s」 */
function fmtByteRate(bytes: number, elapsedMs: number): string {
  if (!(bytes > 0) || !(elapsedMs > 300)) return "";
  const bps = bytes / (elapsedMs / 1000);
  if (!Number.isFinite(bps) || bps <= 0) return "";
  return `${fmtBytes(bps)}/s`;
}

/** 按当前速率推算剩余时间（done/total 单位一致即可）；算不出来返回空串 */
function fmtEta(done: number, total: number, elapsedMs: number): string {
  if (!(done > 0) || !(total > 0) || done >= total || !(elapsedMs > 300)) return "";
  const rate = done / (elapsedMs / 1000);
  if (!(rate > 0)) return "";
  const left = (total - done) / rate;
  if (!Number.isFinite(left) || left <= 0) return "";
  if (left < 1) return "剩余 <1s";
  if (left < 60) return `剩余约 ${Math.ceil(left)}s`;
  const m = Math.floor(left / 60);
  const s = Math.round(left - m * 60);
  return `剩余约 ${m}m${String(s).padStart(2, "0")}s`;
}
