import { toastError, errText } from "../../lib/toast";
import { describeSshError } from "../../lib/sshError";
import {
  Fragment,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Terminal as XTerm } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import {
  Activity,
  ArrowUp,
  ChevronDown,
  Copy,
  Download,
  FileText,
  Folder,
  FolderPlus,
  FolderUp,
  Home,
  Pencil,
  Plus,
  PlugZap,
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
import { useThemeStore } from "../../stores/themeStore";
import { getPalette } from "../../theme/palettes";
import { buildTerminalTheme } from "../../theme/terminalTheme";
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
import { RunStatusPanel } from "./RunStatusPanel";

/** 编辑器标签页在右侧 Tabs 中的固定 key */
const EDITOR_KEY = "editor";

export default function TerminalPage() {
  const { message } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) =>
    s.connections.find((c) => c.id === connId),
  );
  const [termTabs, setTermTabs] = useState<number[]>([1]);
  const [activeTerm, setActiveTerm] = useState(1);
  const [activeKey, setActiveKey] = useState<string>("1");
  /** 运行状态面板：上次的开关状态记在本地，重开连接保持习惯 */
  const [statsOpen, setStatsOpen] = useState(
    () => localStorage.getItem("omni.pane.stats") !== "0",
  );
  const toggleStats = () => {
    setStatsOpen((v) => {
      localStorage.setItem("omni.pane.stats", v ? "0" : "1");
      return !v;
    });
  };
  /** 工作区实际宽度：窄窗口下面板改为浮层，避免把终端压成一条缝 */
  const [paneWidth, setPaneWidth] = useState(0);
  const paneRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = paneRef.current;
    if (!el) return;
    const ro = new ResizeObserver(([entry]) =>
      setPaneWidth(entry.contentRect.width),
    );
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  // 236px 面板 + 终端至少留 420px，再减去左栏，低于 780 就浮起来
  const statsFloat = paneWidth > 0 && paneWidth < 780;

  // 文件编辑器状态：双击左侧 SFTP 文件后在右侧编辑器标签页打开
  const [editing, setEditing] = useState<{
    path: string;
    content: string;
  } | null>(null);
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);

  /**
   * 终端会话是否真的连上（后端发来 ready 帧）。
   * 左栏 SFTP 目录和右侧运行状态都要等它为 true 才开始取数：
   * 拨号阶段并发请求必然失败，会把两侧刷成错误卡片，而用户真正的注意力在终端。
   */
  const [sshReady, setSshReady] = useState(false);
  useEffect(() => {
    setSshReady(false);
  }, [connId]);

  if (!connId || !conn) {
    return (
      <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>
    );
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
          <span className="flex items-center gap-1.5">
            <span className="font-mono text-[11px] text-content-faint">
              {conn.user}
            </span>
            <button
              type="button"
              onClick={toggleStats}
              title={statsOpen ? "收起运行状态" : "打开运行状态"}
              aria-label="运行状态"
              className={`flex h-6 w-6 cursor-pointer items-center justify-center rounded transition-colors ${
                statsOpen
                  ? "bg-primary-subtle text-primary"
                  : "text-content-faint hover:bg-surface-raised hover:text-content"
              }`}
            >
              <Activity className="h-3.5 w-3.5" />
            </button>
          </span>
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
              key={connId}
              connId={connId}
              ready={sshReady}
              editingPath={editing?.path ?? null}
              dirty={dirty}
              onOpenFile={openFile}
              onEditingDeleted={closeEditorIf}
            />
          }
        >
          <div ref={paneRef} className="relative flex h-full min-h-0 gap-2">
            <div className="min-w-0 flex-1">
              <Tabs
                // 让 tab 内容区撑满剩余高度：antd 默认内容区是 auto 高度，
                // 终端只按 xterm 初始行列占住上半屏，下面留一大片背景。
                className="omni-tabs-pills h-full min-h-0 [&>.ant-tabs-body-holder]:min-h-0 [&>.ant-tabs-body-holder]:flex-1 [&_.ant-tabs-body]:h-full [&_.ant-tabs-content]:h-full [&>.ant-tabs-content-holder]:min-h-0 [&>.ant-tabs-content-holder]:flex-1 [&_.ant-tabs-tabpane]:h-full"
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
                        onReady={() => setSshReady(true)}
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
                              <span className="max-w-[180px] truncate">
                                {baseName(editing.path)}
                              </span>
                              {dirty && (
                                <span className="h-1.5 w-1.5 rounded-full bg-warning" />
                              )}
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
                                setEditing((ed) =>
                                  ed ? { ...ed, content: v } : ed,
                                )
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
            </div>
            {statsOpen && (
              <div
                className={
                  statsFloat
                    ? "absolute inset-y-2 right-2 z-30 flex shadow-pop"
                    : "flex shrink-0"
                }
              >
                <RunStatusPanel
                  connId={connId}
                  ready={sshReady}
                  onClose={() => toggleStats()}
                />
              </div>
            )}
          </div>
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
        <span
          className="truncate font-mono text-xs text-content"
          title={editing.path}
        >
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
        <Button
          size="small"
          type="text"
          icon={<X className="h-3.5 w-3.5" />}
          onClick={onClose}
          title="关闭"
        />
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

