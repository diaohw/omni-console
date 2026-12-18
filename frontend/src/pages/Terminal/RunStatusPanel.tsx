import { useCallback, useEffect, useId, useRef, useState } from "react";
import { ChevronDown, Info, X } from "lucide-react";
import {
  getSshStats,
  listSshProcs,
  type SshProc,
  type SshStats,
} from "../../api/ssh";
import { SysInfoModal } from "./SysInfoModal";

/** 轮询间隔：和 FinalShell 一个量级，够实时又不至于把链路压满 */
const POLL_MS = 2000;
/** 网络速率小柱图保留的点数 */
const HIST_POINTS = 30;

function fmtBytes(n: number, digits = 1): string {
  if (!n || n < 1) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  const i = Math.min(
    Math.floor(Math.log(n) / Math.log(1024)),
    units.length - 1,
  );
  const v = n / 1024 ** i;
  return `${v.toFixed(i === 0 ? 0 : digits)} ${units[i]}`;
}

/** 百分比 → 进度条颜色：70% 以下主色，70~90 警示，90+ 危险 */
function barTone(pct: number): string {
  if (pct >= 90) return "bg-danger";
  if (pct >= 70) return "bg-warning";
  return "bg-primary";
}

function Bar({ percent, height = 4 }: { percent: number; height?: number }) {
  const p = Math.max(0, Math.min(100, percent || 0));
  return (
    <div
      className="w-full overflow-hidden rounded-full bg-surface-raised"
      style={{ height }}
    >
      <div
        className={`h-full rounded-full transition-[width] duration-500 ${barTone(p)}`}
        style={{ width: `${p}%` }}
      />
    </div>
  );
}

function MetricRow({
  label,
  percent,
  detail,
  badge,
}: {
  label: string;
  percent?: number;
  detail: string;
  badge?: string;
}) {
  const pct = percent ?? 0;
  return (
    <div className="space-y-1">
      <div className="flex items-baseline justify-between text-[11px]">
        <span className="text-content-secondary">{label}</span>
        <span className="flex items-baseline gap-1.5">
          <span className="font-mono text-content">
            {badge ?? `${pct.toFixed(0)}%`}
          </span>
          <span className="text-[10px] text-content-faint">{detail}</span>
        </span>
      </div>
      <Bar percent={pct} />
    </div>
  );
}

/**
 * 单调三次插值：曲线平滑但绝不过冲。
 * 普通 Catmull-Rom 在速率突变处会甩出负值鼓包，看起来像有负流量。
 */
function smoothPath(pts: { x: number; y: number }[]): string {
  const n = pts.length;
  if (n === 0) return "";
  if (n === 1) return `M${pts[0].x},${pts[0].y}`;
  const dx: number[] = [];
  const slope: number[] = [];
  for (let i = 0; i < n - 1; i++) {
    dx[i] = pts[i + 1].x - pts[i].x;
    slope[i] = dx[i] === 0 ? 0 : (pts[i + 1].y - pts[i].y) / dx[i];
  }
  const tan: number[] = [slope[0]];
  for (let i = 1; i < n - 1; i++) {
    tan[i] = slope[i - 1] * slope[i] <= 0 ? 0 : (slope[i - 1] + slope[i]) / 2;
  }
  tan[n - 1] = slope[n - 2];
  // Fritsch–Carlson 限幅，把切线压回不会过冲的范围
  for (let i = 0; i < n - 1; i++) {
    if (slope[i] === 0) {
      tan[i] = 0;
      tan[i + 1] = 0;
      continue;
    }
    const a = tan[i] / slope[i];
    const b = tan[i + 1] / slope[i];
    const s = a * a + b * b;
    if (s > 9) {
      const tau = 3 / Math.sqrt(s);
      tan[i] = tau * a * slope[i];
      tan[i + 1] = tau * b * slope[i];
    }
  }
  let d = `M${pts[0].x},${pts[0].y}`;
  for (let i = 0; i < n - 1; i++) {
    const h = dx[i];
    d += ` C${pts[i].x + h / 3},${pts[i].y + (tan[i] * h) / 3} ${pts[i + 1].x - h / 3},${
      pts[i + 1].y - (tan[i + 1] * h) / 3
    } ${pts[i + 1].x},${pts[i + 1].y}`;
  }
  return d;
}

