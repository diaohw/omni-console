import { toastError } from "../../lib/toast";
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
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
import { App, Button, Input, Modal, Tabs, Tree } from "antd";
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
import { ResizableAside } from "../../components/layout/WorkspaceSplit";

export default function TerminalPage() {
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [termTabs, setTermTabs] = useState<number[]>([1]);
  const [activeTerm, setActiveTerm] = useState(1);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  const addTerm = () => {
    const id = (termTabs[termTabs.length - 1] ?? 0) + 1;
    setTermTabs((s) => [...s, id]);
    setActiveTerm(id);
  };

  const closeTerm = (id: number) => {
    setTermTabs((s) => {
      const next = s.filter((x) => x !== id);
      if (next.length === 0) next.push(1);
      if (activeTerm === id) setActiveTerm(next[next.length - 1]);
      return next;
    });
  };

  return (
    <div className="flex h-full flex-col">
      <ConnBar
        conn={conn}
        extra={
          <span className="font-mono text-[11px] text-content-faint">
            {conn.user}
          </span>
        }
      />
      <div className="min-h-0 flex-1 px-2 pb-2">
        <Tabs
          // 让 tab 内容区撑满剩余高度：antd 默认内容区是 auto 高度，
          // 终端只按 xterm 初始行列占住上半屏，下面留一大片背景。
          // antd v6 的容器类名是 body-holder / body / content（v5 为 content-holder / tabpane）。
          className="h-full min-h-0 [&>.ant-tabs-body-holder]:min-h-0 [&>.ant-tabs-body-holder]:flex-1 [&_.ant-tabs-body]:h-full [&_.ant-tabs-content]:h-full [&>.ant-tabs-content-holder]:min-h-0 [&>.ant-tabs-content-holder]:flex-1 [&_.ant-tabs-tabpane]:h-full"
          activeKey={activeTerm === -1 ? "files" : String(activeTerm)}
          onChange={(k) => setActiveTerm(k === "files" ? -1 : Number(k))}
          tabBarExtraContent={
            <Button
              type="text"
              size="small"
              icon={<Plus className="h-3.5 w-3.5" />}
              onClick={addTerm}
            >
              新建终端
            </Button>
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
              children: <TerminalView key={id} connId={connId} />,
            })),
            {
              key: "files",
              label: "文件管理",
              children: <FileManager connId={connId} />,
            },
          ]}
        />
      </div>
    </div>
  );
}

/** 断线后最多自动重试几次，用完后只留手动重连 */
const MAX_RETRY = 5;

