// 各 MQ 通用的批量投递任务进度模型，与后端 internal/batchjob 对应。

export interface BatchTargetResult {
  target: string;
  sent: number;
  failed: number;
  err?: string;
}

export interface BatchJob {
  id: string;
  connId: string;
  kind: string;
  status: "running" | "done" | "cancelled" | "error";
  targets: string[];
  count: number;
  total: number;
  rate: number;
  sent: number;
  failed: number;
  byTarget: BatchTargetResult[];
  err?: string;
  startedAt: string;
  finishedAt?: string;
}

/** 任务是否已到终态。 */
export function batchTerminal(job: BatchJob): boolean {
  return job.status === "done" || job.status === "cancelled" || job.status === "error";
}

/**
 * 批量任务进度 SSE 地址。后端在进度 tick 与终态时推送 snapshot 事件，
 * 替代前端每秒轮询。EventSource 带不了请求头，cluster 模式用 ?token= 兜底。
 */
export function batchStreamUrl(kind: string, id: string, job: string): string {
  const isTauri =
    typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;
  const base = isTauri ? "http://127.0.0.1:18000/api" : `${location.origin}/api`;
  const qs = new URLSearchParams();
  const token = localStorage.getItem("omni.auth.token");
  if (token) qs.set("token", token);
  const q = qs.toString();
  return `${base}/${kind}/${id}/publish/batch/${job}/stream${q ? `?${q}` : ""}`;
}

/** 进度流断线后等待浏览器自动重连恢复快照的宽限时间。 */
export const BATCH_STREAM_RECONNECT_GRACE_MS = 15_000;

/**
 * 默认等待终态的最短超时：30 分钟。
 * 后端单个批量任务最多 20000 条（internal/batchjob.MaxTotal），不限速时正常远小于该值；
 * 限速任务用 batchWaitTimeoutMs(job) 按理论耗时放大，避免合法的大任务被误判超时。
 */
export const BATCH_WAIT_MIN_TIMEOUT_MS = 30 * 60_000;

/**
 * 按任务快照估算等待终态的合理超时：限速任务取「理论耗时（总条数 / 每秒条数）× 2 + 2 分钟」
 * 与 30 分钟中的较大值；不限速或拿不到快照时用 30 分钟兜底。
 * 后端 rate=1、total=20000 的合法任务可跑 5 个多小时，固定 30 分钟会误报，所以按快照放大。
 */
export function batchWaitTimeoutMs(job?: Pick<BatchJob, "total" | "rate"> | null): number {
  let ms = BATCH_WAIT_MIN_TIMEOUT_MS;
  if (job && job.rate > 0 && job.total > 0) {
    const etaMs = (job.total / job.rate) * 1000;
    ms = Math.max(ms, Math.ceil(etaMs * 2) + 2 * 60_000);
  }
  return ms;
}

export interface BatchStreamErrorInfo {
  /** 浏览器是否会自动重连；false 表示流已彻底关闭，不会再收到快照。 */
  willRetry: boolean;
  /** willRetry=false 时的原因：closed=EventSource 不再重连；reconnect-timeout=宽限内未恢复。 */
  reason?: "closed" | "reconnect-timeout";
}

export interface BatchStreamOptions {
  /** 连接出错时回调（终态后的正常关闭不会触发）。 */
  onError?: (info: BatchStreamErrorInfo) => void;
  /**
   * 出错后等待浏览器自动重连恢复（收到新快照）的最长毫秒数；超过则主动 close 并回调
   * onError({ willRetry: false, reason: "reconnect-timeout" })。不设置则交给浏览器无限重连。
   */
  reconnectGraceMs?: number;
}

/**
 * 打开批量任务进度 SSE，逐帧回调快照；返回关闭函数。
 *
 * EventSource 遇网络错误会按浏览器策略自动重连，后端每次（重）连都会先推一份当前快照，
 * 因此这里不在首次 error 时 close；收到终态快照后必须主动 close，否则服务端关闭连接时
 * 浏览器还会再次重连。显式 close 后不应再有回调。
 */