/**
 * 终端连接失败的居中卡片。
 * 之前只有右下角一个长条胶囊，小窗口里被忽略，而且内容是 `dial tcp …: i/o timeout`。
 */
function SshFailPanel({
  raw,
  connId,
  onRetry,
}: {
  raw: string;
  connId: string;
  onRetry: () => void;
}) {
  const err = describeSshError(raw);
  const navigate = useNavigate();
  return (
    <div className="w-full max-w-[380px] rounded-xl border border-line bg-surface-panel/95 p-4 shadow-pop backdrop-blur-sm">
      <div className="flex items-center gap-2">
        <PlugZap className="h-4 w-4 shrink-0 text-danger" />
        <span className="text-[13px] font-medium text-content">
          {err.title}
        </span>
        {err.target && (
          <span className="font-mono text-[11px] text-content-muted">
            {err.target}
          </span>
        )}
      </div>
      <p className="mt-2 text-[11px] leading-relaxed text-content-secondary">
        {err.reason}
      </p>
      <p className="mt-1 text-[11px] leading-relaxed text-content-faint">
        {err.hint}
      </p>
      <div className="mt-3 flex items-center gap-2">
        <Button
          size="small"
          type="primary"
          icon={<RotateCw className="h-3.5 w-3.5" />}
          onClick={onRetry}
        >
          重新连接
        </Button>
        <Button
          size="small"
          onClick={() => navigate(`/connections/${connId}/edit`)}
        >
          检查配置
        </Button>
      </div>
      <details className="mt-2">
        <summary className="cursor-pointer text-[10px] text-content-faint hover:text-content">
          原始错误
        </summary>
        <pre className="mt-1 max-h-20 overflow-auto whitespace-pre-wrap break-all font-mono text-[10px] leading-relaxed text-content-faint">
          {err.raw}
        </pre>
      </details>
    </div>
  );
}

