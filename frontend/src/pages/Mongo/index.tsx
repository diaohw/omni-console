import { toastError } from "../../lib/toast";
import { isOfflineError } from "../../lib/offline";
import ConnOffline from "../../components/ui/ConnOffline";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import Editor from "../../components/common/LazyEditor";
import { Boxes, Database, LayoutGrid, ListTree, Plus } from "lucide-react";
import { App, Button, Modal, Segmented, Select, Tooltip } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import { useThemeStore } from "../../stores/themeStore";
import { onPrefChange, prefGet, PREF_KEYS, setPref } from "../../stores/prefsStore";
import DomainLayout from "../../components/domain/DomainLayout";
import ConnBar from "../../components/ui/ConnBar";
import JsonDocWorkbench, { docColumns } from "../../components/domain/JsonDocWorkbench";
import ColumnPicker, { useColumnChoice } from "../../components/domain/ColumnPicker";
import Pager from "../../components/domain/Pager";
import MongoCondBuilder, {
  buildMongoFilter,
  emptyCondRow,
  type MongoCondRow,
} from "../../components/domain/MongoCondBuilder";
import {
  listMongoDatabases,
  listMongoCollections,
  findDocuments,
  countDocuments,
  insertDocument,
  deleteDocument,
  type MongoSort,
} from "../../api/mongo";

const PAGE_SIZES = [20, 50, 100, 200];


/** 把文档字段摊成「字段 → 类型」，给条件构建器做联想；嵌套只下探一层，和结果表列一致 */
function walkFields(
  src: Record<string, unknown>,
  out: Record<string, string>,
  prefix = "",
  depth = 0
): void {
  Object.keys(src).forEach((k) => {
    const v = src[k];
    const key = prefix ? `${prefix}.${k}` : k;
    const t =
      v === null
        ? "null"
        : Array.isArray(v)
          ? "array"
          : typeof v === "object"
            ? "object"
            : typeof v;
    if (!out[key]) out[key] = t;
    if (v && typeof v === "object" && !Array.isArray(v) && depth < 1) {
      walkFields(v as Record<string, unknown>, out, key, depth + 1);
    }
  });
}

/** 每个「连接 + 库 + 集合」记住上次执行的条件，切走再切回来不用重填 */
type SavedCond = { rows: MongoCondRow[]; logic: "and" | "or" };
const condKey = (connId: string, db: string, coll: string) =>
  `omni.mongo.cond.${connId}.${db}.${coll}`;

function readCond(connId: string, db: string, coll: string): SavedCond | null {
  try {
    const raw = sessionStorage.getItem(condKey(connId, db, coll));
    if (!raw) return null;
    const v = JSON.parse(raw) as SavedCond;
    if (!Array.isArray(v?.rows) || v.rows.length === 0) return null;
    return { rows: v.rows, logic: v.logic === "or" ? "or" : "and" };
  } catch {
    return null;
  }
}

