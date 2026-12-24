import { useEffect, useRef, useState } from "react";
import type { OnMount } from "@monaco-editor/react";
import Editor from "./LazyEditor";
import { useThemeStore } from "../../stores/themeStore";

type CodeEditorProps = {
  value: string;
  onChange?: (v: string) => void;
  /** monaco 语言 id：json / plaintext / sql … */
  language?: string;
  readOnly?: boolean;
  /**
   * 每个「文档」一个 model（如 redis://db0/key）。
   * 同一个 path 复用 model，切走再切回不会丢撤销栈，也不会串内容。
   */
  path?: string;
  /** Ctrl/Cmd+S */
  onSave?: () => void;
  /** 行太长时是否自动折行（JSON 值默认开） */
  wordWrap?: boolean;
  /** 需要外部拿实例时（格式化、定位等） */
  onReady?: (editor: Parameters<OnMount>[0]) => void;
  ariaLabel?: string;
};

/**
 * 全局统一用 codingame 的 vscode 版 Monaco（main.tsx 里已 loader.config），
 * 所以这里就是 VSCode 同一个编辑器内核，主题、JSON 校验、折叠、查找都跟着 VSCode 走。
 *
 * 注意：monaco-vscode-api 接管 layout 后 automaticLayout 不再跟随容器，
 * 直接挂会得到 5×5 的小方块，必须用 ResizeObserver 手动 layout。
 */
export default function CodeEditor({
  value,
  onChange,
  language = "json",
  readOnly = false,
  path,
  onSave,
  wordWrap = true,
  onReady,
  ariaLabel,
}: CodeEditorProps) {
  const dark = useThemeStore((s) => s.dark);
  const [loading, setLoading] = useState(true);
  const observer = useRef<ResizeObserver | null>(null);
  // 保存回调每次渲染都是新函数，用 ref 让命令里始终拿到最新的
  const saveRef = useRef(onSave);
  saveRef.current = onSave;

  useEffect(() => () => observer.current?.disconnect(), []);

  const handleMount: OnMount = (editor, monaco) => {
    setLoading(false);
    const ro = new ResizeObserver(() => editor.layout());
    ro.observe(editor.getContainerDomNode());
    observer.current?.disconnect();
    observer.current = ro;
    editor.layout();
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => saveRef.current?.());
    // 调试句柄：新版 Monaco 用 EditContext 收输入，联调只能走 editor API
    if (import.meta.env.DEV) (window as any).__omniCodeEditor = editor;
    onReady?.(editor);
  };

  return (
    <div className="relative min-h-0 flex-1 overflow-hidden rounded-lg border border-line bg-surface-panel">
      {loading && (
        <div className="absolute inset-0 flex items-center justify-center text-xs text-content-faint">
          编辑器加载中…
        </div>
      )}
      <Editor
        height="100%"
        language={language}
        path={path}
        theme={dark ? "vs-dark" : "vs"}
        value={value}
        onChange={(v) => onChange?.(v ?? "")}
        onMount={handleMount}
        options={{
          readOnly,
          minimap: { enabled: false },
          fontSize: 13,
          lineNumbers: "on",
          scrollBeyondLastLine: false,
          wordWrap: wordWrap ? "on" : "off",
          folding: true,
          renderLineHighlight: readOnly ? "none" : "line",
          contextmenu: true,
          scrollbar: { alwaysConsumeMouseWheel: false },
          automaticLayout: false,
          padding: { top: 8, bottom: 8 },
          // Redis 里的 JSON 经常混排中文/全角标点，逐字符高亮歧义字符只会干扰阅读
          unicodeHighlight: { ambiguousCharacters: false, invisibleCharacters: false },
          ariaLabel,
        }}
      />
    </div>
  );
}