import { toastError, errText } from "../../lib/toast";
import { Fragment, useCallback, useEffect, useMemo, useRef, useState, type MutableRefObject } from "react";
import { useParams } from "react-router-dom";
import { Terminal as XTerm } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import {
  ArrowUp,
  Copy,
  Download,
  FileText,
  Folder,
  FolderPlus,
  FolderUp,
  Home,
  Pencil,
  Plus,
  RotateCw,
  Save,
  Shield,
  TextCursorInput,
  Trash2,
  Upload,
  X,
  type LucideIcon,
} from "lucide-react";
import { App, Button, Checkbox, Input, Modal, Tabs } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import {
  listFiles,
  readFile,
  writeFile,
  deleteFile,
  mkdir,
  renameFile,
  chmodFile,
  uploadChunk,
  uploadStat,
  finishUpload,
  OffsetMismatchError,
  isDesktop,
  downloadUrl,
  downloadTo,
  terminalWsUrl,
} from "../../api/ssh";
import type { FileInfo } from "../../api/ssh";
import ConnBar from "../../components/ui/ConnBar";
import WorkspaceSplit from "../../components/layout/WorkspaceSplit";

/** 编辑器标签页在右侧 Tabs 中的固定 key */
const EDITOR_KEY = "editor";

export default function TerminalPage() {
  const { message } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [termTabs, setTermTabs] = useState<number[]>([1]);
  const [activeTerm, setActiveTerm] = useState(1);
  const [activeKey, setActiveKey] = useState<string>("1");
  /** 当前激活终端的聚焦句柄，路径框跳转后把焦点还给终端 */
  const termFocusRef = useRef<(() => void) | null>(null);
  /** connId -> 活跃 XTerm 实例，避免只依赖可能被 cleanup 置空的闭包 */
  const termInstances = useRef<Map<string, XTerm>>(new Map());

  /** 把焦点还给当前激活的终端：优先调用活跃实例的 focus()，兜底定位本连接的隐藏输入框 */
  const focusTerminal = useCallback(() => {
    if (!connId) return;
    const term = termInstances.current.get(connId);
    if (term) {
      term.focus();
      return;
    }
    const ta = (
      document.querySelector(`[data-conn-id="${connId}"] .xterm-helper-textarea`) ??
      document.querySelector('[data-active="true"] .xterm-helper-textarea') ??
      document.querySelector('.xterm-helper-textarea')
    ) as HTMLElement | null;
    ta?.focus();
  }, [connId]);

  // 文件编辑器状态：双击左侧 SFTP 文件后在右侧编辑器标签页打开
  const [editing, setEditing] = useState<{ path: string; content: string } | null>(null);
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  const addTerm = () => {
    const id = (termTabs[termTabs.length - 1] ?? 0) + 1;
    setTermTabs((s) => [...s, id]);
    setActiveTerm(id);
    setActiveKey(String(id));
  };

  const closeTerm = (id: number) => {
    setTermTabs((s) => {
      const next = s.filter((x) => x !== id);
      if (next.length === 0) next.push(1);
      if (activeTerm === id) {
        const last = next[next.length - 1];
        setActiveTerm(last);
        if (activeKey !== EDITOR_KEY) setActiveKey(String(last));
      }
      return next;
    });
  };

  /** 打开远端文件进入右侧编辑器标签页（脏检查在 SftpBrowser 内做） */
  const openFile = async (full: string) => {
    try {
      const r = await readFile(connId, full);
      setEditing({ path: full, content: r.content });
      setDirty(false);
      setActiveKey(EDITOR_KEY);
    } catch (e) {
      toastError("读取文件失败", e);
    }
  };

  const save = () => {
    if (!editing) return;
    setSaving(true);
    writeFile(connId, editing.path, editing.content)
      .then(() => {
        setDirty(false);
        message.success("已保存");
      })
      .catch((e) => toastError("保存失败", e))
      .finally(() => setSaving(false));
  };

  const closeEditor = () => {
    setEditing(null);
    setDirty(false);
    setActiveKey(String(termTabs[termTabs.length - 1] ?? 1));
  };

  /** 编辑器内打开的远端文件被 SFTP 删除时，关闭编辑器标签页 */
  const closeEditorIf = (full: string) => {
    if (editing?.path === full || editing?.path.startsWith(`${full}/`)) {
      closeEditor();
    }
  };

  return (
    <div className="flex h-full flex-col">
      <ConnBar
        conn={conn}
        extra={
          <span className="font-mono text-[11px] text-content-faint">{conn.user}</span>
        }
      />
      <div className="min-h-0 flex-1 px-2 pb-2 pt-2">
        <WorkspaceSplit
          defaultWidth={380}
          minWidth={240}
          maxWidth={560}
          persistKey="omni.pane.sftp"
          left={
            <SftpBrowser
              connId={connId}
              editingPath={editing?.path ?? null}
              dirty={dirty}
              onOpenFile={openFile}
              onEditingDeleted={closeEditorIf}
              onPathNavigated={focusTerminal}
            />
          }
        >
          <Tabs
            // 让 tab 内容区撑满剩余高度：antd 默认内容区是 auto 高度，
            // 终端只按 xterm 初始行列占住上半屏，下面留一大片背景。
            className="h-full min-h-0 [&>.ant-tabs-body-holder]:min-h-0 [&>.ant-tabs-body-holder]:flex-1 [&_.ant-tabs-body]:h-full [&_.ant-tabs-content]:h-full [&>.ant-tabs-content-holder]:min-h-0 [&>.ant-tabs-content-holder]:flex-1 [&_.ant-tabs-tabpane]:h-full"
            activeKey={activeKey}
            onChange={(k) => {
              setActiveKey(k);
              if (k !== EDITOR_KEY) setActiveTerm(Number(k));
            }}
            tabBarExtraContent={
              <Button
                type="text"
                size="small"
                icon={<Plus className="h-3.5 w-3.5" />}
                onClick={addTerm}
                title="新建终端"
                aria-label="新建终端"
              />
            }
            items={[
              ...termTabs.map((id) => ({
                key: String(id),
                label: (
                  <span className="flex items-center gap-2">
                    终端 {id}
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        closeTerm(id);
                      }}
                      className="flex h-4 w-4 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-black/10 hover:text-content"
                    >
                      ×
                    </button>
                  </span>
                ),
                children: (
                  <TerminalView
                    key={id}
                    connId={connId}
                    active={activeKey === String(id)}
                    termFocusRef={termFocusRef}
                    termInstances={termInstances}
                  />
                ),
              })),
              ...(editing
                ? [
                    {
                      key: EDITOR_KEY,
                      label: (
                        <span className="flex items-center gap-2">
                          <FileText className="h-3.5 w-3.5 text-primary-light" />
                          <span className="max-w-[180px] truncate">{baseName(editing.path)}</span>
                          {dirty && <span className="h-1.5 w-1.5 rounded-full bg-warning" />}
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              closeEditor();
                            }}
                            className="flex h-4 w-4 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-black/10 hover:text-content"
                          >
                            ×
                          </button>
                        </span>
                      ),
                      children: (
                        <EditorPane
                          editing={editing}
                          dirty={dirty}
                          saving={saving}
                          onContentChange={(v) =>
                            setEditing((ed) => (ed ? { ...ed, content: v } : ed))
                          }
                          onDirtyChange={setDirty}
                          onSave={save}
                          onClose={closeEditor}
                        />
                      ),
                    },
                  ]
                : []),
            ]}
          />
        </WorkspaceSplit>
      </div>
    </div>
  );
}

