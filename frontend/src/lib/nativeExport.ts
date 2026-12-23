/**
 * 桌面端（Tauri）原生落盘。
 *
 * WebView2 里没有 File System Access API，导出只能「整份读进内存再下载」，
 * GB 级文件会直接把窗口拖死。桌面壳提供了两个命令补上这块：
 *
 *  - native_save_dialog：系统原生保存对话框，拿到用户选定的绝对路径
 *  - native_sink_open / write / close / abort：打开、追加、收尾、放弃一个本地文件
 *
 * 浏览器（无 Tauri）下这些函数不会被调用，调用方先用 isDesktopShell() 判断。
 */

export function isDesktopShell(): boolean {
  if (typeof window === "undefined") return false;
  const w = window as unknown as { __TAURI_INTERNALS__?: unknown; isTauri?: boolean };
  return Boolean(w.__TAURI_INTERNALS__) || w.isTauri === true;
}

type Invoke = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;

let invokeLoader: Promise<Invoke> | null = null;

/** 懒加载 @tauri-apps/api/core：浏览器构建里这段代码永远不执行 */
function tauriInvoke(): Promise<Invoke> {
  if (!invokeLoader) {
    invokeLoader = import("@tauri-apps/api/core").then(
      (m) => m.invoke as unknown as Invoke
    );
  }
  return invokeLoader;
}

export interface SaveFilter {
  /** 对话框里的类型名，例如「SQL 转储文件」 */
  name: string;
  /** 不带点的扩展名列表，例如 ["sql"] */
  extensions: string[];
}

/** 弹系统保存对话框；用户取消返回 null。 */
export async function pickSavePath(
  suggestedName: string,
  filter?: SaveFilter
): Promise<string | null> {
  const invoke = await tauriInvoke();
  const path = await invoke<string | null>("native_save_dialog", {
    suggestedName,
    filterName: filter?.name ?? null,
    extensions: filter?.extensions ?? null,
  });
  return path ?? null;
}

const B64_CHUNK = 0x4000;

/** Uint8Array → base64（分片拼字符串，避免 fromCharCode 参数过多爆栈） */
function toBase64(bytes: Uint8Array): string {
  let out = "";
  for (let i = 0; i < bytes.length; i += B64_CHUNK) {
    const slice = bytes.subarray(i, Math.min(i + B64_CHUNK, bytes.length));
    out += String.fromCharCode.apply(null, slice as unknown as number[]);
  }
  return btoa(out);
}

/** 一个已打开的本地文件，写满后必须 close() 或 abort()。 */
export class NativeFileSink {
  private constructor(
    private readonly handle: number,
    readonly path: string
  ) {}

  static async open(path: string): Promise<NativeFileSink> {
    const invoke = await tauriInvoke();
    const handle = await invoke<number>("native_sink_open", { path });
    return new NativeFileSink(handle, path);
  }

  /** 追加一段字节，返回累计已写字节数 */
  async write(bytes: Uint8Array): Promise<number> {
    const invoke = await tauriInvoke();
    return invoke<number>("native_sink_write", { handle: this.handle, data: toBase64(bytes) });
  }

  /** 刷盘并关闭，返回最终字节数 */
  async close(): Promise<number> {
    const invoke = await tauriInvoke();
    return invoke<number>("native_sink_close", { handle: this.handle });
  }

  /** 放弃写入；remove 为真时删掉半截文件 */
  async abort(remove = true): Promise<void> {
    const invoke = await tauriInvoke();
    await invoke("native_sink_abort", { handle: this.handle, remove }).catch(() => undefined);
  }
}

export interface NativeSaveResult {
  /** 用户取消保存 */
  canceled: boolean;
  path?: string;
  bytes: number;
}

/** 把 Blob 写到用户选定的文件（分块读、分块写，不额外复制整份内容）。 */
export async function saveBlobNative(
  blob: Blob,
  suggestedName: string,
  filter: SaveFilter,
  onProgress?: (written: number, total: number) => void
): Promise<NativeSaveResult> {
  const path = await pickSavePath(suggestedName, filter);
  if (!path) return { canceled: true, bytes: 0 };

  const sink = await NativeFileSink.open(path);
  let written = 0;
  const total = blob.size;
  try {
    const reader = blob.stream().getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      if (value && value.byteLength > 0) {
        written = await sink.write(value);
        onProgress?.(written, total);
      }
    }
    const bytes = await sink.close();
    onProgress?.(bytes, total);
    return { canceled: false, path, bytes };
  } catch (e) {
    await sink.abort(true);
    throw e;
  }
}

/** 在资源管理器 / 访达里定位文件 */
export async function revealFile(path: string): Promise<void> {
  const invoke = await tauriInvoke();
  await invoke("native_reveal", { path });
}
