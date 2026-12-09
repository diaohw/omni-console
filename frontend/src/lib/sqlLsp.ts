// SQL 语言客户端：monaco-languageclient（v11）接管协议，引擎里的 omni-sql-lsp 不变。
//
// 手写客户端的时代结束了：文档同步（didOpen/didChange）、能力协商、provider 注册、
// 请求取消与重连都由 vscode-languageclient 处理，前端只剩「连到哪个地址」这一件事。
// 以后引擎实现 hover / diagnostics / definition，前端零改动即可生效。
//
// 生命周期要点（都是踩过的坑）：
// 1. React StrictMode 会「挂载 → 卸载 → 再挂载」，如果卸载时立刻 dispose，这一轮 dispose
//    会打断还在握手中的客户端：vscode-ws-jsonrpc 往未 OPEN 的 socket 写消息，抛
//    "WebSocket is already in CLOSING or CLOSED state"，紧接着 dispose 抛
//    "Disposing the monaco-languageclient resulted in error"。
// 2. 因此这里按「连接 + 库」做单例 + 引用计数：同一个 key 再次 start 直接复用，
//    卸载后延迟销毁，StrictMode 的第二次挂载会把销毁取消掉——全程只建一个客户端。
// 3. 真正销毁时先 await start 落地，再 dispose，避免上面那两条噪音。

import { LanguageClientWrapper, LcWebSocket } from "monaco-languageclient/lcwrapper";

export interface SqlLanguageClientHandle {
  dispose: () => Promise<void>;
}

interface Session {
  key: string;
  wrapper: LanguageClientWrapper;
  /** start 的落地结果，内部吞掉异常，只用于"等它结束" */
  ready: Promise<void>;
  refs: number;
  disposed: boolean;
  disposeTimer?: number;
}

/** StrictMode 双挂载的窗口通常 < 100ms，留 400ms 足够稳 */
const DISPOSE_GRACE_MS = 400;

let current: Session | null = null;

function wsBase() {
  return window.location.origin.replace(/^http/, "ws");
}

async function destroy(session: Session) {
  if (session.disposed) return;
  session.disposed = true;
  // 必须等握手结束：start 还在飞时 dispose，客户端会朝尚未 OPEN 的 socket 发 shutdown/exit
  await session.ready;
  try {
    await session.wrapper.dispose();
  } catch {
    // 内核在服务未完全就绪时 dispose 会抛，属已知噪音，不再往上冒
  }
}

function makeHandle(session: Session): SqlLanguageClientHandle {
  let released = false;
  return {
    dispose: async () => {
      if (released) return;
      released = true;
      session.refs = Math.max(0, session.refs - 1);
      if (session.refs > 0 || session.disposed) return;
      session.disposeTimer = window.setTimeout(() => {
        session.disposeTimer = undefined;
        if (current === session) current = null;
        void destroy(session);
      }, DISPOSE_GRACE_MS);
    },
  };
}

/**
 * 为「连接 + 库」启动语言客户端。相同组合重复调用会复用同一个客户端；
 * 切连接或库时先释放旧的，再启动新的。
 */
export function startSqlLanguageClient(opts: {
  connId: string;
  db: string;
  onError?: (err: unknown) => void;
}): SqlLanguageClientHandle {
  const key = `${opts.connId}::${opts.db}`;

  if (current && current.key === key && !current.disposed) {
    current.refs += 1;
    if (current.disposeTimer !== undefined) {
      window.clearTimeout(current.disposeTimer);
      current.disposeTimer = undefined;
    }
    return makeHandle(current);
  }

  const previous = current;
  if (previous) {
    previous.refs = 0;
    if (previous.disposeTimer !== undefined) {
      window.clearTimeout(previous.disposeTimer);
      previous.disposeTimer = undefined;
    }
    void destroy(previous);
  }

  const url = `${wsBase()}/ws/lsp/${opts.connId}?db=${encodeURIComponent(opts.db)}`;

  const wrapper = new LanguageClientWrapper({
    languageId: "sql",
    connection: {
      options: {
        $family: "WebSocket",
        webSocketUrl: url,
        realization: () => new LcWebSocket(),
      },
      // 引擎没起时不要无限重连，2 次足够覆盖页面刷新初期的抖动
      retryConfig: { retries: 2, timeout: 2000 },
    },
    clientOptions: {
      documentSelector: [{ language: "sql" }],
    },
  });

  const session: Session = {
    key,
    wrapper,
    ready: wrapper.start().catch((err) => {
      opts.onError?.(err);
    }),
    refs: 1,
    disposed: false,
  };
  current = session;
  return makeHandle(session);
}