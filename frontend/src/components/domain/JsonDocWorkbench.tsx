import { useRef, useState, type ReactNode } from "react";
import Editor from "@monaco-editor/react";
import type { OnMount } from "@monaco-editor/react";
import { App, Button, Select } from "antd";
import { Copy, Database, Plus, Search, Trash2 } from "lucide-react";
import { useThemeStore } from "../../stores/themeStore";

type JsonDocWorkbenchProps = {
  /** 顶部显示当前节点：库/集合、索引名 */
  nodeLabel: string;
  /** 是否选好了集合/索引；没选就不挂编辑器，避免 5×5 空编辑器 */
  ready: boolean;
  notReadyHint: string;
  editorValue: string;
  onEditorChange: (v: string) => void;
  onRun: () => void;
  running: boolean;
  insertLabel: string;
  onInsert: () => void;
  docs: unknown[];
  /** 是否已经执行过查询，用于区分“还没查”和“查了没结果” */
  searched: boolean;
  emptyHint: string;
  /** 传了才出现删除按钮，并带二次确认 */
  onDelete?: (doc: unknown) => Promise<void> | void;
  /** 每次取多少条（有的域由 DSL 自己带 size，就不传） */
  limit?: number;
  onLimitChange?: (n: number) => void;
  limitOptions?: number[];
  /** 编辑器初始高度 */
  editorHeight?: number;
  /** 结果区底部附加内容（分页条等） */
  footer?: ReactNode;
};

const MIN_EDITOR_H = 96;

/**
 * Mongo / ES 这类「JSON 条件 + 文档结果」工作台的共用实现。
 * 两个页面原来几乎逐行同构（固定 200/220px 编辑器、pre 列表、hover 删除、无确认），
 * 收敛到这里后行为一致：编辑器高度可拖、删除二次确认、结果可复制、条数可选。
 */
export default function JsonDocWorkbench({
  nodeLabel,
  ready,
  notReadyHint,
  editorValue,
  onEditorChange,
  onRun,
  running,
  insertLabel,
  onInsert,
  docs,
  searched,
  emptyHint,
  onDelete,
  limit,
  onLimitChange,
  limitOptions = [20, 50, 100, 200],
  editorHeight = 200,
  footer,
}: JsonDocWorkbenchProps) {
  const editorDark = useThemeStore((s) => s.dark);
  const { message, modal } = App.useApp();
  const [height, setHeight] = useState(editorHeight);
  const [dragging, setDragging] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);

  // monaco-vscode-api 的 layout 服务接管后不会跟随容器，首次挂载可能是 5×5
  const handleMount: OnMount = (editor) => {
    const ro = new ResizeObserver(() => editor.layout());
    ro.observe(editor.getContainerDomNode());
    editor.layout();
  };

  const onDragStart = (e: React.PointerEvent<HTMLDivElement>) => {
    e.preventDefault();
    const startY = e.clientY;
    const startH = height;
    const maxH = Math.max(MIN_EDITOR_H, (wrapRef.current?.clientHeight ?? 600) - 160);
    e.currentTarget.setPointerCapture(e.pointerId);
    setDragging(true);

    const move = (ev: PointerEvent) => {
      setHeight(Math.min(Math.max(startH + ev.clientY - startY, MIN_EDITOR_H), maxH));
    };
    const up = () => {
      setDragging(false);
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      document.body.style.cursor = "";
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    document.body.style.cursor = "row-resize";
  };

  const confirmDelete = (doc: unknown) => {
    if (!onDelete) return;
    modal.confirm({
      title: "删除这条文档？",
      content: "删除后无法恢复，请确认过滤条件无误。",
      okText: "删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: () => onDelete(doc),
    });
  };

  const copyDoc = (doc: unknown) => {
    const text = JSON.stringify(doc, null, 2);
    navigator.clipboard?.writeText(text).then(
      () => message.success("已复制 JSON"),
      () => message.error("复制失败，请手动选择文本")
    );
  };

  return (
    <div ref={wrapRef} className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-center gap-2 border-b border-line px-4 py-2">
        <span className="truncate text-sm text-content-muted">{nodeLabel}</span>
        <div className="ml-auto flex shrink-0 items-center gap-2">
          {limit !== undefined && onLimitChange && (
            <Select
              size="small"
              value={limit}
              onChange={onLimitChange}
              style={{ width: 104 }}
              aria-label="每次返回条数"
              options={limitOptions.map((n) => ({ value: n, label: `每次 ${n} 条` }))}
            />
          )}
          <Button icon={<Plus className="h-4 w-4" />} onClick={onInsert} disabled={!ready}>
            {insertLabel}
          </Button>
          <Button
            type="primary"
            icon={<Search className="h-4 w-4" />}
            loading={running}
            disabled={!ready}
            onClick={onRun}
          >
            查询
          </Button>
        </div>
      </div>

      {ready ? (
        <>
          <div style={{ height }} className="relative shrink-0 overflow-hidden border-b border-line">
            <Editor
              height="100%"
              language="json"
              theme={editorDark ? "vs-dark" : "vs"}
              value={editorValue}
              onChange={(v) => onEditorChange(v ?? "")}
              onMount={handleMount}
              options={{ minimap: { enabled: false }, fontSize: 13, scrollBeyondLastLine: false }}
            />
            <div
              role="separator"
              aria-orientation="horizontal"
              aria-label="调整条件编辑器高度"
              tabIndex={0}
              onPointerDown={onDragStart}
              onDoubleClick={() => setHeight(editorHeight)}
              onKeyDown={(e) => {
                if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
                e.preventDefault();
                setHeight((h) => Math.max(MIN_EDITOR_H, h + (e.key === "ArrowUp" ? -16 : 16)));
              }}
              className={`group absolute inset-x-0 bottom-0 z-10 flex h-[6px] cursor-row-resize items-center justify-center outline-none ${
                dragging ? "bg-primary/40" : "hover:bg-primary/25"
              }`}
            />
          </div>

          <div className="min-h-0 flex-1 overflow-auto p-3">
            {docs.length === 0 && (
              <div className="flex h-full items-center justify-center text-sm text-content-faint">
                {searched ? "没有匹配的文档" : emptyHint}
              </div>
            )}
            {docs.map((d, i) => (
              <div key={i} className="group relative mb-2">
                <pre className="whitespace-pre-wrap break-all rounded-lg border border-line-subtle bg-surface-panel p-3 pr-16 font-mono text-xs text-content">
                  {JSON.stringify(d, null, 2)}
                </pre>
                <div className="absolute right-2 top-2 hidden gap-0.5 group-hover:flex">
                  <button
                    type="button"
                    onClick={() => copyDoc(d)}
                    className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-surface-raised hover:text-content"
                    aria-label="复制 JSON"
                    title="复制 JSON"
                  >
                    <Copy className="h-3.5 w-3.5" />
                  </button>
                  {onDelete && (
                    <button
                      type="button"
                      onClick={() => confirmDelete(d)}
                      className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-danger/10 hover:text-danger"
                      aria-label="删除文档"
                      title="删除文档"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>
              </div>
            ))}
          </div>

          {footer && (
            <div className="flex shrink-0 items-center gap-2 border-t border-line px-4 py-1.5 text-xs text-content-muted">
              {footer}
            </div>
          )}
        </>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 text-sm text-content-faint">
          <Database className="h-6 w-6 text-content-faint/60" />
          {notReadyHint}
        </div>
      )}
    </div>
  );
}