function TerminalView({ connId }: { connId: string }) {
  const boxRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<XTerm | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const timerRef = useRef<number | null>(null);
  const tickRef = useRef<number | null>(null);
  const retryRef = useRef(0);
  const stoppedRef = useRef(false);
  const connectRef = useRef<() => void>(() => {});
  const [status, setStatus] = useState<"connecting" | "open" | "closed" | "failed">("connecting");
  const [attempt, setAttempt] = useState(0);
  const [left, setLeft] = useState(0);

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
    ws.onmessage = (e) => term.write(e.data);
    ws.onclose = () => {
      if (wsRef.current !== ws) return;
      wsRef.current = null;
      if (stoppedRef.current) {
        setStatus("closed");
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
    fitAddon.fit();
    termRef.current = term;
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

    // 容器尺寸变化（切 tab、收起侧栏、拖窗口）后重新 fit，否则行列数停在首次布局的值
    let raf = 0;
    const refit = () => {
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(() => {
        try {
          fitAddon.fit();
        } catch {
          // 容器尚未布局完成，忽略
        }
      });
    };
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

  const tone =
    status === "open"
      ? "bg-success"
      : status === "connecting"
        ? "bg-primary animate-pulse"
        : status === "failed"
          ? "bg-danger"
          : "bg-warning";

  return (
    <div className="relative h-full w-full rounded-lg bg-[#0d0d0d] p-2">
      <div ref={boxRef} className="h-full w-full" />
      {status !== "open" && (
        <div className="absolute bottom-3 right-3 flex items-center gap-2 rounded-full border border-line bg-surface-panel/95 px-3 py-1.5 text-xs shadow-panel">
          <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${tone}`} />
          <span className="text-content-muted">
            {status === "connecting"
              ? attempt > 0
                ? `重连中（第 ${attempt}/${MAX_RETRY} 次）…`
                : "连接中…"
              : status === "failed"
                ? "连接已断开"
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

/* -------------------------------- 文件管理 -------------------------------- */

type DirNode = {
  key: string;
  title: React.ReactNode;
  isLeaf: boolean;
  children?: DirNode[];
};

function FileManager({ connId }: { connId: string }) {
  const { message, modal } = App.useApp();
  const [dir, setDir] = useState("/");
  const [cache, setCache] = useState<Record<string, FileInfo[]>>({});
  const [expanded, setExpanded] = useState<string[]>(["/"]);
  const [loading, setLoading] = useState(false);
  const [editing, setEditing] = useState<{ path: string; content: string } | null>(null);
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);

  const [mkdirVisible, setMkdirVisible] = useState(false);
  const [mkdirName, setMkdirName] = useState("");
  const [renameTarget, setRenameTarget] = useState<string | null>(null);
  const [renameName, setRenameName] = useState("");
  const [chmodTarget, setChmodTarget] = useState<string | null>(null);
  const [chmodMode, setChmodMode] = useState("755");
  const [copyOpen, setCopyOpen] = useState(false);

  // 目录清单缓存：树和右侧列表共用同一份数据，点树不重复请求
  const cacheRef = useRef<Record<string, FileInfo[]>>({});
  const dirRef = useRef("/");
  const treeBoxRef = useRef<HTMLDivElement>(null);
  const dirtyRef = useRef(false);
  const editingRef = useRef<string | null>(null);

  dirtyRef.current = dirty;
  editingRef.current = editing?.path ?? null;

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

  const selectDir = useCallback(
    async (p: string) => {
      dirRef.current = p;
      setDir(p);
      setExpanded((old) => Array.from(new Set([...old, ...ancestorsOf(p)])));
      setLoading(true);
      try {
        for (const k of ancestorsOf(p)) {
          if (!cacheRef.current[k]) await fetchDir(k);
        }
        // 从面包屑/上级跳进来时，树上的选中节点可能在可视区外
        requestAnimationFrame(() => {
          treeBoxRef.current
            ?.querySelector(".ant-tree-treenode-selected")
            ?.scrollIntoView({ block: "nearest" });
        });
      } catch (e) {
        toastError("加载目录失败", e);
      } finally {
        setLoading(false);
      }
    },
    [fetchDir]
  );

  useEffect(() => {
    void selectDir("/");
  }, [selectDir]);

  const files = useMemo(() => sortEntries(cache[dir] ?? []), [cache, dir]);

  const treeData = useMemo<DirNode[]>(() => {
    const build = (p: string): DirNode[] =>
      sortEntries(cache[p] ?? [])
        .filter((f) => f.isDir)
        .map((f) => {
          const child = joinPath(p, f.name);
          return {
            key: child,
            title: <span className="block truncate" title={f.name}>{f.name}</span>,
            isLeaf: false,
            children: cache[child] ? build(child) : undefined,
          };
        });
    return [
      { key: "/", title: "/", isLeaf: false, children: cache["/"] ? build("/") : undefined },
    ];
  }, [cache]);

  const crumbs = useMemo(
    () =>
      ancestorsOf(dir).map((p) => ({
        path: p,
        name: p === "/" ? "/" : p.slice(p.lastIndexOf("/") + 1),
      })),
    [dir]
  );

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
      } catch (e) {
        toastError("刷新失败", e);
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

  // 刷新：整棵树的缓存作废、展开态收回，只沿当前路径重载，避免 expandedKeys
  // 指向已失效的子节点、展开后一片空白。
  const refreshAll = () => {
    invalidate("/");
    setExpanded(["/"]);
    void selectDir(dirRef.current);
  };

  const doOpen = async (full: string) => {
    try {
      const r = await readFile(connId, full);
      setEditing({ path: full, content: r.content });
      setDirty(false);
    } catch (e) {
      toastError("读取文件失败", e);
    }
  };

  const openFile = (f: FileInfo) => {
    const full = joinPath(dir, f.name);
    if (dirtyRef.current && editingRef.current !== full) {
      modal.confirm({
        title: "有未保存的修改",
        content: `${editingRef.current} 尚未保存，打开其它文件会丢失修改。`,
        okText: "继续",
        cancelText: "取消",
        onOk: () => void doOpen(full),
      });
      return;
    }
    void doOpen(full);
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
    if (dirty) {
      modal.confirm({
        title: "放弃未保存的修改？",
        content: editing?.path,
        okText: "放弃",
        okButtonProps: { danger: true },
        cancelText: "继续编辑",
        onOk: () => {
          setEditing(null);
          setDirty(false);
        },
      });
      return;
    }
    setEditing(null);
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
          if (editingRef.current === full || editingRef.current?.startsWith(`${full}/`)) {
            setEditing(null);
            setDirty(false);
          }
          invalidate(full);
          await refresh();
        } catch (e) {
          toastError("删除失败", e);
        }
      },
    });
  };

  const doMkdir = () => {
    if (!mkdirName.trim()) return;
    const target = joinPath(dirRef.current, mkdirName.trim());
    mkdir(connId, target)
      .then(async () => {
        message.success("目录已创建");
        setMkdirVisible(false);
        setMkdirName("");
        await refresh();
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
    chmodFile(connId, chmodTarget, parseInt(chmodMode, 8))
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
      {/* 通栏功能条：横跨左侧目录树和右侧文件列表 */}
      <div className="flex shrink-0 items-center gap-1 rounded-lg border border-line bg-surface-panel px-2 py-1.5">
        <Button
          size="small"
          type="text"
          icon={<ArrowUp className="h-4 w-4" />}
          disabled={dir === "/"}
          onClick={goUp}
          title="上级目录"
        />
        <div className="flex min-w-0 flex-1 items-center gap-0.5 overflow-hidden font-mono text-xs">
          {crumbs.map((c, i) => (
            <Fragment key={c.path}>
              {/* 根节点自己就是「/」，后面不再重复画分隔符 */}
              {i > 1 && <span className="shrink-0 text-content-faint">/</span>}
              <button
                type="button"
                title={c.path}
                onClick={() => {
                  if (c.path !== dir) void selectDir(c.path);
                }}
                className={`max-w-[180px] shrink-0 truncate rounded px-1 py-0.5 ${
                  c.path === dir
                    ? "cursor-default font-medium text-content"
                    : "cursor-pointer text-content-muted hover:bg-surface-raised hover:text-content"
                }`}
              >
                {c.name}
              </button>
            </Fragment>
          ))}
          <Button
            className="shrink-0"
            size="small"
            type="text"
            icon={<Copy className="h-3.5 w-3.5" />}
            onClick={() => void copyPath()}
            title="复制当前路径"
          />
        </div>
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
            onClick={refreshAll}
            title="刷新"
          />
        </div>
      </div>

      <div className="flex min-h-0 flex-1 gap-2">
      {/* 左：目录树 */}
      <ResizableAside
        flush
        defaultWidth={220}
        minWidth={160}
        maxWidth={380}
        persistKey="omni.pane.sftp.tree"
        className="flex flex-col rounded-lg border border-line bg-surface-panel"
      >
        <div ref={treeBoxRef} className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden px-1 py-2 text-sm">
          <Tree
            blockNode
            selectedKeys={[dir]}
            expandedKeys={expanded}
            onExpand={(keys) => setExpanded(keys.map(String))}
            onSelect={(keys) => {
              const k = keys[0];
              if (k) void selectDir(String(k));
            }}
            loadData={(node) =>
              fetchDir(String(node.key))
                .then(() => undefined)
                .catch((e) => toastError("加载目录失败", e))
            }
            treeData={treeData}
          />
        </div>
      </ResizableAside>

      {/* 中：当前目录内容 */}
      <div className="flex min-w-0 flex-1 flex-col rounded-lg border border-line bg-surface-panel">
        <div className="grid grid-cols-[minmax(0,1fr)_88px_132px] gap-2 border-b border-line px-3 py-1 text-[11px] text-content-faint">
          <span>名称</span>
          <span className="text-right">大小</span>
          <span className="text-right">修改时间</span>
        </div>

        <div className="min-h-0 flex-1 overflow-auto">
          {files.map((f) => (
            <div
              key={f.name}
              className="group relative grid cursor-default grid-cols-[minmax(0,1fr)_88px_132px] items-center gap-2 px-3 py-1.5 text-sm text-content hover:bg-surface-raised"
              onDoubleClick={() => (f.isDir ? void selectDir(joinPath(dir, f.name)) : openFile(f))}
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
              <span className="text-right font-mono text-[11px] text-content-faint">
                {formatTime(f.modTime)}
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
                    setRenameTarget(joinPath(dir, f.name));
                    setRenameName(f.name);
                  }}
                />
                <IconBtn
                  icon={Shield}
                  title="权限"
                  onClick={() => {
                    setChmodTarget(joinPath(dir, f.name));
                    setChmodMode("755");
                  }}
                />
                <IconBtn icon={Trash2} title="删除" danger onClick={() => remove(f)} />
              </span>
            </div>
          ))}
          {files.length === 0 && (
            <div className="px-3 py-6 text-center text-xs text-content-faint">
              {loading ? "加载中…" : "空目录"}
            </div>
          )}
        </div>
      </div>

      {/* 右：编辑器（双击文件后出现） */}
      {editing && (
        <div className="flex min-w-0 flex-1 flex-col rounded-lg border border-line bg-surface-panel">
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
              onClick={save}
            >
              保存
            </Button>
            <Button
              size="small"
              type="text"
              icon={<X className="h-3.5 w-3.5" />}
              onClick={closeEditor}
              title="关闭"
            />
          </div>
          <textarea
            value={editing.content}
            onChange={(e) => {
              setEditing({ ...editing, content: e.target.value });
              setDirty(true);
            }}
            className="min-h-0 flex-1 resize-none bg-transparent p-3 font-mono text-xs text-content outline-none"
            spellCheck={false}
          />
        </div>
      )}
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
        <Input value={chmodMode} onChange={(e) => setChmodMode(e.target.value)} placeholder="八进制权限，如 755" />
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

function joinPath(base: string, name: string) {
  return base === "/" ? `/${name}` : `${base}/${name}`;
}

function parentOf(p: string) {
  if (p === "/") return "/";
  const i = p.lastIndexOf("/");
  return i <= 0 ? "/" : p.slice(0, i);
}

/** "/var/lib/docker" → ["/", "/var", "/var/lib", "/var/lib/docker"] */
function ancestorsOf(p: string) {
  const out = ["/"];
  let acc = "";
  for (const seg of p.split("/").filter(Boolean)) {
    acc += `/${seg}`;
    out.push(acc);
  }
  return out;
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

function formatTime(ms: number): string {
  if (!ms) return "";
  const d = new Date(ms);
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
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