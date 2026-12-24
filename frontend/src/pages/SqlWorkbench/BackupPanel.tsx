import { useCallback, useEffect, useMemo, useRef, useState } from "react";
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
  Switch,
  Table,
  Tabs,
  Tag,
  Upload,
} from "antd";
import {
  Archive,
  Clock,
  Download,
  History,
  PauseCircle,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Trash2,
  UploadCloud,
} from "lucide-react";
import { listConnections } from "../../api/connections";
import {
  cancelBackupHistory,
  deleteBackupHistory,
  deleteBackupPlan,
  downloadBackupHistory,
  listBackupHistory,
  listBackupPlans,
  restoreBackup,
  runBackupPlan,
  saveBackupPlan,
  type BackupHistory,
  type BackupPlan,
  type BackupPlanPayload,
  type RestoreBackupResult,
} from "../../api/backup";
import type { ConnConfig } from "../../types";

interface Props {
  open: boolean;
  onClose: () => void;
  /** 当前 SQL 工作台连接，作为新建计划/恢复的默认目标 */
  connId?: string;
  conn?: ConnConfig;
  database?: string;
  schema?: string;
  onRestored?: () => void;
}

const DB_TYPES = new Set(["mysql", "postgresql", "dm", "clickhouse"]);

const STATUS_META: Record<string, { label: string; color: string }> = {
  running: { label: "执行中", color: "processing" },
  success: { label: "成功", color: "success" },
  failed: { label: "失败", color: "error" },
  cancelled: { label: "已取消", color: "default" },
};

const WEEKDAYS = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];

