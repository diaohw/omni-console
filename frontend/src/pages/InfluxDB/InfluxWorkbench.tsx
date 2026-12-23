import { useEffect, useMemo, useState } from "react";
import { App, Button, Dropdown, Input, Select, Tabs, Tag } from "antd";
import {
  AlertTriangle,
  ChevronDown,
  Clock,
  Copy,
  Database,
  Eraser,
  Play,
  RefreshCw,
  Search,
  Trash2,
} from "lucide-react";
import CodeEditor from "../../components/common/CodeEditor";
import ColumnPicker, { useColumnChoice } from "../../components/domain/ColumnPicker";
import Pager from "../../components/domain/Pager";
import { errText, toastError } from "../../lib/toast";
import {
  influxDelete,
  influxMeasurements,
  influxQuery,
  influxSchema,
  influxWrite,
} from "../../api/influxdb";
import type { InfluxBucketStat, InfluxQueryResult, InfluxSchema } from "../../api/influxdb";

type WorkMode = "query" | "write" | "delete";

const PAGE_SIZE_OPTIONS = [
  { value: 20, label: "20 条/页" },
  { value: 50, label: "50 条/页" },
  { value: 100, label: "100 条/页" },
];

const PRECISION_OPTIONS = [
  { value: "ns", label: "纳秒 (ns)" },
  { value: "us", label: "微秒 (us)" },
  { value: "ms", label: "毫秒 (ms)" },
  { value: "s", label: "秒 (s)" },
];

const TEMPLATE_ITEMS = [
  { key: "recent", label: "最近 1 小时数据" },
  { key: "mean", label: "按分钟聚合（mean）" },
  { key: "count", label: "按 Measurement 计数" },
];

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

function retentionLabel(seconds: number): string {
  if (!seconds || seconds <= 0) return "永久保留";
  const days = Math.floor(seconds / 86400);
  if (days >= 1) {
    const hours = Math.floor((seconds % 86400) / 3600);
    return hours ? `${days} 天 ${hours} 小时` : `${days} 天`;
  }
  const hours = Math.floor(seconds / 3600);
  if (hours >= 1) {
    const minutes = Math.floor((seconds % 3600) / 60);
    return minutes ? `${hours} 小时 ${minutes} 分钟` : `${hours} 小时`;
  }
  const minutes = Math.floor(seconds / 60);
  return minutes >= 1 ? `${minutes} 分钟` : `${seconds} 秒`;
}

function bucketTypeLabel(type?: string): string {
  if (!type) return "—";
  if (type === "system") return "系统";
  if (type === "user") return "用户";
  return type;
}

/** 本地时间 → datetime-local 输入框接受的值（YYYY-MM-DDTHH:mm，本机时区）。 */
function toLocalInput(d: Date): string {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

/** Flux 里引用 tag 的写法：普通标识符用 r.name，特殊字符用 r["name"]。 */
function tagAccessor(name: string): string {
  return /^[A-Za-z_][A-Za-z0-9_]*$/.test(name) ? `r.${name}` : `r[${JSON.stringify(name)}]`;
}

function baseQuery(bucket: string): string {
  return [
    `from(bucket: ${JSON.stringify(bucket)})`,
    "  |> range(start: -1h)",
    "  |> limit(n: 100)",
  ].join("\n");
}

function measurementQuery(bucket: string, measurement: string): string {
  return [
    `from(bucket: ${JSON.stringify(bucket)})`,
    "  |> range(start: -1h)",
    `  |> filter(fn: (r) => r._measurement == ${JSON.stringify(measurement)})`,
    "  |> limit(n: 100)",
  ].join("\n");
}

function allMeasurementsQuery(bucket: string): string {
  return [
    `from(bucket: ${JSON.stringify(bucket)})`,
    "  |> range(start: -1h)",
    '  |> keep(columns: ["_measurement"])',
    "  |> group()",
    '  |> distinct(column: "_measurement")',
  ].join("\n");
}

function meanTemplate(bucket: string, measurement: string): string {
  const lines = [`from(bucket: ${JSON.stringify(bucket)})`, "  |> range(start: -1h)"];
  if (measurement) {
    lines.push(`  |> filter(fn: (r) => r._measurement == ${JSON.stringify(measurement)})`);
  }
  lines.push("  |> aggregateWindow(every: 1m, fn: mean, createEmpty: false)");
  return lines.join("\n");
}

function countTemplate(bucket: string, measurement: string): string {
  const lines = [`from(bucket: ${JSON.stringify(bucket)})`, "  |> range(start: -1h)"];
  if (measurement) {
    lines.push(`  |> filter(fn: (r) => r._measurement == ${JSON.stringify(measurement)})`);
  }
  lines.push('  |> count(column: "_value")');
  return lines.join("\n");
}

function draftKey(connId: string, bucket: string): string {
  return `omni.influx.draft.${connId}.${bucket}`;
}

function readDraft(connId: string, bucket: string): string | null {
  try {
    const v = sessionStorage.getItem(draftKey(connId, bucket));
    return v && v.trim() ? v : null;
  } catch {
    return null;
  }
}

function measurementKey(connId: string, bucket: string): string {
  return `omni.influx.measurement.${connId}.${bucket}`;
}

/** 从 Flux 草稿中读取 _measurement 字面量过滤，避免恢复草稿后 Schema 面板指向别的 Measurement。 */
function measurementFromQuery(queryText: string | null): string {
  if (!queryText) return "";
  const m = /(?:r\.)?_measurement\s*==\s*"((?:[^"\\]|\\.)*)"/.exec(queryText);
  if (!m) return "";
  try {
    const parsed: unknown = JSON.parse(`"${m[1]}"`);
    return typeof parsed === "string" ? parsed : "";
  } catch {
    return "";
  }
}

