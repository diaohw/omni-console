import { useEffect, useState, type ComponentProps } from "react";
import Editor from "@monaco-editor/react";
import { ensureEditorKernel } from "../../lib/editorKernel";

type LazyEditorProps = ComponentProps<typeof Editor>;

/**
 * 带内核门控的 <Editor>。
 *
 * monaco 内核现在是按需加载的（见 lib/editorKernel.ts），在 loader.config({ monaco })
 * 之前渲染 <Editor>，@monaco-editor/react 会去 CDN 拉一份自己的 monaco —— 离线环境白屏，
 * 且两份实例会让 LSP provider 互相看不见。所以这里必须等内核就绪再挂载编辑器。
 *
 * 加载态沿用 antd 的中性配色，避免深色主题下闪一块白。
 */
export default function LazyEditor(props: LazyEditorProps) {
  const [ready, setReady] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    ensureEditorKernel()
      .then(() => {
        if (alive) setReady(true);
      })
      .catch((err) => {
        if (alive) setError(err instanceof Error ? err.message : String(err));
      });
    return () => {
      alive = false;
    };
  }, []);

  if (error) {
    return (
      <div
        style={{
          padding: "12px 14px",
          fontSize: 13,
          color: "var(--color-danger, #ff4d4f)",
          background: "var(--color-bg-elevated, rgba(0,0,0,0.02))",
          borderRadius: 6,
        }}
      >
        编辑器内核加载失败：{error}
      </div>
    );
  }

  if (!ready) {
    return (
      <div
        style={{
          padding: "12px 14px",
          fontSize: 13,
          color: "var(--color-text-secondary, rgba(0,0,0,0.45))",
          background: "var(--color-bg-elevated, rgba(0,0,0,0.02))",
          borderRadius: 6,
        }}
      >
        编辑器加载中…
      </div>
    );
  }

  return <Editor {...props} />;
}
