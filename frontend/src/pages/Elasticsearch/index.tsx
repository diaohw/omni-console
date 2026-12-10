import { toastError } from "../../lib/toast";
import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import Editor from "@monaco-editor/react";
import { Database } from "lucide-react";
import { App, Button, Modal, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import { useThemeStore } from "../../stores/themeStore";
import DomainLayout from "../../components/domain/DomainLayout";
import JsonDocWorkbench from "../../components/domain/JsonDocWorkbench";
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
  const [searched, setSearched] = useState(false);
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
      .then((r) => {
        setResult(r);
        setSearched(true);
      })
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

  const removeDoc = (doc: unknown) => {
    const id = (doc as { _id?: string })._id;
    if (!id) return;
    return esDeleteDoc(connId, selected, id)
      .then(() => {
        message.success("已删除");
        runSearch();
      })
      .catch((e) => {
        toastError("删除失败", e);
      });
  };

  const hits = (result?.hits as { hits?: unknown[]; total?: unknown })?.hits ?? [];
  const total = (result?.hits as { total?: { value?: number } | number })?.total;
  const totalValue = typeof total === "number" ? total : total?.value;

  return (
    <DomainLayout
      conn={conn}
      asideKey="omni.pane.es"
      extra={
        health && (
          <Tag color={health.status === "green" ? "green" : "orange"}>
            {String(health.status ?? "")}
          </Tag>
        )
      }
      aside={
        <>
          <div className="px-3 py-2 text-xs text-content-muted">索引（{indices.length}）</div>
          {indices.length === 0 && (
            <div className="px-3 py-2 text-xs text-content-faint">加载中…</div>
          )}
          {indices.map((idx) => (
            <button
              key={idx}
              type="button"
              onClick={() => {
                setSelected(idx);
                setResult(null);
                setSearched(false);
              }}
              className={`flex w-full cursor-pointer items-center gap-2 px-3 py-1.5 text-left font-mono text-sm transition-colors ${
                selected === idx
                  ? "bg-primary/15 text-primary"
                  : "text-content hover:bg-surface-raised"
              }`}
            >
              <Database className="h-3.5 w-3.5 shrink-0 text-primary-light" />
              <span className="truncate">{idx}</span>
            </button>
          ))}
        </>
      }
    >
      <JsonDocWorkbench
        nodeLabel={selected || "选择索引"}
        ready={Boolean(selected)}
        notReadyHint="先在左侧选择索引"
        editorValue={dsl}
        onEditorChange={setDsl}
        onRun={runSearch}
        running={loading}
        insertLabel="索引文档"
        onInsert={() => setInsertVisible(true)}
        docs={hits}
        searched={searched}
        emptyHint="写好 DSL 后点击查询"
        onDelete={removeDoc}
        editorHeight={220}
        footer={
          searched &&
          result && (
            <span>
              命中 {totalValue ?? hits.length} 条，本次返回 {hits.length} 条（条数由 DSL 的 size
              决定）
            </span>
          )
        }
      />

      <Modal
        open={insertVisible}
        title="索引文档"
        onCancel={() => setInsertVisible(false)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setInsertVisible(false)}>取消</Button>
            <Button type="primary" onClick={doInsert}>
              索引
            </Button>
          </div>
        }
        width={720}
      >
        <Editor
          height="300px"
          language="json"
          theme={editorDark ? "vs-dark" : "vs"}
          value={insertDoc}
          onChange={(v) => setInsertDoc(v ?? "{}")}
          options={{ minimap: { enabled: false }, fontSize: 13 }}
        />
      </Modal>
    </DomainLayout>
  );
}