export default function MongoPage() {
  const { message } = App.useApp();
  const editorDark = useThemeStore((s) => s.dark);
  const { connId } = useParams<{ connId: string }>();
  // 早退下沉到 hooks 之后后，此处不再有 TS 窄化；hook/函数区统一用非空别名，行为与原先 connId || "" 一致
  const cid = connId ?? "";
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === cid));
  const [databases, setDatabases] = useState<string[]>([]);
  const [collections, setCollections] = useState<string[]>([]);
  /** 目标服务不可达：内容区直接显示离线空态，不展开原因 */
  const [offline, setOffline] = useState(false);
  const [selectedDb, setSelectedDb] = useState("");
  const [selectedColl, setSelectedColl] = useState("");
  /** JSON 模式下手写的 filter */
  const [filter, setFilter] = useState("{}");
  const [mode, setMode] = useState<"cond" | "json">("cond");
  const [rows, setRows] = useState<MongoCondRow[]>([emptyCondRow()]);
  const [logic, setLogic] = useState<"and" | "or">("and");
  const [fieldTypes, setFieldTypes] = useState<Record<string, string>>({});
  const [docs, setDocs] = useState<Record<string, unknown>[]>([]);
  const [loading, setLoading] = useState(false);
  const [searched, setSearched] = useState(false);
  const [limit, setLimit] = useState(50);
  const [skip, setSkip] = useState(0);
  /** 总条数由服务端 count 回来，用于页码与末页 */
  const [total, setTotal] = useState(-1);
  const [sort, setSort] = useState<MongoSort | null>(null);
  /** 结果区视图：表格扫字段，JSON 看嵌套（控件画在条件行右侧） */
  const [view, setView] = useState<"table" | "json">("table");
  const [insertVisible, setInsertVisible] = useState(false);
  const [insertDoc, setInsertDoc] = useState("{}");

  /** 条件区收起状态存服务端偏好，和 ES 一致 */
  const [collapsed, setCollapsed] = useState(
    () => prefGet(PREF_KEYS.mongoCondCollapsed) === "1"
  );
  useEffect(
    () => onPrefChange(PREF_KEYS.mongoCondCollapsed, (v) => setCollapsed(v === "1")),
    []
  );
  const toggleCollapsed = (v: boolean) => {
    setCollapsed(v);
    setPref(PREF_KEYS.mongoCondCollapsed, v ? "1" : "0");
  };

  const loadDbs = useCallback(() => {
    if (!cid) return;
    listMongoDatabases(cid)
      .then(setDatabases)
      .catch((e) => {
        if (isOfflineError(e)) setOffline(true);
        else toastError("加载数据库失败", e);
      });
  }, [cid]);

  useEffect(() => {
    setOffline(false);
    loadDbs();
  }, [cid, loadDbs]);

  const condFilter = useMemo(() => buildMongoFilter(rows, logic), [rows, logic]);
  const condFilterText = useMemo(() => JSON.stringify(condFilter), [condFilter]);

  // db/coll 允许显式传入：点集合节点时状态还没刷新，不能依赖闭包里的旧值
  const runFind = useCallback(
    (
      nextSkip = 0,
      nextLimit = limit,
      db = selectedDb,
      coll = selectedColl,
      filterText = mode === "cond" ? condFilterText : filter,
      sortOpt: MongoSort | null = sort
    ) => {
      if (!db || !coll) return;
      setLoading(true);
      // count 与 find 并发：总数用于页码/末页，count 失败用 -1 表示“不知道”
      Promise.all([
        findDocuments(cid!, db, coll, filterText, nextLimit, nextSkip, sortOpt),
        countDocuments(cid!, db, coll, filterText).catch(() => -1),
      ])
        .then(([d, n]) => {
          setDocs(d);
          setTotal(n);
          setSkip(nextSkip);
          setSearched(true);
          // 条件构建器的字段联想来自实际文档，随手累积
          setFieldTypes((prev) => {
            const next = { ...prev };
            d.forEach((doc) => {
              if (doc && typeof doc === "object") {
                walkFields(doc as Record<string, unknown>, next);
              }
            });
            return next;
          });
          try {
            sessionStorage.setItem(
              condKey(cid!, db, coll),
              JSON.stringify({ rows: rows.filter((r) => r.field.trim()), logic })
            );
          } catch {
            // 存储不可用就只留内存
          }
        })
        .catch((e) => toastError("查询失败", e))
        .finally(() => setLoading(false));
    },
    [cid, limit, selectedDb, selectedColl, mode, condFilterText, filter, sort, rows, logic]
  );

  // 切集合时把条件还原成这个集合上次用的
  const lastColl = useRef("");
  useEffect(() => {
    const tag = selectedDb && selectedColl ? `${selectedDb}/${selectedColl}` : "";
    if (!tag || tag === lastColl.current) return;
    lastColl.current = tag;
    const saved = readCond(cid ?? "", selectedDb, selectedColl);
    const nextRows = saved?.rows.length ? saved.rows : [emptyCondRow()];
    const nextLogic = saved?.logic ?? "and";
    setRows(nextRows);
    setLogic(nextLogic);
    setDocs([]);
    setSearched(false);
    setSkip(0);
    setTotal(-1);
    setFieldTypes({});
    runFind(
      0,
      limit,
      selectedDb,
      selectedColl,
      mode === "json"
        ? filter
        : JSON.stringify(buildMongoFilter(nextRows, nextLogic))
    );
  }, [cid, selectedDb, selectedColl, limit, mode, filter, runFind]);

  const ready = Boolean(selectedDb && selectedColl);


  const page = Math.floor(skip / limit) + 1;
  // 总数已知就按总数算页数；count 失败时只能按“这页是否满”推断有没有下一页
  const pages =
    total >= 0
      ? Math.max(1, Math.ceil(total / limit))
      : docs.length === limit
        ? page + 1
        : page;
  const allColumns = useMemo(() => docColumns(docs), [docs]);
  const colPrefKey = selectedDb && selectedColl ? `mongo.${cid}.${selectedDb}.${selectedColl}` : "";
  const colChoice = useColumnChoice(colPrefKey, allColumns);

  // 空态/离线态放在全部 hook 之后：conn 从 undefined 变可用时 hook 数量不能变，
  // 否则 React 抛 #310（Rendered more hooks than during the previous render）整页白屏。
  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  if (offline) {
    return (
      <div className="flex h-full flex-col">
        <ConnBar conn={conn} />
        <ConnOffline onRetry={loadDbs} />
      </div>
    );
  }
  const goPage = (p: number) => {
    const target = Math.min(Math.max(1, p), pages);
    if (target === page) return;
    runFind((target - 1) * limit);
  };

  const selectDb = (db: string) => {
    setSelectedDb(db);
    setSelectedColl("");
    setDocs([]);
    setSearched(false);
    setSkip(0);
    lastColl.current = "";
    listMongoCollections(connId, db)
      .then(setCollections)
      .catch((e) => toastError("加载集合失败", e));
  };

  const selectColl = (coll: string) => {
    setSelectedColl(coll);
    setDocs([]);
    setSkip(0);
    // 真正的查询在下面那个 useEffect 里：切集合、条件还原、自动查第一页一条链路
  };

  const clearCond = () => {
    setRows([emptyCondRow()]);
    setLogic("and");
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

  const switchMode = (v: "cond" | "json") => {
    if (v === mode) return;
    if (v === "json") {
      // 种子用当前条件，方便在此基础上手改 $expr 之类
      setFilter(
        Object.keys(condFilter).length ? JSON.stringify(condFilter, null, 2) : "{}"
      );
    } else {
      // 表单看不懂手写的 filter，切回条件模式只按表单条件查，别让人以为 JSON 生效了
      let same = false;
      try {
        same = JSON.stringify(JSON.parse(filter || "{}")) === condFilterText;
      } catch {
        same = false;
      }
      if (!same) message.info("JSON 里的改动不带回表单，切回条件模式后按表单条件查询");
    }
    setMode(v);
  };

  // 结果视图切换 + 插入文档，合并进条件行右侧，别再单独占一行
  const resultTools = (
    <div className="flex items-center gap-1.5">
      <Tooltip title="结果展示：表格适合扫字段，JSON 适合看嵌套">
        <Segmented
          size="small"
          value={view}
          onChange={(v) => setView(v as "table" | "json")}
          options={[
            { value: "table", icon: <LayoutGrid className="h-3.5 w-3.5" />, title: "表格" },
            { value: "json", icon: <ListTree className="h-3.5 w-3.5" />, title: "JSON" },
          ]}
        />
      </Tooltip>
      <Button
        size="small"
        icon={<Plus className="h-3.5 w-3.5" />}
        disabled={!ready}
        onClick={() => setInsertVisible(true)}
      >
        插入文档
      </Button>
      <ColumnPicker
        allColumns={allColumns}
        selected={colChoice.selected}
        onChange={colChoice.set}
        onReset={colChoice.reset}
        showId={colChoice.showId}
        onShowIdChange={colChoice.setShowId}
      />
      <span className="mx-0.5 h-4 w-px bg-line" />
    </div>
  );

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
        condBar={
          <MongoCondBuilder
            rows={rows}
            logic={logic}
            fieldTypes={fieldTypes}
            mode={mode}
            collapsed={collapsed}
            running={loading}
            disabled={!ready}
            onRowsChange={setRows}
            onLogicChange={setLogic}
            onModeChange={switchMode}
            onCollapsedChange={toggleCollapsed}
            onRun={() => runFind(0)}
            onClear={clearCond}
            extra={resultTools}
          />
        }
        hideEditor={mode === "cond"}
        hideHeaderBar
        view={view}
        onViewChange={setView}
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
        emptyHint="该集合没有文档，或条件没匹配到结果（不设条件＝查全部）"
        onDelete={removeDoc}
        columns={colChoice.selected}
        showId={colChoice.showId}

        editorHeight={200}
        sort={sort}
        onSortChange={(next) => {
          setSort(next);
          // 换排序相当于换了一套顺序，回到第一页
          runFind(0, limit, selectedDb, selectedColl, undefined, next);
        }}
        footer={
          ready && (
            <>
              <span className="shrink-0 whitespace-nowrap tabular-nums">
                共 {total < 0 ? "—" : total.toLocaleString()} 条 · 第 {page} / {pages} 页
              </span>
              <span className="flex shrink-0 items-center gap-1">
                <span className="text-content-faint">每页</span>
                <Select
                  size="small"
                  value={limit}
                  onChange={(n) => {
                    setLimit(n);
                    runFind(0, n);
                  }}
                  style={{ width: 92 }}
                  aria-label="每次返回条数"
                  options={PAGE_SIZES.map((n) => ({ value: n, label: `${n} 条` }))}
                />
              </span>
              <Pager
                className="ml-auto"
                page={page}
                pages={pages}
                disabled={loading}
                onChange={goPage}
              />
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
