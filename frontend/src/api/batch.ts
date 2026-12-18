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

/**
 * 打开批量任务进度 SSE，逐帧回调快照；返回关闭函数。
 * 替代原先每秒 GET 轮询。连接异常时浏览器自动重连，此处兜底关闭避免泄漏。
 */
export function openBatchStream(
  kind: string,
  id: string,
  job: string,
  onSnapshot: (job: BatchJob) => void
): () => void {
  const es = new EventSource(batchStreamUrl(kind, id, job));
  const handler = (ev: MessageEvent) => {
    try {
      onSnapshot(JSON.parse(ev.data) as BatchJob);
    } catch {
      /* 丢弃无法解析的帧 */
    }
  };
  es.addEventListener("snapshot", handler);
  es.onerror = () => es.close();
  return () => es.close();
}

/**
 * 等待批量任务到达终态，返回最终快照；期间逐帧回调 onSnapshot 刷新进度。
 * 供循环发送每一轮内部等待任务结束使用，全程走 SSE，不再轮询 GET。
 */
export function awaitBatchTerminal(
  kind: string,
  id: string,
  job: string,
  onSnapshot: (job: BatchJob) => void
): Promise<BatchJob> {
  return new Promise((resolve) => {
    let last: BatchJob | null = null;
    const close = openBatchStream(kind, id, job, (cur) => {
      last = cur;
      onSnapshot(cur);
      if (batchTerminal(cur)) {
        close();
        resolve(cur);
      }
    });
    // 兜底：SSE 意外断开且尚未拿到终态帧时，按最后快照结束等待，避免永久挂起
    window.setTimeout(() => {
      if (last) {
        close();
        resolve(last);
      }
    }, 30_000);
  });
}
