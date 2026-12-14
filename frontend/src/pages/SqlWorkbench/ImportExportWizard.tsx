import { useEffect, useMemo, useState } from "react";
import { App, Modal, Input, Select, Button } from "antd";
import { toastError } from "../../lib/toast";
import {
  listColumns,
  listTables,
  pageTable,
  insertRow,
  execDatabase,
} from "../../api/database";
import type { TableMeta } from "../../api/database";
import { exportRows, parseValue, type ExportFormat } from "./exportFormats";

/**
 * 导入 / 导出向导（全局入口，位于对象导航工具栏「备份」旁）。
 * 表数据页的按钮不绑定当前表，所以这里要用户自己选目标表；
 * 数据页仍保留「导出为 DDL」，那是结构导出，与这里的数据导出不是一回事。
 */
export default function ImportExportWizard({
  open,
  onClose,
  connId,
  db,
  defaultSchema,
  defaultTable,
}: {
  open: boolean;
  onClose: () => void;
  connId: string;
  /** 当前库；达梦为空串也行（单库多模式） */
  db: string;
  defaultSchema?: string;
  defaultTable?: string;
}) {
  const { message } = App.useApp();
  const [mode, setMode] = useState<"export" | "import">("export");
  const [tables, setTables] = useState<TableMeta[]>([]);
  const [loading, setLoading] = useState(false);
  const [schema, setSchema] = useState(defaultSchema ?? "");
  const [table, setTable] = useState(defaultTable ?? "");
  const [format, setFormat] = useState<ExportFormat>("csv");
  const [limit, setLimit] = useState("1000");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!open) return;
    setSchema(defaultSchema ?? "");
    setTable(defaultTable ?? "");
    setLoading(true);
    listTables(connId, db)
      .then((t) => setTables(t ?? []))
      .catch(() => setTables([]))
      .finally(() => setLoading(false));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, connId, db]);

  const schemas = useMemo(
    () => Array.from(new Set(tables.map((t) => t.schema).filter(Boolean))).sort(),
    [tables]
  );
  const schemaTables = useMemo(
    () => (schema ? tables.filter((t) => t.schema === schema) : tables),
    [tables, schema]
  );

  const doExport = async () => {
    if (!table) {
      message.warning("请先选择表");
      return;
    }
    const n = Math.max(1, Math.min(100000, Number(limit) || 1000));
    setBusy(true);
    try {
      const data = await pageTable(connId, schema, table, 0, n);
      if (data.rows.length === 0) {
        message.warning("该表没有数据可导出");
        return;
      }
      await exportRows(
        table,
        data.columns.map((c) => c.name),
        data.rows,
        format
      );
      message.success(`已导出 ${data.rows.length} 行`);
      onClose();
    } catch (e) {
      toastError("导出失败", e);
    } finally {
      setBusy(false);
    }
  };

  const doImport = async (file: File) => {
    if (!table) {
      message.warning("请先选择表");
      return;
    }
    setBusy(true);
    try {
      const cols = (await listColumns(connId, schema, table))
        .filter((c) => !c.primaryKey)
        .map((c) => c.name);
      const ext = file.name.split(".").pop()?.toLowerCase() ?? "";
      let n = 0;
      if (ext === "sql") {
        const statements = (await file.text())
          .split(/;\s*(?:\r?\n|$)/)
          .map((s) => s.trim())
          .filter(Boolean);
        for (const stmt of statements) await execDatabase(connId, stmt);
        message.success(`已执行 ${statements.length} 条 SQL`);
      } else if (ext === "xlsx" || ext === "xls") {
        const XLSX = await import("xlsx");
        const wb = XLSX.read(await file.arrayBuffer());
        const ws = wb.Sheets[wb.SheetNames[0]];
        const rows = XLSX.utils.sheet_to_json<unknown[]>(ws, { header: 1 });
        if (rows.length < 2) {
          message.warning("文件内容为空");
          return;
        }
        const header = (rows[0] as unknown[]).map((h) => String(h ?? ""));
        const map = cols.map((c) => header.indexOf(c));
        for (const r of rows.slice(1)) {
          const arr = r as unknown[];
          const values = map.map((i) => (i >= 0 ? parseValue(String(arr[i] ?? "")) : null));
          await insertRow(connId, schema, table, cols, values);
          n += 1;
        }
        message.success(`已导入 ${n} 行`);
      } else if (ext === "json") {
        const parsed = JSON.parse(await file.text()) as Record<string, unknown>[];
        if (!Array.isArray(parsed)) {
          message.error("JSON 需为对象数组");
          return;
        }
        for (const obj of parsed) {
          const values = cols.map((c) => parseValue(String(obj[c] ?? "")));
          await insertRow(connId, schema, table, cols, values);
          n += 1;
        }
        message.success(`已导入 ${n} 行`);
      } else {
        const lines = (await file.text()).split(/\r?\n/).filter(Boolean);
        if (lines.length < 2) {
          message.warning("CSV 内容为空");
          return;
        }
        for (const line of lines.slice(1)) {
          const values = line.split(",").map((v) => parseValue(v.replace(/^"|"$/g, "")));
          await insertRow(connId, schema, table, cols, values);
          n += 1;
        }
        message.success(`已导入 ${n} 行`);
      }
      onClose();
    } catch (e) {
      toastError("导入失败", e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      title="导入 / 导出向导"
      onCancel={onClose}
      footer={null}
      destroyOnHidden
      width={560}
    >
      <div className="space-y-4 pt-2">
        <div className="flex items-center gap-2">
          <span className="w-16 shrink-0 text-sm text-content-secondary">方式</span>
          <Select
            value={mode}
            onChange={(v) => setMode(v)}
            style={{ width: 160 }}
            options={[
              { label: "导出数据", value: "export" },
              { label: "导入数据", value: "import" },
            ]}
          />
        </div>

        {schemas.length > 1 && (
          <div className="flex items-center gap-2">
            <span className="w-16 shrink-0 text-sm text-content-secondary">模式</span>
            <Select
              value={schema}
              onChange={(v) => {
                setSchema(v);
                setTable("");
              }}
              style={{ width: "100%" }}
              options={[
                { label: "全部模式", value: "" },
                ...schemas.map((s) => ({ label: s, value: s })),
              ]}
            />
          </div>
        )}

        <div className="flex items-center gap-2">
          <span className="w-16 shrink-0 text-sm text-content-secondary">表</span>
          <Select
            showSearch
            loading={loading}
            value={table || undefined}
            onChange={setTable}
            placeholder="选择目标表"
            style={{ width: "100%" }}
            optionFilterProp="label"
            options={schemaTables.map((t) => ({
              label: t.schema ? `${t.schema}.${t.name}` : t.name,
              value: t.name,
            }))}
          />
        </div>

        {mode === "export" ? (
          <>
            <div className="flex items-center gap-2">
              <span className="w-16 shrink-0 text-sm text-content-secondary">格式</span>
              <Select
                value={format}
                onChange={(v) => setFormat(v as ExportFormat)}
                style={{ width: "100%" }}
                options={[
                  { label: "CSV（逗号分隔）", value: "csv" },
                  { label: "JSON（对象数组）", value: "json" },
                  { label: "XML", value: "xml" },
                  { label: "HTML（网页表格）", value: "html" },
                  { label: "SQL（INSERT 语句）", value: "sql" },
                  { label: "Excel（.xlsx）", value: "xlsx" },
                ]}
              />
            </div>
            <div className="flex items-center gap-2">
              <span className="w-16 shrink-0 text-sm text-content-secondary">行数</span>
              <Input
                value={limit}
                onChange={(e) => setLimit(e.target.value)}
                suffix="上限"
                style={{ width: 160 }}
              />
              <span className="text-xs text-content-faint">最多 100000 行</span>
            </div>
            <div className="flex justify-end gap-2 pt-1">
              <Button onClick={onClose}>取消</Button>
              <Button type="primary" loading={busy} onClick={() => void doExport()}>
                导出
              </Button>
            </div>
          </>
        ) : (
          <>
            <div className="flex items-center gap-2">
              <span className="w-16 shrink-0 text-sm text-content-secondary">文件</span>
              <input
                type="file"
                accept=".csv,.json,.sql,.xlsx,.xls"
                disabled={busy}
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  if (f) void doImport(f);
                  e.target.value = "";
                }}
                className="block w-full cursor-pointer rounded-lg border border-line bg-surface px-3 py-2 text-sm text-content file:mr-3 file:cursor-pointer file:rounded file:border-0 file:bg-primary file:px-3 file:py-1 file:text-white"
              />
            </div>
            <p className="text-xs text-content-faint">
              支持 CSV / JSON / SQL / Excel(.xlsx)，CSV 与 Excel 首行需为列名；主键列自动跳过。
            </p>
            {busy && <p className="text-xs text-primary">正在导入…</p>}
          </>
        )}
      </div>
    </Modal>
  );
}