/**
 * 网络速率曲线：下行主色、上行绿色，平滑折线 + 渐变面积。
 * 纵轴按窗口内峰值自适应，窄栏里比柱状更容易看出趋势。
 */
function NetChart({ series }: { series: { rx: number; tx: number }[] }) {
  const uid = useId().replace(/:/g, "");
  const W = 200;
  const H = 42;
  const max = Math.max(1, ...series.map((s) => Math.max(s.rx, s.tx)));
  const toPts = (key: "rx" | "tx") =>
    series.map((s, i) => ({
      x: series.length > 1 ? (i / (series.length - 1)) * W : W,
      y: H - (s[key] / max) * (H - 2) - 1,
    }));

  if (series.length < 2) {
    return (
      <div className="flex h-[42px] items-center justify-center text-[10px] text-content-faint">
        采样中…
      </div>
    );
  }

  const rx = toPts("rx");
  const tx = toPts("tx");
  const area = (pts: { x: number; y: number }[]) =>
    `${smoothPath(pts)} L${W},${H} L${pts[0].x},${H} Z`;

  return (
    <svg
      viewBox={`0 0 ${W} ${H}`}
      preserveAspectRatio="none"
      className="h-[42px] w-full"
      role="img"
      aria-label="网络速率曲线"
    >
      <defs>
        <linearGradient id={`rx${uid}`} x1="0" y1="0" x2="0" y2="1">
          <stop
            offset="0%"
            stopColor="rgb(var(--color-primary))"
            stopOpacity="0.38"
          />
          <stop
            offset="100%"
            stopColor="rgb(var(--color-primary))"
            stopOpacity="0"
          />
        </linearGradient>
        <linearGradient id={`tx${uid}`} x1="0" y1="0" x2="0" y2="1">
          <stop
            offset="0%"
            stopColor="rgb(var(--color-success))"
            stopOpacity="0.3"
          />
          <stop
            offset="100%"
            stopColor="rgb(var(--color-success))"
            stopOpacity="0"
          />
        </linearGradient>
      </defs>
      <path d={area(rx)} fill={`url(#rx${uid})`} />
      <path d={area(tx)} fill={`url(#tx${uid})`} />
      <path
        d={smoothPath(tx)}
        fill="none"
        stroke="rgb(var(--color-success))"
        strokeWidth="1.4"
        strokeLinecap="round"
        vectorEffect="non-scaling-stroke"
      />
      <path
        d={smoothPath(rx)}
        fill="none"
        stroke="rgb(var(--color-primary))"
        strokeWidth="1.4"
        strokeLinecap="round"
        vectorEffect="non-scaling-stroke"
      />
    </svg>
  );
}

/**
 * SSH 运行状态面板：常驻窄栏，2 秒采样一次。
 * 只做实时值，不做历史曲线和告警——那是 Grafana 的活。
 */
