import { toastError } from "../../lib/toast";
import { useEffect, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import { Terminal as XTerm } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import {
  Folder,
  FileText,
  Save,
  Trash2,
  ArrowUp,
  FolderPlus,
  Pencil,
  Shield,
  Upload,
  Download,
} from "lucide-react";
import { App, Button, Input, Modal, Tabs } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import {
  listFiles,
  readFile,
  writeFile,
  deleteFile,
  mkdir,
  renameFile,
  chmodFile,
  uploadFile,
  downloadFile,
  terminalWsUrl,
} from "../../api/ssh";
import type { FileInfo } from "../../api/ssh";
import ConnBar from "../../components/ui/ConnBar";
import { ResizableAside } from "../../components/layout/WorkspaceSplit";

export default function TerminalPage() {
  const { message } = App.useApp();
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
      <div className="min-h-0 flex-1 p-2">
        <Tabs
          activeKey={activeTerm === -1 ? "files" : String(activeTerm)}
          onChange={(k) => setActiveTerm(k === "files" ? -1 : Number(k))}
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
        <button
          type="button"
          onClick={addTerm}
          className="mt-1 cursor-pointer rounded px-2 py-1 text-xs text-content-muted transition-colors hover:bg-surface-raised hover:text-content"
        >
          + 新建终端
        </button>
      </div>
    </div>
  );
}

function TerminalView({ connId }: { connId: string }) {
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!ref.current) return;
    const term = new XTerm({
      cursorBlink: true,
      fontSize: 14,
      fontFamily: "JetBrains Mono, Consolas, monospace",
      theme: { background: "#0d0d0d", foreground: "#e6e6e6", cursor: "#366ef4" },
    });
    const fitAddon = new FitAddon();
    term.loadAddon(fitAddon);
    term.open(ref.current);
    fitAddon.fit();
    term.writeln("\x1b[1;34mOmni Console 终端\x1b[0m 正在连接...");

    const ws = new WebSocket(terminalWsUrl(connId));
    ws.onopen = () => {
      term.onData((d) => ws.send(d));
      term.onResize(({ cols, rows }) => ws.send(JSON.stringify({ type: "resize", cols, rows })));
    };
    ws.onmessage = (e) => term.write(e.data);
    ws.onerror = () => term.write("\r\n\x1b[1;31m[错误] 终端连接失败，请检查 SSH 连接配置\x1b[0m\r\n");
    ws.onclose = () => term.write("\r\n\x1b[1;33m[连接已关闭]\x1b[0m\r\n");

    return () => {
      ws.close();
      term.dispose();
    };
  }, [connId]);

  return <div ref={ref} className="h-full w-full rounded-lg bg-[#0d0d0d] p-2" />;
}