function TerminalView({
  connId,
  onReady,
}: {
  connId: string;
  onReady?: () => void;
}) {
  const boxRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<XTerm | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const timerRef = useRef<number | null>(null);
  const tickRef = useRef<number | null>(null);
  /** 当前这次连接是第几次尝试；用 ref 存是为了让 connect 的闭包依赖保持稳定 */
  const attemptRef = useRef(0);
  const stoppedRef = useRef(false);
  /** 致命失败（认证/握手被拒）：不再自动重连，等用户手动点重连 */
  const fatalRef = useRef(false);
  const connectRef = useRef<(n?: number) => void>(() => {});
  const [status, setStatus] = useState<
    "connecting" | "open" | "closed" | "failed"
  >("connecting");
  const [attempt, setAttempt] = useState(0);
  const [left, setLeft] = useState(0);
  const activeTheme = useThemeStore((s) => s.active);
  const palette = getPalette(activeTheme);
  const [failMsg, setFailMsg] = useState("");
  /** failMsg 的镜像：onclose 里要读最新值，state 闭包拿不到 */
  const failMsgRef = useRef("");
  /** 上一条已经写进终端的错误：重连重试时同样的错不反复刷屏 */
  const lastErrRef = useRef("");
  /** 会话真正连上后的回调；用 ref 存，避免它变化导致 connect/effect 重建终端 */
  const onReadyRef = useRef(onReady);
  onReadyRef.current = onReady;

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

  /**
   * 建立一条新的 WebSocket；断线后由 onclose 自己排下一轮重试。
   * tryNo 是「这条连接是第几次尝试」，用参数而不是 ref 传递：
   * ref 会被 StrictMode 双挂载 / 组件重挂载重置，导致重试永远停在 1/5。
   */
  const connect = useCallback(
    (tryNo = 0) => {
      const term = termRef.current;
      if (!term) return;
      clearTimers();
      stoppedRef.current = false;
      fatalRef.current = false;
      // 不清空 failMsg：重连失败时还要靠它告诉用户上次是因为什么断的
      setStatus("connecting");
      setLeft(0);

      const ws = new WebSocket(terminalWsUrl(connId));
      wsRef.current = ws;

      ws.onopen = () => {
        // 注意：WS 打开只是引擎接了这个请求，SSH 是否连上还要看后面有没有 pty 输出。
        // 之前在这里把重试计数清零，导致「引擎秒接、SSH 超时」时会永远停在 1/5 次重连。
        setStatus("open");
        // 新会话的行列要重新对齐，否则远端按 120x40 排版
        try {
          ws.send(
            JSON.stringify({
              type: "resize",
              cols: term.cols,
              rows: term.rows,
            }),
          );
        } catch {
          // 忽略
        }
      };
      ws.onmessage = (e) => {
        const data = typeof e.data === "string" ? e.data : "";
        // 控制帧：后端下发的建连/会话错误（认证失败、握手失败等），不是 pty 输出
        let ctrl: { type?: string; fatal?: boolean; message?: string } | null =
          null;
        try {
          ctrl = data ? JSON.parse(data) : null;
        } catch {
          ctrl = null;
        }
        // 会话就绪帧：拨号 + pty + shell 全部成功。左栏目录和右侧运行状态要等它，
        // 否则终端还在拨号时它们就并发请求，必然先闪一串失败。
        if (ctrl && ctrl.type === "ready") {
          setStatus("open");
          if (attemptRef.current !== 0) {
            attemptRef.current = 0;
            setAttempt(0);
          }
          onReadyRef.current?.();
          return;
        }
        if (ctrl && ctrl.type === "error") {
          const msg = ctrl.message || "连接失败";
          setFailMsg(msg);
          failMsgRef.current = msg;
          // 把结论写进终端本身：底部胶囊在小窗口里容易被忽略，
          // 而用户盯的就是终端区域，得在那儿直接告诉他为什么连不上
          if (lastErrRef.current !== msg) {
            lastErrRef.current = msg;
            const info = describeSshError(msg);
            term.writeln("");
            term.writeln(
              `\x1b[1;31m✗ ${info.title}\x1b[0m${info.target ? `  \x1b[90m${info.target}\x1b[0m` : ""}`,
            );
            term.writeln(`\x1b[90m  ${info.reason}\x1b[0m`);
            term.writeln(`\x1b[90m  ${info.hint}\x1b[0m`);
          }
          if (ctrl.fatal) {
            // 确定性失败：停止自动重试，只留手动重连
            fatalRef.current = true;
            stoppedRef.current = true;
            setStatus("failed");
          }
          return;
        }
        // 真正收到远端输出才算这次连接成功，此时才清掉重试计数
        if (attemptRef.current !== 0) {
          attemptRef.current = 0;
          setAttempt(0);
        }
        if (failMsgRef.current) {
          failMsgRef.current = "";
          setFailMsg("");
        }
        term.write(e.data);
      };
      ws.onclose = () => {
        if (wsRef.current !== ws) return;
        wsRef.current = null;
        if (fatalRef.current) {
          setStatus("failed");
          return;
        }
        if (stoppedRef.current) {
          setStatus("closed");
          return;
        }
        const next = tryNo + 1;
        attemptRef.current = next;
        setAttempt(next);
        if (next > MAX_RETRY) {
          // 重试用尽：把最近一次错误留在失败卡片上，别只显示「连接失败」
          setFailMsg((m) => m || lastErrRef.current);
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
          connectRef.current(next);
        }, delay);
      };
    },
    [connId],
  );
  connectRef.current = connect;

  const reconnectNow = () => {
    attemptRef.current = 0;
    setAttempt(0);
    // 手动重连等于开一个新会话：清掉上一轮的画面，免得新旧输出混在一起；
    // 自动重连则保留历史，用户还能看到断线前在干什么。
    termRef.current?.reset();
    termRef.current?.writeln("\x1b[1;34mOmni Console 终端\x1b[0m");
    // 手动重连时清掉去重标记，同样的错误也要再提示一次
    lastErrRef.current = "";
    connect(0);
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
      // 初始配色取当前主题；后续换肤由下面的 effect 直接改 options.theme 热更新
      theme: buildTerminalTheme(getPalette(useThemeStore.getState().active)),
    });
    const fitAddon = new FitAddon();
    term.loadAddon(fitAddon);
    term.open(boxRef.current);
    termRef.current = term;
    term.writeln("\x1b[1;34mOmni Console 终端\x1b[0m");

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
    };
  }, [connect]);

  // 换肤时热更新终端配色：xterm 支持直接替换 options.theme，不必重建实例（重建会丢会话缓冲）
  useEffect(() => {
    const term = termRef.current;
    if (!term) return;
    term.options.theme = buildTerminalTheme(getPalette(activeTheme));
  }, [activeTheme]);

  const tone =
    status === "open"
      ? "bg-success"
      : status === "connecting"
        ? "bg-primary animate-pulse"
        : status === "failed"
          ? "bg-danger"
          : "bg-warning";

  return (
    <div
      className="relative h-full w-full rounded-lg border p-2"
      // 浅色主题下终端底色和画布几乎同色，靠这条内描边把终端范围标出来
      style={{ backgroundColor: palette.bgBase, borderColor: palette.border }}
    >
      <div ref={boxRef} className="h-full w-full" />
      {/* 常驻重连入口：连接正常时也留着，方便手动重开会话（换 shell、清屏卡死） */}
      {status !== "failed" && (
        <button
          type="button"
          onClick={reconnectNow}
          title="重新连接"
          aria-label="重新连接"
          className="absolute right-2 top-2 z-20 flex h-6 w-6 cursor-pointer items-center justify-center rounded border border-line bg-surface-panel/80 text-content-faint opacity-70 transition-opacity hover:text-content hover:opacity-100"
        >
          <RotateCw className="h-3.5 w-3.5" />
        </button>
      )}
      {status === "failed" ? (
        <div className="absolute inset-0 z-10 flex items-center justify-center p-4">
          <SshFailPanel raw={failMsg} connId={connId} onRetry={reconnectNow} />
        </div>
      ) : (
        status !== "open" && (
          <div className="absolute bottom-3 right-3 flex max-w-[80%] items-center gap-2 rounded-full border border-line bg-surface-panel/95 px-3 py-1.5 text-xs shadow-panel">
            <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${tone}`} />
            <span className="min-w-0 truncate text-content-muted">
              {status === "connecting"
                ? attempt > 0
                  ? `重连中（第 ${attempt}/${MAX_RETRY} 次）…`
                  : "连接中…"
                : `连接已断开${left > 0 ? `，${left}s 后第 ${attempt}/${MAX_RETRY} 次重连` : ""}`}
            </span>
            {status === "closed" && left > 0 && (
              <>
                <Button size="small" type="text" onClick={reconnectNow}>
                  立即重连
                </Button>
                <Button size="small" type="text" onClick={stopRetry}>
                  取消
                </Button>
              </>
            )}
          </div>
        )
      )}
    </div>
  );
}

/* -------------------------------- SFTP 文件浏览器（左栏） -------------------------------- */

/** 一个上传任务 = 一个文件；目录阶段只体现在 note 上，不单独占行 */
type UploadTask = {
  id: string;
  name: string;
  size: number;
  sent: number;
  status: "wait" | "run" | "done" | "error" | "cancel";
  error?: string;
};

const TERMINAL_TASK: UploadTask["status"][] = ["done", "error", "cancel"];
const isLiveTask = (t: UploadTask) => !TERMINAL_TASK.includes(t.status);

/** 列表底部的上传状态条：一行汇总常驻，点开才展开逐文件明细 */
function UploadTaskList({
  tasks,
  note,
  open,
  onToggle,
  onCancel,
  onClearSettled,
}: {
  tasks: UploadTask[];
  note: string;
  open: boolean;
  onToggle: () => void;
  onCancel: (id: string) => void;
  onClearSettled: () => void;
}) {
  const done = tasks.filter((t) => t.status === "done").length;
  const failed = tasks.filter((t) => t.status === "error").length;
  const canceled = tasks.filter((t) => t.status === "cancel").length;
  const live = tasks.filter(isLiveTask).length;
  const settled = tasks.length - live;
  const mb = (n: number) => (n / 1024 / 1024).toFixed(1);
  const tone =
    live > 0 ? "text-primary" : failed > 0 ? "text-danger" : "text-success";

  const label = (t: UploadTask) =>
    t.status === "wait"
      ? "等待"
      : t.status === "run"
        ? `${mb(t.sent)}/${mb(t.size)} MB`
        : t.status === "done"
          ? "完成"
          : t.status === "error"
            ? "失败"
            : "已取消";

  return (
    <div className="shrink-0 overflow-hidden rounded-lg border border-line bg-surface-panel">
      <div className="flex w-full items-center gap-2 px-2 py-1 text-[11px]">
        <button
          type="button"
          onClick={onToggle}
          title={open ? "收起明细" : "展开明细"}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left"
        >
          <span
            className={`h-1.5 w-1.5 shrink-0 rounded-full bg-current ${tone}`}
          />
          <span className={tone}>
            上传 {done}/{tasks.length}
          </span>
          {live > 0 && (
            <span className="text-content-faint">进行中 {live}</span>
          )}
          {failed > 0 && <span className="text-danger">失败 {failed}</span>}
          {canceled > 0 && (
            <span className="text-content-faint">取消 {canceled}</span>
          )}
          {note && (
            <span className="min-w-0 flex-1 truncate text-content-faint">
              {note}
            </span>
          )}
          {live > 0 && (
            <span
              role="button"
              tabIndex={-1}
              onClick={(e) => {
                e.stopPropagation();
                tasks.filter(isLiveTask).forEach((t) => onCancel(t.id));
              }}
              className="shrink-0 cursor-pointer rounded px-1 text-content-faint hover:bg-surface-raised hover:text-danger"
              title="取消所有未完成的上传"
            >
              全部取消
            </span>
          )}
          {settled > 0 && (
            <span
              role="button"
              tabIndex={-1}
              onClick={(e) => {
                e.stopPropagation();
                onClearSettled();
              }}
              className="shrink-0 cursor-pointer rounded px-1 text-content-faint hover:bg-surface-raised hover:text-content"
              title="清掉已完成、失败和已取消的记录"
            >
              清空记录
            </span>
          )}
          <ChevronDown
            className={`shrink-0 text-content-faint transition-transform ${
              open ? "rotate-180" : ""
            }`}
            size={12}
          />
        </button>
      </div>
      {open && (
        <div className="max-h-40 space-y-1 overflow-auto border-t border-line px-2 py-1.5">
          {tasks.map((t) => {
            const pct = t.size
              ? Math.min(100, (t.sent / t.size) * 100)
              : t.status === "done"
                ? 100
                : 0;
            const barTone =
              t.status === "error"
                ? "bg-danger"
                : t.status === "done"
                  ? "bg-success"
                  : t.status === "cancel"
                    ? "bg-line"
                    : "bg-primary";
            return (
              <div key={t.id} className="space-y-1">
                <div className="flex items-baseline gap-2 text-[11px]">
                  <span
                    className={`min-w-0 flex-1 truncate ${
                      t.status === "cancel"
                        ? "text-content-faint line-through"
                        : "text-content-secondary"
                    }`}
                    title={t.name}
                  >
                    {t.name}
                  </span>
                  <span
                    className={`shrink-0 font-mono text-[10px] ${
                      t.status === "error"
                        ? "text-danger"
                        : t.status === "done"
                          ? "text-success"
                          : "text-content-faint"
                    }`}
                    title={t.error}
                  >
                    {label(t)}
                  </span>
                  {isLiveTask(t) && (
                    <span
                      role="button"
                      tabIndex={-1}
                      onClick={() => onCancel(t.id)}
                      className="shrink-0 cursor-pointer rounded px-1 text-[10px] text-content-faint hover:bg-surface-raised hover:text-danger"
                      title="取消这个文件的上传"
                    >
                      取消
                    </span>
                  )}
                </div>
                <div className="h-1 w-full overflow-hidden rounded-full bg-surface-raised">
                  <div
                    className={`h-full rounded-full ${barTone}`}
                    style={{
                      width: `${t.status === "error" || t.status === "done" ? 100 : pct}%`,
                    }}
                  />
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

function SftpBrowser({
  connId,
  ready,
  editingPath,
  dirty,
  onOpenFile,
  onEditingDeleted,
}: {
  connId: string;
  /** 终端会话是否已连上：没连上就不发目录请求，避免左栏先闪一串失败 */
  ready: boolean;
  /** 右侧编辑器当前打开的远端路径，用于脏检查与行内高亮 */
  editingPath: string | null;
  /** 是否存在未保存修改 */
  dirty: boolean;
  onOpenFile: (full: string) => void;
  onEditingDeleted: (full: string) => void;
}) {
  const { message, modal } = App.useApp();
  const [dir, setDir] = useState("/");
  const [cache, setCache] = useState<Record<string, FileInfo[]>>({});
  const [loading, setLoading] = useState(false);
  /** 目录列表加载失败的常驻错误信息；为空表示正常 */
  const [loadError, setLoadError] = useState("");
  /** 有文件被拖到面板上：显示提示层，松手即上传 */
  const [dragOver, setDragOver] = useState(false);
  /** 上传任务列表：左栏底部浮层展示，逐个文件显示进度 */
  const [tasks, setTasks] = useState<UploadTask[]>([]);
  /** 浮层是否展开：收起后任务不丢，底部状态栏留一个入口可以再点开 */
  const [tasksOpen, setTasksOpen] = useState(false);
  /** 目录创建阶段的提示，如「创建目录 2/7」；文件阶段为空 */
  const [uploadNote, setUploadNote] = useState("");
  /** 当前批次注册的取消函数（跨批次链式调用，点旧批次的行也能取消） */
  const batchRef = useRef<((id: string) => void) | null>(null);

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
  /** 补全回车/点选后，跳过本次 onBlur 的二次导航（避免与回车那次重复加载目录） */
  const justPickedRef = useRef(false);
  /** 是否用上下键浏览过高亮候选项：是则回车采用高亮项，否则按字面草稿跳转（可直达根目录 /） */
  const arrowPickedRef = useRef(false);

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
    [connId, put],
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
    [fetchDir],
  );

  useEffect(() => {
    if (!ready) return;
    void selectDir("/");
  }, [ready, selectDir]);

  // 当前目录变化后，把路径草稿同步成最新路径
  useEffect(() => {
    setPathDraft(dir);
  }, [dir]);

  /** 路径输入框跳转：解析相对/绝对路径与 .. 、.，失败时回退到原路径；焦点留在输入框 */
  const navigateTo = useCallback(
    async (raw: string) => {
      const p = normalizePath(raw.trim(), dirRef.current);
      if (p === dirRef.current) {
        setPathDraft(dirRef.current);
        return;
      }
      const ok = await selectDir(p);
      if (!ok) setPathDraft(goodDirRef.current);
    },
    [selectDir],
  );

  /** 选中补全候选：更新草稿、关闭下拉并跳转 */
  const pickOption = useCallback(
    (v: string) => {
      justPickedRef.current = true;
      arrowPickedRef.current = false;
      setPathDraft(v);
      setDdOpen(false);
      setActiveIdx(0);
      void navigateTo(v);
    },
    [navigateTo],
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
      .filter(
        (f) => f.isDir && f.name.toLowerCase().startsWith(prefix.toLowerCase()),
      )
      .map((f) => ({
        value: abs
          ? joinPath(parent || "/", f.name)
          : joinPath(dirRef.current, f.name),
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
    [fetchDir, invalidate],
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
    onProgress: (sent: number) => void,
    signal?: AbortSignal,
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
      await uploadChunk(connId, tmp, new Blob([]), 0, 0, signal);
      await finishUpload(connId, tmp, remote);
      return;
    }

    let resets = 0;
    while (offset < file.size) {
      if (signal?.aborted) throw new DOMException("aborted", "AbortError");
      try {
        const blob = file.slice(
          offset,
          Math.min(offset + CHUNK_SIZE, file.size),
        );
        const r = await uploadChunk(
          connId,
          tmp,
          blob,
          offset,
          file.size,
          signal,
        );
        offset = r.size;
        onProgress(offset);
      } catch (e) {
        // 远端大小与 offset 漂移（上次写了一半 / 别人也在写）：重查后对齐重来，最多自愈一次。
        if (e instanceof OffsetMismatchError && resets < 1) {
          resets += 1;
          const st = await uploadStat(connId, tmp);
          offset =
            st.size < file.size && st.size % CHUNK_SIZE === 0 ? st.size : 0;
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
    target: string,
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
      (a, b) => a.split("/").length - b.split("/").length,
    );

    // 每条文件一个任务行，进度直接落在左栏底部的列表里：
    // 拖一整个目录时会有几十个文件，message 那一行根本看不出当前传到哪个。
    // 新一批追加到已有记录后面：已成功/失败的行保留，用户手动「清空记录」才移除。
    const stamp = Date.now();
    const init: UploadTask[] = picked.map((p, i) => ({
      id: `${stamp}-${i}`,
      name: p.relativePath,
      size: p.file.size,
      sent: 0,
      status: "wait",
    }));
    setTasks((prev) => [...prev, ...init]);
    setTasksOpen(true);
    setUploadNote(dirList.length ? `创建目录 0/${dirList.length}` : "准备上传");

    // 取消集合：wait 里的直接跳过，run 里的 abort 掉当前分块请求；
    // 已写进 .part 的字节留在远端，下次再传同一个文件会从断点续上。
    const cancelSet = new Set<string>();
    const aborts = new Map<string, AbortController>();
    const cancel = (id: string) => {
      cancelSet.add(id);
      aborts.get(id)?.abort();
      // 还没轮到它跑，也没有在途请求：直接落终态，别等循环轮询
      setTasks((prev) =>
        prev.map((t) =>
          t.id === id && t.status === "wait" ? { ...t, status: "cancel" } : t,
        ),
      );
    };
    const prevBatch = batchRef.current;
    batchRef.current = (id) => {
      prevBatch?.(id);
      cancel(id);
    };

    const patch = (id: string, next: Partial<UploadTask>) =>
      setTasks((prev) =>
        prev.map((t) => (t.id === id ? { ...t, ...next } : t)),
      );

    let ok = 0;
    try {
      for (let i = 0; i < dirList.length; i++) {
        await mkdir(connId, joinPath(target, dirList[i]));
        setUploadNote(`创建目录 ${i + 1}/${dirList.length}`);
      }
      setUploadNote("");
      for (let i = 0; i < picked.length; i++) {
        const p = picked[i];
        const id = init[i].id;
        if (cancelSet.has(id)) {
          patch(id, { status: "cancel" });
          continue;
        }
        const ctl = new AbortController();
        aborts.set(id, ctl);
        patch(id, { status: "run", sent: 0 });
        try {
          let lastPaint = 0;
          await uploadOneFile(
            p.file,
            joinPath(target, p.relativePath),
            (sent) => {
              const now = Date.now();
              // 小文件（一块以内）只在结束时刷一次，大文件 120ms 节流
              if (now - lastPaint < 120 && sent < p.file.size) return;
              lastPaint = now;
              patch(id, { sent });
            },
            ctl.signal,
          );
          patch(id, { status: "done", sent: p.file.size });
          ok += 1;
        } catch (err) {
          if (cancelSet.has(id)) {
            patch(id, { status: "cancel" });
            // 主动取消 = 放弃这次上传：把远端半成品 .part 也删掉，别在服务器上留垃圾。
            // 失败/断线不走这条，保留 .part 供下次续传。
            const part = `${joinPath(target, p.relativePath)}.part`;
            window.setTimeout(() => {
              void deleteFile(connId, part).catch(() => {});
            }, 400);
          } else {
            patch(id, { status: "error", error: errText(err) });
          }
        } finally {
          aborts.delete(id);
        }
      }
      const canceled = picked.filter((_, i) =>
        cancelSet.has(init[i].id),
      ).length;
      message.open({
        key: `upload-${stamp}`,
        type: ok === picked.length ? "success" : "warning",
        content:
          ok === picked.length
            ? `已上传 ${ok} 个文件`
            : `已上传 ${ok}/${picked.length} 个文件${canceled ? `，取消 ${canceled}` : "，其余失败"}`,
        duration: 2.5,
      });
    } catch (e) {
      toastError("上传中断", e);
    } finally {
      setUploadNote("");
      // 本批结束后把取消入口让回上一层，别让批次闭包越攒越多
      if (batchRef.current !== prevBatch) batchRef.current = prevBatch;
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
        dirRef.current,
      );
    };
    input.click();
  };

  /* ---------- 拖拽上传：文件与目录都支持，目录保留层级 ---------- */

  /** 拖拽计数器：在子元素间移动会触发 enter/leave 抖动，用计数抵消 */
  const dragDepth = useRef(0);

  // 用 types 判断而不是 items：dragover 阶段部分浏览器会把 items 清空，types 始终可靠
  const carriesFiles = (e: React.DragEvent) =>
    Array.from(e.dataTransfer?.types ?? []).includes("Files");

  const onDragEnter = (e: React.DragEvent) => {
    if (!carriesFiles(e)) return;
    e.preventDefault();
    dragDepth.current += 1;
    setDragOver(true);
  };

  const onDragOver = (e: React.DragEvent) => {
    if (!carriesFiles(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
  };

  const onDragLeave = () => {
    dragDepth.current = Math.max(0, dragDepth.current - 1);
    if (dragDepth.current === 0) setDragOver(false);
  };

  const onDrop = async (e: React.DragEvent) => {
    if (!carriesFiles(e)) return;
    e.preventDefault();
    dragDepth.current = 0;
    setDragOver(false);
    if (!ready) {
      message.warning("终端还没连上，稍后再拖");
      return;
    }
    const picked = await collectDropEntries(e.dataTransfer);
    if (!picked.length) return;
    await uploadBatch(picked, dirRef.current);
  };

  // 拖偏到面板外（比如落在终端或标签栏）时，别让浏览器直接把文件当页面打开
  useEffect(() => {
    const stop = (e: DragEvent) => {
      const hasFile = Array.from(e.dataTransfer?.items ?? []).some(
        (i) => i.kind === "file",
      );
      if (hasFile) e.preventDefault();
    };
    window.addEventListener("dragover", stop);
    window.addEventListener("drop", stop);
    return () => {
      window.removeEventListener("dragover", stop);
      window.removeEventListener("drop", stop);
    };
  }, []);

  /**
   * 下载按环境分流：
   * - 桌面壳：让本机引擎把文件流式写到用户下载目录，拿到真实路径后提示；
   * - 浏览器：给 <a download> 直链，由浏览器下载管理器接管（进度、暂停都是原生的）。
   */
  const handleDownload = (f: FileInfo) => {
    const full = joinPath(dir, f.name);
    if (isDesktop()) {
      const key = `dl-${Date.now()}`;
      message.open({
        key,
        type: "loading",
        content: `正在下载 ${f.name}…`,
        duration: 0,
      });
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
    <div
      className="relative flex h-full flex-col gap-2"
      onDragEnter={onDragEnter}
      onDragOver={onDragOver}
      onDragLeave={onDragLeave}
      onDrop={(e) => void onDrop(e)}
    >
      {/* 拖拽提示层：盖住整块面板，告诉用户松手会落到哪个目录 */}
      {dragOver && (
        <div className="pointer-events-none absolute inset-0 z-40 flex items-center justify-center rounded-lg border-2 border-dashed border-primary bg-primary/10 px-4 text-center text-[12px] font-medium text-primary">
          松手上传到 {dir}
        </div>
      )}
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
          <Button
            size="small"
            type="text"
            icon={<Upload className="h-4 w-4" />}
            onClick={() => handleUpload(false)}
          >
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
                arrowPickedRef.current = false;
                setPathDraft(e.target.value);
                setDdOpen(true);
                setActiveIdx(0);
              }}
              onFocus={() => {
                arrowPickedRef.current = false;
                setDdOpen(true);
              }}
              onBlur={() => {
                setDdOpen(false);
                if (justPickedRef.current) {
                  justPickedRef.current = false;
                  return;
                }
                void navigateTo(pathDraft);
              }}
              onKeyDown={(e) => {
                if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                  e.preventDefault();
                  if (!pathOptions.length) return;
                  arrowPickedRef.current = true;
                  const d = e.key === "ArrowDown" ? 1 : -1;
                  setActiveIdx(
                    (i) => (i + d + pathOptions.length) % pathOptions.length,
                  );
                } else if (e.key === "Enter") {
                  e.preventDefault();
                  // 未用上下键浏览时按字面草稿跳转（可直达根目录 /）；浏览过下拉才采用高亮候选项
                  const opt = arrowPickedRef.current
                    ? pathOptions[activeIdx]
                    : undefined;
                  setDdOpen(false);
                  arrowPickedRef.current = false;
                  setActiveIdx(0);
                  if (opt) pickOption(opt.value);
                  else void navigateTo(pathDraft);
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
                      i === activeIdx
                        ? "bg-brand/15 text-content"
                        : "text-content-muted"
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
          <span className="shrink-0 pr-1 text-[11px] text-content-faint">
            共 {files.length} 项
          </span>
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
                onDoubleClick={() =>
                  f.isDir ? void selectDir(full) : openFile(f)
                }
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
                    <IconBtn
                      icon={Pencil}
                      title="编辑"
                      onClick={() => openFile(f)}
                    />
                  )}
                  {!f.isDir && (
                    <IconBtn
                      icon={Download}
                      title="下载"
                      onClick={() => handleDownload(f)}
                    />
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
                  <IconBtn
                    icon={Trash2}
                    title="删除"
                    danger
                    onClick={() => remove(f)}
                  />
                </span>
              </div>
            );
          })}
          {loadError ? (
            <div className="flex items-center justify-center gap-2 px-3 py-6 text-xs text-content-faint">
              <span>目录读取失败</span>
              <button
                type="button"
                onClick={() => void refresh()}
                className="cursor-pointer rounded border border-line px-2 py-0.5 text-content-secondary hover:bg-surface-raised"
              >
                重试
              </button>
            </div>
          ) : (
            files.length === 0 && (
              <div className="px-3 py-6 text-center text-xs text-content-faint">
                {loading ? "加载中…" : ready ? "空目录" : "等待终端连接…"}
              </div>
            )
          )}
        </div>
      </div>

      {/* 底部只留上传状态条：有任务才出现，一行汇总，点开看逐文件明细 */}
      {tasks.length > 0 && (
        <UploadTaskList
          tasks={tasks}
          note={uploadNote}
          open={tasksOpen}
          onToggle={() => setTasksOpen((v) => !v)}
          onCancel={(id) => batchRef.current?.(id)}
          onClearSettled={() =>
            setTasks((prev) => {
              const kept = prev.filter(isLiveTask);
              // 清完没有进行中的任务，就顺手把空条收掉，别留一条「上传 0/0」
              if (!kept.length) setTasksOpen(false);
              return kept;
            })
          }
        />
      )}

      <Modal
        open={mkdirVisible}
        title="新建目录"
        onCancel={() => setMkdirVisible(false)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setMkdirVisible(false)}>取消</Button>
            <Button type="primary" onClick={doMkdir}>
              创建
            </Button>
          </div>
        }
      >
        <Input
          value={mkdirName}
          onChange={(e) => setMkdirName(e.target.value)}
          placeholder="目录名"
        />
      </Modal>

      <Modal
        open={!!renameTarget}
        title="重命名"
        onCancel={() => setRenameTarget(null)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setRenameTarget(null)}>取消</Button>
            <Button type="primary" onClick={doRename}>
              确定
            </Button>
          </div>
        }
      >
        <Input
          value={renameName}
          onChange={(e) => setRenameName(e.target.value)}
          placeholder="新名称"
        />
      </Modal>

      <Modal
        open={!!chmodTarget}
        title="修改权限"
        onCancel={() => setChmodTarget(null)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setChmodTarget(null)}>取消</Button>
            <Button type="primary" onClick={doChmod}>
              确定
            </Button>
          </div>
        }
      >
        <div
          className="mb-3 truncate font-mono text-xs text-content-faint"
          title={chmodTarget ?? undefined}
        >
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
                      setChmodMask((m) =>
                        e.target.checked ? m | b.v : m & ~b.v,
                      )
                    }
                  />
                </div>
              ))}
            </Fragment>
          ))}
        </div>
        <div className="mt-4 flex items-center gap-2 font-mono text-sm">
          <span className="text-content-faint">权限码</span>
          <span className="font-semibold text-content">
            {octalPerm(chmodMask)}
          </span>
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
    }),
  ).join("");

/**
 * 拖拽上传：把 DataTransfer 里的文件和目录摊平成「文件 + 相对路径」。
 * 目录走 webkitGetAsEntry 递归读——拖进来的 File 只有名字，不摊开就会丢掉目录结构。
 */
async function collectDropEntries(
  dt: DataTransfer,
): Promise<{ file: File; relativePath: string }[]> {
  const out: { file: File; relativePath: string }[] = [];

  const readFile = (entry: FileSystemFileEntry) =>
    new Promise<File>((resolve, reject) => entry.file(resolve, reject));

  const readBatch = (reader: FileSystemDirectoryReader) =>
    new Promise<FileSystemEntry[]>((resolve, reject) =>
      reader.readEntries(resolve, reject),
    );

  const walk = async (entry: FileSystemEntry, prefix: string) => {
    if (entry.isFile) {
      const file = await readFile(entry as FileSystemFileEntry).catch(
        () => null,
      );
      if (file) {
        out.push({
          file,
          relativePath: prefix ? `${prefix}/${file.name}` : file.name,
        });
      }
      return;
    }
    if (!entry.isDirectory) return;
    const dir = entry as FileSystemDirectoryEntry;
    const base = prefix ? `${prefix}/${dir.name}` : dir.name;
    const reader = dir.createReader();
    // readEntries 一次最多吐 100 条，必须循环读到空数组为止
    for (;;) {
      const batch = await readBatch(reader).catch(() => []);
      if (!batch.length) break;
      for (const child of batch) await walk(child, base);
    }
  };

  const entries: FileSystemEntry[] = [];
  for (const item of Array.from(dt.items ?? [])) {
    if (item.kind !== "file") continue;
    const e = item.webkitGetAsEntry?.();
    if (e) entries.push(e);
  }
  if (entries.length) {
    for (const e of entries) await walk(e, "");
    return out;
  }
  // 拿不到 entry 的环境（部分 WebView）退化成只认文件，至少能得到名字
  for (const f of Array.from(dt.files ?? [])) {
    out.push({ file: f, relativePath: f.name });
  }
  return out;
}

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
        : 1,
  );
}

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024)
    return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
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