export function RunStatusPanel({
  connId,
  ready,
  onClose,
}: {
  connId: string;
  /** 终端会话是否已连上：没连上就不采样，面板只显示等待占位 */
  ready: boolean;
  onClose: () => void;
}) {
  const [tab, setTab] = useState<"res" | "proc">("res");
  const [sysOpen, setSysOpen] = useState(false);
  /** 每块网卡各自一条历史：切走再切回来，曲线还接得上 */
  const [hist, setHist] = useState<
    Record<string, { rx: number; tx: number }[]>
  >({});
  /** 手动指定的网卡；null 表示按当前流量自动选 */
  const [netSel, setNetSel] = useState<string | null>(null);
  const [netMenu, setNetMenu] = useState(false);
  const [stats, setStats] = useState<SshStats | null>(null);
  const [procs, setProcs] = useState<SshProc[]>([]);
  const aliveRef = useRef(true);
  const tabRef = useRef(tab);
  tabRef.current = tab;

  const load = useCallback(
    async (force = false) => {
      // 轮询时页面在后台就跳过，省一次 SSH exec；首次进入强制采一次，
      // 否则用户从后台标签页切进来会一直显示「采样中」。
      if (
        !force &&
        typeof document !== "undefined" &&
        document.visibilityState === "hidden"
      )
        return;
      try {
        const st = await getSshStats(connId);
        if (!aliveRef.current) return;
        setStats(st);
        // 每块网卡都推点：面板窄，切换网卡时不能从零开始画
        setHist((prev) => {
          const next: Record<string, { rx: number; tx: number }[]> = {
            ...prev,
          };
          for (const n of st.nets) {
            next[n.name] = [
              ...(prev[n.name] ?? []),
              { rx: n.rxRate, tx: n.txRate },
            ].slice(-HIST_POINTS);
          }
          return next;
        });
        if (tabRef.current === "proc") {
          const list = await listSshProcs(connId);
          if (aliveRef.current) setProcs(list);
        }
      } catch {
        // 采样失败不在这里报：连接是否可用由终端自己说，面板只负责安静地显示已有数值
      }
    },
    [connId],
  );

  useEffect(() => {
    // 终端没连上就不采样：拨号阶段打 /stats 只会得到一条必然失败的请求
    if (!ready) return;
    aliveRef.current = true;
    void load(true);
    const timer = window.setInterval(() => void load(), POLL_MS);
    return () => {
      aliveRef.current = false;
      window.clearInterval(timer);
    };
  }, [load, ready]);

  // 切到进程页签时立刻拉一次，不等下一个轮询周期
  useEffect(() => {
    if (!ready || tab !== "proc") return;
    void listSshProcs(connId)
      .then((list) => aliveRef.current && setProcs(list))
      .catch(() => {});
  }, [tab, connId, ready]);

  const cpu = stats?.cpu;
  const mem = stats?.mem;
  const nets = stats?.nets ?? [];
  // 默认盯流量最大的那块卡：多网卡机器上 eth0 常常不是最忙的
  const busiestNet = nets.reduce<(typeof nets)[number] | undefined>(
    (best, n) =>
      !best || n.rxRate + n.txRate > best.rxRate + best.txRate ? n : best,
    undefined,
  );
  const net =
    (netSel ? nets.find((n) => n.name === netSel) : undefined) ?? busiestNet;
  const netSeries = hist[net?.name ?? ""] ?? [];
  const netPeak = Math.max(0, ...netSeries.map((s) => Math.max(s.rx, s.tx)));
  // 过滤掉 proc/sys 这类容量极小的伪挂载点，再按占用率降序：排前面的才是需要关心的
  const disks = [...(stats?.disks ?? [])]
    .filter((d) => d.total >= 128 * 1024 * 1024)
    .sort((a, b) => b.percent - a.percent)
    .slice(0, 12);

  return (
    // 常驻窄栏；换成进程页签时放宽一点，否则命令被截成十几个字符没法看
    <aside
      className={`flex h-full shrink-0 flex-col overflow-hidden rounded-lg border border-line bg-surface-panel ${
        tab === "proc" ? "w-[300px] xl:w-[360px]" : "w-[236px] xl:w-[268px]"
      }`}
    >
      <div className="flex h-9 shrink-0 items-center justify-between border-b border-line px-3">
        <span className="text-[12px] font-medium text-content">运行状态</span>
        <button
          type="button"
          onClick={onClose}
          aria-label="收起运行状态"
          className="flex h-5 w-5 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-surface-raised hover:text-content"
        >
          <X className="h-3.5 w-3.5" />
        </button>
      </div>

      <div className="flex shrink-0 items-center gap-1 border-b border-line px-2 py-1.5">
        {([["res", "服务器资源"]] as const).map(([key, label]) => (
          <button
            key={key}
            type="button"
            onClick={() => setTab(key)}
            className={`cursor-pointer rounded px-2 py-1 text-[11px] transition-colors ${
              tab === key
                ? "bg-surface-raised font-medium text-content"
                : "text-content-muted hover:text-content"
            }`}
          >
            {label}
          </button>
        ))}
        {/* 详情：静态规格信息一次性拉取，不参与 2s 轮询 */}
        <button
          type="button"
          onClick={() => setSysOpen(true)}
          title="系统信息"
          aria-label="系统信息"
          className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint transition-colors hover:bg-surface-raised hover:text-content"
        >
          <Info className="h-3.5 w-3.5" />
        </button>
        {/* 进程单独收在最右侧，和资源监控区分开 */}
        <button
          type="button"
          onClick={() => setTab("proc")}
          className={`ml-auto cursor-pointer rounded px-2 py-1 text-[11px] transition-colors ${
            tab === "proc"
              ? "bg-surface-raised font-medium text-content"
              : "text-content-muted hover:text-content"
          }`}
        >
          进程
        </button>
      </div>

      <div className="min-h-0 flex-1 overflow-auto px-3 py-2.5">
        {!ready ? (
          <div className="py-6 text-center text-[11px] text-content-faint">
            等待终端连接…
          </div>
        ) : (
          <>
            {tab === "res" && (
              <div className="space-y-3">
                <MetricRow
                  label="CPU"
                  percent={cpu?.percent ?? 0}
                  badge={
                    cpu && cpu.percent >= 0 ? `${cpu.percent.toFixed(0)}%` : "—"
                  }
                  detail={
                    cpu
                      ? `${cpu.cores} 核 · 负载 ${(cpu.load1 ?? 0).toFixed(2)}`
                      : "采样中"
                  }
                />
                <MetricRow
                  label="内存"
                  percent={mem?.percent ?? 0}
                  detail={
                    mem ? `${fmtBytes(mem.used)}/${fmtBytes(mem.total)}` : "—"
                  }
                />
                {mem && mem.swapTotal > 0 && (
                  <MetricRow
                    label="交换"
                    percent={mem.swapPercent}
                    detail={`${fmtBytes(mem.swapUsed)}/${fmtBytes(mem.swapTotal)}`}
                  />
                )}

                <div className="space-y-1 border-t border-line pt-2.5">
                  <div className="flex items-baseline justify-between text-[11px]">
                    <span className="text-content-secondary">网络</span>
                    <button
                      type="button"
                      onClick={() => setNetMenu((v) => !v)}
                      disabled={nets.length === 0}
                      title="切换网卡"
                      className="flex cursor-pointer items-center gap-0.5 rounded px-1 font-mono text-[10px] text-content-faint hover:bg-surface-raised hover:text-content disabled:cursor-default"
                    >
                      {net?.name ?? "—"}
                      <ChevronDown className="h-3 w-3" />
                    </button>
                  </div>

                  {netMenu && (
                    <div className="max-h-40 overflow-auto rounded border border-line bg-surface-raised p-1">
                      <button
                        type="button"
                        onClick={() => {
                          setNetSel(null);
                          setNetMenu(false);
                        }}
                        className={`flex w-full cursor-pointer items-center justify-between rounded px-1.5 py-1 text-[10px] hover:bg-surface-panel ${
                          netSel === null
                            ? "text-content"
                            : "text-content-muted"
                        }`}
                      >
                        <span>自动（按流量）</span>
                      </button>
                      {nets.map((n) => (
                        <button
                          key={n.name}
                          type="button"
                          onClick={() => {
                            setNetSel(n.name);
                            setNetMenu(false);
                          }}
                          className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded px-1.5 py-1 font-mono text-[10px] hover:bg-surface-panel ${
                            net?.name === n.name
                              ? "text-content"
                              : "text-content-muted"
                          }`}
                        >
                          <span className="truncate">{n.name}</span>
                          <span className="shrink-0 text-content-faint">
                            ↓{fmtBytes(n.rxRate)} ↑{fmtBytes(n.txRate)}
                          </span>
                        </button>
                      ))}
                    </div>
                  )}

                  {net ? (
                    <div className="flex items-baseline gap-3 font-mono text-[11px]">
                      <span className="text-success">
                        ↑ {fmtBytes(net.txRate)}/s
                      </span>
                      <span className="text-primary">
                        ↓ {fmtBytes(net.rxRate)}/s
                      </span>
                    </div>
                  ) : (
                    <div className="text-[11px] text-content-faint">—</div>
                  )}
                  <div className="relative">
                    <NetChart series={netSeries} />
                    {netPeak > 0 && (
                      <span className="pointer-events-none absolute right-0 top-0 font-mono text-[9px] text-content-faint">
                        峰值 {fmtBytes(netPeak)}/s
                      </span>
                    )}
                  </div>
                </div>

                <div className="space-y-1.5 border-t border-line pt-2.5">
                  <div className="flex items-baseline justify-between text-[11px]">
                    <span className="text-content-secondary">磁盘</span>
                    <span className="text-[10px] text-content-faint">
                      {disks.length} 个挂载点
                    </span>
                  </div>
                  {disks.length === 0 && (
                    <div className="text-[11px] text-content-faint">采样中</div>
                  )}
                  {disks.map((d) => (
                    <div key={d.path} className="space-y-1">
                      <div className="flex items-baseline justify-between gap-2 text-[11px]">
                        <span
                          className="min-w-0 truncate text-content"
                          title={d.path}
                        >
                          {d.path}
                        </span>
                        <span className="shrink-0 font-mono text-[10px] text-content-faint">
                          {fmtBytes(d.available)} 可用 / {fmtBytes(d.total)}
                        </span>
                      </div>
                      <Bar percent={d.percent} height={3} />
                    </div>
                  ))}
                </div>

                {stats && (
                  <div className="border-t border-line pt-2 text-[10px] text-content-faint">
                    已运行 {Math.floor(stats.uptime / 86400)} 天{" "}
                    {Math.floor((stats.uptime % 86400) / 3600)} 小时
                  </div>
                )}
              </div>
            )}

            {tab === "proc" && (
              <div className="space-y-1">
                <div className="flex items-center gap-2 text-[10px] text-content-faint">
                  <span className="w-11 shrink-0">PID</span>
                  <span className="w-9 shrink-0 text-right">CPU</span>
                  <span className="w-9 shrink-0 text-right">内存</span>
                  <span className="min-w-0 flex-1">命令</span>
                </div>
                {procs.length === 0 && (
                  <div className="py-2 text-[11px] text-content-faint">
                    加载中…
                  </div>
                )}
                {procs.map((p) => (
                  <div
                    key={p.pid}
                    className="flex items-center gap-2 rounded px-1 py-0.5 font-mono text-[11px] hover:bg-surface-raised"
                  >
                    <span className="w-11 shrink-0 text-content-faint">
                      {p.pid}
                    </span>
                    <span className="w-9 shrink-0 text-right text-content">
                      {p.cpu.toFixed(1)}
                    </span>
                    <span className="w-9 shrink-0 text-right text-content-muted">
                      {p.mem.toFixed(1)}
                    </span>
                    <span
                      className="min-w-0 flex-1 truncate text-content-secondary"
                      title={p.args}
                    >
                      {p.args}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </>
        )}
      </div>

      {sysOpen && (
        <SysInfoModal connId={connId} onClose={() => setSysOpen(false)} />
      )}
    </aside>
  );
}