function formatBytes(n: number) {
  if (!n) return "0 B";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MB`;
  return `${(n / 1024 / 1024 / 1024).toFixed(2)} GB`;
}

function formatTime(ms?: number | string) {
  if (!ms) return "—";
  const d = typeof ms === "number" ? new Date(ms) : new Date(ms);
  if (Number.isNaN(d.getTime())) return "—";
  const pad = (v: number) => String(v).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

function scheduleText(p: BackupPlan) {
  const hm = `${String(p.hour ?? 0).padStart(2, "0")}:${String(p.minute ?? 0).padStart(2, "0")}`;
  if (p.frequency === "hourly") return `每小时第 ${p.minute ?? 0} 分`;
  if (p.frequency === "weekly") return `每${WEEKDAYS[p.weekday ?? 1] ?? "周一"} ${hm}`;
  return `每天 ${hm}`;
}

function parseTables(json: string): string[] {
  try {
    const arr = JSON.parse(json || "[]");
    return Array.isArray(arr) ? arr.map(String) : [];
  } catch {
    return [];
  }
}

function planToPayload(p: BackupPlan): BackupPlanPayload {
  return {
    name: p.name,
    connId: p.connId,
    database: p.database,
    schema: p.schema,
    include: p.include ?? [],
    exclude: p.exclude ?? [],
    format: p.format || "sql",
    structure: p.structure,
    data: p.data,
    dropTable: p.dropTable,
    maxRows: p.maxRows || 0,
    frequency: p.frequency || "daily",
    hour: p.hour ?? 2,
    minute: p.minute ?? 0,
    weekday: p.weekday ?? 1,
    keep: p.keep || 7,
    outputDir: p.outputDir || "",
    enabled: p.enabled,
  };
}

/* ---------------------------- 计划编辑弹窗 ---------------------------- */

interface PlanEditorProps {
  open: boolean;
  plan?: BackupPlan | null;
  connections: ConnConfig[];
  defaultConnId?: string;
  defaultDatabase?: string;
  defaultSchema?: string;
  onCancel: () => void;
  onSaved: () => void;
}

function PlanEditorModal({
  open,
  plan,
  connections,
  defaultConnId,
  defaultDatabase,
  defaultSchema,
  onCancel,
  onSaved,
}: PlanEditorProps) {
  const { message } = App.useApp();
  const [form, setForm] = useState<BackupPlanPayload>(() => emptyPlan());
  const [saving, setSaving] = useState(false);

  function emptyPlan(): BackupPlanPayload {
    return {
      name: "",
      connId: defaultConnId || connections[0]?.id || "",
      database: defaultDatabase || "",
      schema: defaultSchema || "",
      include: [],
      exclude: [],
      format: "sql",
      structure: true,
      data: true,
      dropTable: false,
      maxRows: 0,
      frequency: "daily",
      hour: 2,
      minute: 0,
      weekday: 1,
      keep: 7,
      outputDir: "",
      enabled: true,
    };
  }

  useEffect(() => {
    if (!open) return;
    if (plan) {
      setForm(planToPayload(plan));
    } else {
      const c = connections.find((x) => x.id === defaultConnId);
      setForm({
        ...emptyPlan(),
        database: defaultDatabase || c?.database || "",
        schema: defaultSchema || "",
      });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, plan?.id]);

  const patch = (p: Partial<BackupPlanPayload>) => setForm((f) => ({ ...f, ...p }));

  const submit = async () => {
    if (!form.name.trim()) {
      message.warning("请输入备份计划名称");
      return;
    }
    if (!form.connId) {
      message.warning("请选择要备份的数据库连接");
      return;
    }
    if (!form.structure && !form.data) {
      message.warning("请至少选择备份「结构」或「数据」");
      return;
    }
    setSaving(true);
    try {
      await saveBackupPlan(
        {
          ...form,
          name: form.name.trim(),
          include: form.include.map((s) => s.trim()).filter(Boolean),
          exclude: form.exclude.map((s) => s.trim()).filter(Boolean),
          outputDir: form.outputDir.trim(),
        },
        plan?.id
      );
      message.success(plan ? "备份计划已更新" : "备份计划已创建");
      onSaved();
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "保存备份计划失败");
    } finally {
      setSaving(false);
    }
  };

  const defaultDirHint =
    plan?.defaultDir || "服务端配置目录/backups（standalone / 桌面端由后端决定）";

  return (
    <Modal
      open={open}
      title={plan ? `编辑备份计划 · ${plan.name}` : "新建备份计划"}
      onCancel={onCancel}
      onOk={() => void submit()}
      okText={plan ? "保存" : "创建"}
      confirmLoading={saving}
      width={780}
      destroyOnHidden
    >
      <div className="grid grid-cols-2 gap-x-4 gap-y-3 pt-2 text-xs">
        <div className="col-span-2">
          <div className="mb-1 text-content-faint">计划名称</div>
          <Input
            size="small"
            value={form.name}
            placeholder="例如：核心库每日备份"
            onChange={(e) => patch({ name: e.target.value })}
          />
        </div>
        <div>
          <div className="mb-1 text-content-faint">连接</div>
          <Select
            size="small"
            className="w-full"
            showSearch
            optionFilterProp="label"
            value={form.connId || undefined}
            options={connections.map((c) => ({ value: c.id, label: `${c.name}（${c.type}）` }))}
            onChange={(v) => {
              const c = connections.find((x) => x.id === v);
              patch({ connId: v, database: c?.database || form.database });
            }}
          />
        </div>
        <div>
          <div className="mb-1 text-content-faint">输出目录（留空使用默认目录）</div>
          <Input
            size="small"
            value={form.outputDir}
            placeholder={`默认：${defaultDirHint}`}
            onChange={(e) => patch({ outputDir: e.target.value })}
          />
        </div>
        <div>
          <div className="mb-1 text-content-faint">数据库（MySQL / ClickHouse 必填；PG 可指定跨库）</div>
          <Input
            size="small"
            value={form.database}
            placeholder="留空使用连接默认库"
            onChange={(e) => patch({ database: e.target.value })}
          />
        </div>
        <div>
          <div className="mb-1 text-content-faint">模式 / Schema（PG / 达梦）</div>
          <Input
            size="small"
            value={form.schema}
            placeholder="留空使用默认模式"
            onChange={(e) => patch({ schema: e.target.value })}
          />
        </div>
        <div>
          <div className="mb-1 text-content-faint">包含表（逗号分隔，支持 * 或 %，留空为全部表）</div>
          <Input
            size="small"
            value={form.include.join(", ")}
            placeholder="例如：user_%, order_*"
            onChange={(e) => patch({ include: e.target.value.split(/[,\n]/).map((s) => s.trim()).filter(Boolean) })}
          />
        </div>
        <div>
          <div className="mb-1 text-content-faint">排除表（逗号分隔，支持 * 或 %）</div>
          <Input
            size="small"
            value={form.exclude.join(", ")}
            placeholder="例如：*_log, tmp_*"
            onChange={(e) => patch({ exclude: e.target.value.split(/[,\n]/).map((s) => s.trim()).filter(Boolean) })}
          />
        </div>

        <div className="col-span-2 mt-1 flex flex-wrap items-center gap-x-5 gap-y-2 rounded-lg border border-line bg-surface px-3 py-2">
          <Checkbox checked={form.structure} onChange={(e) => patch({ structure: e.target.checked })}>
            备份结构（DDL）
          </Checkbox>
          <Checkbox checked={form.data} onChange={(e) => patch({ data: e.target.checked })}>
            备份数据（INSERT）
          </Checkbox>
          <Checkbox checked={form.dropTable} onChange={(e) => patch({ dropTable: e.target.checked })}>
            包含 DROP TABLE IF EXISTS
          </Checkbox>
          <span className="flex items-center gap-1.5 text-content-faint">
            每表最大行数
            <InputNumber
              size="small"
              min={0}
              max={100000000}
              value={form.maxRows}
              onChange={(v) => patch({ maxRows: Number(v) || 0 })}
              className="w-24"
            />
            <span>0 为不限</span>
          </span>
          <span className="flex items-center gap-1.5 text-content-faint">
            格式
            <Select
              size="small"
              className="w-28"
              value={form.format}
              onChange={(v) => patch({ format: v })}
              options={[
                { value: "sql", label: ".sql" },
                { value: "sql.gz", label: ".sql.gz" },
              ]}
            />
          </span>
        </div>

        <div className="col-span-2 mt-1 rounded-lg border border-line bg-surface px-3 py-2">
          <div className="mb-2 flex items-center gap-2 text-content-secondary">
            <Clock className="h-3.5 w-3.5" />
            调度与保留
          </div>
          <div className="flex flex-wrap items-end gap-3">
            <div>
              <div className="mb-1 text-content-faint">频率</div>
              <Select
                size="small"
                className="w-28"
                value={form.frequency}
                onChange={(v) => patch({ frequency: v })}
                options={[
                  { value: "hourly", label: "每小时" },
                  { value: "daily", label: "每天" },
                  { value: "weekly", label: "每周" },
                ]}
              />
            </div>
            {form.frequency === "weekly" && (
              <div>
                <div className="mb-1 text-content-faint">星期</div>
                <Select
                  size="small"
                  className="w-24"
                  value={form.weekday}
                  onChange={(v) => patch({ weekday: v })}
                  options={WEEKDAYS.map((label, value) => ({ value, label }))}
                />
              </div>
            )}
            {form.frequency !== "hourly" && (
              <div>
                <div className="mb-1 text-content-faint">时</div>
                <InputNumber
                  size="small"
                  min={0}
                  max={23}
                  value={form.hour}
                  onChange={(v) => patch({ hour: Number(v) || 0 })}
                  className="w-20"
                />
              </div>
            )}
            <div>
              <div className="mb-1 text-content-faint">分</div>
              <InputNumber
                size="small"
                min={0}
                max={59}
                value={form.minute}
                onChange={(v) => patch({ minute: Number(v) || 0 })}
                className="w-20"
              />
            </div>
            <div>
              <div className="mb-1 text-content-faint">保留份数</div>
              <InputNumber
                size="small"
                min={1}
                max={500}
                value={form.keep}
                onChange={(v) => patch({ keep: Number(v) || 7 })}
                className="w-20"
              />
            </div>
            <span className="flex items-center gap-2 pb-0.5">
              <Switch
                size="small"
                checked={form.enabled}
                onChange={(v) => patch({ enabled: v })}
              />
              <span className="text-content-secondary">启用定时调度</span>
            </span>
          </div>
        </div>
      </div>
    </Modal>
  );
}

/* ---------------------------- 恢复弹窗 ---------------------------- */

interface RestoreState {
  open: boolean;
  history?: BackupHistory | null;
  file?: File | null;
}

interface RestoreEditorProps {
  state: RestoreState;
  connections: ConnConfig[];
  defaultConnId?: string;
  defaultDatabase?: string;
  defaultSchema?: string;
  onCancel: () => void;
  onDone: () => void;
}

function RestoreModal({
  state,
  connections,
  defaultConnId,
  defaultDatabase,
  defaultSchema,
  onCancel,
  onDone,
}: RestoreEditorProps) {
  const { message } = App.useApp();
  const [connId, setConnId] = useState(defaultConnId || "");
  const [database, setDatabase] = useState(defaultDatabase || "");
  const [schema, setSchema] = useState(defaultSchema || "");
  const [tables, setTables] = useState("");
  const [stopOnError, setStopOnError] = useState(true);
  const [file, setFile] = useState<File | null>(null);
  const [running, setRunning] = useState(false);
  const [result, setResult] = useState<RestoreBackupResult | null>(null);

  useEffect(() => {
    if (!state.open) return;
    setConnId(state.history?.connId || defaultConnId || connections[0]?.id || "");
    setDatabase(defaultDatabase || "");
    setSchema(defaultSchema || "");
    setTables("");
    setStopOnError(true);
    setFile(null);
    setResult(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state.open, state.history?.id]);

  const isUpload = !state.history;

  const submit = async () => {
    if (!connId) {
      message.warning("请选择恢复目标连接");
      return;
    }
    if (isUpload && !file) {
      message.warning("请选择要恢复的 .sql 或 .sql.gz 备份文件");
      return;
    }
    setRunning(true);
    setResult(null);
    try {
      const res = await restoreBackup({
        connId,
        database: database.trim() || undefined,
        schema: schema.trim() || undefined,
        tables: tables.trim() || undefined,
        stopOnError,
        historyId: state.history?.id,
        file: isUpload ? file ?? undefined : undefined,
      });
      setResult(res);
      if (res.failed > 0 || res.errors.length > 0) {
        message.warning(`恢复完成，但有 ${res.failed} 条语句失败，请查看错误明细`);
      } else {
        message.success(`恢复完成：执行 ${res.applied} 条语句，写入 ${res.rows} 行`);
      }
      onDone();
    } catch (e: any) {
      const msg =
        e?.response?.data?.error ?? e?.message ?? "恢复请求失败";
      message.error(msg);
    } finally {
      setRunning(false);
    }
  };

  return (
    <Modal
      open={state.open}
      title={
        <span className="flex items-center gap-2">
          <RotateCcw className="h-4 w-4" />
          从{isUpload ? "上传文件" : "备份历史"}恢复
        </span>
      }
      onCancel={onCancel}
      width={720}
      destroyOnHidden
      footer={
        <div className="flex items-center justify-end gap-2">
          <Button onClick={onCancel}>关闭</Button>
          <Button
            danger
            type="primary"
            loading={running}
            onClick={() => void submit()}
          >
            开始恢复
          </Button>
        </div>
      }
    >
      <div className="space-y-3 pt-1 text-xs">
        <Alert
          type="warning"
          showIcon
          message="逻辑备份恢复会覆盖/写入目标库对象与数据，请确认目标连接、库与模式无误；恢复前会再次进行二次确认。逻辑备份不等同于物理备份 / PITR。"
        />
        {state.history ? (
          <div className="rounded-lg border border-line bg-surface px-3 py-2">
            <div className="text-content-secondary">
              来源：{state.history.fileName || state.history.id}
            </div>
            <div className="mt-1 text-content-faint">
              连接：{state.history.connName || state.history.connId} · 格式：
              {state.history.format} · 大小：{formatBytes(state.history.fileSize)} · 完成于{" "}
              {formatTime(state.history.finishedAt || state.history.startedAt)}
            </div>
          </div>
        ) : (
          <div>
            <div className="mb-1 text-content-faint">备份文件（.sql / .sql.gz，自动识别 gzip）</div>
            <Upload
              accept=".sql,.gz"
              maxCount={1}
              fileList={file ? [{ uid: "restore-file", name: file.name, status: "done" }] : []}
              beforeUpload={(f) => {
                setFile(f as File);
                return false;
              }}
              onRemove={() => {
                setFile(null);
                return false;
              }}
            >
              <Button size="small" icon={<UploadCloud className="h-3.5 w-3.5" />}>
                选择备份文件
              </Button>
            </Upload>
          </div>
        )}
        <div className="grid grid-cols-3 gap-3">
          <div>
            <div className="mb-1 text-content-faint">目标连接</div>
            <Select
              size="small"
              className="w-full"
              showSearch
              optionFilterProp="label"
              value={connId || undefined}
              options={connections.map((c) => ({ value: c.id, label: `${c.name}（${c.type}）` }))}
              onChange={(v) => setConnId(v)}
            />
          </div>
          <div>
            <div className="mb-1 text-content-faint">目标数据库（可留空）</div>
            <Input
              size="small"
              value={database}
              placeholder="默认使用连接库"
              onChange={(e) => setDatabase(e.target.value)}
            />
          </div>
          <div>
            <div className="mb-1 text-content-faint">目标模式 / Schema（可留空）</div>
            <Input
              size="small"
              value={schema}
              placeholder="默认使用默认模式"
              onChange={(e) => setSchema(e.target.value)}
            />
          </div>
        </div>
        <div>
          <div className="mb-1 text-content-faint">
            仅恢复指定表（逗号或换行分隔；留空恢复备份中的全部对象）
          </div>
          <Input.TextArea
            rows={2}
            value={tables}
            placeholder="例如：users, orders"
            onChange={(e) => setTables(e.target.value)}
          />
        </div>
        <div className="flex items-center gap-2">
          <Checkbox checked={stopOnError} onChange={(e) => setStopOnError(e.target.checked)}>
            遇到错误立即停止（建议开启）
          </Checkbox>
          <span className="text-[11px] text-content-faint">
            恢复会跳过 CREATE/DROP DATABASE、USE、SET 等库级切换语句
          </span>
        </div>

        {result && (
          <div className="space-y-2 rounded-lg border border-line bg-surface p-3">
            <div className="flex flex-wrap gap-x-4 gap-y-1 text-content-secondary">
              <span>语句总数：{result.statements}</span>
              <span className="text-green-600">已执行：{result.applied}</span>
              <span>跳过：{result.skipped}</span>
              <span className={result.failed ? "text-danger" : ""}>失败：{result.failed}</span>
              <span>写入行数：{result.rows}</span>
              <span>耗时：{result.elapsedMs} ms</span>
            </div>
            {result.tables.length > 0 && (
              <div className="text-content-secondary">涉及表：{result.tables.join(", ")}</div>
            )}
            {result.errors.length > 0 && (
              <pre className="max-h-40 overflow-auto rounded border border-danger/40 bg-danger-subtle p-2 font-mono text-[11px] text-danger">
                {result.errors.join("\n")}
              </pre>
            )}
          </div>
        )}
      </div>
    </Modal>
  );
}

/* ---------------------------- 主面板 ---------------------------- */

export default function BackupPanel({
  open,
  onClose,
  connId,
  conn,
  database,
  schema,
  onRestored,
}: Props) {
  const { message, modal } = App.useApp();
  const [tab, setTab] = useState("plans");
  const [plans, setPlans] = useState<BackupPlan[]>([]);
  const [history, setHistory] = useState<BackupHistory[]>([]);
  const [connections, setConnections] = useState<ConnConfig[]>([]);
  const [loading, setLoading] = useState(false);
  const [historyLoading, setHistoryLoading] = useState(false);
  const [editor, setEditor] = useState<{ open: boolean; plan?: BackupPlan | null }>({ open: false });
  const [restore, setRestore] = useState<RestoreState>({ open: false });
  const [runningPlanId, setRunningPlanId] = useState("");
  const [downloadingId, setDownloadingId] = useState("");
  const timerRef = useRef<number | null>(null);

  const loadConnections = useCallback(async () => {
    try {
      const all = await listConnections();
      setConnections(
        all.filter((c) => c.category === "database" || DB_TYPES.has(c.type))
      );
    } catch {
      setConnections([]);
    }
  }, []);

  const loadPlans = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const list = await listBackupPlans();
      setPlans(list);
    } catch (e: any) {
      if (!silent) message.error(e?.response?.data?.error ?? "读取备份计划失败");
    } finally {
      if (!silent) setLoading(false);
    }
  }, [message]);

  const loadHistory = useCallback(async (silent = false) => {
    if (!silent) setHistoryLoading(true);
    try {
      const list = await listBackupHistory({ connId: connId || undefined });
      setHistory(list);
    } catch (e: any) {
      if (!silent) message.error(e?.response?.data?.error ?? "读取备份历史失败");
    } finally {
      if (!silent) setHistoryLoading(false);
    }
  }, [connId, message]);

  const reload = useCallback(async (silent = false) => {
    await Promise.all([loadPlans(silent), loadHistory(silent)]);
  }, [loadPlans, loadHistory]);

  useEffect(() => {
    if (!open) return;
    void loadConnections();
    void reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, connId]);

  // 有 running 历史时自动轮询刷新
  useEffect(() => {
    if (!open) return;
    const hasRunning = history.some((h) => h.status === "running");
    if (!hasRunning) return;
    timerRef.current = window.setInterval(() => {
      void reload(true);
    }, 1500);
    return () => {
      if (timerRef.current) window.clearInterval(timerRef.current);
      timerRef.current = null;
    };
  }, [open, history, reload]);

  const historyPlanName = useMemo(() => {
    const m = new Map<string, string>();
    for (const p of plans) m.set(p.id, p.name);
    return m;
  }, [plans]);

  const togglePlan = async (p: BackupPlan, enabled: boolean) => {
    try {
      await saveBackupPlan({ ...planToPayload(p), enabled }, p.id);
      message.success(enabled ? "已启用定时调度" : "已停用定时调度");
      void loadPlans(true);
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "更新计划失败");
    }
  };

  const runNow = async (p: BackupPlan) => {
    setRunningPlanId(p.id);
    try {
      await runBackupPlan(p.id);
      message.success(`备份任务已启动：${p.name}`);
      setTab("history");
      void reload(true);
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "启动备份失败");
    } finally {
      setRunningPlanId("");
    }
  };

  const removePlan = (p: BackupPlan) => {
    modal.confirm({
      title: `删除备份计划「${p.name}」`,
      content: "仅删除计划配置，不会删除已生成的备份文件；已生成的历史仍可在「备份历史」中下载或恢复。",
      okText: "删除",
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await deleteBackupPlan(p.id);
          message.success("备份计划已删除");
          void loadPlans(true);
        } catch (e: any) {
          message.error(e?.response?.data?.error ?? "删除备份计划失败");
        }
      },
    });
  };

  const cancelHistory = async (h: BackupHistory) => {
    try {
      await cancelBackupHistory(h.id);
      message.success("已请求取消，正在清理临时文件");
      void loadHistory(true);
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "取消备份失败");
    }
  };

  const removeHistory = (h: BackupHistory) => {
    modal.confirm({
      title: "删除备份记录",
      content: `将删除记录及对应的备份文件「${h.fileName || h.id}」，此操作不可恢复。`,
      okText: "删除",
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await deleteBackupHistory(h.id);
          message.success("备份记录已删除");
          void loadHistory(true);
        } catch (e: any) {
          message.error(e?.response?.data?.error ?? "删除备份记录失败");
        }
      },
    });
  };

  const download = async (h: BackupHistory) => {
    setDownloadingId(h.id);
    try {
      const name = await downloadBackupHistory(h.id);
      message.success(`已开始下载 ${name}`);
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "下载备份文件失败");
    } finally {
      setDownloadingId("");
    }
  };

  const planColumns = [
    {
      title: "计划",
      dataIndex: "name",
      width: 170,
      render: (v: string, r: BackupPlan) => (
        <div className="leading-tight">
          <div className="font-medium text-content">{v}</div>
          <div className="text-[11px] text-content-faint">{r.connName || r.connId}</div>
        </div>
      ),
    },
    {
      title: "目标",
      key: "scope",
      width: 150,
      render: (_: unknown, r: BackupPlan) => (
        <div className="font-mono text-[11px] leading-tight text-content-secondary">
          <div>{r.database || "默认库"}</div>
          <div>{r.schema || "默认模式"}</div>
        </div>
      ),
    },
    {
      title: "内容",
      key: "content",
      width: 150,
      render: (_: unknown, r: BackupPlan) => (
        <div className="space-y-1">
          <div className="flex flex-wrap gap-1">
            {r.structure && <Tag>结构</Tag>}
            {r.data && <Tag>数据</Tag>}
            {r.dropTable && <Tag color="orange">DROP</Tag>}
            <Tag color="blue">{r.format || "sql"}</Tag>
          </div>
          {(r.include?.length > 0 || r.exclude?.length > 0) && (
            <div className="truncate text-[11px] text-content-faint">
              {r.include?.length > 0 ? `含：${r.include.join(", ")}` : ""}
              {r.include?.length > 0 && r.exclude?.length > 0 ? " · " : ""}
              {r.exclude?.length > 0 ? `排：${r.exclude.join(", ")}` : ""}
            </div>
          )}
        </div>
      ),
    },
    {
      title: "调度",
      key: "schedule",
      width: 150,
      render: (_: unknown, r: BackupPlan) => (
        <div className="leading-tight">
          <div className="text-xs text-content">{scheduleText(r)}</div>
          <div className="text-[11px] text-content-faint">
            {r.enabled ? `下次：${formatTime(r.nextRunAt)}` : "未启用调度"}
          </div>
        </div>
      ),
    },
    {
      title: "保留",
      dataIndex: "keep",
      width: 64,
      render: (v: number) => <span>{v} 份</span>,
    },
    {
      title: "启用",
      key: "enabled",
      width: 64,
      render: (_: unknown, r: BackupPlan) => (
        <Switch size="small" checked={r.enabled} onChange={(v) => void togglePlan(r, v)} />
      ),
    },
    {
      title: "操作",
      key: "actions",
      width: 210,
      render: (_: unknown, r: BackupPlan) => (
        <div className="flex items-center gap-1">
          <Button
            size="small"
            type="link"
            icon={<Play className="h-3.5 w-3.5" />}
            loading={runningPlanId === r.id}
            onClick={() => void runNow(r)}
          >
            运行
          </Button>
          <Button size="small" type="link" onClick={() => setEditor({ open: true, plan: r })}>
            编辑
          </Button>
          <Button
            size="small"
            type="link"
            danger
            icon={<Trash2 className="h-3.5 w-3.5" />}
            onClick={() => removePlan(r)}
          >
            删除
          </Button>
        </div>
      ),
    },
  ];

  const historyColumns = [
    {
      title: "状态",
      dataIndex: "status",
      width: 92,
      render: (v: string) => {
        const meta = STATUS_META[v] ?? { label: v, color: "default" };
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      title: "备份文件 / 计划",
      key: "file",
      width: 230,
      render: (_: unknown, r: BackupHistory) => (
        <div className="leading-tight">
          <div className="truncate font-mono text-[11px] text-content" title={r.fileName}>
            {r.fileName || "（未生成文件）"}
          </div>
          <div className="truncate text-[11px] text-content-faint">
            {historyPlanName.get(r.planId) || (r.planId ? r.planId.slice(0, 8) : "临时任务")} ·{" "}
            {r.connName || r.connId}
          </div>
        </div>
      ),
    },
    {
      title: "触发",
      dataIndex: "triggerType",
      width: 72,
      render: (v: string) => (v === "schedule" ? "定时" : "手动"),
    },
    {
      title: "开始时间",
      dataIndex: "startedAt",
      width: 150,
      render: (v: number) => formatTime(v),
    },
    {
      title: "耗时 / 大小",
      key: "size",
      width: 110,
      render: (_: unknown, r: BackupHistory) => (
        <div className="leading-tight text-[11px] text-content-secondary">
          <div>{r.elapsedMs ? `${(r.elapsedMs / 1000).toFixed(2)} s` : "—"}</div>
          <div>{r.status === "success" ? formatBytes(r.fileSize) : "—"}</div>
        </div>
      ),
    },
    {
      title: "表",
      dataIndex: "tablesJson",
      width: 90,
      render: (v: string, r: BackupHistory) => {
        const tables = parseTables(v);
        if (r.error) {
          return (
            <span className="block max-w-[220px] truncate text-[11px] text-danger" title={r.error}>
              {r.error}
            </span>
          );
        }
        return (
          <span title={tables.join(", ")} className="text-[11px] text-content-secondary">
            {tables.length ? `${tables.length} 张` : "—"}
          </span>
        );
      },
    },
    {
      title: "操作",
      key: "actions",
      width: 230,
      render: (_: unknown, r: BackupHistory) => (
        <div className="flex items-center gap-0.5">
          {r.status === "success" && (
            <>
              <Button
                size="small"
                type="link"
                icon={<Download className="h-3.5 w-3.5" />}
                loading={downloadingId === r.id}
                onClick={() => void download(r)}
              >
                下载
              </Button>
              <Button
                size="small"
                type="link"
                icon={<RotateCcw className="h-3.5 w-3.5" />}
                onClick={() => setRestore({ open: true, history: r })}
              >
                恢复
              </Button>
            </>
          )}
          {r.status === "running" && (
            <Button
              size="small"
              type="link"
              icon={<PauseCircle className="h-3.5 w-3.5" />}
              onClick={() => void cancelHistory(r)}
            >
              取消
            </Button>
          )}
          <Button
            size="small"
            type="link"
            danger
            icon={<Trash2 className="h-3.5 w-3.5" />}
            onClick={() => removeHistory(r)}
          >
            删除
          </Button>
        </div>
      ),
    },
  ];

  const plansTab = (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Button
          size="small"
          type="primary"
          icon={<Plus className="h-3.5 w-3.5" />}
          onClick={() => setEditor({ open: true, plan: null })}
        >
          新建备份计划
        </Button>
        <Button
          size="small"
          icon={<RefreshCw className="h-3.5 w-3.5" />}
          loading={loading}
          onClick={() => void reload()}
        >
          刷新
        </Button>
        <span className="text-[11px] text-content-faint">
          逻辑备份：导出 .sql / .sql.gz 到服务端备份目录；默认按计划保留最近 N 份成功备份。
        </span>
      </div>
      <Table<BackupPlan>
        size="small"
        rowKey="id"
        loading={loading}
        dataSource={plans}
        columns={planColumns}
        pagination={{ pageSize: 8, showSizeChanger: false, hideOnSinglePage: true }}
        locale={{ emptyText: "还没有备份计划，点击「新建备份计划」按小时/每天/每周定时备份" }}
      />
    </div>
  );

  const historyTab = (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Button
          size="small"
          icon={<UploadCloud className="h-3.5 w-3.5" />}
          onClick={() => setRestore({ open: true, history: null })}
        >
          上传备份文件恢复
        </Button>
        <Button
          size="small"
          icon={<RefreshCw className="h-3.5 w-3.5" />}
          loading={historyLoading}
          onClick={() => void loadHistory()}
        >
          刷新
        </Button>
        <span className="text-[11px] text-content-faint">
          {connId ? "当前仅显示本连接相关的备份历史；" : ""}
          可从成功备份直接下载或恢复到指定连接/库/模式；失败与取消任务会清理未完成的临时文件。
        </span>
      </div>
      <Table<BackupHistory>
        size="small"
        rowKey="id"
        loading={historyLoading}
        dataSource={history}
        columns={historyColumns}
        pagination={{ pageSize: 8, showSizeChanger: false, hideOnSinglePage: true }}
        locale={{ emptyText: "暂无备份历史" }}
      />
    </div>
  );

  return (
    <>
      <Modal
        open={open}
        onCancel={onClose}
        footer={null}
        width={1180}
        destroyOnHidden
        title={
          <span className="flex items-center gap-2">
            <Archive className="h-4 w-4" />
            备份与恢复
            {conn && <span className="text-xs font-normal text-content-faint">当前连接：{conn.name}</span>}
          </span>
        }
      >
        <Tabs
          activeKey={tab}
          onChange={setTab}
          items={[
            {
              key: "plans",
              label: (
                <span className="flex items-center gap-1">
                  <Clock className="h-3.5 w-3.5" />
                  备份计划
                </span>
              ),
              children: plansTab,
            },
            {
              key: "history",
              label: (
                <span className="flex items-center gap-1">
                  <History className="h-3.5 w-3.5" />
                  备份历史与恢复
                  {history.some((h) => h.status === "running") && <Spin size="small" />}
                </span>
              ),
              children: historyTab,
            },
          ]}
        />
      </Modal>

      <PlanEditorModal
        open={editor.open}
        plan={editor.plan}
        connections={connections}
        defaultConnId={connId}
        defaultDatabase={database}
        defaultSchema={schema}
        onCancel={() => setEditor({ open: false })}
        onSaved={() => {
          setEditor({ open: false });
          void reload(true);
        }}
      />
      <RestoreModal
        state={restore}
        connections={connections}
        defaultConnId={connId}
        defaultDatabase={database}
        defaultSchema={schema}
        onCancel={() => setRestore({ open: false })}
        onDone={() => {
          void loadHistory(true);
          onRestored?.();
        }}
      />
    </>
  );
}