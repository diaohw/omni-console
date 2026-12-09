import { toastError } from "../../lib/toast";
import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import Editor from "@monaco-editor/react";
import { Search, Database, Plus, Trash2 } from "lucide-react";
import { App, Button, Modal, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import { useThemeStore } from "../../stores/themeStore";
import ConnBar from "../../components/ui/ConnBar";
import { esHealth, esIndices, esSearch, esIndexDoc, esDeleteDoc } from "../../api/es";

const DEFAULT_DSL = `{\n  "query": {\n    "match_all": {}\n  },\n  "size": 20\n}`;

export default function ElasticsearchPage() {
  const { message } = App.useApp();
  const editorDark = useThemeStore((s) => s.dark);
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [indices, setIndices] = useState<string[]>([]);
  const [selected, setSelected] = useState("");
  const [health, setHealth] = useState<Record<string, unknown> | null>(null);
  const [dsl, setDsl] = useState(DEFAULT_DSL);
  const [result, setResult] = useState<Record<string, unknown> | null>(null);
  const [loading, setLoading] = useState(false);
  const [insertVisible, setInsertVisible] = useState(false);
  const [insertDoc, setInsertDoc] = useState("{}");

  useEffect(() => {
    if (!connId) return;
    esIndices(connId)
      .then(setIndices)
      .catch((e) => toastError("加载索引失败", e));
    esHealth(connId)
      .then(setHealth)
      .catch((e) => toastError("加载健康信息失败", e));
  }, [connId]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  const runSearch = () => {
    if (!selected) return;
    setLoading(true);
    esSearch(connId, selected, dsl)
      .then(setResult)
      .catch((e) => toastError("查询失败", e))
      .finally(() => setLoading(false));
  };

  const doInsert = () => {
    if (!selected) return;
    esIndexDoc(connId, selected, insertDoc)
      .then(() => {
        message.success("已索引文档");
        setInsertVisible(false);
        setInsertDoc("{}");
        runSearch();
      })
      .catch((e) => {
        toastError("索引失败", e);
      });
  };

  const removeDoc = (hit: Record<string, unknown>) => {
    const id = (hit as { _id?: string })._id;
    if (!id) return;
    esDeleteDoc(connId, selected, id)
      .then(() => {
        message.success("已删除");
        runSearch();
      })
      .catch((e) => {
        toastError("删除失败", e);
      });
  };

  const hits = (result?.hits as { hits?: unknown[] })?.hits ?? [];

  return (
    <div className="flex h-full flex-col">
      <ConnBar
        conn={conn}
        extra={
          health && (
            <Tag color={health.status === "green" ? "green" : "orange"}>
              {String(health.status ?? "")}
            </Tag>
          )
        }
      />

      <div className="flex min-h-0 flex-1">
        <aside className="w-64 shrink-0 overflow-auto border-r border-line bg-surface-panel">
          <div className="px-3 py-2 text-xs text-content-muted">索引（{indices.length}）</div>
          {indices.map((idx) => (
            <button
              key={idx}
              type="button"
              onClick={() => setSelected(idx)}
              className={`flex w-full cursor-pointer items-center gap-2 px-3 py-1.5 text-left font-mono text-sm transition-colors ${
                selected === idx ? "bg-primary/15 text-primary" : "text-content hover:bg-surface-raised"
              }`}
            >
              <Database className="h-3.5 w-3.5 shrink-0 text-primary-light" />
              <span className="truncate">{idx}</span>
            </button>
          ))}
        </aside>

        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex items-center gap-2 border-b border-line px-4 py-2">
            <span className="text-sm text-content-muted">{selected || "选择索引"}</span>
            <Button
              className="ml-auto"
              icon={<Plus className="h-4 w-4" />}
              onClick={() => setInsertVisible(true)}
            >
              索引文档
            </Button>
            <Button
              type="primary"
              icon={<Search className="h-4 w-4" />}
              loading={loading}
              onClick={runSearch}
            >
              查询
            </Button>
          </div>

          <div className="h-[220px] shrink-0 border-b border-line">
            <Editor
              height="100%"
              language="json"
              theme={editorDark ? "vs-dark" : "light"}
              value={dsl}
              onChange={(v) => setDsl(v ?? DEFAULT_DSL)}
              options={{ minimap: { enabled: false }, fontSize: 13, scrollBeyondLastLine: false }}
            />
          </div>

          <div className="min-h-0 flex-1 overflow-auto p-3">
            {hits.map((h, i) => (
              <div key={i} className="group relative mb-2">
                <pre className="whitespace-pre-wrap break-all rounded-lg border border-line-subtle bg-surface-panel p-3 font-mono text-xs text-content">
                  {JSON.stringify(h, null, 2)}
                </pre>
                <button
                  type="button"
                  onClick={() => removeDoc(h as Record<string, unknown>)}
                  className="absolute right-2 top-2 hidden h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-danger/10 hover:text-danger group-hover:flex"
                  aria-label="删除文档"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            ))}
            {hits.length === 0 && (
              <div className="flex h-full items-center justify-center text-sm text-content-faint">
                输入 DSL 后点击查询
              </div>
            )}
          </div>
        </div>
      </div>

      <Modal
        open={insertVisible}
        title="索引文档"
        onCancel={() => setInsertVisible(false)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setInsertVisible(false)}>取消</Button>
            <Button type="primary" onClick={doInsert}>索引</Button>
          </div>
        }
        width={720}
      >
        <Editor
          height="300px"
          language="json"
          theme={editorDark ? "vs-dark" : "light"}
          value={insertDoc}
          onChange={(v) => setInsertDoc(v ?? "{}")}
          options={{ minimap: { enabled: false }, fontSize: 13 }}
        />
      </Modal>
    </div>
  );
}