function FileManager({ connId }: { connId: string }) {
  const { message } = App.useApp();
  const [path, setPath] = useState("/");
  const [files, setFiles] = useState<FileInfo[]>([]);
  const [editing, setEditing] = useState<string | null>(null);
  const [content, setContent] = useState("");
  const [mkdirVisible, setMkdirVisible] = useState(false);
  const [mkdirName, setMkdirName] = useState("");
  const [renameTarget, setRenameTarget] = useState<string | null>(null);
  const [renameName, setRenameName] = useState("");
  const [chmodTarget, setChmodTarget] = useState<string | null>(null);
  const [chmodMode, setChmodMode] = useState("755");

  const load = (p: string) => {
    setPath(p);
    listFiles(connId, p)
      .then(setFiles)
      .catch((e) => toastError("加载目录失败", e));
  };

  useEffect(() => load("/"), [connId]);

  const join = (a: string, b: string) => (a === "/" ? `/${b}` : `${a}/${b}`);

  const openEntry = (f: FileInfo) => {
    const full = join(path, f.name);
    if (f.isDir) {
      load(full);
    } else {
      readFile(connId, full)
        .then((r) => {
          setEditing(full);
          setContent(r.content);
        })
        .catch((e) => toastError("读取文件失败", e));
    }
  };

  const save = () => {
    if (!editing) return;
    writeFile(connId, editing, content)
      .then(() => message.success("已保存"))
      .catch((e) => {
        toastError("保存失败", e);
        message.error("保存失败");
      });
  };

  const remove = (f: FileInfo) => {
    deleteFile(connId, join(path, f.name))
      .then(() => {
        message.success("已删除");
        load(path);
      })
      .catch((e) => {
        toastError("删除失败", e);
        message.error("删除失败");
      });
  };

  const goUp = () => {
    if (path === "/") return;
    const parent = path.slice(0, path.lastIndexOf("/")) || "/";
    load(parent);
  };

  const doMkdir = () => {
    if (!mkdirName.trim()) return;
    mkdir(connId, join(path, mkdirName.trim()))
      .then(() => {
        message.success("目录已创建");
        setMkdirVisible(false);
        setMkdirName("");
        load(path);
      })
      .catch((e) => {
        toastError("创建失败", e);
      });
  };

  const doRename = () => {
    if (!renameTarget || !renameName.trim()) return;
    renameFile(connId, renameTarget, join(path, renameName.trim()))
      .then(() => {
        message.success("已重命名");
        setRenameTarget(null);
        load(path);
      })
      .catch((e) => {
        toastError("重命名失败", e);
      });
  };

  const doChmod = () => {
    if (!chmodTarget) return;
    chmodFile(connId, chmodTarget, parseInt(chmodMode, 8))
      .then(() => {
        message.success("权限已更新");
        setChmodTarget(null);
        load(path);
      })
      .catch((e) => {
        toastError("权限修改失败", e);
      });
  };

  const handleUpload = () => {
    const input = document.createElement("input");
    input.type = "file";
    input.onchange = (e) => {
      const file = (e.target as HTMLInputElement).files?.[0];
      if (!file) return;
      const reader = new FileReader();
      reader.onload = () => {
        const base64 = String(reader.result).split(",")[1] ?? "";
        uploadFile(connId, join(path, file.name), base64)
          .then(() => {
            message.success("上传完成");
            load(path);
          })
          .catch((e) => {
            toastError("上传失败", e);
          });
      };
      reader.readAsDataURL(file);
    };
    input.click();
  };

  const handleDownload = (f: FileInfo) => {
    const full = join(path, f.name);
    downloadFile(connId, full)
      .then((r) => {
        const blob = base64ToBlob(r.content);
        const url = URL.createObjectURL(blob);
        const a = document.createElement("a");
        a.href = url;
        a.download = f.name;
        a.click();
        URL.revokeObjectURL(url);
      })
      .catch((e) => {
        toastError("下载失败", e);
      });
  };

  return (
    <div className="flex h-full gap-2">
      {/* 文件列表：宽度可拖、可收起 */}
      <ResizableAside
        flush
        defaultWidth={320}
        minWidth={200}
        maxWidth={560}
        persistKey="omni.pane.sftp"
        className="flex flex-col rounded-lg border border-line bg-surface-panel"
      >
        <div className="flex items-center gap-2 border-b border-line px-3 py-2">
          <Button size="small" type="text" onClick={goUp} icon={<ArrowUp className="h-4 w-4" />} />
          <span className="truncate font-mono text-sm text-content">{path}</span>
          <Button
            size="small"
            type="text"
            icon={<Upload className="h-4 w-4" />}
            onClick={handleUpload}
            title="上传文件"
          />
          <Button
            className="ml-auto"
            size="small"
            type="text"
            icon={<FolderPlus className="h-4 w-4" />}
            onClick={() => setMkdirVisible(true)}
            title="新建目录"
          />
        </div>
        <div className="min-h-0 flex-1 overflow-auto">
          {files.map((f) => (
            <div
              key={f.name}
              className="group flex cursor-pointer items-center gap-2 px-3 py-1.5 text-sm text-content hover:bg-surface-raised"
              onDoubleClick={() => openEntry(f)}
            >
              {f.isDir ? (
                <Folder className="h-4 w-4 shrink-0 text-warning" />
              ) : (
                <FileText className="h-4 w-4 shrink-0 text-primary-light" />
              )}
              <span className="truncate" onClick={() => openEntry(f)}>
                {f.name}
              </span>
              {!f.isDir && (
                <button
                  type="button"
                  onClick={() => handleDownload(f)}
                  className="ml-auto hidden h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:text-content group-hover:flex"
                  aria-label="下载"
                >
                  <Download className="h-3.5 w-3.5" />
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  setRenameTarget(join(path, f.name));
                  setRenameName(f.name);
                }}
                className="hidden h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:text-content group-hover:flex"
                aria-label="重命名"
              >
                <Pencil className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                onClick={() => {
                  setChmodTarget(join(path, f.name));
                  setChmodMode("755");
                }}
                className="hidden h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:text-content group-hover:flex"
                aria-label="权限"
              >
                <Shield className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                onClick={() => remove(f)}
                className="hidden h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:text-danger group-hover:flex"
                aria-label="删除"
              >
                <Trash2 className="h-3.5 w-3.5" />
              </button>
              <span className="ml-1 font-mono text-xs text-content-faint">
                {f.isDir ? "" : formatSize(f.size)}
              </span>
            </div>
          ))}
        </div>
      </ResizableAside>

      {/* 编辑区 */}
      <div className="flex min-w-0 flex-1 flex-col rounded-lg border border-line bg-surface-panel">
        {editing ? (
          <>
            <div className="flex items-center gap-2 border-b border-line px-3 py-2">
              <span className="truncate font-mono text-sm text-content">{editing}</span>
              <Button
                className="ml-auto"
                size="small"
                type="primary"
                icon={<Save className="h-4 w-4" />}
                onClick={save}
              >
                保存
              </Button>
            </div>
            <textarea
              value={content}
              onChange={(e) => setContent(e.target.value)}
              className="min-h-0 flex-1 resize-none bg-transparent p-3 font-mono text-sm text-content outline-none"
              spellCheck={false}
            />
          </>
        ) : (
          <div className="flex h-full items-center justify-center text-sm text-content-faint">
            双击文件进行编辑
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
    </div>
  );
}

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes}B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)}KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)}MB`;
}

function base64ToBlob(base64: string): Blob {
  const binary = atob(base64);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }
  return new Blob([bytes]);
}
