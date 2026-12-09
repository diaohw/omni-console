// 极简 LSP 客户端（JSON-RPC 2.0 over WebSocket）。
//
// 只实现 SQL 工作台当前用到的子集：initialize / didOpen / didChange / completion。
// 之所以不引 monaco-languageclient：它依赖 codingame 的 monaco-vscode-api（整套 VS Code 服务层），
// 要求 Monaco 改用它的构建，和 @monaco-editor/react + monaco-editor 的现有接法冲突；
// 而我们只需要协议本身的几个方法，自己实现约 150 行，后续加 hover、diagnostics
// 时再扩 request 即可，协议形状不用改。

type Pending = {
  resolve: (v: unknown) => void;
  reject: (e: unknown) => void;
};

export interface LspCompletionItem {
  label: string;
  kind?: number;
  detail?: string;
  documentation?: string;
  insertText?: string;
  insertTextFormat?: number;
  sortText?: string;
}

export class SqlLspClient {
  private ws?: WebSocket;
  private seq = 1;
  private pending = new Map<number, Pending>();
  private queue: unknown[] = [];
  private uri: string;
  ready = false;

  constructor(
    private connId: string,
    private db: string,
    private onOpen?: () => void
  ) {
    this.uri = `file:///omni/${connId}/${db}/query.sql`;
  }

  connect() {
    const base = window.location.origin.replace(/^http/, "ws");
    const url = `${base}/ws/lsp/${this.connId}?db=${encodeURIComponent(this.db)}`;
    let ws: WebSocket;
    try {
      ws = new WebSocket(url);
    } catch {
      return;
    }
    this.ws = ws;
    ws.onopen = () => {
      void this.request("initialize", {
        processId: null,
        rootUri: null,
        capabilities: { textDocument: { completion: {} } },
      })
        .then((cap) => {
          this.notify("initialized", {});
          this.ready = true;
          this.onOpen?.();
          return cap;
        })
        .catch(() => {
          this.ready = false;
        });
    };
    ws.onmessage = (ev) => {
      let msg: { id?: number; result?: unknown; error?: unknown };
      try {
        msg = JSON.parse(String(ev.data));
      } catch {
        return;
      }
      if (msg.id === undefined) return;
      const p = this.pending.get(msg.id);
      if (!p) return;
      this.pending.delete(msg.id);
      if (msg.error) p.reject(msg.error);
      else p.resolve(msg.result);
    };
    ws.onclose = () => {
      this.ready = false;
    };
    ws.onerror = () => {
      this.ready = false;
    };
  }

  private send(payload: unknown) {
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify(payload));
      return true;
    }
    this.queue.push(payload);
    return false;
  }

  /** 连接建立前发出的通知先入队，onopen 后补发 */
  private flush() {
    const q = this.queue;
    this.queue = [];
    q.forEach((p) => this.send(p));
  }

  notify(method: string, params: unknown) {
    this.send({ jsonrpc: "2.0", method, params });
  }

  request<T = unknown>(method: string, params: unknown): Promise<T> {
    const id = this.seq++;
    return new Promise<T>((resolve, reject) => {
      this.pending.set(id, { resolve: resolve as (v: unknown) => void, reject });
      const ok = this.send({ jsonrpc: "2.0", id, method, params });
      if (ok) this.flush();
      // 3s 未响应就放弃，避免编辑器卡在 pending
      setTimeout(() => {
        if (this.pending.delete(id)) reject(new Error("lsp timeout"));
      }, 3000);
    });
  }

  didOpen(text: string) {
    this.notify("textDocument/didOpen", {
      textDocument: { uri: this.uri, languageId: "sql", version: 1, text },
    });
    if (this.ws?.readyState === WebSocket.OPEN) this.flush();
  }

  didChange(text: string) {
    this.notify("textDocument/didChange", {
      textDocument: { uri: this.uri, version: 2 },
      contentChanges: [{ text }],
    });
  }

  async completion(line: number, character: number): Promise<LspCompletionItem[]> {
    const res = await this.request<{ items?: LspCompletionItem[] }>(
      "textDocument/completion",
      { textDocument: { uri: this.uri }, position: { line, character } }
    );
    return res?.items ?? [];
  }

  dispose() {
    this.ready = false;
    this.pending.clear();
    this.queue = [];
    try {
      this.ws?.close();
    } catch {
      /* 忽略关闭异常 */
    }
    this.ws = undefined;
  }
}