export function openBatchStream(
  kind: string,
  id: string,
  job: string,
  onSnapshot: (job: BatchJob) => void,
  options: BatchStreamOptions = {}
): () => void {
  const es = new EventSource(batchStreamUrl(kind, id, job));
  let closed = false;
  let graceTimer: number | undefined;

  const clearGrace = () => {
    if (graceTimer !== undefined) {
      window.clearTimeout(graceTimer);
      graceTimer = undefined;
    }
  };

  const close = () => {
    if (closed) return;
    closed = true;
    clearGrace();
    es.removeEventListener("snapshot", handler);
    es.onerror = null;
    es.close();
  };

  const handler = (ev: MessageEvent) => {
    if (closed) return;
    let cur: BatchJob;
    try {
      cur = JSON.parse(ev.data) as BatchJob;
    } catch {
      return; // 丢弃无法解析的帧，继续等下一帧/终态
    }
    if (!cur || typeof cur !== "object" || typeof cur.status !== "string") return;
    clearGrace();
    try {
      onSnapshot(cur);
    } catch (e) {
      // 进度回调异常不能打断等待：否则终态帧到了也无法 settle
      console.error("批量任务进度回调异常", e);
    }
    // 终态后服务端会关闭流；必须主动关闭 EventSource，避免浏览器自动重连
    if (batchTerminal(cur)) close();
  };
  es.addEventListener("snapshot", handler);

  es.onerror = () => {
    if (closed) return;
    if (es.readyState === EventSource.CLOSED) {
      // 浏览器不会再重连（例如 404 或响应不是 event-stream）
      close();
      options.onError?.({ willRetry: false, reason: "closed" });
      return;
    }
    const grace = options.reconnectGraceMs;
    if (grace === undefined) {
      options.onError?.({ willRetry: true });
      return;
    }
    if (graceTimer !== undefined) return; // 重连期间会反复 error，只按第一次起算
    graceTimer = window.setTimeout(() => {
      graceTimer = undefined;
      if (closed) return;
      close();
      options.onError?.({ willRetry: false, reason: "reconnect-timeout" });
    }, Math.max(0, grace));
  };

  return close;
}

export type BatchWaitErrorCode = "timeout" | "aborted" | "stream";

/** 等待批量任务终态失败。区分超时、取消、进度流中断三种情况。 */
export class BatchWaitError extends Error {
  readonly code: BatchWaitErrorCode;
  readonly jobId: string;

  constructor(code: BatchWaitErrorCode, jobId: string, message: string) {
    super(message);
    this.name = "BatchWaitError";
    this.code = code;
    this.jobId = jobId;
  }
}

export interface AwaitBatchOptions {
  /** 最长等待毫秒数；默认按 options.job 由 batchWaitTimeoutMs 估算（至少 30 分钟）。 */
  timeoutMs?: number;
  /** 起始任务快照（total/rate），用于估算默认超时；不影响进度回调。 */
  job?: Pick<BatchJob, "total" | "rate">;
  /** 中止等待：立即关闭 SSE 并 reject（code=aborted）。只停等待，不会取消后台任务。 */
  signal?: AbortSignal;
  /** 断线后允许浏览器自动重连的宽限毫秒数；默认 BATCH_STREAM_RECONNECT_GRACE_MS。 */
  reconnectGraceMs?: number;
}

function describeDuration(ms: number): string {
  if (ms >= 3_600_000) {
    const hours = ms / 3_600_000;
    return `${Number.isInteger(hours) ? hours : hours.toFixed(1)} 小时`;
  }
  if (ms >= 60_000) return `${Math.round(ms / 60_000)} 分钟`;
  return `${Math.max(1, Math.round(ms / 1000))} 秒`;
}

