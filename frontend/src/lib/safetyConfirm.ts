/**
 * 写操作二次确认的全局出口。
 *
 * 安全网关（frontend/src/api/safety.ts）在 axios 拦截器里处理 428 / 403，
 * 那里拿不到 React 上下文，所以确认框不能直接用 window.confirm，
 * 改由 <SafetyConfirmBridge/> 在应用根部把 antd 的 modal 实例注入进来，
 * 这样弹窗跟随主题、语言与 App 容器，和界面其它部分一致。
 *
 * 未注入时（例如单测、极早期渲染）退回原生 confirm，保证请求不会卡住。
 */

export interface SafetyConfirmRequest {
  /** confirm：高危/生产写操作二次确认；unlock：只读连接临时解锁 */
  kind: "confirm" | "unlock";
  title: string;
  /** 服务端返回的动作标识，如 maintain_table */
  action?: string;
  /** 动作的中文说明，缺省时用 action 本身 */
  actionLabel?: string;
  /** high / medium / low */
  risk?: string;
  /** 服务端给的风险原因 */
  reason?: string;
  production?: boolean;
  connId: string;
  connName?: string;
  /** 请求内容摘要（通常是 SQL） */
  detail?: string;
  /** 内容块的标题，默认「内容」 */
  detailLabel?: string;
  /** 底部补充说明 */
  note?: string;
  okText?: string;
  danger?: boolean;
}

export type SafetyConfirmHandler = (req: SafetyConfirmRequest) => Promise<boolean>;

let handler: SafetyConfirmHandler | null = null;

export function bindSafetyConfirm(fn: SafetyConfirmHandler | null) {
  handler = fn;
}

/** 询问用户是否继续；返回 false 表示取消（调用方不得执行写操作）。 */
export async function askSafetyConfirm(req: SafetyConfirmRequest): Promise<boolean> {
  if (handler) {
    try {
      return await handler(req);
    } catch {
      return false;
    }
  }
  if (typeof window === "undefined") return false;
  const text = [req.title, req.reason ?? "", req.actionLabel ?? "", req.detail ?? "", req.note ?? ""]
    .filter(Boolean)
    .join("\n");
  return window.confirm(text);
}
