import { toastError } from "../../lib/toast";
import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import Editor from "@monaco-editor/react";
import { Database, Boxes, Search, Plus, Trash2 } from "lucide-react";
import { App, Button, Modal } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import ConnBar from "../../components/ui/ConnBar";
import {
  listMongoDatabases,
  listMongoCollections,
  findDocuments,
  insertDocument,
  deleteDocument,
} from "../../api/mongo";
import { useThemeStore } from "../../stores/themeStore";

export default function MongoPage() {
  const { message } = App.useApp();
  const editorDark = useThemeStore((s) => s.dark);
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [databases, setDatabases] = useState<string[]>([]);
  const [collections, setCollections] = useState<string[]>([]);
  const [selectedDb, setSelectedDb] = useState("");
  const [selectedColl, setSelectedColl] = useState("");
  const [filter, setFilter] = useState("{}");
  const [docs, setDocs] = useState<Record<string, unknown>[]>([]);
  const [loading, setLoading] = useState(false);
  const [insertVisible, setInsertVisible] = useState(false);
  const [insertDoc, setInsertDoc] = useState("{}");

  useEffect(() => {
    if (connId) {
      listMongoDatabases(connId)
        .then(setDatabases)
        .catch((e) => toastError("加载数据库失败", e));
    }
  }, [connId]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  const selectDb = (db: string) => {
    setSelectedDb(db);
    setSelectedColl("");
    setDocs([]);
    listMongoCollections(connId, db)
      .then(setCollections)
      .catch((e) => toastError("加载集合失败", e));
  };

  const search = () => {
    if (!selectedDb || !selectedColl) return;
    setLoading(true);
    findDocuments(connId, selectedDb, selectedColl, filter, 100)
      .then(setDocs)
      .catch((e) => toastError("查询失败", e))
      .finally(() => setLoading(false));
  };

  const doInsert = () => {
    if (!selectedDb || !selectedColl) return;
    insertDocument(connId, selectedDb, selectedColl, insertDoc)
      .then(() => {
        message.success("已插入");
        setInsertVisible(false);
        setInsertDoc("{}");
        search();
      })
      .catch((e) => {
        toastError("插入失败", e);
      });
  };

  const removeDoc = (doc: Record<string, unknown>) => {
    const id = doc._id;
    if (id === undefined) return;
    const filterJson = JSON.stringify({ _id: id });
    deleteDocument(connId, selectedDb, selectedColl, filterJson)
      .then(() => {
        message.success("已删除");
        search();
      })
      .catch((e) => {
        toastError("删除失败", e);
      });
  };

  return (
    <div className="flex h-full flex-col">
      <ConnBar conn={conn} />

      <div className="flex min-h-0 flex-1">
        {/* 左侧：库 → 集合 */}
        <aside className="w-64 shrink-0 overflow-auto border-r border-line bg-surface-panel">
          {databases.map((db) => {
            const open = selectedDb === db;
            return (
              <div key={db}>
                <button
                  type="button"
                  onClick={() => selectDb(db)}
                  className={`flex w-full cursor-pointer items-center gap-2 px-3 py-1.5 text-sm transition-colors ${
                    open ? "bg-primary/15 text-primary" : "text-content hover:bg-surface-raised"
                  }`}
                >
                  <Database className="h-4 w-4 text-primary-light" />
                  <span className="truncate">{db}</span>
                </button>
                {open && (
                  <div className="ml-4 border-l border-line-subtle pl-2">
                    {collections.map((coll) => (
                      <button
                        key={coll}
                        type="button"
                        onClick={() => setSelectedColl(coll)}
                        className={`flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-sm transition-colors ${
                          selectedColl === coll ? "bg-primary/15 text-primary" : "text-content-secondary hover:bg-surface-raised"
                        }`}
                      >
                        <Boxes className="h-3.5 w-3.5 text-primary-light" />
                        <span className="truncate">{coll}</span>
                      </button>
                    ))}
                  </div>
                )}
              </div>
            );
          })}
        </aside>

        {/* 右侧：查询 + 结果 */}
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex items-center gap-2 border-b border-line px-4 py-2">
            <span className="text-sm text-content-muted">
              {selectedDb ? `${selectedDb} / ${selectedColl || "选择集合"}` : "选择数据库与集合"}
            </span>
            <Button
              className="ml-auto"
              icon={<Plus className="h-4 w-4" />}
              onClick={() => setInsertVisible(true)}
            >
              插入文档
            </Button>
            <Button
              type="primary"
              icon={<Search className="h-4 w-4" />}
              loading={loading}
              onClick={search}
            >
              查询
            </Button>
          </div>

          <div className="h-[200px] shrink-0 border-b border-line">
            <Editor
              height="100%"
              language="json"
              theme={editorDark ? "vs-dark" : "light"}
              value={filter}
              onChange={(v) => setFilter(v ?? "{}")}
              options={{ minimap: { enabled: false }, fontSize: 13, scrollBeyondLastLine: false }}
            />
          </div>

          <div className="min-h-0 flex-1 overflow-auto p-3">
            {docs.map((d, i) => (
              <div key={i} className="group relative mb-2">
                <pre className="whitespace-pre-wrap break-all rounded-lg border border-line-subtle bg-surface-panel p-3 font-mono text-xs text-content">
                  {JSON.stringify(d, null, 2)}
                </pre>
                <button
                  type="button"
                  onClick={() => removeDoc(d)}
                  className="absolute right-2 top-2 hidden h-6 w-6 cursor-pointer items-center justify-center rounded text-content-faint hover:bg-danger/10 hover:text-danger group-hover:flex"
                  aria-label="删除文档"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            ))}
            {docs.length === 0 && (
              <div className="flex h-full items-center justify-center text-sm text-content-faint">
                输入 filter 条件后点击查询（默认 {} 查询全部）
              </div>
            )}
          </div>
        </div>
      </div>

      <Modal
        open={insertVisible}
        title="插入文档"
        onCancel={() => setInsertVisible(false)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setInsertVisible(false)}>取消</Button>
            <Button type="primary" onClick={doInsert}>插入</Button>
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
