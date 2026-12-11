import { toastError } from "../../lib/toast";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import {
  RefreshCw,
  Terminal,
  KeyRound,
  Trash2,
  Pencil,
  ChevronRight,
  ChevronDown,
  Plus,
  Database,
  Save,
  Wand2,
  Loader2,
  ChevronLeft,
  Search,
} from "lucide-react";
import { App, Button, Input, Modal, Select, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import { useThemeStore } from "../../stores/themeStore";
import ConnBar from "../../components/ui/ConnBar";
import CodeEditor from "../../components/common/CodeEditor";
import { ResizableAside } from "../../components/layout/WorkspaceSplit";
import {
  listDatabases,
  listKeys,
  getValue,
  execRedis,
  deleteKey,
  expireKey,
  setKeyValue,
  getKeySize,
  renameKey,
  setElement,
  searchValue,
  getKeyDetail,
  getInfo,
  getSlowLog,
} from "../../api/redis";
import type {
  KeyValue,
  KeyDetail,
  SlowLogEntry,
  RedisDB,
  ZMember,
  SearchHit,
} from "../../api/redis";

interface KeyNode {
  name: string;
  fullKey: string;
  isLeaf: boolean;
  children: KeyNode[];
}

function buildTree(keys: string[]): KeyNode[] {
  const root: KeyNode[] = [];
  for (const key of keys) {
    const parts = key.split(":");
    let level = root;
    let acc = "";
    for (let i = 0; i < parts.length; i++) {
      const p = parts[i];
      acc = i === 0 ? p : `${acc}:${p}`;
      const isLeaf = i === parts.length - 1;
      let node = level.find((n) => n.name === p);
      if (!node) {
        node = { name: p, fullKey: acc, isLeaf, children: [] };
        level.push(node);
      }
      if (isLeaf) node.isLeaf = true;
      level = node.children;
    }
  }
  return sortNodes(root);
}

function sortNodes(nodes: KeyNode[]): KeyNode[] {
  nodes.sort((a, b) => a.name.localeCompare(b.name));
  nodes.forEach((n) => sortNodes(n.children));
  return nodes;
}

const TYPE_OPTIONS = [
  { label: "全部类型", value: "" },
  { label: "string", value: "string" },
  { label: "hash", value: "hash" },
  { label: "list", value: "list" },
  { label: "set", value: "set" },
  { label: "zset", value: "zset" },
  { label: "stream", value: "stream" },
];

const CREATE_TYPES = TYPE_OPTIONS.filter((t) => t.value).map((t) => ({
  label: t.label,
  value: t.value,
}));

/** 只读预览最多渲染这么多字符。 */
const PREVIEW_LIMIT = 128 * 1024;
/** string 超过这个体量就不再进编辑器，改为只读分块浏览。 */
const STRING_EDIT_LIMIT = 128 * 1024;
/** 大 string 分块浏览的块大小（与首屏读取上限一致，翻页边界才对得上）。 */
const STRING_CHUNK = STRING_EDIT_LIMIT;
/** 集合类默认每页条数（引擎侧也是 20）。 */
const DEFAULT_PAGE_SIZE = 20;
/** 每页条数可选项。 */
const PAGE_SIZES = [20, 50, 100, 200];
/** 短值（可双击行内直接改）的长度/行数门槛。 */
const QUICK_EDIT_MAX = 512;

export default function RedisPage() {
  const { connId } = useParams<{ connId: string }>();
  const { message, modal } = App.useApp();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [dbs, setDbs] = useState<RedisDB[]>([]);
  const [keysByDb, setKeysByDb] = useState<Record<string, string[]>>({});
  const [expandedDbs, setExpandedDbs] = useState<Set<string>>(new Set());
  const [loadingKeys, setLoadingKeys] = useState<Set<string>>(new Set());
  const [activeDb, setActiveDb] = useState("0");
  const [pattern, setPattern] = useState("*");
  const [typeFilter, setTypeFilter] = useState("");
  const [selected, setSelected] = useState<string | null>(null);
  const [kv, setKv] = useState<KeyValue | null>(null);
  const [valueLoading, setValueLoading] = useState(false);
  const [editing, setEditing] = useState(false);
  const [ttlInput, setTtlInput] = useState("");
  const [size, setSize] = useState<number | null>(null);
  const [detail, setDetail] = useState<KeyDetail | null>(null);
  const [selectedKeys, setSelectedKeys] = useState<Set<string>>(new Set());
  const [monitorVisible, setMonitorVisible] = useState(false);
  const [infoData, setInfoData] = useState<Record<string, string>>({});
  const [renameVisible, setRenameVisible] = useState(false);
  const [newKey, setNewKey] = useState("");
  const [hashFields, setHashFields] = useState<{ field: string; val: string }[]>([]);
  const [slowlog, setSlowlog] = useState<SlowLogEntry[]>([]);
  const [hexView, setHexView] = useState(false);
  const [cmd, setCmd] = useState("");
  const [cmdResult, setCmdResult] = useState("");

  // 新增键值
  const [createVisible, setCreateVisible] = useState(false);
  const [nkName, setNkName] = useState("");
  const [nkType, setNkType] = useState("string");
  const [nkValue, setNkValue] = useState("");
  const [nkFields, setNkFields] = useState<{ field: string; val: string }[]>([
    { field: "", val: "" },
  ]);
  const [nkTtl, setNkTtl] = useState("");
  const [creating, setCreating] = useState(false);

  const loadDbs = () => {
    if (!connId) return;
    listDatabases(connId)
      .then(setDbs)
      .catch((e) => toastError("加载库列表失败", e));
  };

  const loadKeysOf = (db: string) => {
    if (!connId) return;
    setLoadingKeys((prev) => new Set(prev).add(db));
    listKeys(connId, pattern, typeFilter, db)
      .then((list) => setKeysByDb((prev) => ({ ...prev, [db]: list })))
      .catch((e) => toastError("加载键失败", e))
      .finally(() =>
        setLoadingKeys((prev) => {
          const next = new Set(prev);
          next.delete(db);
          return next;
        })
      );
  };

  // 展开的库全部重新加载（刷新、换匹配模式、换类型过滤都走这里）
  const reload = (list?: string[]) => {
    const targets = list ?? Array.from(expandedDbs);
    loadDbs();
    targets.forEach(loadKeysOf);
  };

  const toggleDb = (db: string) => {
    setExpandedDbs((prev) => {
      const next = new Set(prev);
      if (next.has(db)) next.delete(db);
      else next.add(db);
      return next;
    });
    // 展开某个库即把它设为当前库，命令行与删除/改 TTL 等操作都落在这个库上
    if (!(db in keysByDb)) loadKeysOf(db);
    setActiveDb(db);
    setSelected(null);
    setSelectedKeys(new Set());
  };

  useEffect(() => {
    if (!connId) return;
    setActiveDb(conn?.database || "0");
    setKeysByDb({});
    // 与 SQL 工作台一致：默认只列库，展开哪个库再拉哪个库的键
    setExpandedDbs(new Set());
    setSelected(null);
    setKv(null);
    setSelectedKeys(new Set());
    loadDbs();
  }, [connId, conn?.database]);

  useEffect(() => {
    if (!connId) return;
    Array.from(expandedDbs).forEach(loadKeysOf);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [typeFilter]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  const selectKey = (k: string, db: string = activeDb) => {
    setSelected(k);
    setActiveDb(db);
    setEditing(false);
    setHexView(false);
    setValueLoading(true);
    // 只取便于编辑的一段，超大 string 走分块浏览，避免一上来就拉 2MB
    getValue(connId, k, db, { maxBytes: STRING_EDIT_LIMIT })
      .then((v) => {
        setKv(v);
        setTtlInput(v.ttl === -1 ? "-1" : String(v.ttl));
      })
      .catch((e) => toastError("获取值失败", e))
      .finally(() => setValueLoading(false));
    getKeySize(connId, k, db)
      .then(setSize)
      .catch(() => setSize(null));
    getKeyDetail(connId, k, db)
      .then(setDetail)
      .catch(() => setDetail(null));
  };

  /** 大 string 分块翻页：只换值，不动选中态 */
  const loadChunk = (offset: number) => {
    if (!selected) return;
    setValueLoading(true);
    getValue(connId, selected, activeDb, { offset, maxBytes: STRING_CHUNK })
      .then(setKv)
      .catch((e) => toastError("读取分块失败", e))
      .finally(() => setValueLoading(false));
  };

  const removeKey = () => {
    if (!selected) return;
    deleteKey(connId, selected, activeDb)
      .then(() => {
        message.success("已删除");
        setKv(null);
        setSelected(null);
        reload();
      })
      .catch((e) => {
        toastError("删除失败", e);
      });
  };

  const batchDelete = () => {
    if (selectedKeys.size === 0) return;
    const targets = Array.from(selectedKeys);
    let done = 0;
    targets.forEach((k) => {
      deleteKey(connId, k, activeDb)
        .then(() => {
          done += 1;
          if (done === targets.length) {
            message.success(`已删除 ${done} 个键`);
            setSelectedKeys(new Set());
            reload();
          }
        })
        .catch((e) => toastError(e));
    });
  };

  const toggleSelect = (k: string) => {
    setSelectedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(k)) next.delete(k);
      else next.add(k);
      return next;
    });
  };

  const openMonitor = () => {
    getInfo(connId)
      .then(setInfoData)
      .catch((e) => toastError(e));
    getSlowLog(connId, 10)
      .then(setSlowlog)
      .catch(() => setSlowlog([]));
    setMonitorVisible(true);
  };

  const saveTtl = () => {
    if (!selected) return;
    expireKey(connId, selected, parseInt(ttlInput, 10), activeDb)
      .then(() => {
        message.success("TTL 已更新");
        selectKey(selected);
      })
      .catch((e) => {
        toastError("TTL 更新失败", e);
      });
  };

  const doRename = () => {
    if (!selected || !newKey.trim()) {
      message.warning("请输入新键名");
      return;
    }
    renameKey(connId, selected, newKey.trim(), activeDb)
      .then(() => {
        message.success("已重命名");
        setRenameVisible(false);
        reload();
        selectKey(newKey.trim());
      })
      .catch((e) => {
        toastError("重命名失败", e);
      });
  };

  const startEdit = () => {
    if (!kv) return;
    if (kv.type === "hash") {
      const fields = Object.entries((kv.value ?? {}) as Record<string, string>).map(
        ([field, val]) => ({ field, val })
      );
      setHashFields(fields.length > 0 ? fields : [{ field: "", val: "" }]);
      setEditing(true);
    }
  };

  const saveHash = () => {
    if (!selected || !kv) return;
    const map: Record<string, string> = {};
    hashFields.forEach((f) => {
      if (f.field) map[f.field] = f.val;
    });
    setKeyValue(connId, selected, "hash", map, activeDb)
      .then(() => {
        message.success("已保存");
        setEditing(false);
        selectKey(selected);
      })
      .catch((e) => {
        toastError("保存失败", e);
      });
  };

  // string 值：编辑器里改完直接写回 Redis（原样保存，不做二次编码）
  const saveStringValue = async (text: string) => {
    if (!selected) return;
    try {
      await setKeyValue(connId, selected, "string", text, activeDb);
      message.success("已保存");
      selectKey(selected);
    } catch (e) {
      toastError("保存失败", e);
      throw e;
    }
  };

  const runCmd = () => {
    const args = cmd.trim().split(/\s+/).filter(Boolean);
    if (args.length === 0) return;
    execRedis(connId, args, activeDb)
      .then((r) => setCmdResult(JSON.stringify(r.result, null, 2)))
      .catch((e) => {
        toastError(e);
        setCmdResult("(error) 执行失败");
      });
  };

  const openCreate = () => {
    setNkName("");
    setNkType("string");
    setNkValue("");
    setNkFields([{ field: "", val: "" }]);
    setNkTtl("");
    setCreateVisible(true);
  };

  const buildCreateValue = (): { ok: true; value: unknown } | { ok: false; msg: string } => {
    if (nkType === "string") return { ok: true, value: nkValue };
    if (nkType === "hash") {
      const map: Record<string, string> = {};
      nkFields.forEach((f) => {
        if (f.field) map[f.field] = f.val;
      });
      if (Object.keys(map).length === 0) return { ok: false, msg: "请至少填写一个字段" };
      return { ok: true, value: map };
    }
    if (nkType === "list" || nkType === "set") {
      const items = nkValue.split("\n").filter((s) => s !== "");
      if (items.length === 0) return { ok: false, msg: "每行一个元素，至少填一行" };
      return { ok: true, value: items };
    }
    if (nkType === "zset") {
      const members: ZMember[] = [];
      for (const line of nkValue.split("\n")) {
        const t = line.trim();
        if (!t) continue;
        // 支持 "member 1.5" 与 "member:1.5" 两种写法
        const m = /^(.+?)[\s:]+(-?\d+(?:\.\d+)?)$/.exec(t);
        if (!m) return { ok: false, msg: `第 ${members.length + 1} 行格式不对，应为 member score` };
        members.push({ member: m[1], score: Number(m[2]) });
      }
      if (members.length === 0) return { ok: false, msg: "每行一条 member score，至少填一行" };
      return { ok: true, value: members };
    }
    return { ok: false, msg: "该类型暂不支持新建" };
  };

  const doCreate = () => {
    const name = nkName.trim();
    if (!name) {
      message.warning("请输入键名");
      return;
    }
    const built = buildCreateValue();
    if (!built.ok) {
      message.warning(built.msg);
      return;
    }
    const ttl = Number(nkTtl);
    const submit = () => {
      setCreating(true);
      setKeyValue(connId, name, nkType, built.value, activeDb)
        .then(async () => {
          if (nkTtl.trim() !== "" && Number.isFinite(ttl)) {
            await expireKey(connId, name, ttl, activeDb);
          }
          message.success("已创建");
          setCreateVisible(false);
          setExpandedDbs((prev) => new Set(prev).add(activeDb));
          loadKeysOf(activeDb);
          selectKey(name);
        })
        .catch((e) => toastError("创建失败", e))
        .finally(() => setCreating(false));
    };
    // 同名键存在时问一句，避免手滑覆盖线上数据
    getValue(connId, name, activeDb)
      .then((exist) => {
        if (exist.type && exist.type !== "none") {
          modal.confirm({
            title: "键已存在，覆盖它？",
            content: `${name} 当前是 ${exist.type} 类型，写入后原值会被替换。`,
            okText: "覆盖",
            okButtonProps: { danger: true },
            cancelText: "取消",
            onOk: submit,
          });
        } else {
          submit();
        }
      })
      .catch(() => submit());
  };

  return (
    <div className="flex h-full flex-col">
      {/* 顶栏：连接信息 */}
      <ConnBar conn={conn} />

      {/* 键空间工具条 */}
      <div className="flex h-10 shrink-0 items-center gap-1.5 overflow-x-auto border-b border-line bg-surface-panel px-3">
        {selectedKeys.size > 0 && (
          <Button size="small" danger onClick={batchDelete}>
            删除选中 ({selectedKeys.size})
          </Button>
        )}
        <span className="text-[11px] text-content-faint">当前库</span>
        <span className="font-mono text-xs text-content-muted">DB {activeDb}</span>
        <Select
          size="small"
          value={typeFilter}
          options={TYPE_OPTIONS}
          onChange={(v) => setTypeFilter(v as string)}
          style={{ width: 110 }}
        />
        <Input
          size="small"
          value={pattern}
          onChange={(e) => setPattern(e.target.value)}
          onPressEnter={() => reload()}
          placeholder="键匹配模式，如 user:*"
          style={{ width: 200 }}
          className="font-mono"
        />
        <span className="ml-auto flex shrink-0 items-center gap-1.5">
          <Button size="small" icon={<Plus className="h-3.5 w-3.5" />} onClick={openCreate}>
            新增键
          </Button>
          <Button
            size="small"
            icon={<RefreshCw className="h-3.5 w-3.5" />}
            onClick={() => reload()}
          >
            刷新
          </Button>
          <Button size="small" onClick={openMonitor}>
            监控
          </Button>
        </span>
      </div>

      {/* 主体 */}
      <div className="flex min-h-0 flex-1">
        {/* 键空间树：库 → 键 */}
        <ResizableAside defaultWidth={288} persistKey="omni.pane.redis" className="py-1">
          <div className="px-3 py-1.5 text-2xs uppercase tracking-wider text-content-faint">
            键空间
          </div>
          {dbs.length === 0 && (
            <div className="px-3 py-2 text-xs text-content-faint">加载中…</div>
          )}
          {dbs.map((d) => {
            const dbKey = String(d.db);
            const open = expandedDbs.has(dbKey);
            const list = keysByDb[dbKey];
            const dbTree = list ? buildTree(list) : [];
            return (
              <div key={dbKey}>
                <button
                  type="button"
                  onClick={() => toggleDb(dbKey)}
                  className={`flex w-full cursor-pointer items-center gap-1.5 px-2 py-1.5 text-left text-sm transition-colors ${
                    activeDb === dbKey
                      ? "bg-primary/10 text-primary"
                      : "text-content hover:bg-surface-raised"
                  }`}
                >
                  {open ? (
                    <ChevronDown className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                  ) : (
                    <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                  )}
                  <Database className="h-3.5 w-3.5 shrink-0" />
                  <span className="truncate font-mono">DB {d.db}</span>
                  <span
                    className={`ml-auto shrink-0 font-mono text-2xs ${
                      d.keys > 0 ? "text-content-muted" : "text-content-faint"
                    }`}
                    title={`DB ${d.db} 共有 ${d.keys} 个键`}
                  >
                    {loadingKeys.has(dbKey) ? "…" : `${d.keys} 键`}
                  </span>
                </button>
                {open && (
                  <div className="pb-1">
                    {list === undefined ? (
                      <div className="px-3 py-1 text-xs text-content-faint">加载中…</div>
                    ) : list.length === 0 ? (
                      <div className="py-1 pl-8 pr-2 text-xs text-content-faint">无匹配键</div>
                    ) : (
                      dbTree.map((n) => (
                        <KeyTreeNode
                          key={`${dbKey}:${n.fullKey}`}
                          node={n}
                          depth={1}
                          selected={activeDb === dbKey ? selected : null}
                          onSelect={(k) => selectKey(k, dbKey)}
                          selectedKeys={activeDb === dbKey ? selectedKeys : undefined}
                          onToggleSelect={toggleSelect}
                        />
                      ))
                    )}
                    {list && list.length >= 500 && (
                      <div className="py-1 pl-8 pr-2 text-2xs text-content-faint">
                        仅显示前 500 个键，可用模式缩小范围
                      </div>
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </ResizableAside>

        {/* 值视图 */}
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden p-4">
            {valueLoading && (
              <div className="absolute inset-0 z-20 flex items-center justify-center gap-2 bg-surface/60 backdrop-blur-[1px]">
                <Loader2 className="h-5 w-5 animate-spin text-primary-light" />
                <span className="text-xs text-content-muted">正在加载值…</span>
              </div>
            )}
            {kv ? (
              <div className="flex min-h-0 flex-1 flex-col">
                {/* 键名可能极长（如 Authorization:login:last-active:<jwt>），一律单行省略，悬停看全名 */}
                <div className="mb-3 flex items-center gap-2">
                  <span
                    className="min-w-0 flex-1 truncate font-mono text-base font-medium text-content"
                    title={kv.key}
                  >
                    {kv.key}
                  </span>
                  <span className="flex shrink-0 items-center gap-2">
                  <Tag color="blue">{kv.type}</Tag>
                  {size !== null && (
                    <span className="text-xs text-content-faint">
                      {size} {kv.type === "string" ? "字节" : "项"}
                    </span>
                  )}
                  {detail && (
                    <span className="text-xs text-content-faint">
                      {detail.encoding} · {formatMemory(detail.memory)}
                    </span>
                  )}
                  {(kv.type === "string" || kv.type === "none") && (
                    <button
                      type="button"
                      onClick={() => setHexView(!hexView)}
                      className={`cursor-pointer rounded-md px-2 py-1 text-xs transition-colors ${
                        hexView
                          ? "bg-primary/15 text-primary"
                          : "text-content-muted hover:bg-surface-raised hover:text-content"
                      }`}
                    >
                      HEX
                    </button>
                  )}
                  {kv.type === "hash" && (
                    <button
                      type="button"
                      onClick={startEdit}
                      className="flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-xs text-content-muted transition-colors hover:bg-surface-raised hover:text-content"
                    >
                      <Pencil className="h-3.5 w-3.5" /> 编辑
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => {
                      setNewKey(kv.key);
                      setRenameVisible(true);
                    }}
                    className="flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-xs text-content-muted transition-colors hover:bg-surface-raised hover:text-content"
                  >
                    重命名
                  </button>
                  <button
                    type="button"
                    onClick={removeKey}
                    className="flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-xs text-content-muted transition-colors hover:bg-danger/10 hover:text-danger"
                  >
                    <Trash2 className="h-3.5 w-3.5" /> 删除
                  </button>
                  </span>
                </div>

                {/* TTL */}
                <div className="mb-3 flex items-center gap-2">
                  <span className="text-xs text-content-muted">TTL:</span>
                  <Input
                    value={ttlInput}
                    onChange={(e) => setTtlInput(e.target.value)}
                    style={{ width: 100 }}
                  />
                  <Button size="small" variant="outlined" onClick={saveTtl}>
                    应用
                  </Button>
                  {[
                    { label: "永久", v: -1 },
                    { label: "1h", v: 3600 },
                    { label: "1d", v: 86400 },
                    { label: "1w", v: 604800 },
                  ].map((q) => (
                    <Button
                      key={q.label}
                      size="small"
                      type="text"
                      onClick={() => {
                        setTtlInput(String(q.v));
                        expireKey(connId, selected!, q.v, activeDb).then(() => selectKey(selected!));
                      }}
                    >
                      {q.label}
                    </Button>
                  ))}
                </div>

                {editing && kv.type === "hash" ? (
                  <div className="min-h-0 flex-1 overflow-auto">
                    <HashForm
                      fields={hashFields}
                      onChange={setHashFields}
                      onSave={saveHash}
                      onCancel={() => setEditing(false)}
                    />
                  </div>
                ) : kv.type === "string" || kv.type === "none" ? (
                  <StringValueEditor
                    key={`${activeDb}:${kv.key}`}
                    kv={kv}
                    db={activeDb}
                    hexView={hexView}
                    onSave={saveStringValue}
                    onChunk={loadChunk}
                  />
                ) : (
                  <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
                    <CollectionView
                      kv={kv}
                      connId={connId}
                      db={activeDb}
                      onRefresh={() => selectKey(kv.key)}
                    />
                  </div>
                )}
              </div>
            ) : (
              <div className="flex flex-1 items-center justify-center text-sm text-content-faint">
                从左侧选择键查看值
              </div>
            )}
          </div>

          {/* 命令执行 */}
          <div className="flex items-center gap-2 border-t border-line px-4 py-2">
            <Terminal className="h-4 w-4 text-primary-light" />
            <Input
              value={cmd}
              onChange={(e) => setCmd(e.target.value)}
              onPressEnter={runCmd}
              placeholder="输入命令，如 GET key / DEL key"
              style={{ fontFamily: "JetBrains Mono, monospace" }}
            />
            <Button type="primary" onClick={runCmd}>执行</Button>
          </div>
          {cmdResult && (
            <pre className="max-h-40 overflow-auto border-t border-line bg-surface p-3 font-mono text-xs text-content">
              {cmdResult}
            </pre>
          )}

          <Modal
            open={renameVisible}
            title="重命名键"
            onCancel={() => setRenameVisible(false)}
            footer={
              <div className="flex justify-end gap-2">
                <Button onClick={() => setRenameVisible(false)}>取消</Button>
                <Button type="primary" onClick={doRename}>确定</Button>
              </div>
            }
          >
            <div className="space-y-2">
              <label className="block text-sm text-content-secondary">新键名</label>
              <Input
                value={newKey}
                onChange={(e) => setNewKey(e.target.value)}
                placeholder="输入新的键名"
              />
            </div>
          </Modal>

          <Modal
            open={createVisible}
            title={`新增键（DB ${activeDb}）`}
            onCancel={() => setCreateVisible(false)}
            width={620}
            footer={
              <div className="flex justify-end gap-2">
                <Button onClick={() => setCreateVisible(false)}>取消</Button>
                <Button type="primary" loading={creating} onClick={doCreate}>
                  创建
                </Button>
              </div>
            }
          >
            <div className="space-y-3">
              <div className="flex items-center gap-2">
                <span className="w-16 shrink-0 text-right text-sm text-content-secondary">键名</span>
                <Input
                  value={nkName}
                  onChange={(e) => setNkName(e.target.value)}
                  placeholder="如 user:1001:profile"
                  className="font-mono"
                  autoFocus
                />
              </div>
              <div className="flex items-center gap-2">
                <span className="w-16 shrink-0 text-right text-sm text-content-secondary">类型</span>
                <Select
                  value={nkType}
                  options={CREATE_TYPES}
                  onChange={(v) => setNkType(v as string)}
                  style={{ width: 140 }}
                />
                <span className="ml-2 text-sm text-content-secondary">TTL(秒)</span>
                <Input
                  value={nkTtl}
                  onChange={(e) => setNkTtl(e.target.value)}
                  placeholder="留空为永久"
                  style={{ width: 120 }}
                />
              </div>
              <div className="flex items-start gap-2">
                <span className="w-16 shrink-0 pt-2 text-right text-sm text-content-secondary">值</span>
                <div className="min-w-0 flex-1">
                  {nkType === "hash" ? (
                    <div className="max-h-56 space-y-2 overflow-auto">
                      {nkFields.map((f, i) => (
                        <div key={i} className="flex items-center gap-2">
                          <Input
                            value={f.field}
                            onChange={(e) =>
                              setNkFields((prev) =>
                                prev.map((x, idx) => (idx === i ? { ...x, field: e.target.value } : x))
                              )
                            }
                            placeholder="字段名"
                            style={{ width: 200 }}
                          />
                          <Input
                            value={f.val}
                            onChange={(e) =>
                              setNkFields((prev) =>
                                prev.map((x, idx) => (idx === i ? { ...x, val: e.target.value } : x))
                              )
                            }
                            placeholder="值"
                          />
                          <Button
                            size="small"
                            type="text"
                            icon={<Trash2 className="h-4 w-4" />}
                            onClick={() => setNkFields((prev) => prev.filter((_, idx) => idx !== i))}
                          />
                        </div>
                      ))}
                      <Button
                        size="small"
                        variant="outlined"
                        icon={<Plus className="h-3.5 w-3.5" />}
                        onClick={() => setNkFields((prev) => [...prev, { field: "", val: "" }])}
                      >
                        添加字段
                      </Button>
                    </div>
                  ) : (
                    <Input.TextArea
                      value={nkValue}
                      onChange={(e) => setNkValue(e.target.value)}
                      rows={8}
                      className="font-mono"
                      placeholder={
                        nkType === "string"
                          ? "字符串内容，JSON 可直接粘贴"
                          : nkType === "list" || nkType === "set"
                            ? "每行一个元素"
                            : "每行一条：member score"
                      }
                    />
                  )}
                </div>
              </div>
            </div>
          </Modal>

          <Modal
            open={monitorVisible}
            title="Redis 服务器监控"
            onCancel={() => setMonitorVisible(false)}
            footer={null}
            width={640}
          >
            <div className="grid grid-cols-3 gap-3">
              <Metric label="版本" value={infoData.redis_version} />
              <Metric label="客户端连接" value={infoData.connected_clients} />
              <Metric label="已用内存" value={infoData.used_memory_human} />
              <Metric label="峰值内存" value={infoData.used_memory_peak_human} />
              <Metric label="命中率" value={calcHitRate(infoData)} />
              <Metric label="运行时长(秒)" value={infoData.uptime_in_seconds} />
              <Metric label="累计连接" value={infoData.total_connections_received} />
              <Metric label="命令执行数" value={infoData.total_commands_processed} />
            </div>
            <div className="mt-4">
              <div className="mb-2 text-sm text-content-secondary">慢查询日志（最近 10 条）</div>
              {slowlog.length === 0 ? (
                <div className="text-sm text-content-faint">无慢查询记录</div>
              ) : (
                <div className="max-h-48 space-y-1 overflow-auto">
                  {slowlog.map((s) => (
                    <div
                      key={s.id}
                      className="flex items-center gap-2 rounded bg-surface px-2 py-1 font-mono text-xs text-content"
                    >
                      <span className="shrink-0 text-warning">{s.duration}μs</span>
                      <span className="truncate">{s.args.join(" ")}</span>
                      <span className="ml-auto shrink-0 text-content-faint">
                        {new Date(s.time * 1000).toLocaleTimeString()}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </Modal>
        </div>
      </div>
    </div>
  );
}

function KeyTreeNode({
  node,
  selected,
  onSelect,
  depth = 0,
  selectedKeys,
  onToggleSelect,
}: {
  node: KeyNode;
  selected: string | null;
  onSelect: (k: string) => void;
  depth?: number;
  selectedKeys?: Set<string>;
  onToggleSelect?: (k: string) => void;
}) {
  const [open, setOpen] = useState(true);
  const hasChildren = node.children.length > 0;

  return (
    <div>
      <div
        className={`flex w-full items-center gap-1.5 py-1 pr-2 font-mono text-sm transition-colors ${
          selected === node.fullKey ? "bg-primary/15 text-primary" : "text-content hover:bg-surface-raised"
        }`}
        style={{ paddingLeft: depth * 14 + 8 }}
      >
        {node.isLeaf && (
          <input
            type="checkbox"
            checked={selectedKeys?.has(node.fullKey) ?? false}
            onChange={() => onToggleSelect?.(node.fullKey)}
            onClick={(e) => e.stopPropagation()}
            className="shrink-0 cursor-pointer accent-primary"
          />
        )}
        <button
          type="button"
          onClick={() => {
            if (node.isLeaf) onSelect(node.fullKey);
            else setOpen(!open);
          }}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left"
          title={node.fullKey}
        >
          {hasChildren ? (
            open ? (
              <ChevronDown className="h-3.5 w-3.5 shrink-0 text-content-muted" />
            ) : (
              <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-muted" />
            )
          ) : (
            <KeyRound className="h-3.5 w-3.5 shrink-0 text-content-muted" />
          )}
          <span className="truncate">{node.name}</span>
          {!node.isLeaf && hasChildren && (
            <span className="ml-auto text-xs text-content-faint">{node.children.length}</span>
          )}
        </button>
      </div>
      {hasChildren &&
        open &&
        node.children.map((c) => (
          <KeyTreeNode
            key={c.fullKey}
            node={c}
            selected={selected}
            onSelect={onSelect}
            depth={depth + 1}
            selectedKeys={selectedKeys}
            onToggleSelect={onToggleSelect}
          />
        ))}
    </div>
  );
}

/** 尝试把字符串解析成 JSON 并美化；不是合法 JSON 时返回 null。 */
function prettyJson(raw: string): string | null {
  if (!raw.trim()) return null;
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return null;
  }
}

/**
 * string 值编辑器。
 * - 体量正常且是合法 JSON：按格式化后的 JSON 打开，可编辑，Ctrl/Cmd+S 保存；
 * - 普通字符串按纯文本编辑；
 * - 超过 STRING_EDIT_LIMIT：只读 + 64 KB 分块浏览，避免一次性把几十 MB 塞进 DOM。
 */
function StringValueEditor({
  kv,
  db,
  hexView,
  onSave,
  onChunk,
}: {
  kv: KeyValue;
  db: string;
  hexView: boolean;
  onSave: (text: string) => Promise<void>;
  onChunk: (offset: number) => void;
}) {
  const { message } = App.useApp();
  const raw = String(kv.value ?? "");
  const size = kv.size || raw.length;
  const offset = kv.offset ?? 0;
  const chunkBytes = useMemo(() => new TextEncoder().encode(raw).length, [raw]);
  const big = size > STRING_EDIT_LIMIT;

  const editable = !big && !hexView;
  const pretty = useMemo(() => (editable ? prettyJson(raw) : null), [raw, editable]);
  const language = pretty ? "json" : "plaintext";

  const [text, setText] = useState(pretty ?? raw);
  const [dirty, setDirty] = useState(false);
  const [err, setErr] = useState("");
  const [saving, setSaving] = useState(false);
  const saveRef = useRef<() => void>(() => {});

  useEffect(() => {
    setText(pretty ?? raw);
    setDirty(false);
    setErr("");
    // 分块翻页时 raw 变化也要重置编辑态，key 里带 offset
  }, [kv.key, offset, pretty, raw]);

  const doSave = useCallback(
    async (next: string, lang: string) => {
      if (lang === "json") {
        try {
          JSON.parse(next);
        } catch (e) {
          const msg = `JSON 语法错误：${(e as Error).message}`;
          setErr(msg);
          message.error(msg);
          return;
        }
      }
      setErr("");
      setSaving(true);
      try {
        await onSave(next);
        setDirty(false);
      } catch {
        /* toast 已在调用方给出 */
      } finally {
        setSaving(false);
      }
    },
    [message, onSave]
  );

  saveRef.current = () => {
    if (!editable || saving) return;
    void doSave(text, language);
  };

  // 编辑器失焦时也能用 Ctrl+S；编辑器内有 Monaco 自己的 Ctrl+S 绑定，避免重复保存
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
        const t = e.target as HTMLElement | null;
        if (t?.closest?.(".monaco-editor")) return;
        e.preventDefault();
        saveRef.current();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const formatJson = () => {
    const formatted = prettyJson(text);
    if (formatted === null) {
      message.error("当前内容不是合法 JSON");
      return;
    }
    setText(formatted);
    setDirty(true);
  };

  // Tab 缩进交给 Monaco 自己处理，textarea 时代的 onKeyDown 不再需要

  const atEnd = offset + chunkBytes >= size;
  const chunkNo = Math.floor(offset / STRING_CHUNK) + 1;
  const chunkTotal = Math.max(1, Math.ceil(size / STRING_CHUNK));

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2">
      {/* 工具条放在内容上方，底部不再单独占一行 */}
      <div className="flex flex-wrap items-center gap-2">
        {editable ? (
          <>
            <Button
              size="small"
              type="primary"
              icon={<Save className="h-3.5 w-3.5" />}
              loading={saving}
              onClick={() => saveRef.current()}
            >
              保存
            </Button>
            <span className="text-2xs text-content-faint">Ctrl+S</span>
            {language === "json" && (
              <Button size="small" icon={<Wand2 className="h-3.5 w-3.5" />} onClick={formatJson}>
                格式化
              </Button>
            )}
          </>
        ) : big ? (
          <>
            <Button size="small" type="text" disabled={offset <= 0} onClick={() => onChunk(0)}>
              首块
            </Button>
            <Button
              size="small"
              type="text"
              disabled={offset <= 0}
              onClick={() => onChunk(Math.max(0, offset - STRING_CHUNK))}
            >
              上一块
            </Button>
            <Button size="small" type="text" disabled={atEnd} onClick={() => onChunk(offset + STRING_CHUNK)}>
              下一块
            </Button>
            <span className="font-mono text-2xs text-content-faint">
              第 {chunkNo}/{chunkTotal} 块 · {offset} – {offset + chunkBytes} 字节
            </span>
          </>
        ) : null}
        <span className="text-2xs text-content-faint">
          {language === "json" ? "JSON" : "纯文本"} · {formatBytes(size)}
        </span>
        <span className="ml-auto text-2xs">
          {err ? (
            <span className="text-danger">{err}</span>
          ) : big ? (
            <span className="text-content-faint">分块只读</span>
          ) : dirty ? (
            <span className="text-warning">未保存</span>
          ) : (
            <span className="text-content-faint">已同步</span>
          )}
        </span>
      </div>

      {big && (
        <div className="rounded-md border border-warning/40 bg-warning/10 px-3 py-2 text-xs text-warning">
          值较大（{formatBytes(size)}），已切换为只读并按 {formatBytes(STRING_CHUNK)} 分块浏览，
          避免整体渲染把界面卡死；需要全文请用命令行（GET key）或继续翻看下一块。
        </div>
      )}

      {big || hexView ? (
        <CodeEditor
          path={`redis://db${db}/${kv.key}/${hexView ? "hex" : `chunk-${offset}`}`}
          language="plaintext"
          readOnly
          wordWrap={!hexView}
          value={hexView ? toHex(raw.slice(0, PREVIEW_LIMIT)) : raw}
        />
      ) : (
        <CodeEditor
          path={`redis://db${db}/${kv.key}`}
          language={language}
          value={text}
          onChange={(v) => {
            setText(v);
            setDirty(true);
            if (err) setErr("");
          }}
          onSave={() => saveRef.current()}
        />
      )}
    </div>
  );
}

/** hash / list / set / zset / stream 的值视图：分页 + 值搜索 + 底部内联编辑。 */
function CollectionView({
  kv,
  connId,
  db,
  onRefresh,
}: {
  kv: KeyValue;
  connId: string;
  db: string;
  onRefresh: () => void;
}) {
  const { message } = App.useApp();
  // list/zset/stream 有真实下标，可以正反翻页；hash/set 无序，只能用会话令牌往后翻
  const cursorMode = kv.type === "hash" || kv.type === "set";

  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);
  const [rows, setRows] = useState<Row[]>(() => buildRows(kv, 0));
  const [total, setTotal] = useState(kv.size ?? 0);
  const [hasMore, setHasMore] = useState(Boolean(kv.hasMore));
  const [nextToken, setNextToken] = useState(kv.token ?? "");
  const [seen, setSeen] = useState(buildRows(kv, 0).length);
  const [loading, setLoading] = useState(false);
  const [panel, setPanel] = useState<Row | null>(null);
  const [quick, setQuick] = useState<{ row: Row; text: string } | null>(null);
  const [keyword, setKeyword] = useState("");
  const [searching, setSearching] = useState(false);
  const [hits, setHits] = useState<SearchHit[] | null>(null);
  const [searchMeta, setSearchMeta] = useState<{
    scanned: number;
    truncated: boolean;
    ms: number;
  } | null>(null);

  // 父组件给的 kv 就是第 0 页，换键/换库时按它的内容重置本地分页状态
  useEffect(() => {
    const first = buildRows(kv, 0);
    setPage(0);
    setPageSize(DEFAULT_PAGE_SIZE);
    setRows(first);
    setTotal(kv.size ?? 0);
    setHasMore(Boolean(kv.hasMore));
    setNextToken(kv.token ?? "");
    setSeen(first.length);
    setPanel(null);
    setQuick(null);
    setKeyword("");
    setHits(null);
    setSearchMeta(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [kv.key, kv.type, db]);

  const applyPage = (nv: KeyValue, base: number, append: boolean) => {
    const next = buildRows(nv, base);
    setRows((prev) => (append ? [...prev, ...next] : next));
    setTotal(nv.size ?? 0);
    setHasMore(Boolean(nv.hasMore));
    setNextToken(nv.token ?? "");
    setSeen(base + next.length);
    return next;
  };

  /**
   * 拉一页：p 为页码，base 为本页之前的累计条数，append 用于 hash/set 累加。
   * cur 是 hash/set 上一页签发的会话令牌；list/zset 按下标取，传空。
   */
  const fetchPage = async (
    p: number,
    size: number,
    cur: string,
    base: number,
    append = false
  ) => {
    setLoading(true);
    try {
      const nv = await getValue(connId, kv.key, db, {
        page: p,
        pageSize: size,
        ...(cur ? { token: cur } : {}),
      });
      applyPage(nv, base, append);
      setPage(p);
      setPageSize(size);
      return true;
    } catch (e) {
      toastError("加载这一页失败", e);
      return false;
    } finally {
      setLoading(false);
    }
  };

  // hash/set 没法回翻，保存后从第 0 页重新加载；list/zset 只刷新当前页
  const reloadCurrent = () =>
    cursorMode ? fetchPage(0, pageSize, "", 0) : fetchPage(page, pageSize, "", page * pageSize);

  const goPage = (target: number) => {
    const base = target * pageSize;
    void fetchPage(target, pageSize, "", base);
  };

  const changePageSize = (size: number) => {
    void fetchPage(0, size, "", 0);
    setHits(null);
    setSearchMeta(null);
  };

  const loadMore = () => {
    void fetchPage(page + 1, pageSize, nextToken, seen, true);
  };

  const doSearch = async () => {
    const kw = keyword.trim();
    if (!kw) {
      setHits(null);
      setSearchMeta(null);
      return;
    }
    setSearching(true);
    try {
      const res = await searchValue(connId, kv.key, kw, db, { limit: 200, maxScan: 5000 });
      setHits(res.hits);
      setSearchMeta({ scanned: res.scanned, truncated: res.truncated, ms: res.elapsedMs });
    } catch (e) {
      toastError("值搜索失败", e);
    } finally {
      setSearching(false);
    }
  };

  const clearSearch = () => {
    setKeyword("");
    setHits(null);
    setSearchMeta(null);
  };

  const elementPayload = (row: Row, value: string, score?: string) => ({
    key: kv.key,
    type: kv.type,
    index: kv.type === "list" ? row.index - 1 : undefined,
    field: kv.type === "hash" ? row.left : undefined,
    member: kv.type === "set" || kv.type === "zset" ? row.raw : undefined,
    value,
    score: kv.type === "zset" ? Number(score || row.score || 0) : undefined,
  });

  const saveQuick = async () => {
    if (!quick) return;
    try {
      await setElement(connId, elementPayload(quick.row, quick.text), db);
      message.success("已保存");
      setQuick(null);
      void reloadCurrent();
      onRefresh();
    } catch (e) {
      toastError("保存失败", e);
    }
  };

  const canQuickEdit = (r: Row) => r.raw.length <= QUICK_EDIT_MAX && !r.raw.includes("\n");
  const hasScore = kv.type === "zset";
  const hasField = kv.type === "hash";

  const displayRows: Row[] = hits
    ? hits.map((h) => ({
        index: h.index,
        left: h.field ?? h.member ?? "",
        right: clip(h.value),
        raw: h.value,
        score: h.score === undefined ? undefined : String(h.score),
      }))
    : rows;

  const pageStart = page * pageSize + 1;
  const pageEnd = page * pageSize + rows.length;

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2">
      {/* 工具条：搜索 + 每页条数 + 翻页 */}
      <div className="flex flex-wrap items-center gap-2">
        <Input
          size="small"
          allowClear
          style={{ width: 240 }}
          prefix={<Search className="h-3.5 w-3.5 text-content-faint" />}
          placeholder="在值里搜索（子串，不分大小写）"
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          onPressEnter={() => void doSearch()}
        />
        <Button size="small" onClick={() => void doSearch()} loading={searching}>
          搜索
        </Button>
        {hits && (
          <Button size="small" type="text" onClick={clearSearch}>
            退出搜索
          </Button>
        )}
        <span className="ml-auto flex items-center gap-1 text-2xs text-content-faint">
          每页
          <Select
            size="small"
            value={pageSize}
            style={{ width: 68 }}
            options={PAGE_SIZES.map((n) => ({ label: String(n), value: n }))}
            onChange={changePageSize}
          />
          条
        </span>
        {!cursorMode && (
          <span className="flex items-center gap-1">
            <Button
              size="small"
              type="text"
              title="上一页"
              disabled={page === 0 || loading}
              icon={<ChevronLeft className="h-3.5 w-3.5" />}
              onClick={() => goPage(page - 1)}
            />
            <span className="text-2xs text-content-muted">
              {rows.length === 0 ? "0" : `${pageStart}–${pageEnd}`} / 共 {total}
            </span>
            <Button
              size="small"
              type="text"
              title="下一页"
              disabled={!hasMore || loading}
              onClick={() => goPage(page + 1)}
            >
              <ChevronRight className="h-3.5 w-3.5" />
            </Button>
          </span>
        )}
        {cursorMode && (
          <span className="flex items-center gap-2">
            <span className="text-2xs text-content-muted">
              已加载 {seen} / 共 {total}
            </span>
            <Button size="small" type="text" disabled={!hasMore || loading} onClick={loadMore}>
              加载更多
            </Button>
          </span>
        )}
        {loading && <Loader2 className="h-3.5 w-3.5 animate-spin text-primary-light" />}
      </div>

      {searchMeta && (
        <div className="text-2xs text-content-faint">
          命中 {hits?.length ?? 0} 条，扫描 {searchMeta.scanned} 条，耗时 {searchMeta.ms} ms
          {searchMeta.truncated && "（已达扫描预算，结果可能不全，缩小范围或改用命令行）"}
        </div>
      )}

      {displayRows.length === 0 ? (
        <div className="rounded-lg border border-line px-3 py-6 text-center text-xs text-content-faint">
          {hits ? "没有命中的值" : "空集合"}
        </div>
      ) : (
        <div className="min-h-0 flex-1 overflow-auto rounded-lg border border-line">
          {displayRows.map((r, i) => {
            const active = panel && panel.index === r.index && panel.left === r.left;
            return (
              <div
                key={`${r.index}-${r.left}-${i}`}
                className={`flex w-full items-start gap-3 border-b border-line-subtle px-3 py-1.5 text-left transition-colors last:border-b-0 ${
                  active ? "bg-primary/10" : "hover:bg-surface-raised"
                }`}
              >
                <button
                  type="button"
                  onClick={() => {
                    setPanel(r);
                    setQuick(null);
                  }}
                  onDoubleClick={() => {
                    if (!canQuickEdit(r)) return;
                    setQuick({ row: r, text: r.raw });
                  }}
                  title={
                    canQuickEdit(r)
                      ? "单击在下方编辑，双击行内改"
                      : "点击在下方编辑这一条"
                  }
                  className="flex min-w-0 flex-1 cursor-pointer items-start gap-3 text-left"
                >
                  <span className="w-10 shrink-0 text-right font-mono text-2xs leading-5 text-content-faint">
                    {r.index}
                  </span>
                  {hasScore && (
                    <span className="w-20 shrink-0 truncate text-right font-mono text-xs text-primary-light">
                      {r.score}
                    </span>
                  )}
                  {hasField && (
                    <span
                      className="w-1/4 shrink-0 truncate font-mono text-xs text-content-muted"
                      title={r.left}
                    >
                      {r.left}
                    </span>
                  )}
                  {quick && quick.row.index === r.index && quick.row.left === r.left ? (
                    <span className="min-w-0 flex-1">
                      <Input
                        size="small"
                        autoFocus
                        value={quick.text}
                        onChange={(e) => setQuick({ ...quick, text: e.target.value })}
                        onPressEnter={() => void saveQuick()}
                        onKeyDown={(e) => {
                          if (e.key === "Escape") setQuick(null);
                        }}
                        onClick={(e) => e.stopPropagation()}
                      />
                    </span>
                  ) : (
                    <span
                      className="min-w-0 flex-1 truncate font-mono text-xs leading-5 text-content"
                      title={r.right}
                    >
                      {r.right}
                    </span>
                  )}
                </button>
              </div>
            );
          })}
        </div>
      )}

      {panel && (
        <ElementPanel
          key={`${kv.key}:${panel.index}:${panel.left}`}
          kv={kv}
          connId={connId}
          db={db}
          row={panel}
          onCancel={() => setPanel(null)}
          onSaved={() => {
            setPanel(null);
            void reloadCurrent();
            onRefresh();
          }}
        />
      )}
    </div>
  );
}

/** 集合单条编辑：底部内联面板，不弹窗、不遮挡列表。 */
function ElementPanel({
  kv,
  connId,
  db,
  row,
  onCancel,
  onSaved,
}: {
  kv: KeyValue;
  connId: string;
  db: string;
  row: Row;
  onCancel: () => void;
  onSaved: () => void;
}) {
  const { message } = App.useApp();
  const [text, setText] = useState(row.raw);
  const [score, setScore] = useState(row.score ?? "");
  const [saving, setSaving] = useState(false);

  const title =
    kv.type === "hash"
      ? `字段 ${row.left}`
      : kv.type === "zset"
        ? `第 ${row.index} 个成员`
        : `第 ${row.index} 项`;

  const doSave = async () => {
    setSaving(true);
    try {
      await setElement(
        connId,
        {
          key: kv.key,
          type: kv.type,
          index: kv.type === "list" ? row.index - 1 : undefined,
          field: kv.type === "hash" ? row.left : undefined,
          member: kv.type === "set" || kv.type === "zset" ? row.raw : undefined,
          value: text,
          score: kv.type === "zset" ? Number(score) : undefined,
        },
        db
      );
      message.success("已保存这一条");
      onSaved();
    } catch (e) {
      toastError("保存失败", e);
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="flex shrink-0 flex-col gap-2 rounded-lg border border-line bg-surface-raised/40 p-3">
      <div className="flex items-center gap-2">
        <span className="shrink-0 text-xs font-medium text-content">编辑 {title}</span>
        {kv.type === "zset" && (
          <>
            <span className="ml-2 shrink-0 text-2xs text-content-faint">score</span>
            <Input
              size="small"
              value={score}
              onChange={(e) => setScore(e.target.value)}
              style={{ width: 120 }}
            />
          </>
        )}
        <span className="ml-auto flex shrink-0 items-center gap-2">
          <span className="text-2xs text-content-faint">Ctrl+S 保存</span>
          <Button size="small" onClick={onCancel}>
            取消
          </Button>
          <Button size="small" type="primary" loading={saving} onClick={() => void doSave()}>
            保存
          </Button>
        </span>
      </div>
      <div className="flex h-[220px] flex-col">
        <CodeEditor
          path={`redis://db${db}/${kv.key}/elem-${row.index}`}
          language={prettyJson(text) ? "json" : "plaintext"}
          value={prettyJson(text) ?? text}
          onChange={setText}
          onSave={() => void doSave()}
        />
      </div>
    </div>
  );
}

function clip(s: string, max = 2000): string {
  return s.length > max ? `${s.slice(0, max)}…` : s;
}

/** 集合里的一行：序号 + （hash 字段名 / zset score）+ 值。raw 是未截断的原值，编辑用。 */
type Row = { index: number; left: string; right: string; raw: string; score?: string };

/** base 是本页之前已加载的条数：list 的绝对下标、hash/set 的累计序号都靠它算。 */
function buildRows(kv: KeyValue, base = 0): Row[] {
  const v = kv.value;
  if (kv.type === "hash" && v && typeof v === "object") {
    return Object.entries(v as Record<string, unknown>).map(([k, val], i) => ({
      index: base + i + 1,
      left: k,
      right: clip(String(val)),
      raw: String(val),
    }));
  }
  if (Array.isArray(v)) {
    if (kv.type === "zset") {
      return v.map((m, i) => ({
        index: base + i + 1,
        left: String((m as ZMember).member ?? ""),
        right: clip(String((m as ZMember).member ?? "")),
        raw: String((m as ZMember).member ?? ""),
        score: String((m as ZMember).score ?? ""),
      }));
    }
    if (kv.type === "stream") {
      return v.map((m, i) => {
        const e = m as { id?: string; values?: unknown };
        const raw = JSON.stringify(e.values ?? null);
        return { index: base + i + 1, left: String(e.id ?? ""), right: clip(raw), raw };
      });
    }
    return v.map((item, i) => ({
      index: base + i + 1,
      left: "",
      right: clip(String(item)),
      raw: String(item),
    }));
  }
  if (v === null || v === undefined) return [];
  const raw = typeof v === "string" ? v : JSON.stringify(v, null, 2);
  return [{ index: base + 1, left: "", right: clip(raw), raw }];
}

function toHex(s: string): string {
  const bytes = new TextEncoder().encode(s);
  let hex = "";
  for (let i = 0; i < bytes.length; i++) {
    hex += bytes[i].toString(16).padStart(2, "0");
    if ((i + 1) % 16 === 0) hex += "\n";
    else if ((i + 1) % 2 === 0) hex += " ";
  }
  return hex || "(空)";
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(2)} MB`;
}

function formatMemory(bytes: number): string {
  if (bytes < 1024) return `${bytes}B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)}KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)}MB`;
}

function Metric({ label, value }: { label: string; value?: string }) {
  return (
    <div className="rounded-lg border border-line bg-surface p-3">
      <div className="text-xs text-content-muted">{label}</div>
      <div className="mt-1 font-mono text-base text-content">{value ?? "—"}</div>
    </div>
  );
}

function calcHitRate(info: Record<string, string>): string {
  const hits = Number(info.keyspace_hits ?? 0);
  const misses = Number(info.keyspace_misses ?? 0);
  const total = hits + misses;
  if (total === 0) return "0%";
  return `${((hits / total) * 100).toFixed(1)}%`;
}

function HashForm({
  fields,
  onChange,
  onSave,
  onCancel,
}: {
  fields: { field: string; val: string }[];
  onChange: (fields: { field: string; val: string }[]) => void;
  onSave: () => void;
  onCancel: () => void;
}) {
  const update = (i: number, key: "field" | "val", value: string) => {
    onChange(fields.map((f, idx) => (idx === i ? { ...f, [key]: value } : f)));
  };

  return (
    <div className="flex flex-col gap-2">
      <div className="max-h-64 space-y-2 overflow-auto">
        {fields.map((f, i) => (
          <div key={i} className="flex items-center gap-2">
            <Input
              value={f.field}
              onChange={(e) => update(i, "field", e.target.value)}
              placeholder="字段名"
              style={{ width: 200 }}
            />
            <Input
              value={f.val}
              onChange={(e) => update(i, "val", e.target.value)}
              placeholder="值"
            />
            <Button
              size="small"
              type="text"
              icon={<Trash2 className="h-4 w-4" />}
              onClick={() => onChange(fields.filter((_, idx) => idx !== i))}
            />
          </div>
        ))}
      </div>
      <Button
        size="small"
        variant="outlined"
        icon={<Plus className="h-3.5 w-3.5" />}
        onClick={() => onChange([...fields, { field: "", val: "" }])}
      >
        添加字段
      </Button>
      <div className="flex gap-2">
        <Button size="small" type="primary" onClick={onSave}>
          保存
        </Button>
        <Button size="small" variant="outlined" onClick={onCancel}>
          取消
        </Button>
      </div>
    </div>
  );
}