/** 编辑器标签页内容：远端文件文本编辑 + 保存/关闭 */
function EditorPane({
  editing,
  dirty,
  saving,
  onContentChange,
  onDirtyChange,
  onSave,
  onClose,
}: {
  editing: { path: string; content: string };
  dirty: boolean;
  saving: boolean;
  onContentChange: (v: string) => void;
  onDirtyChange: (v: boolean) => void;
  onSave: () => void;
  onClose: () => void;
}) {
  return (
    <div className="flex h-full flex-col rounded-lg border border-line bg-surface-panel">
      <div className="flex items-center gap-2 border-b border-line px-3 py-2">
        <FileText className="h-3.5 w-3.5 shrink-0 text-primary-light" />
        <span className="truncate font-mono text-xs text-content" title={editing.path}>
          {editing.path}
          {dirty && <span className="ml-1 text-warning">●</span>}
        </span>
        <Button
          className="ml-auto"
          size="small"
          type="primary"
          icon={<Save className="h-3.5 w-3.5" />}
          loading={saving}
          onClick={onSave}
        >
          保存
        </Button>
        <Button size="small" type="text" icon={<X className="h-3.5 w-3.5" />} onClick={onClose} title="关闭" />
      </div>
      <textarea
        value={editing.content}
        onChange={(e) => {
          onContentChange(e.target.value);
          onDirtyChange(true);
        }}
        className="min-h-0 flex-1 resize-none bg-transparent p-3 font-mono text-xs text-content outline-none"
        spellCheck={false}
      />
    </div>
  );
}

/** 断线后最多自动重试几次，用完后只留手动重连 */
const MAX_RETRY = 5;