/** 恢复草稿时优先跟随草稿里的 _measurement，其次用上次记住的选择。 */
function readMeasurementHint(connId: string, bucket: string): string {
  const fromDraft = measurementFromQuery(readDraft(connId, bucket));
  if (fromDraft) return fromDraft;
  try {
    return sessionStorage.getItem(measurementKey(connId, bucket)) ?? "";
  } catch {
    return "";
  }
}

/** 结果列集指纹：同一个 Bucket 的不同查询各有各的列选择缓存，避免旧列集把新结果全部过滤掉。 */
function columnsFingerprint(columns: string[]): string {
  let h = 2166136261;
  const src = columns.join("\u0000");
  for (let i = 0; i < src.length; i += 1) {
    h ^= src.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return `${columns.length}-${(h >>> 0).toString(36)}`;
}

export default function InfluxWorkbench({
  connId,
  bucket,
  bucketInfo,
  onChanged,
}: {
  connId: string;
  bucket: string;
  bucketInfo?: InfluxBucketStat;
  onChanged?: () => void;
}) {
  const { message, modal } = App.useApp();
  const [mode, setMode] = useState<WorkMode>("query");

  // ---------- Measurement / Schema 浏览器 ----------
  const [measurements, setMeasurements] = useState<string[]>([]);
  const [measurementsLoading, setMeasurementsLoading] = useState(true);
  const [measurementsError, setMeasurementsError] = useState("");
  const [measurementKeyword, setMeasurementKeyword] = useState("");
  const [measurementsTick, setMeasurementsTick] = useState(0);
  const [activeMeasurement, setActiveMeasurement] = useState("");
  const [measurementHint] = useState(() => readMeasurementHint(connId, bucket));
  const [schema, setSchema] = useState<InfluxSchema | null>(null);
  const [schemaLoading, setSchemaLoading] = useState(false);
  const [schemaError, setSchemaError] = useState("");

  // ---------- 查询 ----------
  const [query, setQuery] = useState(() => readDraft(connId, bucket) ?? baseQuery(bucket));
  const [queryTouched, setQueryTouched] = useState(() => Boolean(readDraft(connId, bucket)));
  const [querying, setQuerying] = useState(false);
  const [result, setResult] = useState<InfluxQueryResult | null>(null);
  const [queryError, setQueryError] = useState("");
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(50);

  // ---------- 写入 ----------
  const [data, setData] = useState("");
  const [precision, setPrecision] = useState("ns");
  const [writing, setWriting] = useState(false);
  const [writeError, setWriteError] = useState("");

  // ---------- 数据管理 ----------
  const [start, setStart] = useState(() => toLocalInput(new Date(Date.now() - 3600_000)));
  const [stop, setStop] = useState(() => toLocalInput(new Date()));
  const [predicate, setPredicate] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState("");
  const [deleteResult, setDeleteResult] = useState("");

  // 拉取 Measurement 列表；刷新后若原选中项还在就保留它
  useEffect(() => {
    let alive = true;
    setMeasurementsLoading(true);
    setMeasurementsError("");
    influxMeasurements(connId, bucket)
      .then((list) => {
        if (!alive) return;
        const names = Array.isArray(list)
          ? list.filter((x): x is string => typeof x === "string")
          : [];
        setMeasurements(names);
        setActiveMeasurement((prev) => {
          const preferred = prev || measurementHint;
          return preferred && names.includes(preferred) ? preferred : names[0] ?? "";
        });
      })
      .catch((e) => {
        if (!alive) return;
        setMeasurementsError(errText(e));
        toastError("加载 Measurement 失败", e);
      })
      .finally(() => {
        if (alive) setMeasurementsLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [connId, bucket, measurementsTick, measurementHint]);

  // 选中 Measurement 后拉取字段与 Tag
  useEffect(() => {
    // 列表还在加载或当前选中项不在列表里时先不拉 schema，避免恢复出的草稿 Measurement 失效时误报错
    if (!activeMeasurement || measurementsLoading || !measurements.includes(activeMeasurement)) {
      setSchema(null);
      setSchemaError("");
      setSchemaLoading(false);
      return;
    }
    let alive = true;
    setSchemaLoading(true);
    setSchemaError("");
    influxSchema(connId, bucket, activeMeasurement)
      .then((s) => {
        if (!alive) return;
        setSchema({
          measurement: s.measurement || activeMeasurement,
          fields: Array.isArray(s.fields) ? s.fields : [],
          tags: Array.isArray(s.tags) ? s.tags : [],
        });
      })
      .catch((e) => {
        if (!alive) return;
        setSchema(null);
        setSchemaError(errText(e));
        toastError("加载 Schema 失败", e);
      })
      .finally(() => {
        if (alive) setSchemaLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [connId, bucket, activeMeasurement, measurementsLoading, measurements]);

  // 默认模板跟随当前 Measurement；用户改过编辑器后不再自动覆盖
  useEffect(() => {
    if (queryTouched || !activeMeasurement) return;
    setQuery(measurementQuery(bucket, activeMeasurement));
  }, [activeMeasurement, queryTouched, bucket]);

  // 每个 Bucket 一份 Flux 草稿，切走再回来还在
  useEffect(() => {
    try {
      if (query) sessionStorage.setItem(draftKey(connId, bucket), query);
      else sessionStorage.removeItem(draftKey(connId, bucket));
    } catch {
      // 存储不可用时只保留内存里的草稿
    }
  }, [query, connId, bucket]);

  // 记住当前 Measurement，刷新/恢复 Flux 草稿时让 Schema 面板与草稿保持一致
  useEffect(() => {
    if (!activeMeasurement) return;
    try {
      sessionStorage.setItem(measurementKey(connId, bucket), activeMeasurement);
    } catch {
      // 存储不可用时只保留内存里的选择
    }
  }, [activeMeasurement, connId, bucket]);

  const filteredMeasurements = useMemo(() => {
    const k = measurementKeyword.trim().toLowerCase();
    return k ? measurements.filter((m) => m.toLowerCase().includes(k)) : measurements;
  }, [measurements, measurementKeyword]);

  const rows = result?.rows ?? [];
  const allColumns = useMemo(() => {
    if (!result) return [];
    if (Array.isArray(result.columns) && result.columns.length > 0) return result.columns;
    const first = result.rows?.[0];
    return first ? Object.keys(first) : [];
  }, [result]);
  const columnCacheKey = useMemo(
    () => `influx:${connId}:${bucket}:${columnsFingerprint(allColumns)}`,
    [connId, bucket, allColumns]
  );
  const { selected: selectedColumns, set: setSelectedColumns, reset: resetColumns } =
    useColumnChoice(columnCacheKey, allColumns, allColumns.length);
  const visibleColumns = selectedColumns;

  const pageCount = Math.max(1, Math.ceil(rows.length / pageSize));
  const safePage = Math.min(page, pageCount - 1);
  const pageRows = rows.slice(safePage * pageSize, (safePage + 1) * pageSize);

  // 结果变少 / 换页大小后，页码越界则回到第一页
  useEffect(() => {
    if (page > 0 && page * pageSize >= rows.length) setPage(0);
  }, [page, pageSize, rows.length]);

  const applyQuery = (next: string) => {
    setQuery(next);
    setQueryTouched(true);
  };

  const generateQuery = () => {
    applyQuery(activeMeasurement ? measurementQuery(bucket, activeMeasurement) : baseQuery(bucket));
  };

  const applyRecent = () => {
    applyQuery(activeMeasurement ? measurementQuery(bucket, activeMeasurement) : baseQuery(bucket));
  };

  const applyAllMeasurements = () => {
    applyQuery(allMeasurementsQuery(bucket));
  };

  const applyTemplate = (key: string) => {
    if (key === "mean") applyQuery(meanTemplate(bucket, activeMeasurement));
    else if (key === "count") applyQuery(countTemplate(bucket, activeMeasurement));
    else applyRecent();
  };

  /** 在 limit 之前插入一个过滤器，保证「先过滤再 limit」；重复过滤不重复插入。 */
  const appendFilter = (expr: string) => {
    const current = query.trim() || baseQuery(bucket);
    if (current.includes(`filter(fn: (r) => ${expr})`)) return;
    const lines = current.split("\n");
    const line = `  |> filter(fn: (r) => ${expr})`;
    const limitIndex = lines.findIndex((l) => /^\s*\|>\s*limit\(/.test(l));
    if (limitIndex >= 0) lines.splice(limitIndex, 0, line);
    else lines.push(line);
    setQuery(lines.join("\n"));
    setQueryTouched(true);
  };

  const copyText = (text: string, label: string) => {
    if (!navigator.clipboard?.writeText) {
      message.error("当前环境不支持复制");
      return;
    }
    navigator.clipboard
      .writeText(text)
      .then(() => message.success(`已复制${label}：${text}`))
      .catch(() => message.error("复制失败"));
  };

  const resetQuery = () => {
    setQuery(activeMeasurement ? measurementQuery(bucket, activeMeasurement) : baseQuery(bucket));
    setQueryTouched(false);
    setResult(null);
    setQueryError("");
    setPage(0);
  };

  const runQuery = () => {
    if (querying) return;
    const text = query.trim();
    if (!text) {
      message.warning("请输入 Flux 查询语句");
      return;
    }
    setQuerying(true);
    setQueryError("");
    influxQuery(connId, text)
      .then((r) => {
        const rRows = Array.isArray(r.rows) ? r.rows : [];
        setResult({
          columns: Array.isArray(r.columns) ? r.columns : [],
          rows: rRows,
          rowCount: typeof r.rowCount === "number" ? r.rowCount : rRows.length,
          durationMs: typeof r.durationMs === "number" ? r.durationMs : 0,
        });
        setPage(0);
      })
      .catch((e) => {
        setResult(null);
        setQueryError(errText(e));
        toastError("查询失败", e);
      })
      .finally(() => setQuerying(false));
  };

  // ---------- 写入 ----------
  const loadSample = () => {
    const ts = (BigInt(Date.now()) * 1000000n).toString();
    setData(`temperature,location=room1 value=23.5 ${ts}`);
    setPrecision("ns");
    setWriteError("");
  };

  const doWrite = () => {
    if (writing) return;
    const text = data.trim();
    if (!text) {
      message.warning("请输入要写入的 Line Protocol 数据");
      return;
    }
    setWriting(true);
    setWriteError("");
    influxWrite(connId, { bucket, data: text, precision })
      .then(() => {
        message.success("已写入");
        onChanged?.();
      })
      .catch((e) => {
        setWriteError(errText(e));
        toastError("写入失败", e);
      })
      .finally(() => setWriting(false));
  };

  // ---------- 数据管理 ----------
  const tzName = useMemo(() => {
    try {
      return Intl.DateTimeFormat().resolvedOptions().timeZone || "本地时区";
    } catch {
      return "本地时区";
    }
  }, []);
  const tzOffset = -new Date().getTimezoneOffset();
  const tzLabel = `UTC${tzOffset >= 0 ? "+" : "-"}${pad2(Math.floor(Math.abs(tzOffset) / 60))}:${pad2(Math.abs(tzOffset) % 60)}`;

  const startMs = start ? new Date(start).getTime() : Number.NaN;
  const stopMs = stop ? new Date(stop).getTime() : Number.NaN;
  const startIso = Number.isFinite(startMs) ? new Date(startMs).toISOString() : "";
  const stopIso = Number.isFinite(stopMs) ? new Date(stopMs).toISOString() : "";

  const resetRange = () => {
    const now = new Date();
    setStart(toLocalInput(new Date(now.getTime() - 3600_000)));
    setStop(toLocalInput(now));
  };

  const doDelete = async () => {
    if (deleting) return;
    const pred = predicate.trim();
    setDeleting(true);
    setDeleteError("");
    setDeleteResult("");
    try {
      await influxDelete(connId, {
        bucket,
        start: new Date(start).toISOString(),
        stop: new Date(stop).toISOString(),
        predicate: pred || undefined,
      });
      message.success("已删除指定时间范围内的数据");
      setDeleteResult(
        `已删除 ${bucket} 在 ${new Date(start).toLocaleString()} 至 ${new Date(stop).toLocaleString()} 之间的数据${
          pred ? `（predicate：${pred}）` : ""
        }。若此前查询过数据，请重新运行查询查看最新结果。`
      );
      onChanged?.();
    } catch (e) {
      setDeleteError(errText(e));
      toastError("删除失败", e);
    } finally {
      setDeleting(false);
    }
  };

  const askDelete = () => {
    if (deleting) return;
    if (!start || !Number.isFinite(startMs)) {
      message.error("请填写有效的开始时间");
      return;
    }
    if (!stop || !Number.isFinite(stopMs)) {
      message.error("请填写有效的结束时间");
      return;
    }
    if (startMs >= stopMs) {
      message.error("开始时间必须早于结束时间");
      return;
    }
    const pred = predicate.trim();
    modal.confirm({
      title: "确认按时间范围删除数据？",
      content: (
        <div className="space-y-1.5 text-xs leading-relaxed">
          <div className="font-medium text-danger">此操作不可恢复，删除后无法找回数据。</div>
          <div>
            Bucket：<span className="font-mono">{bucket}</span>
          </div>
          <div>
            开始：<span className="font-mono">{new Date(startMs).toLocaleString()}</span>
            <div className="font-mono text-[11px] text-content-faint">{startIso}</div>
          </div>
          <div>
            结束：<span className="font-mono">{new Date(stopMs).toLocaleString()}</span>
            <div className="font-mono text-[11px] text-content-faint">{stopIso}</div>
          </div>
          <div className="break-all">
            Predicate：<span className="font-mono">{pred || "（未填写，将删除时间范围内的全部数据）"}</span>
          </div>
        </div>
      ),
      okText: "确认删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: async () => {
        await doDelete();
      },
    });
  };

  const bucketKind = bucketTypeLabel(bucketInfo?.type);
  const retentionText = bucketInfo ? retentionLabel(bucketInfo.retentionSeconds) : "—";

  // ============================ 查询面板 ============================
  const queryPane = (
    <div className="flex flex-col gap-3 xl:flex-row">
      <div className="w-full shrink-0 xl:w-64">
        <div className="rounded-lg border border-line bg-surface-panel">
          <div className="flex items-center justify-between gap-2 border-b border-line px-3 py-2">
            <span className="text-xs font-medium text-content">Measurements</span>
            <span className="flex items-center gap-1">
              <span className="text-[11px] tabular-nums text-content-faint">{measurements.length}</span>
              <button
                type="button"
                title="刷新 Measurement 与 Schema"
                disabled={measurementsLoading}
                onClick={() => setMeasurementsTick((n) => n + 1)}
                className="cursor-pointer rounded p-0.5 text-content-faint hover:bg-surface-raised hover:text-content disabled:cursor-wait"
              >
                <RefreshCw className={`h-3 w-3 ${measurementsLoading ? "animate-spin" : ""}`} />
              </button>
            </span>
          </div>
          <div className="p-2">
            <Input
              size="small"
              allowClear
              value={measurementKeyword}
              onChange={(e) => setMeasurementKeyword(e.target.value)}
              placeholder="搜索 Measurement"
              prefix={<Search className="h-3.5 w-3.5 text-content-faint" />}
            />
          </div>
          <div className="max-h-48 overflow-auto px-1.5 pb-1.5">
            {measurementsLoading && measurements.length === 0 && (
              <div className="px-1.5 py-2 text-[11px] text-content-faint">加载中…</div>
            )}
            {measurementsError && (
              <div className="break-all px-1.5 py-2 text-[11px] text-danger">
                加载失败：{measurementsError}
              </div>
            )}
            {!measurementsLoading && !measurementsError && filteredMeasurements.length === 0 && (
              <div className="px-1.5 py-2 text-[11px] text-content-faint">
                {measurements.length ? "没有匹配的 Measurement" : "该 Bucket 暂无 Measurement"}
              </div>
            )}
            {filteredMeasurements.map((m) => (
              <button
                key={m}
                type="button"
                title={m}
                onClick={() => setActiveMeasurement(m)}
                className={`flex w-full cursor-pointer items-center gap-1.5 rounded px-1.5 py-1 text-left font-mono text-xs ${
                  activeMeasurement === m
                    ? "bg-primary/15 text-primary"
                    : "text-content-muted hover:bg-surface-raised hover:text-content"
                }`}
              >
                <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-current opacity-60" />
                <span className="truncate">{m}</span>
              </button>
            ))}
          </div>
        </div>

        <div className="mt-2 rounded-lg border border-line bg-surface-panel">
          <div className="border-b border-line px-3 py-2 text-xs font-medium text-content">
            Schema
            {activeMeasurement && (
              <span className="ml-1.5 font-mono text-[11px] font-normal text-content-faint">
                {activeMeasurement}
              </span>
            )}
          </div>
          <div className="max-h-64 overflow-auto p-2 text-xs">
            {!activeMeasurement ? (
              <div className="px-1 text-[11px] text-content-faint">
                选择 Measurement 查看字段与 Tag
              </div>
            ) : schemaLoading ? (
              <div className="px-1 text-[11px] text-content-faint">加载 Schema 中…</div>
            ) : schemaError ? (
              <div className="break-all px-1 text-[11px] text-danger">
                加载失败：{schemaError}
              </div>
            ) : !schema ? (
              <div className="px-1 text-[11px] text-content-faint">暂无 Schema 信息</div>
            ) : (
              <>
                <div className="mb-1 px-1 text-[11px] text-content-faint">
                  Fields（{schema.fields.length}）
                </div>
                {schema.fields.length === 0 && (
                  <div className="px-1 text-[11px] text-content-faint">无字段</div>
                )}
                <div className="space-y-0.5">
                  {schema.fields.map((f, i) => (
                    <div
                      key={`field-${i}-${f}`}
                      className="flex items-center gap-1 rounded px-1 py-0.5 hover:bg-surface-raised"
                    >
                      <button
                        type="button"
                        onClick={() => appendFilter(`r._field == ${JSON.stringify(f)}`)}
                        title="点击在查询中插入该字段的过滤条件"
                        className="min-w-0 flex-1 cursor-pointer truncate text-left font-mono text-content hover:text-primary"
                      >
                        {f}
                      </button>
                      <button
                        type="button"
                        aria-label={`复制字段 ${f}`}
                        title="复制字段名"
                        onClick={() => copyText(f, "字段名")}
                        className="shrink-0 cursor-pointer rounded p-0.5 text-content-faint hover:text-content"
                      >
                        <Copy className="h-3 w-3" />
                      </button>
                    </div>
                  ))}
                </div>

                <div className="mb-1 mt-2 px-1 text-[11px] text-content-faint">
                  Tags（{schema.tags.length}）
                </div>
                {schema.tags.length === 0 && (
                  <div className="px-1 text-[11px] text-content-faint">无 Tag</div>
                )}
                <div className="space-y-0.5">
                  {schema.tags.map((t, i) => (
                    <div
                      key={`tag-${i}-${t}`}
                      className="flex items-center gap-1 rounded px-1 py-0.5 hover:bg-surface-raised"
                    >
                      <button
                        type="button"
                        onClick={() => appendFilter(`exists ${tagAccessor(t)}`)}
                        title="点击在查询中插入该 Tag 的存在性过滤"
                        className="min-w-0 flex-1 cursor-pointer truncate text-left font-mono text-content hover:text-primary"
                      >
                        {t}
                      </button>
                      <button
                        type="button"
                        aria-label={`复制 Tag ${t}`}
                        title="复制 Tag 名"
                        onClick={() => copyText(t, "Tag 名")}
                        className="shrink-0 cursor-pointer rounded p-0.5 text-content-faint hover:text-content"
                      >
                        <Copy className="h-3 w-3" />
                      </button>
                    </div>
                  ))}
                </div>
                <div className="mt-2 px-1 text-[10px] leading-relaxed text-content-faint">
                  点击字段名 / Tag 名可把过滤条件插入编辑器；右侧图标复制名称。
                </div>
              </>
            )}
          </div>
        </div>
      </div>

      <div className="min-w-0 flex-1 space-y-3">
        <div className="rounded-lg border border-line bg-surface-panel p-3">
          <div className="flex flex-wrap items-center gap-1.5">
            <Button size="small" onClick={generateQuery}>
              生成查询
            </Button>
            <Button size="small" onClick={applyRecent}>
              最近数据
            </Button>
            <Button size="small" onClick={applyAllMeasurements}>
              全部 measurement
            </Button>
            <Dropdown
              trigger={["click"]}
              menu={{
                items: TEMPLATE_ITEMS,
                onClick: ({ key }) => applyTemplate(String(key)),
              }}
            >
              <Button size="small">
                快速模板
                <ChevronDown className="ml-0.5 h-3.5 w-3.5" />
              </Button>
            </Dropdown>
            <span className="flex-1" />
            <Button
              size="small"
              type="primary"
              icon={<Play className="h-3.5 w-3.5" />}
              loading={querying}
              onClick={runQuery}
            >
              运行查询
            </Button>
            <Button
              size="small"
              icon={<Eraser className="h-3.5 w-3.5" />}
              disabled={querying}
              onClick={resetQuery}
            >
              清空
            </Button>
          </div>
          <div
            className="mt-2 flex h-[260px] min-h-0 flex-col"
            onKeyDownCapture={(e) => {
              if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                e.preventDefault();
                e.stopPropagation();
                runQuery();
              }
            }}
          >
            <CodeEditor
              value={query}
              onChange={(v) => {
                setQuery(v);
                setQueryTouched(true);
              }}
              language="sql"
              path={`influxdb://${connId}/${bucket}/query.flux`}
              ariaLabel="Flux 查询编辑器"
            />
          </div>
          <div className="mt-1.5 flex flex-wrap items-center justify-between gap-1 text-[11px] text-content-faint">
            <span>Flux 查询 · Ctrl/⌘ + Enter 运行</span>
            <span>Flux 可跨 Bucket 查询；默认模板只读取当前 Bucket，range 默认最近 1 小时。</span>
          </div>
        </div>

        <div className="rounded-lg border border-line bg-surface-panel">
          <div className="flex flex-wrap items-center gap-2 border-b border-line px-3 py-2">
            <span className="text-xs font-medium text-content">查询结果</span>
            {result && (
              <span className="text-[11px] text-content-muted">
                耗时 <span className="tabular-nums text-content">{result.durationMs}</span> ms · 共{" "}
                <span className="tabular-nums text-content">{result.rowCount}</span> 行
              </span>
            )}
            {result && (
              <span className="ml-auto flex items-center gap-1.5">
                <ColumnPicker
                  allColumns={allColumns}
                  selected={selectedColumns}
                  onChange={setSelectedColumns}
                  onReset={resetColumns}
                />
              </span>
            )}
          </div>
          <div className="p-3">
            {queryError && (
              <div className="flex items-start gap-2 rounded-lg border border-danger/30 bg-danger/5 px-3 py-2 text-xs text-danger">
                <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <div className="min-w-0">
                  <div className="font-medium">查询失败</div>
                  <pre className="mt-1 whitespace-pre-wrap break-all font-mono text-[11px] leading-relaxed">
                    {queryError}
                  </pre>
                </div>
              </div>
            )}

            {!queryError && !result && (
              <div className="text-xs text-content-muted">
                <div>
                  输入 Flux 查询后点击「运行查询」，也可以从左侧选择 Measurement 后点击「生成查询」。
                </div>
                <pre className="mt-2 overflow-x-auto rounded bg-surface-raised/60 p-2 font-mono text-[11px] leading-relaxed text-content-muted">
                  {baseQuery(bucket)}
                </pre>
              </div>
            )}

            {result && rows.length === 0 && (
              <div className="rounded-lg bg-surface-raised/40 px-3 py-6 text-center text-xs text-content-faint">
                查询成功，但没有返回数据。可以尝试放宽 range、移除过滤条件，或确认数据已写入该 Bucket。
              </div>
            )}

            {result && rows.length > 0 && (
              <>
                {visibleColumns.length === 0 ? (
                  <div className="rounded-lg bg-surface-raised/40 px-3 py-6 text-center text-xs text-content-faint">
                    当前未选择任何显示列，请在右上角「列」中勾选。
                  </div>
                ) : (
                  <div className="max-h-[480px] overflow-auto rounded-lg border border-line">
                    <table className="w-full text-xs">
                      <thead className="sticky top-0 z-10 bg-surface-panel">
                        <tr className="text-content-faint">
                          {visibleColumns.map((c) => (
                            <th
                              key={c}
                              className="whitespace-nowrap border-b border-line px-3 py-1.5 text-left font-medium"
                            >
                              {c}
                            </th>
                          ))}
                        </tr>
                      </thead>
                      <tbody>
                        {pageRows.map((row, ri) => (
                          <tr
                            key={safePage * pageSize + ri}
                            className="border-b border-line-subtle last:border-b-0 hover:bg-surface-raised"
                          >
                            {visibleColumns.map((c) => {
                              const raw: unknown = row[c];
                              const isNull = raw === null || raw === undefined;
                              const text: string = isNull
                                ? "—"
                                : typeof raw === "object"
                                  ? JSON.stringify(raw) ?? String(raw)
                                  : String(raw);
                              return (
                                <td
                                  key={c}
                                  className={`max-w-[420px] whitespace-nowrap px-3 py-1.5 align-top ${
                                    typeof raw === "number" ? "text-right tabular-nums" : "text-left"
                                  }`}
                                >
                                  <span
                                    className={`block max-w-[420px] truncate ${
                                      isNull
                                        ? "text-content-faint"
                                        : typeof raw === "object"
                                          ? "font-mono text-content-muted"
                                          : "text-content"
                                    }`}
                                    title={text.length > 60 ? text : undefined}
                                  >
                                    {text}
                                  </span>
                                </td>
                              );
                            })}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}

                <div className="mt-2 flex flex-wrap items-center gap-2 text-[11px] text-content-muted">
                  <span>
                    第 <span className="tabular-nums">{safePage + 1}</span> /{" "}
                    <span className="tabular-nums">{pageCount}</span> 页 · 共{" "}
                    <span className="tabular-nums">{result.rowCount}</span> 行
                  </span>
                  <Select
                    size="small"
                    className="w-28"
                    value={pageSize}
                    options={PAGE_SIZE_OPTIONS}
                    onChange={(v) => {
                      setPageSize(Number(v));
                      setPage(0);
                    }}
                  />
                  <Pager
                    className="ml-auto"
                    page={safePage + 1}
                    pages={pageCount}
                    onChange={(p) => setPage(p - 1)}
                  />
                </div>
              </>
            )}
          </div>
        </div>
      </div>
    </div>
  );

  // ============================ 写入面板 ============================
  const writePane = (
    <div className="flex flex-col gap-3 xl:flex-row">
      <div className="min-w-0 flex-1 rounded-lg border border-line bg-surface-panel p-3">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs font-medium text-content">Line Protocol</span>
          <Button size="small" onClick={loadSample}>
            载入示例
          </Button>
          <Button
            size="small"
            disabled={writing}
            onClick={() => {
              setData("");
              setWriteError("");
            }}
          >
            清空
          </Button>
          <span className="flex-1" />
          <Button
            size="small"
            type="primary"
            icon={<Play className="h-3.5 w-3.5" />}
            loading={writing}
            onClick={doWrite}
          >
            写入数据
          </Button>
        </div>
        <div className="mt-2 flex h-[280px] min-h-0 flex-col">
          <CodeEditor
            value={data}
            onChange={(v) => {
              setData(v);
              setWriteError("");
            }}
            language="plaintext"
            path={`influxdb://${connId}/${bucket}/write.lp`}
            ariaLabel="Line Protocol 写入编辑器"
          />
        </div>
        <div className="mt-2 flex flex-wrap items-center gap-2 text-xs text-content-muted">
          <span>时间戳精度</span>
          <Select
            size="small"
            className="w-32"
            value={precision}
            options={PRECISION_OPTIONS}
            onChange={(v) => setPrecision(String(v))}
          />
          <span className="text-[11px] text-content-faint">
            必须与数据中的时间戳一致；未写时间戳时由服务端补当前时间。
          </span>
        </div>
        {writeError && (
          <div className="mt-2 flex items-start gap-2 rounded-lg border border-danger/30 bg-danger/5 px-3 py-2 text-xs text-danger">
            <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <div className="min-w-0">
              <div className="font-medium">写入失败</div>
              <pre className="mt-1 whitespace-pre-wrap break-all font-mono text-[11px] leading-relaxed">
                {writeError}
              </pre>
            </div>
          </div>
        )}
      </div>

      <div className="w-full shrink-0 rounded-lg border border-line bg-surface-panel p-3 text-xs leading-relaxed text-content-muted xl:w-80">
        <div className="font-medium text-content">格式说明</div>
        <pre className="mt-2 overflow-x-auto rounded bg-surface-raised/60 p-2 font-mono text-[11px] text-content">
          {"<measurement>,[tag=value,...] <field>=<value>[,<field>=<value>] [timestamp]"}
        </pre>
        <p className="mt-2">
          每行一条数据。measurement、tag key/value 之间用逗号分隔；tag 集合与 field 集合之间用空格分隔。
        </p>
        <p className="mt-1">示例：</p>
        <pre className="mt-1 overflow-x-auto rounded bg-surface-raised/60 p-2 font-mono text-[11px] text-content">
          {"temperature,location=room1 value=23.5 1735689600000000000"}
        </pre>
        <p className="mt-1">
          字符串类型的 field 值需要用双引号包裹，例如 <code>status="ok"</code>。
        </p>
        <div className="mt-3 border-t border-line pt-2">
          <div className="text-content-faint">目标 Bucket（只读）</div>
          <div className="mt-1 flex items-center gap-1.5 font-mono text-content">
            <Database className="h-3.5 w-3.5 text-primary-light" />
            {bucket}
          </div>
          <div className="mt-1 text-[11px] text-content-faint">
            固定为当前选中的 Bucket；如需切换请先在左侧选择其他 Bucket。
          </div>
        </div>
      </div>
    </div>
  );

  // ============================ 数据管理面板 ============================
  const deletePane = (
    <div className="max-w-4xl space-y-3">
      <div className="rounded-lg border border-danger/30 bg-danger/5 p-3">
        <div className="flex items-start gap-2">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-danger" />
          <div className="text-xs leading-relaxed text-content-muted">
            <div className="font-medium text-danger">危险操作：按时间范围删除数据后不可恢复。</div>
            <div className="mt-1">
              删除范围限定在当前 Bucket <span className="font-mono text-content">{bucket}</span>{" "}
              内，提交后调用 InfluxDB 的删除接口。执行前请确认时间范围与 predicate。
            </div>
          </div>
        </div>
      </div>

      <div className="rounded-lg border border-line bg-surface-panel p-4">
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <div>
            <label htmlFor="influx-del-start" className="mb-1 block text-xs text-content-muted">
              开始时间（本机时区）
            </label>
            <Input
              id="influx-del-start"
              type="datetime-local"
              value={start}
              onChange={(e) => setStart(e.target.value)}
            />
          </div>
          <div>
            <label htmlFor="influx-del-stop" className="mb-1 block text-xs text-content-muted">
              结束时间（本机时区）
            </label>
            <Input
              id="influx-del-stop"
              type="datetime-local"
              value={stop}
              onChange={(e) => setStop(e.target.value)}
            />
          </div>
        </div>

        <div className="mt-2 flex flex-wrap items-center gap-2 text-[11px] text-content-faint">
          <Clock className="h-3 w-3 shrink-0" />
          <span>
            本机时区：{tzName}（{tzLabel}）；提交时换算为 UTC 的 RFC3339 时间。
          </span>
          <Button size="small" type="link" className="px-1" onClick={resetRange}>
            重置为最近 1 小时
          </Button>
        </div>
        <div className="mt-2 rounded bg-surface-raised/40 px-2 py-1.5 text-[11px] text-content-faint">
          <div>
            开始（UTC）：<span className="font-mono">{startIso || "—"}</span>
          </div>
          <div>
            结束（UTC）：<span className="font-mono">{stopIso || "—"}</span>
          </div>
        </div>

        <div className="mt-4">
          <label htmlFor="influx-del-predicate" className="mb-1 block text-xs text-content-muted">
            Predicate（可选）
          </label>
          <Input
            id="influx-del-predicate"
            value={predicate}
            onChange={(e) => setPredicate(e.target.value)}
            placeholder={`_measurement="cpu" AND host="server01"`}
            allowClear
          />
          <div className="mt-1 text-[11px] leading-relaxed text-content-faint">
            InfluxDB delete predicate 示例：<code className="font-mono">_measurement="cpu"</code>、
            <code className="font-mono">_measurement="cpu" AND host="server01"</code>。
            留空则删除该 Bucket 在时间范围内的全部数据；predicate 必须使用 Influx predicate 语法。
          </div>
        </div>

        <div className="mt-4 flex flex-wrap items-center gap-2">
          <Button
            danger
            type="primary"
            icon={<Trash2 className="h-3.5 w-3.5" />}
            loading={deleting}
            onClick={askDelete}
          >
            删除数据
          </Button>
          <span className="text-[11px] text-content-faint">
            点击后还会弹出二次确认，不会自动执行删除。
          </span>
        </div>

        {deleteError && (
          <div className="mt-2 flex items-start gap-2 rounded-lg border border-danger/30 bg-danger/5 px-3 py-2 text-xs text-danger">
            <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <div className="min-w-0">
              <div className="font-medium">删除失败</div>
              <pre className="mt-1 whitespace-pre-wrap break-all font-mono text-[11px] leading-relaxed">
                {deleteError}
              </pre>
            </div>
          </div>
        )}
        {deleteResult && (
          <div className="mt-2 rounded-lg border border-emerald-500/40 bg-surface-raised/60 px-3 py-2 text-xs leading-relaxed text-content">
            {deleteResult}
          </div>
        )}
      </div>
    </div>
  );

  return (
    <div className="h-full min-h-0 overflow-auto p-4 md:p-6">
      <div className="mx-auto w-full max-w-[1400px]">
        <div className="flex flex-wrap items-center gap-2">
          <Database className="h-4 w-4 shrink-0 text-primary-light" />
          <span className="break-all font-mono text-base font-semibold text-content">{bucket}</span>
          {bucketInfo && (
            <Tag color={bucketInfo.type === "system" ? "gold" : "blue"}>{bucketKind}</Tag>
          )}
          <span className="text-xs text-content-muted">保留策略：{retentionText}</span>
          {bucketInfo?.description && (
            <span className="min-w-0 truncate text-xs text-content-faint">
              · {bucketInfo.description}
            </span>
          )}
        </div>

        <Tabs
          className="mt-1"
          activeKey={mode}
          onChange={(k) => setMode(k as WorkMode)}
          items={[
            { key: "query", label: "查询", children: queryPane },
            { key: "write", label: "写入", children: writePane },
            { key: "delete", label: "数据管理", children: deletePane },
          ]}
        />
      </div>
    </div>
  );
}
