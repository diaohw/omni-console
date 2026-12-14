import { useEffect, useRef, useState, type ReactNode } from "react";
import axios from "axios";
import { useLocation } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Loader2, RotateCw, ServerCrash } from "lucide-react";
import { Button } from "antd";
import { API_BASE } from "../../api/client";
import { useEngineStore } from "../../stores/engineStore";

/**
 * 引擎不可用时的「整页提示」。
 *
 * 为什么放在最外层：连接列表、库/schema/表树、连接测试全靠引擎，
 * 引擎不回话时每个面板都会各自报一次 500，用户只能看到一堆红字，
 * 既不知道是哪个服务挂了，也不知道该点哪。
 *
 * 这里只挡「连续失败、确认不是偶发」的情况，并且给两条路：
 * - 自动/手动重试，恢复后界面自己回来（不刷新页面）
 * - 「先按缓存看」暂时收起遮挡，方便翻已加载的结果
 */
const RETRY_MS = 4000;

function fmtTime(ts: number): string {
  if (!ts) return "—";
  const d = new Date(ts);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export default function EngineGate({ children }: { children: ReactNode }) {
  const status = useEngineStore((s) => s.status);
  const reason = useEngineStore((s) => s.reason);
  const lastOkAt = useEngineStore((s) => s.lastOkAt);
  const dismissed = useEngineStore((s) => s.dismissed);
  const dismiss = useEngineStore((s) => s.dismiss);
  const markOk = useEngineStore((s) => s.markOk);
  const { pathname } = useLocation();
  const [checking, setChecking] = useState(false);
  const qc = useQueryClient();
  const prevStatus = useRef(status);

  const blocked = status === "down" && !dismissed && !pathname.startsWith("/login");

  /** 探一次最轻的接口：/connections 既是引擎自检也是首屏必需 */
  const probe = async (manual = false) => {
    if (manual) setChecking(true);
    try {
      await axios.get(`${API_BASE}/connections`, { timeout: 4000 });
      markOk();
    } catch {
      // 失败就继续等下一轮，不用额外提示：页面本身已经在说这件事
    } finally {
      if (manual) setChecking(false);
    }
  };

  // 只要判定为「引擎不可用」就每 4 秒自检一次——即使用户点了「先按缓存看」，
  // 也要能在引擎恢复后自己回来（probe 成功会 markOk，并作废失败过的查询）
  useEffect(() => {
    if (status !== "down" || pathname.startsWith("/login")) return;
    void probe();
    const t = window.setInterval(() => void probe(), RETRY_MS);
    return () => window.clearInterval(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [status, pathname]);

  // 恢复后失败过的查询不会自己变新鲜：统一作废一次，侧栏/页面重新取数
  useEffect(() => {
    if (prevStatus.current !== "ok" && status === "ok") {
      void qc.invalidateQueries();
    }
    prevStatus.current = status;
  }, [status, qc]);

  if (!blocked) return <>{children}</>;

  const isDesktop = typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-surface px-6">
      <div className="w-full max-w-[520px] rounded-xl border border-line bg-surface-panel p-7 shadow-panel">
        <div className="flex items-start gap-3">
          <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-danger/10 text-danger">
            <ServerCrash className="h-5 w-5" />
          </span>
          <div className="min-w-0">
            <h1 className="text-base font-semibold text-content">引擎服务未响应</h1>
            <p className="mt-1 text-[13px] leading-5 text-content-muted">
              {isDesktop
                ? "桌面端的 sidecar 进程可能已退出。重启应用即可恢复；若反复出现，请查看日志。"
                : "后端的 omni-engine-server 可能已停止，或开发代理转发不到它。"}
            </p>
          </div>
        </div>

        <dl className="mt-5 grid grid-cols-[88px_1fr] gap-x-3 gap-y-1.5 rounded-lg border border-line bg-surface/60 px-3 py-2.5 text-[12px]">
          <dt className="text-content-faint">接口地址</dt>
          <dd className="truncate font-mono text-content-muted">{API_BASE}</dd>
          <dt className="text-content-faint">最近错误</dt>
          <dd className="truncate text-danger">{reason || "—"}</dd>
          <dt className="text-content-faint">最后一次成功</dt>
          <dd className="text-content-muted">{fmtTime(lastOkAt)}</dd>
        </dl>

        <div className="mt-4 flex items-start gap-2 rounded-md border border-warning/30 bg-warning/5 px-3 py-2 text-[12px] leading-5 text-warning">
          <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>
            侧栏里的连接是<b>本机缓存的快照</b>（localStorage），不是服务端实时数据；
            这时打开任何连接都会失败。
          </span>
        </div>

        <div className="mt-5 flex items-center gap-2">
          <Button
            type="primary"
            icon={checking ? undefined : <RotateCw className="h-3.5 w-3.5" />}
            loading={checking}
            onClick={() => void probe(true)}
          >
            重试连接
          </Button>
          <Button type="text" onClick={dismiss}>
            先按缓存看
          </Button>
          <span className="ml-auto flex items-center gap-1 text-[11px] text-content-faint">
            <Loader2 className="h-3 w-3 animate-spin" />
            每 {RETRY_MS / 1000} 秒自动重试
          </span>
        </div>
      </div>
    </div>
  );
}
