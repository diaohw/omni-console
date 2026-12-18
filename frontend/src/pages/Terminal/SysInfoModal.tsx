import { useEffect, useState } from "react";
import { X, Loader2 } from "lucide-react";
import { getSshSysInfo, type SshSysInfo } from "../../api/ssh";
import { errText } from "../../lib/toast";

/** 字节转可读单位，与常驻面板的 fmtBytes 口径保持一致 */
function fmtBytes(v: number): string {
  if (!Number.isFinite(v) || v <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  let i = 0;
  let n = v;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n >= 100 ? n.toFixed(0) : n.toFixed(1)} ${units[i]}`;
}

/** 秒数转 uptime 文本，和 FinalShell 的「up 2 years, 5 weeks...」同风格 */
function fmtUptime(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return "—";
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const years = Math.floor(d / 365);
  const days = d % 365;
  const parts: string[] = [];
  if (years > 0) parts.push(`${years} 年`);
  if (days > 0) parts.push(`${days} 天`);
  parts.push(`${h} 小时 ${m} 分`);
  return parts.join("，");
}

/** 分组卡片：标题 + 若干行「标签 / 值」，两列栅格对齐 */
function Card({
  title,
  children,
}: {
  title: string;
  children: React.ReactNode;
}) {
  return (
    <section className="min-w-0 rounded-lg border border-line bg-surface-panel">
      <h3 className="border-b border-line px-3 py-2 text-[12px] font-medium text-content">
        {title}
      </h3>
      <div className="px-3 py-2.5">{children}</div>
    </section>
  );
}

/** 键值栅格：每行成对排布，长值自动换行 */
function KV({ items }: { items: [string, React.ReactNode][] }) {
  return (
    <div className="grid grid-cols-1 gap-x-8 gap-y-1.5 sm:grid-cols-2">
      {items.map(([k, v], i) => (
        <div
          key={`${k}-${i}`}
          className="flex items-baseline gap-3 text-[12px]"
        >
          <span className="w-20 shrink-0 text-content-muted">{k}</span>
          <span className="min-w-0 break-all text-content">{v || "—"}</span>
        </div>
      ))}
    </div>
  );
}

/** 数据表格：首行表头，等宽列。列宽均分、超长内容省略，窄容器也不出横向滚动条 */
function Table({ head, rows }: { head: string[]; rows: React.ReactNode[][] }) {
  return (
    <div className="overflow-hidden">
      <table className="w-full min-w-full table-fixed border-collapse text-[12px]">
        <thead>
          <tr className="text-content-muted">
            {head.map((h, i) => (
              <th
                key={h}
                title={h}
                className={`truncate border-b border-line py-1.5 font-normal ${
                  i === 0 ? "text-left" : "text-right"
                }`}
              >
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r, ri) => (
            <tr key={ri} className="border-b border-line/60 last:border-0">
              {r.map((c, ci) => (
                <td
                  key={ci}
                  className={`truncate py-1.5 ${ci === 0 ? "text-left text-content" : "text-right text-content-secondary"}`}
                >
                  {c}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/**
 * 系统信息浮层：点运行状态面板里的「详情」图标打开。
 * 一次性拉取，不做轮询——静态规格信息不会 2 秒一变。
 */
export function SysInfoModal({
  connId,
  onClose,
}: {
  connId: string;
  onClose: () => void;
}) {
  const [info, setInfo] = useState<SshSysInfo | null>(null);
  const [err, setErr] = useState("");

  useEffect(() => {
    let alive = true;
    getSshSysInfo(connId)
      .then((d) => alive && setInfo(d))
      .catch((e) => alive && setErr(errText(e)));
    return () => {
      alive = false;
    };
  }, [connId]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const u = info?.usage;
  const cpuTotal = u ? u.user + u.system + u.nice + u.idle + u.iowait : 0;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4"
      onClick={onClose}
      role="presentation"
    >
      <div
        className="flex max-h-full w-full max-w-[860px] flex-col overflow-hidden rounded-xl border border-line bg-surface shadow-pop"
        onClick={(e) => e.stopPropagation()}
        role="dialog"
        aria-label="系统信息"
      >
        <div className="flex h-11 shrink-0 items-center justify-between border-b border-line px-4">
          <span className="text-[13px] font-medium text-content">系统信息</span>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭"
            className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-surface-raised hover:text-content"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="min-h-0 flex-1 space-y-3 overflow-auto p-3">
          {!info && !err && (
            <div className="flex items-center justify-center gap-2 py-16 text-[12px] text-content-muted">
              <Loader2 className="h-4 w-4 animate-spin" /> 正在采集…
            </div>
          )}
          {err && !info && (
            <div className="flex items-center justify-center py-16 text-[12px] text-content-faint">
              暂时取不到系统信息
            </div>
          )}

          {info && (
            <>
              <Card title="概览">
                <KV
                  items={[
                    ["操作系统", info.os],
                    ["内核版本", info.kernel],
                    ["主机名称", info.host],
                    ["IP", info.ips.join("  ")],
                    [
                      "负载",
                      `${info.load1.toFixed(2)} ${info.load5.toFixed(2)} ${info.load15.toFixed(2)}`,
                    ],
                    ["硬件架构", info.arch],
                    ["运行", fmtUptime(info.uptime)],
                  ]}
                />
              </Card>

              <Card title="CPU">
                <Table
                  head={["名称", "Cores", "Frequency", "Cache", "BogoMips"]}
                  rows={[
                    [
                      <span
                        className="block truncate text-left"
                        title={info.cpu.name}
                      >
                        {info.cpu.name || "—"}
                      </span>,
                      info.cpu.cores || "—",
                      info.cpu.mhz > 0 ? `${info.cpu.mhz.toFixed(0)} MHz` : "—",
                      info.cpu.cache || "—",
                      info.cpu.bogomips > 0
                        ? info.cpu.bogomips.toFixed(2)
                        : "—",
                    ],
                  ]}
                />
              </Card>

              <Card title="CPU usage">
                <Table
                  head={[
                    "用户",
                    "System",
                    "Nice",
                    "Idle",
                    "IO wait",
                    "IRQ",
                    "SoftIRQ",
                    "Steal",
                  ]}
                  rows={[
                    [
                      `${(u?.user ?? 0).toFixed(1)}%`,
                      `${(u?.system ?? 0).toFixed(1)}%`,
                      `${(u?.nice ?? 0).toFixed(1)}%`,
                      `${(u?.idle ?? 0).toFixed(1)}%`,
                      `${(u?.iowait ?? 0).toFixed(1)}%`,
                      `${(u?.irq ?? 0).toFixed(1)}%`,
                      `${(u?.softirq ?? 0).toFixed(1)}%`,
                      `${(u?.steal ?? 0).toFixed(1)}%`,
                    ],
                  ]}
                />
                {cpuTotal === 0 && (
                  <p className="mt-1.5 text-[11px] text-content-faint">
                    远端没有 top 命令，CPU 构成无法拆分
                  </p>
                )}
              </Card>

              <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
                <Card title="内存">
                  <Table
                    head={["Total", "Used", "Free", "Usage", "Cache"]}
                    rows={[
                      [
                        fmtBytes(info.mem.total),
                        fmtBytes(info.mem.used),
                        fmtBytes(info.mem.free),
                        `${info.mem.percent.toFixed(1)}%`,
                        fmtBytes(info.mem.cached),
                      ],
                    ]}
                  />
                </Card>
                <Card title="交换">
                  {info.swap.total > 0 ? (
                    <Table
                      head={["Total", "Used", "Free", "Usage"]}
                      rows={[
                        [
                          fmtBytes(info.swap.total),
                          fmtBytes(info.swap.used),
                          fmtBytes(info.swap.free),
                          `${info.swap.percent.toFixed(1)}%`,
                        ],
                      ]}
                    />
                  ) : (
                    <div className="py-1 text-[12px] text-content-faint">
                      未启用交换
                    </div>
                  )}
                </Card>
              </div>

              <Card title="网络接口">
                <Table
                  head={["名称", "Sent", "Received"]}
                  rows={info.nets.map((n) => [
                    n.name,
                    fmtBytes(n.txBytes),
                    fmtBytes(n.rxBytes),
                  ])}
                />
              </Card>

              <Card title="文件系统">
                <Table
                  head={["挂载点", "大小", "Used", "Available"]}
                  rows={info.disks.map((d) => [
                    <span key="p" className="flex min-w-0 flex-col">
                      <span
                        className="max-w-[220px] truncate text-content"
                        title={d.path}
                      >
                        {d.path}
                      </span>
                      <span
                        className="max-w-[220px] truncate text-[10px] text-content-faint"
                        title={d.device}
                      >
                        {d.device}
                      </span>
                    </span>,
                    fmtBytes(d.total),
                    `${d.percent.toFixed(1)}%`,
                    fmtBytes(d.available),
                  ])}
                />
              </Card>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