function TerminalView({
  connId,
  active,
  termFocusRef,
  termInstances,
}: {
  connId: string;
  /** 是否为当前激活标签页：用于定位要归还焦点的终端 */
  active: boolean;
  /** 外部调用：把焦点还给本终端（xterm 隐藏输入框） */
  termFocusRef: MutableRefObject<(() => void) | null>;
  /** connId -> 活跃 XTerm 实例表 */
  termInstances: MutableRefObject<Map<string, XTerm>>;
}) {
  const boxRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<XTerm | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const timerRef = useRef<number | null>(null);
  const tickRef = useRef<number | null>(null);
  const retryRef = useRef(0);
  const stoppedRef = useRef(false);
  /** 致命失败（认证/握手被拒）：不再自动重连，等用户手动点重连 */
  const fatalRef = useRef(false);
  const connectRef = useRef<() => void>(() => {});
  const [status, setStatus] = useState<"connecting" | "open" | "closed" | "failed">("connecting");
  const [attempt, setAttempt] = useState(0);
  const [left, setLeft] = useState(0);
  const [failMsg, setFailMsg] = useState("");

  const clearTimers = () => {
    if (timerRef.current) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    if (tickRef.current) {
      window.clearInterval(tickRef.current);
      tickRef.current = null;
    }
  };

  /** 建立一条新的 WebSocket；断线后由 onclose 自己排下一轮重试。 */
  const connect = useCallback(() => {
    const term = termRef.current;
    if (!term) return;
    clearTimers();
    stoppedRef.current = false;
    fatalRef.current = false;
    setFailMsg("");
    setStatus("connecting");
    setLeft(0);

    const ws = new WebSocket(terminalWsUrl(connId));
    wsRef.current = ws;

    ws.onopen = () => {
      retryRef.current = 0;
      setAttempt(0);
      setStatus("open");
      // 新会话的行列要重新对齐，否则远端按 120x40 排版
      try {
        ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
      } catch {
        // 忽略
      }
    };
    ws.onmessage = (e) => {
      const data = typeof e.data === "string" ? e.data : "";
      // 控制帧：后端下发的建连/会话错误（认证失败、握手失败等），不是 pty 输出
      let ctrl: { type?: string; fatal?: boolean; message?: string } | null = null;
      try {
        ctrl = data ? JSON.parse(data) : null;
      } catch {
        ctrl = null;
      }
      if (ctrl && ctrl.type === "error") {
        const msg = ctrl.message || "连接失败";
        setFailMsg(msg);
        if (ctrl.fatal) {
          // 确定性失败：停止自动重试，只留手动重连
          fatalRef.current = true;
          stoppedRef.current = true;
          setStatus("failed");
        }
        return;
      }
      term.write(e.data);
    };
    ws.onclose = () => {
      if (wsRef.current !== ws) return;
      wsRef.current = null;
      if (stoppedRef.current || fatalRef.current) {
        if (fatalRef.current) setStatus("failed");
        else setStatus("closed");
        setAttempt(0);
        return;
      }
      const next = retryRef.current + 1;
      retryRef.current = next;
      setAttempt(next);
      if (next > MAX_RETRY) {
        setStatus("failed");
        return;
      }
      setStatus("closed");
      const delay = Math.min(1000 * 2 ** (next - 1), 8000);
      const deadline = Date.now() + delay;
      setLeft(Math.ceil(delay / 1000));
      tickRef.current = window.setInterval(() => {
        const s = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
        setLeft(s);
        if (s <= 0 && tickRef.current) {
          window.clearInterval(tickRef.current);
          tickRef.current = null;
        }
      }, 250);
      timerRef.current = window.setTimeout(() => {
        clearTimers();
        connectRef.current();
      }, delay);
    };
  }, [connId]);
  connectRef.current = connect;

  const reconnectNow = () => {
    retryRef.current = 0;
    setAttempt(0);
    connect();
  };

  /** 停止自动重试（用户手动取消） */
  const stopRetry = () => {
    clearTimers();
    stoppedRef.current = true;
    setLeft(0);
    setStatus("failed");
  };

  useEffect(() => {
    if (!boxRef.current) return;
    const term = new XTerm({
      cursorBlink: true,
      fontSize: 14,
      fontFamily: "JetBrains Mono, Consolas, monospace",
      theme: { background: "#0d0d0d", foreground: "#e6e6e6", cursor: "#366ef4" },
    });
    const fitAddon = new FitAddon();
    term.loadAddon(fitAddon);
    term.open(boxRef.current);
    termRef.current = term;
    termFocusRef.current = () => term.focus();
    termInstances.current.set(connId, term);
    term.writeln("\x1b[1;34mOmni Console 终端\x1b[0m 正在连接...");

    // 输入只绑一次，始终写向「当前」那条 socket，重连后自动跟着换
    term.onData((d) => {
      try {
        wsRef.current?.send(d);
      } catch {
        // socket 已关，等重连
      }
    });
    term.onResize(({ cols, rows }) => {
      try {
        wsRef.current?.send(JSON.stringify({ type: "resize", cols, rows }));
      } catch {
        // 忽略
      }
    });

    // 容器尺寸为 0（隐藏/刚挂载）时不 fit：renderer 维度未就绪会抛 dimensions 异常。
    const fitSafe = () => {
      const box = boxRef.current;
      if (!box || box.clientWidth === 0 || box.clientHeight === 0) return;
      try {
        fitAddon.fit();
      } catch {
        // 容器尚未布局完成，忽略
      }
    };

    // 容器尺寸变化（切 tab、收起侧栏、拖窗口）后重新 fit，否则行列数停在首次布局的值
    let raf = 0;
    const refit = () => {
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(fitSafe);
    };
    raf = requestAnimationFrame(fitSafe);
    const ro = new ResizeObserver(refit);
    ro.observe(boxRef.current);

    connect();

    return () => {
      cancelAnimationFrame(raf);
      ro.disconnect();
      clearTimers();
      stoppedRef.current = true;
      const ws = wsRef.current;
      wsRef.current = null;
      ws?.close();
      term.dispose();
      termRef.current = null;
      termFocusRef.current = null;
      termInstances.current.delete(connId);
    };
  }, [connect]);

  const tone =
    status === "open"
      ? "bg-success"
      : status === "connecting"
        ? "bg-primary animate-pulse"
        : status === "failed"
          ? "bg-danger"
          : "bg-warning";

  return (
    <div data-active={active} data-conn-id={connId} className="relative h-full w-full rounded-lg bg-[#0d0d0d] p-2">
      <div ref={boxRef} className="h-full w-full" />
      {status !== "open" && (
        <div className="absolute bottom-3 right-3 flex max-w-[80%] items-center gap-2 rounded-full border border-line bg-surface-panel/95 px-3 py-1.5 text-xs shadow-panel">
          <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${tone}`} />
          <span className="min-w-0 truncate text-content-muted" title={failMsg}>
            {status === "connecting"
              ? attempt > 0
                ? `重连中（第 ${attempt}/${MAX_RETRY} 次）…`
                : "连接中…"
              : status === "failed"
                ? failMsg || "连接失败"
                : `连接已断开${left > 0 ? `，${left}s 后第 ${attempt}/${MAX_RETRY} 次重连` : ""}`}
          </span>
          {status !== "connecting" && (
            <Button size="small" type="text" onClick={reconnectNow}>
              立即重连
            </Button>
          )}
          {status === "closed" && left > 0 && (
            <Button size="small" type="text" onClick={stopRetry}>
              取消
            </Button>
          )}
        </div>
      )}
    </div>
  );
}

/* -------------------------------- SFTP 文件浏览器（左栏） -------------------------------- */

function SftpBrowser({
  connId,
  editingPath,
  dirty,
  onOpenFile,
  onEditingDeleted,
  onPathNavigated,
}: {
  connId: string;
  /** 右侧编辑器当前打开的远端路径，用于脏检查与行内高亮 */
  editingPath: string | null;
  /** 是否存在未保存修改 */
  dirty: boolean;
  onOpenFile: (full: string) => void;
  onEditingDeleted: (full: string) => void;
  /** 路径跳转完成回调：用于把焦点还给终端 */
  onPathNavigated?: () => void;
}) {
  const { message, modal } = App.useApp();
  const [dir, setDir] = useState("/");
  const [cache, setCache] = useState<Record<string, FileInfo[]>>({});
  const [loading, setLoading] = useState(false);
  /** 目录列表加载失败的常驻错误信息；为空表示正常 */
  const [loadError, setLoadError] = useState("");

  const [mkdirVisible, setMkdirVisible] = useState(false);
  const [mkdirName, setMkdirName] = useState("");
  const [renameTarget, setRenameTarget] = useState<string | null>(null);
  const [renameName, setRenameName] = useState("");
  const [chmodTarget, setChmodTarget] = useState<string | null>(null);
  const [chmodMask, setChmodMask] = useState(0o755);
  const [copyOpen, setCopyOpen] = useState(false);
  /** 路径输入框草稿：失焦/回车时才真正跳转 */
  const [pathDraft, setPathDraft] = useState(dir);
  /** 路径补全下拉是否展开（受控，选择/跳转后关闭） */
  const [ddOpen, setDdOpen] = useState(false);
  /** 下拉中键盘高亮的候选项下标 */
  const [activeIdx, setActiveIdx] = useState(0);

  // 目录清单缓存：刷新/失效共用同一份数据
  const cacheRef = useRef<Record<string, FileInfo[]>>({});
  const dirRef = useRef("/");
  const dirtyRef = useRef(dirty);
  const editingRef = useRef<string | null>(editingPath);

  dirtyRef.current = dirty;
  editingRef.current = editingPath;

  const put = useCallback((p: string, list: FileInfo[]) => {
    cacheRef.current = { ...cacheRef.current, [p]: list };
    setCache(cacheRef.current);
  }, []);

  const fetchDir = useCallback(
    async (p: string) => {
      const list = await listFiles(connId, p);
      put(p, list);
      return list;
    },
    [connId, put]
  );

  const invalidate = useCallback((p: string) => {
    const next = { ...cacheRef.current };
    const prefix = p === "/" ? "/" : `${p}/`;
    for (const k of Object.keys(next)) {
      if (k === p || k.startsWith(prefix)) delete next[k];
    }
    cacheRef.current = next;
    setCache(next);
  }, []);

  /** 最近一次成功加载的目录，跳转失败时回退到它 */
  const goodDirRef = useRef("/");

  const selectDir = useCallback(
    async (p: string) => {
      setLoading(true);
      try {
        if (!cacheRef.current[p]) await fetchDir(p);
        dirRef.current = p;
        goodDirRef.current = p;
        setDir(p);
        setLoadError("");
        return true;
      } catch (e) {
        setLoadError(errText(e));
        return false;
      } finally {
        setLoading(false);
      }
    },
    [fetchDir]
  );

  useEffect(() => {
    void selectDir("/");
  }, [selectDir]);

  // 当前目录变化后，把路径草稿同步成最新路径
  useEffect(() => {
    setPathDraft(dir);
  }, [dir]);

  /** 路径输入框跳转：解析相对/绝对路径与 .. 、.，失败时回退到原路径 */
  const navigateTo = useCallback(
    async (raw: string) => {
      const p = normalizePath(raw.trim(), dirRef.current);
      if (p === dirRef.current) {
        setPathDraft(dirRef.current);
        onPathNavigated?.();
        return;
      }
      const ok = await selectDir(p);
      if (!ok) setPathDraft(goodDirRef.current);
      onPathNavigated?.();
    },
    [selectDir, onPathNavigated]
  );

  /** 选中补全候选：更新草稿、关闭下拉并跳转 */
  const pickOption = useCallback(
    (v: string) => {
      setPathDraft(v);
      setDdOpen(false);
      setActiveIdx(0);
      void navigateTo(v);
    },
    [navigateTo]
  );

  const files = useMemo(() => sortEntries(cache[dir] ?? []), [cache, dir]);

  /** 路径补全候选：按当前草稿的父级目录与末段前缀，匹配已缓存的子目录 */
  const pathOptions = useMemo(() => {
    const draft = pathDraft.trim();
    if (!draft) return [];
    const abs = draft.startsWith("/");
    const lastSlash = draft.lastIndexOf("/");
    const parent = lastSlash >= 0 ? draft.slice(0, lastSlash) : "";
    const prefix = lastSlash >= 0 ? draft.slice(lastSlash + 1) : draft;
    const parentKey = abs ? parent || "/" : dirRef.current;
    const list = cacheRef.current[parentKey] ?? [];
    return list
      .filter((f) => f.isDir && f.name.toLowerCase().startsWith(prefix.toLowerCase()))
      .map((f) => ({
        value: abs ? joinPath(parent || "/", f.name) : joinPath(dirRef.current, f.name),
        name: f.name,
      }));
  }, [pathDraft, dir]);

  const copyPath = async () => {
    if (await copyToClipboard(dir)) {
      message.success("路径已复制");
    } else {
      // 内嵌 WebView 常拒绝剪贴板写入，退化成可手动复制的弹窗
      setCopyOpen(true);
    }
  };

  const refresh = useCallback(
    async (p = dirRef.current) => {
      invalidate(p);
      setLoading(true);
      try {
        await fetchDir(p);
        setLoadError("");
      } catch (e) {
        setLoadError(errText(e));
      } finally {
        setLoading(false);
      }
    },
    [fetchDir, invalidate]
  );

  const goUp = () => {
    if (dir === "/") return;
    void selectDir(parentOf(dir));
  };

  const openFile = (f: FileInfo) => {
    const full = joinPath(dir, f.name);
    if (dirtyRef.current && editingRef.current !== full) {
      modal.confirm({
        title: "有未保存的修改",
        content: `${editingRef.current} 尚未保存，打开其它文件会丢失修改。`,
        okText: "继续",
        cancelText: "取消",
        onOk: () => onOpenFile(full),
      });
      return;
    }
    onOpenFile(full);
  };

  const remove = (f: FileInfo) => {
    const full = joinPath(dirRef.current, f.name);
    modal.confirm({
      title: `删除${f.isDir ? "目录" : "文件"}`,
      content: `${full}${f.isDir ? "（含其下全部内容）" : ""}`,
      okText: "删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: async () => {
        try {
          await deleteFile(connId, full);
          message.success("已删除");
          onEditingDeleted(full);
          invalidate(full);
          await refresh();
        } catch (e) {
          toastError("删除失败", e);
        }
      },
    });
  };

  const doMkdir = () => {
    const name = mkdirName.trim();
    if (!name) return;
    mkdir(connId, joinPath(dirRef.current, name))
      .then(() => {
        message.success("目录已创建");
        setMkdirVisible(false);
        setMkdirName("");
        setLoadError("");
        // 局部追加新目录，不做整目录刷新，避免列表闪烁/重载
        const cur = dirRef.current;
        const curList = cacheRef.current[cur] ?? [];
        if (!curList.some((f) => f.name === name)) {
          const entry: FileInfo = {
            name,
            isDir: true,
            size: 0,
            mode: 0o755,
            modTime: Date.now(),
          };
          put(cur, [...curList, entry]);
        }
      })
      .catch((e) => toastError("创建失败", e));
  };

  const doRename = () => {
    if (!renameTarget || !renameName.trim()) return;
    const oldPath = renameTarget;
    const newPath = joinPath(parentOf(oldPath), renameName.trim());
    renameFile(connId, oldPath, newPath)
      .then(async () => {
        message.success("已重命名");
        setRenameTarget(null);
        invalidate(oldPath);
        await refresh();
      })
      .catch((e) => toastError("重命名失败", e));
  };

  const doChmod = () => {
    if (!chmodTarget) return;
    chmodFile(connId, chmodTarget, chmodMask)
      .then(async () => {
        message.success("权限已更新");
        setChmodTarget(null);
        await refresh();
      })
      .catch((e) => toastError("权限修改失败", e));
  };

  /** 单块 8MB：千兆内网约 0.1s，5Mbps 家宽上行约 13s，单块失败重传代价可接受。 */
  const CHUNK_SIZE = 8 * 1024 * 1024;

  /**
   * 分块上传单个文件：先写远端 x.part，全部字节到齐后原子换名成 x。
   * 开传前查一次 .part 大小，命中就从中断处续传；要求 .part 是块大小的整数倍，
   * 否则说明上次写残了，从 0 重来（offset=0 的首块会直接截断重建）。
   */
  const uploadOneFile = async (
    file: File,
    remote: string,
    onProgress: (sent: number) => void
  ) => {
    const tmp = `${remote}.part`;
    let offset = 0;
    try {
      const st = await uploadStat(connId, tmp);
      if (st.size > 0 && st.size < file.size && st.size % CHUNK_SIZE === 0) {
        offset = st.size;
      }
    } catch {
      offset = 0;
    }
    onProgress(offset);

    if (file.size === 0) {
      await uploadChunk(connId, tmp, new Blob([]), 0, 0);
      await finishUpload(connId, tmp, remote);
      return;
    }

    let resets = 0;
    while (offset < file.size) {
      try {
        const blob = file.slice(offset, Math.min(offset + CHUNK_SIZE, file.size));
        const r = await uploadChunk(connId, tmp, blob, offset, file.size);
        offset = r.size;
        onProgress(offset);
      } catch (e) {
        // 远端大小与 offset 漂移（上次写了一半 / 别人也在写）：重查后对齐重来，最多自愈一次。
        if (e instanceof OffsetMismatchError && resets < 1) {
          resets += 1;
          const st = await uploadStat(connId, tmp);
          offset = st.size < file.size && st.size % CHUNK_SIZE === 0 ? st.size : 0;
          onProgress(offset);
          continue;
        }
        throw e;
      }
    }
    await finishUpload(connId, tmp, remote);
  };

  /**
   * 上传一批文件到 target。relativePath 形如 "proj/src/main.go"（目录上传时带层级），
   * 先按层级把缺的目录补出来（后端 mkdir 已改成 MkdirAll，可一次补多级），再逐个传文件。
   */
  const uploadBatch = async (
    picked: { file: File; relativePath: string }[],
    target: string
  ) => {
    const dirs = new Set<string>();
    for (const p of picked) {
      const slash = p.relativePath.lastIndexOf("/");
      if (slash <= 0) continue;
      const parts = p.relativePath.slice(0, slash).split("/");
      let acc = "";
      for (const seg of parts) {
        acc = acc ? `${acc}/${seg}` : seg;
        dirs.add(acc);
      }
    }
    const dirList = [...dirs].sort(
      (a, b) => a.split("/").length - b.split("/").length
    );
    const total = dirList.length + picked.length;
    let done = 0;
    const key = `upload-${Date.now()}`;
    const tick = (content: string) =>
      message.open({ key, type: "loading", content, duration: 0 });
    const mb = (n: number) => (n / 1024 / 1024).toFixed(1);

    tick(`准备上传 0/${total}`);
    let ok = 0;
    try {
      for (const d of dirList) {
        await mkdir(connId, joinPath(target, d));
        done += 1;
        tick(`创建目录 ${done}/${total}：${d}`);
      }
      for (const p of picked) {
        try {
          let lastPaint = 0;
          await uploadOneFile(p.file, joinPath(target, p.relativePath), (sent) => {
            const now = Date.now();
            // 小文件（一块以内）只在结束时刷一次，大文件 120ms 节流，别把 message 刷爆。
            if (now - lastPaint < 120 && sent < p.file.size) return;
            lastPaint = now;
            const pct = p.file.size ? ((sent / p.file.size) * 100).toFixed(1) : "100";
            tick(
              `上传中 ${pct}% · ${mb(sent)}/${mb(p.file.size)} MB · ${done + 1}/${total}：${p.relativePath}`
            );
          });
          ok += 1;
        } catch (err) {
          toastError(`上传失败：${p.relativePath}`, err);
        }
        done += 1;
        tick(`上传中 ${done}/${total}：${p.relativePath}`);
      }
      message.open({
        key,
        type: ok === picked.length ? "success" : "warning",
        content:
          ok === picked.length
            ? `已上传 ${ok} 个文件`
            : `已上传 ${ok}/${picked.length} 个文件，其余失败`,
        duration: 2.5,
      });
    } catch (e) {
      message.destroy(key);
      toastError("上传中断", e);
    } finally {
      await refresh(target);
    }
  };

  const handleUpload = (dirMode = false) => {
    const input = document.createElement("input");
    input.type = "file";
    input.multiple = true;
    if (dirMode) {
      // Chrome/Edge/WebView2 与 Firefox 50+/Safari 11.1+ 都认这个非标准属性；
      // 选中目录后每个 File 的 webkitRelativePath 就是 "目录/子目录/文件名"。
      input.setAttribute("webkitdirectory", "");
      input.setAttribute("directory", "");
    }
    input.onchange = async (e) => {
      const list = Array.from((e.target as HTMLInputElement).files ?? []);
      if (!list.length) return;
      await uploadBatch(
        list.map((f) => ({
          file: f,
          relativePath: dirMode ? f.webkitRelativePath || f.name : f.name,
        })),
        dirRef.current
      );
    };
    input.click();
  };

  /**
   * 下载按环境分流：
   * - 桌面壳：让本机引擎把文件流式写到用户下载目录，拿到真实路径后提示；
   * - 浏览器：给 <a download> 直链，由浏览器下载管理器接管（进度、暂停都是原生的）。
   */
  const handleDownload = (f: FileInfo) => {
    const full = joinPath(dir, f.name);
    if (isDesktop()) {
      const key = `dl-${Date.now()}`;
      message.open({ key, type: "loading", content: `正在下载 ${f.name}…`, duration: 0 });
      downloadTo(connId, full)
        .then((r) => {
          const size =
            r.size === 0
              ? "0 B"
              : r.size >= 1024 * 1024
                ? `${(r.size / 1024 / 1024).toFixed(1)} MB`
                : `${Math.max(1, Math.round(r.size / 1024))} KB`;
          message.open({
            key,
            type: "success",
            content:
              r.resumed > 0
                ? `已保存到 ${r.path}（${size}，从 ${(r.resumed / 1024 / 1024).toFixed(1)} MB 处续传）`
                : `已保存到 ${r.path}（${size}）`,
            duration: 4,
          });
        })
        .catch((e) => {
          message.destroy(key);
          toastError("下载失败", e);
        });
      return;
    }
    const a = document.createElement("a");
    a.href = downloadUrl(connId, full);
    a.download = f.name;
    a.rel = "noopener";
    a.click();
  };

  return (
    <div className="flex h-full flex-col gap-2">
      {/* 工具条：上级 / 路径 / 新建目录 / 上传 / 刷新 */}
      <div className="flex shrink-0 items-center gap-1 rounded-lg border border-line bg-surface-panel px-2 py-1.5">
        <Button
          size="small"
          type="text"
          icon={<ArrowUp className="h-4 w-4" />}
          disabled={dir === "/"}
          onClick={goUp}
          title="上级目录"
        />
        <Button
          size="small"
          type="text"
          icon={<Home className="h-4 w-4" />}
          onClick={() => void selectDir("/")}
          title="根目录"
        />
        <div className="flex-1" />
        <div className="flex shrink-0 items-center gap-1">
          <Button
            size="small"
            type="text"
            icon={<FolderPlus className="h-4 w-4" />}
            onClick={() => setMkdirVisible(true)}
            title="新建目录"
          />
          <Button size="small" type="text" icon={<Upload className="h-4 w-4" />} onClick={() => handleUpload(false)}>
            上传
          </Button>
          <Button
            size="small"
            type="text"
            icon={<FolderUp className="h-4 w-4" />}
            onClick={() => handleUpload(true)}
            title="上传目录（保留子目录结构）"
          />
          <Button
            size="small"
            type="text"
            icon={<RotateCw className="h-4 w-4" />}
            onClick={() => void refresh()}
            title="刷新"
          />
        </div>
      </div>

      {/* 当前目录文件列表 */}
      <div className="flex min-h-0 flex-1 flex-col rounded-lg border border-line bg-surface-panel">
        <div className="flex shrink-0 items-center gap-1 border-b border-line px-2 py-1.5">
          <div className="relative min-w-0 flex-1">
            <Input
              size="small"
              spellCheck={false}
              className="min-w-0 font-mono"
              value={pathDraft}
              placeholder="路径，回车跳转"
              onChange={(e) => {
                setPathDraft(e.target.value);
                setDdOpen(true);
                setActiveIdx(0);
              }}
              onFocus={() => setDdOpen(true)}
              onBlur={() => {
                setDdOpen(false);
                void navigateTo(pathDraft);
              }}
              onKeyDown={(e) => {
                if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                  e.preventDefault();
                  if (!pathOptions.length) return;
                  const d = e.key === "ArrowDown" ? 1 : -1;
                  setActiveIdx((i) => (i + d + pathOptions.length) % pathOptions.length);
                } else if (e.key === "Enter") {
                  e.preventDefault();
                  const opt = pathOptions[activeIdx];
                  pickOption(opt ? opt.value : pathDraft);
                } else if (e.key === "Escape") {
                  setDdOpen(false);
                }
              }}
            />
            {ddOpen && pathOptions.length > 0 && (
              <div className="absolute left-0 right-0 top-full z-[1050] mt-1 max-h-56 overflow-auto rounded-md border border-line bg-surface-panel shadow-panel">
                {pathOptions.map((o, i) => (
                  <div
                    key={o.value}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      pickOption(o.value);
                    }}
                    onMouseEnter={() => setActiveIdx(i)}
                    className={`cursor-pointer px-2.5 py-1.5 font-mono text-xs ${
                      i === activeIdx ? "bg-brand/15 text-content" : "text-content-muted"
                    }`}
                  >
                    {o.name}
                  </div>
                ))}
              </div>
            )}
          </div>
          <Button
            className="shrink-0"
            size="small"
            type="text"
            icon={<Copy className="h-3.5 w-3.5" />}
            onClick={() => void copyPath()}
            title="复制当前路径"
          />
        </div>

        <div className="min-h-0 flex-1 overflow-auto">
          {files.map((f) => {
            const full = joinPath(dir, f.name);
            const active = editingPath === full;
            return (
              <div
                key={f.name}
                className={`group relative grid cursor-default grid-cols-[minmax(0,1fr)_88px] items-center gap-2 px-3 py-1.5 text-sm text-content hover:bg-surface-raised ${
                  active ? "bg-primary/10" : ""
                }`}
                onDoubleClick={() => (f.isDir ? void selectDir(full) : openFile(f))}
              >
                <span className="flex min-w-0 items-center gap-2">
                  {f.isDir ? (
                    <Folder className="h-4 w-4 shrink-0 text-warning" />
                  ) : (
                    <FileText className="h-4 w-4 shrink-0 text-primary-light" />
                  )}
                  <span className="truncate">{f.name}</span>
                </span>
                <span className="text-right font-mono text-[11px] text-content-faint">
                  {f.isDir ? "" : formatSize(f.size)}
                </span>
                <span className="pointer-events-none absolute right-2 top-1/2 flex -translate-y-1/2 items-center gap-0.5 rounded bg-surface-panel px-1 opacity-0 shadow-panel group-hover:pointer-events-auto group-hover:opacity-100">
                  {!f.isDir && (
                    <IconBtn icon={Pencil} title="编辑" onClick={() => openFile(f)} />
                  )}
                  {!f.isDir && (
                    <IconBtn icon={Download} title="下载" onClick={() => handleDownload(f)} />
                  )}
                  <IconBtn
                    icon={TextCursorInput}
                    title="重命名"
                    onClick={() => {
                      setRenameTarget(full);
                      setRenameName(f.name);
                    }}
                  />
                  <IconBtn
                    icon={Shield}
                    title="权限"
                    onClick={() => {
                      setChmodTarget(full);
                      setChmodMask(f.mode ?? 0o755);
                    }}
                  />
                  <IconBtn icon={Trash2} title="删除" danger onClick={() => remove(f)} />
                </span>
              </div>
            );
          })}
          {loadError ? (
            <div className="flex flex-col items-center gap-2 px-3 py-6 text-center">
              <span className="max-w-full break-words text-xs text-danger" title={loadError}>
                {loadError}
              </span>
              <Button
                size="small"
                type="text"
                icon={<RotateCw className="h-3.5 w-3.5" />}
                onClick={() => void refresh()}
              >
                重试
              </Button>
            </div>
          ) : (
            files.length === 0 && (
              <div className="px-3 py-6 text-center text-xs text-content-faint">
                {loading ? "加载中…" : "空目录"}
              </div>
            )
          )}
        </div>
      </div>

      {/* 底部状态栏：当前路径 + 条目数 */}
      <div className="flex shrink-0 items-center gap-2 rounded-lg border border-line bg-surface-panel px-3 py-1 text-[11px] text-content-faint">
        <span className="min-w-0 flex-1 truncate font-mono" title={dir}>
          {dir}
        </span>
        <span>共 {files.length} 项</span>
      </div>

      <Modal
        open={mkdirVisible}
        title="新建目录"
        onCancel={() => setMkdirVisible(false)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setMkdirVisible(false)}>取消</Button>
            <Button type="primary" onClick={doMkdir}>创建</Button>
          </div>
        }
      >
        <Input value={mkdirName} onChange={(e) => setMkdirName(e.target.value)} placeholder="目录名" />
      </Modal>

      <Modal
        open={!!renameTarget}
        title="重命名"
        onCancel={() => setRenameTarget(null)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setRenameTarget(null)}>取消</Button>
            <Button type="primary" onClick={doRename}>确定</Button>
          </div>
        }
      >
        <Input value={renameName} onChange={(e) => setRenameName(e.target.value)} placeholder="新名称" />
      </Modal>

      <Modal
        open={!!chmodTarget}
        title="修改权限"
        onCancel={() => setChmodTarget(null)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setChmodTarget(null)}>取消</Button>
            <Button type="primary" onClick={doChmod}>确定</Button>
          </div>
        }
      >
        <div className="mb-3 truncate font-mono text-xs text-content-faint" title={chmodTarget ?? undefined}>
          {chmodTarget}
        </div>
        <div className="grid grid-cols-[64px_1fr_1fr_1fr] items-center gap-2 text-sm">
          <span />
          <span className="text-center text-xs text-content-faint">读</span>
          <span className="text-center text-xs text-content-faint">写</span>
          <span className="text-center text-xs text-content-faint">执行</span>
          {PERM_MATRIX.map((g) => (
            <Fragment key={g.group}>
              <span className="text-content">{g.group}</span>
              {g.bits.map((b) => (
                <div key={b.label} className="flex justify-center">
                  <Checkbox
                    checked={(chmodMask & b.v) !== 0}
                    onChange={(e) =>
                      setChmodMask((m) => (e.target.checked ? m | b.v : m & ~b.v))
                    }
                  />
                </div>
              ))}
            </Fragment>
          ))}
        </div>
        <div className="mt-4 flex items-center gap-2 font-mono text-sm">
          <span className="text-content-faint">权限码</span>
          <span className="font-semibold text-content">{octalPerm(chmodMask)}</span>
          <span className="text-content-muted">{rwxPerm(chmodMask)}</span>
        </div>
      </Modal>

      <Modal
        open={copyOpen}
        title="复制路径"
        onCancel={() => setCopyOpen(false)}
        footer={<Button onClick={() => setCopyOpen(false)}>关闭</Button>}
      >
        <Input
          value={dir}
          readOnly
          autoFocus
          onFocus={(e) => e.currentTarget.select()}
        />
        <div className="mt-2 text-xs text-content-faint">
          当前环境不允许直接写剪贴板，路径已选中，按 Ctrl+C 复制即可。
        </div>
      </Modal>
    </div>
  );
}

function IconBtn({
  icon: Icon,
  title,
  onClick,
  danger,
}: {
  icon: LucideIcon;
  title: string;
  onClick: () => void;
  danger?: boolean;
}) {
  return (
    <button
      type="button"
      title={title}
      aria-label={title}
      onClick={onClick}
      className={`flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-surface-raised ${
        danger ? "hover:text-danger" : "hover:text-content"
      }`}
    >
      <Icon className="h-3.5 w-3.5" />
    </button>
  );
}

/* ---------------------------------- 工具 ---------------------------------- */

/** 权限位矩阵：用户/组/其他 × 读/写/执行，值为对应八进制位 */
const PERM_MATRIX = [
  {
    group: "用户",
    bits: [
      { label: "读", v: 0o400 },
      { label: "写", v: 0o200 },
      { label: "执行", v: 0o100 },
    ],
  },
  {
    group: "组",
    bits: [
      { label: "读", v: 0o040 },
      { label: "写", v: 0o020 },
      { label: "执行", v: 0o010 },
    ],
  },
  {
    group: "其他",
    bits: [
      { label: "读", v: 0o004 },
      { label: "写", v: 0o002 },
      { label: "执行", v: 0o001 },
    ],
  },
];

/** 掩码 → 三位八进制权限码，如 0o755 → "755" */
const octalPerm = (mask: number) => (mask & 0o777).toString(8).padStart(3, "0");

/** 掩码 → rwx 字符串，如 0o755 → "rwxr-xr-x" */
const rwxPerm = (mask: number) =>
  PERM_MATRIX.flatMap((g) =>
    g.bits.map((b) => {
      if ((mask & b.v) === 0) return "-";
      return b.label === "读" ? "r" : b.label === "写" ? "w" : "x";
    })
  ).join("");

function joinPath(base: string, name: string) {
  return base === "/" ? `/${name}` : `${base}/${name}`;
}

function parentOf(p: string) {
  if (p === "/") return "/";
  const i = p.lastIndexOf("/");
  return i <= 0 ? "/" : p.slice(0, i);
}

/**
 * 解析路径：支持绝对路径与相对路径，折叠 `.`、`..`、重复斜杠。
 * 输入相对路径时以 base 为基准。
 */
function normalizePath(input: string, base: string): string {
  if (!input) return base;
  const abs = input.startsWith("/") ? input : joinPath(base, input);
  const parts: string[] = [];
  for (const seg of abs.split("/")) {
    if (seg === "" || seg === ".") continue;
    if (seg === "..") parts.pop();
    else parts.push(seg);
  }
  return "/" + parts.join("/");
}

function baseName(p: string) {
  const i = p.lastIndexOf("/");
  return i < 0 ? p : p.slice(i + 1);
}

function sortEntries(list: FileInfo[]) {
  return [...list].sort((a, b) =>
    a.isDir === b.isDir
      ? a.name.localeCompare(b.name, "zh-Hans-CN", { numeric: true })
      : a.isDir
        ? -1
        : 1
  );
}

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
  return `${(bytes / 1024 / 1024 / 1024).toFixed(2)} GB`;
}

/** 写剪贴板：内嵌 WebView 常拒绝 navigator.clipboard，退回 execCommand，失败再让调用方弹窗兜底。 */
async function copyToClipboard(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    // 走降级
  }
  try {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}
