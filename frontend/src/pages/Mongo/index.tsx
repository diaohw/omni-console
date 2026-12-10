import { toastError } from "../../lib/toast";
import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import Editor from "@monaco-editor/react";
import { Boxes, Database } from "lucide-react";
import { App, Button, Modal } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import { useThemeStore } from "../../stores/themeStore";
import DomainLayout from "../../components/domain/DomainLayout";
import JsonDocWorkbench from "../../components/domain/JsonDocWorkbench";
import {
  listMongoDatabases,
  listMongoCollections,
  findDocuments,
  insertDocument,
  deleteDocument,
} from "../../api/mongo";

const PAGE_SIZES = [20, 50, 100, 200];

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
  const [searched, setSearched] = useState(false);
  const [limit, setLimit] = useState(50);
  const [skip, setSkip] = useState(0);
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

  const ready = Boolean(selectedDb && selectedColl);
  const label = selectedDb
    ? `${selectedDb} / ${selectedColl || "选择集合"}`
    : "选择数据库与集合";

  const runFind = (nextSkip = 0, nextLimit = limit) => {
    if (!selectedDb || !selectedColl) return;
    setLoading(true);
    findDocuments(connId, selectedDb, selectedColl, filter, nextLimit, nextSkip)
      .then((d) => {
        setDocs(d);
        setSkip(nextSkip);
        setSearched(true);
      })
      .catch((e) => toastError("查询失败", e))
      .finally(() => setLoading(false));
  };

  const selectDb = (db: string) => {
    setSelectedDb(db);
    setSelectedColl("");
    setDocs([]);
    setSearched(false);
    setSkip(0);
    listMongoCollections(connId, db)
      .then(setCollections)
      .catch((e) => toastError("加载集合失败", e));
  };

  const selectColl = (coll: string) => {
    setSelectedColl(coll);
    setDocs([]);
    setSearched(false);
    setSkip(0);
  };

  const doInsert = () => {
    if (!ready) return;
    insertDocument(connId, selectedDb, selectedColl, insertDoc)
      .then(() => {
        message.success("已插入");
        setInsertVisible(false);
        setInsertDoc("{}");
        runFind(skip);
      })
      .catch((e) => {
        toastError("插入失败", e);
      });
  };

  const removeDoc = (doc: unknown) => {
    const id = (doc as { _id?: unknown })._id;
    if (id === undefined) return;
    return deleteDocument(connId, selectedDb, selectedColl, JSON.stringify({ _id: id }))
      .then(() => {
        message.success("已删除");
        runFind(skip);
      })
      .catch((e) => {
        toastError("删除失败", e);
      });
  };

  return (
    <DomainLayout
      conn={conn}
      asideKey="omni.pane.mongo"
      aside={
        <>
          {databases.length === 0 && (
            <div className="px-3 py-2 text-xs text-content-faint">加载中…</div>
          )}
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
                  <Database className="h-4 w-4 shrink-0 text-primary-light" />
                  <span className="truncate">{db}</span>
                </button>
                {open && (
                  <div className="ml-4 border-l border-line-subtle pl-2">
                    {collections.map((coll) => (
                      <button
                        key={coll}
                        type="button"
                        onClick={() => selectColl(coll)}
                        className={`flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-sm transition-colors ${
                          selectedColl === coll
                            ? "bg-primary/15 text-primary"
                            : "text-content-secondary hover:bg-surface-raised"
                        }`}
                      >
                        <Boxes className="h-3.5 w-3.5 shrink-0 text-primary-light" />
                        <span className="truncate">{coll}</span>
                      </button>
                    ))}
                  </div>
                )}
              </div>
            );
          })}
        </>
      }
    >
      <JsonDocWorkbench
        nodeLabel={label}
        ready={ready}
        notReadyHint="先在左侧选择数据库与集合"
        editorValue={filter}
        onEditorChange={setFilter}
        onRun={() => runFind(0)}
        running={loading}
        insertLabel="插入文档"
        onInsert={() => setInsertVisible(true)}
        docs={docs}
        searched={searched}
        emptyHint="填写 filter 后点击查询（默认 {} 查询全部）"
        onDelete={removeDoc}
        limit={limit}
        onLimitChange={(n) => {
          setLimit(n);
          runFind(0, n);
        }}
        limitOptions={PAGE_SIZES}
        editorHeight={200}
        footer={
          ready && (
            <>
              <span>
                第 {Math.floor(skip / limit) + 1} 页 · 每页 {limit} 条
                {docs.length === limit ? "（可能还有更多）" : ""}
              </span>
              <div className="ml-auto flex gap-1">
                <Button
                  size="small"
                  disabled={skip === 0 || loading}
                  onClick={() => runFind(Math.max(0, skip - limit))}
                >
                  上一页
                </Button>
                <Button
                  size="small"
                  disabled={docs.length < limit || loading}
                  onClick={() => runFind(skip + limit)}
                >
                  下一页
                </Button>
              </div>
            </>
          )
        }
      />

      <Modal
        open={insertVisible}
        title="插入文档"
        onCancel={() => setInsertVisible(false)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setInsertVisible(false)}>取消</Button>
            <Button type="primary" onClick={doInsert}>
              插入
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