/**
 * 等待批量任务到达终态，返回最终快照；期间逐帧回调 onSnapshot 刷新进度。
 *
 * 与旧实现相比：
 * - 有界等待：超过 timeoutMs 后 reject(timeout)，并在文案中说明任务可能仍在后台执行；
 * - 取消：signal.abort() 时关闭 SSE 并 reject(aborted)；
 * - 断线：EventSource 自动重连并重新收到快照则继续；对端不再重试或宽限内未恢复则
 *   reject(stream)，不再靠“最后快照”猜测终态；
 * - 无论 resolve/reject，都清理定时器、EventSource 和 abort 监听，且只 settle 一次。
 *
 * 注意：reject 只表示“前端没等到终态”，不代表投递失败，任务可能仍在后台继续。
 */
export function awaitBatchTerminal(
  kind: string,
  id: string,
  job: string,
  onSnapshot: (job: BatchJob) => void,
  options: AwaitBatchOptions = {}
): Promise<BatchJob> {
  const timeoutMs = Math.max(1, options.timeoutMs ?? batchWaitTimeoutMs(options.job));
  const graceMs = Math.max(0, options.reconnectGraceMs ?? BATCH_STREAM_RECONNECT_GRACE_MS);

  return new Promise<BatchJob>((resolve, reject) => {
    let settled = false;
    let timer: number | undefined;
    let close: (() => void) | null = null;

    const cleanup = () => {
      if (timer !== undefined) {
        window.clearTimeout(timer);
        timer = undefined;
      }
      options.signal?.removeEventListener("abort", onAbort);
      close?.();
      close = null;
    };

    const settle = (fn: () => void) => {
      if (settled) return;
      settled = true;
      cleanup();
      fn();
    };

    const fail = (code: BatchWaitErrorCode, message: string) => {
      settle(() => reject(new BatchWaitError(code, job, message)));
    };

    const onAbort = () => {
      fail(
        "aborted",
        `已取消等待批量任务 ${job} 的进度；这不代表任务失败，任务可能仍在后台执行。`
      );
    };

    if (options.signal?.aborted) {
      onAbort();
      return;
    }
    options.signal?.addEventListener("abort", onAbort, { once: true });

    timer = window.setTimeout(() => {
      fail(
        "timeout",
        `等待批量任务 ${job} 超时（${describeDuration(timeoutMs)}内未收到终态）。` +
          `超时不代表任务失败：任务可能仍在后台执行，请稍后刷新状态或手动取消，勿直接重复提交。`
      );
    }, timeoutMs);

    try {
      close = openBatchStream(
        kind,
        id,
        job,
        (cur) => {
          if (settled) return;
          try {
            onSnapshot(cur);
          } catch (e) {
            console.error("批量任务进度回调异常", e);
          }
          if (batchTerminal(cur)) settle(() => resolve(cur));
        },
        {
          reconnectGraceMs: graceMs,
          onError: (info) => {
            if (settled) return;
            if (info.reason === "reconnect-timeout") {
              fail(
                "stream",
                `批量任务 ${job} 的进度连接中断，${describeDuration(graceMs)}内自动重连仍未收到快照；` +
                  `这不代表任务失败，任务可能仍在后台执行，请稍后刷新状态。`
              );
            } else {
              fail(
                "stream",
                `批量任务 ${job} 的进度连接已断开且无法重连；无法确认任务结果，任务可能仍在后台执行，请稍后刷新状态。`
              );
            }
          },
        }
      );
    } catch (e) {
      // new EventSource 可能同步抛错（URL 非法等），不能让它带着未清理的定时器逃逸
      fail(
        "stream",
        `无法建立批量任务 ${job} 的进度连接：${e instanceof Error ? e.message : String(e)}；` +
          `这不代表任务失败，任务可能仍在后台执行。`
      );
      return;
    }
    // 极端情况下（同步回调）stream 在 close 赋值前已 settle，补一次关闭
    if (settled) {
      close();
      close = null;
    }
  });
}
