import { toastError } from "../../lib/toast";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import {
  RefreshCw,
  Terminal,
  KeyRound,
  Trash2,
  Pencil,
  PenLine,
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
  renameHashField,
  setElement,
  getElementValue,
  searchValue,
  getKeyDetail,
  getInfo,
  getSlowLog,
  clearCache,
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
  // 带子节点的（层级前缀）排前面，叶子键排后面，一眼能看出哪些是命名空间
  nodes.sort((a, b) => {
    const ac = a.children.length > 0 ? 0 : 1;
    const bc = b.children.length > 0 ? 0 : 1;
    return ac !== bc ? ac - bc : a.name.localeCompare(b.name);
  });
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
/** 单条编辑面板宽度记忆键。 */
const PANEL_WIDTH_KEY = "omni-console.redis.panelWidth";
/** 单条编辑面板宽度：默认给足（大 JSON 一屏能看更多行），仍可拖拽微调。 */
const PANEL_WIDTH_DEFAULT = 720;
const PANEL_WIDTH_MIN = 420;
const PANEL_WIDTH_MAX = 1400;
/** 列表至少要留这么宽，否则面板一拉宽列表就没了 */
const LIST_MIN_WIDTH = 260;
/** 格式化上限：输入 4 MB、输出 8 MB。JSON.parse 2 MB 只要 ~20 ms，卡的是 Monaco 渲染超大文档。 */
const MAX_FORMAT_INPUT = 4 << 20;
const MAX_FORMAT_OUTPUT = 8 << 20;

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

  // 刷新：先让引擎把该连接的快照/分页会话全丢掉，再重拉库、键和当前值，
  // 这样「刷新」= 一定看到 Redis 现状，而不是 60 秒内的快照。
  const [reloadTick, setReloadTick] = useState(0);
  const hardRefresh = async () => {
    try {
      if (connId) await clearCache(connId);
    } catch (e) {
      toastError("清理缓存失败", e);
    }
    reload();
    if (selected) selectKey(selected, activeDb);
    setReloadTick((n) => n + 1);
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

  /** 删除不可恢复：单键和批量都必须过一道确认，把键名和库摆在眼前再点。 */
  const confirmDelete = (targets: string[], onDone: () => void) => {
    const shown = targets.slice(0, 5);
    const rest = targets.length - shown.length;
    modal.confirm({
      title: targets.length > 1 ? `删除 ${targets.length} 个键？` : "删除这个键？",
      icon: <Trash2 className="h-4 w-4 text-danger" />,
      okText: "删除",
      okType: "danger",
      cancelText: "取消",
      width: 420,
      content: (
        <div className="space-y-1.5 pt-1 text-xs">
          <div className="space-y-0.5 rounded-md border border-line-subtle bg-surface-raised/40 px-2 py-1.5">
            {shown.map((k) => (
              <div key={k} className="truncate font-mono text-content" title={k}>
                {k}
              </div>
            ))}
            {rest > 0 && <div className="text-content-faint">…另有 {rest} 个</div>}
          </div>
          <div className="text-content-faint">
            DB {activeDb} · 键和值会一起从 Redis 移除，不可恢复
          </div>
        </div>
      ),
      onOk: async () => {
        let done = 0;
        let failed = 0;
        for (const k of targets) {
          try {
            await deleteKey(connId, k, activeDb);
            done += 1;
          } catch {
            failed += 1;
          }
        }
        if (failed === 0) message.success(done > 1 ? `已删除 ${done} 个键` : "已删除");
        else message.warning(`已删除 ${done} 个，${failed} 个失败`);
        onDone();
      },
    });
  };

  const removeKey = () => {
    if (!selected) return;
    const target = selected;
    confirmDelete([target], () => {
      setKv(null);
      setSelected(null);
      reload();
    });
  };

  const batchDelete = () => {
    if (selectedKeys.size === 0) return;
    confirmDelete(Array.from(selectedKeys), () => {
      setSelectedKeys(new Set());
      reload();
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
          value={typeFilter || undefined}
          allowClear
          placeholder="全部类型"
          options={TYPE_OPTIONS.filter((o) => o.value)}
          onChange={(v) => setTypeFilter((v as string) ?? "")}
          style={{ width: 118 }}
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
            title="丢弃引擎里的快照与分页缓存，重新从 Redis 读取"
            onClick={() => void hardRefresh()}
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
          <div className="flex items-center justify-between px-3 py-1.5 text-2xs uppercase tracking-wider text-content-faint">
            键空间
            <span className="normal-case tracking-normal text-[10px] text-content-faint/80">勾选可批量删</span>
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
                {/* 键名、类型/体积、TTL 和操作合并到一行；空间不够时整体折行，不再单独占两行 */}
                <div className="mb-2 flex flex-wrap items-center gap-x-2 gap-y-1.5">
                  <span
                    className="min-w-[120px] flex-1 truncate font-mono text-base font-medium text-content"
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
                  </span>
                  <span className="flex shrink-0 items-center gap-1 border-l border-line pl-2">
                    <span className="text-2xs text-content-muted">TTL</span>
                    <Input
                      size="small"
                      value={ttlInput}
                      onChange={(e) => setTtlInput(e.target.value)}
                      style={{ width: 72 }}
                      className="font-mono"
                    />
                    <Button size="small" variant="outlined" onClick={saveTtl}>
                      应用
                    </Button>
                    <Select
                      size="small"
                      value={undefined}
                      placeholder="快捷"
                      style={{ width: 84 }}
                      popupMatchSelectWidth={false}
                      options={[
                        { value: -1, label: "永久" },
                        { value: 3600, label: "1 小时" },
                        { value: 86400, label: "1 天" },
                        { value: 604800, label: "1 周" },
                      ]}
                      onChange={(v: number) => {
                        setTtlInput(String(v));
                        expireKey(connId, selected!, v, activeDb).then(() => selectKey(selected!));
                      }}
                    />
                  </span>
                  <span className="flex shrink-0 items-center gap-0.5 border-l border-line pl-1">
                  {(kv.type === "string" || kv.type === "none") && (
                    <button
                      type="button"
                      title="切换十六进制查看"
                      onClick={() => setHexView(!hexView)}
                      className={`cursor-pointer rounded-md px-1.5 py-1 font-mono text-2xs transition-colors ${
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
                      title="编辑全部字段"
                      aria-label="编辑全部字段"
                      onClick={startEdit}
                      className="flex h-7 w-7 cursor-pointer items-center justify-center rounded-md text-content-muted transition-colors hover:bg-surface-raised hover:text-content"
                    >
                      <Pencil className="h-3.5 w-3.5" />
                    </button>
                  )}
                  <button
                    type="button"
                    title="重命名键"
                    aria-label="重命名键"
                    onClick={() => {
                      setNewKey(kv.key);
                      setRenameVisible(true);
                    }}
                    className="flex h-7 w-7 cursor-pointer items-center justify-center rounded-md text-content-muted transition-colors hover:bg-surface-raised hover:text-content"
                  >
                    <PenLine className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    title="删除键"
                    aria-label="删除键"
                    onClick={removeKey}
                    className="flex h-7 w-7 cursor-pointer items-center justify-center rounded-md text-content-muted transition-colors hover:bg-danger/10 hover:text-danger"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                  </span>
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
                      reloadTick={reloadTick}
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
                          <Input.TextArea
                            value={f.val}
                            onChange={(e) =>
                              setNkFields((prev) =>
                                prev.map((x, idx) => (idx === i ? { ...x, val: e.target.value } : x))
                              )
                            }
                            placeholder="值（可多行，JSON 直接粘贴）"
                            autoSize={{ minRows: 1, maxRows: 4 }}
                            className="font-mono text-xs"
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
                            ? "每行一个元素，例如需要 1000 条就粘 1000 行"
                            : "每行一条：成员 分数，例如 orbit-0001 1.37"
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
  showFullKey = false,
}: {
  node: KeyNode;
  selected: string | null;
  onSelect: (k: string) => void;
  depth?: number;
  selectedKeys?: Set<string>;
  onToggleSelect?: (k: string) => void;
  /** 父级是「只有一层前缀」的命名空间时，叶子直接用完整键名，省得靠缩进猜前缀 */
  showFullKey?: boolean;
}) {
  const hasChildren = node.children.length > 0;
  // 只有一层、孩子全是键的命名空间没有继续下钻的必要，直接展开
  const singleLevel = hasChildren && node.children.every((c) => c.children.length === 0);
  // 多层层级默认收起：键多时先看命名空间，展开哪一层由用户决定
  const [open, setOpen] = useState(singleLevel);
  const label = node.isLeaf && showFullKey ? node.fullKey : node.name;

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
            title="勾选后可在顶部批量删除"
            aria-label={`选择 ${node.fullKey}`}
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
          <span className="truncate">{label}</span>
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
            showFullKey={singleLevel}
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
  reloadTick = 0,
  onRefresh,
}: {
  kv: KeyValue;
  connId: string;
  db: string;
  /** 外部强制刷新（点顶部「刷新」时自增），用来把列表重置回第 0 页 */
  reloadTick?: number;
  onRefresh: () => void;
}) {
  const { message, modal } = App.useApp();
  // 五种集合都按页码取：list/zset/stream 有真实下标，hash/set 由引擎用分页会话撑住
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);
  const [rows, setRows] = useState<Row[]>(() => buildRows(kv, 0));
  const [total, setTotal] = useState(kv.size ?? 0);
  const [hasMore, setHasMore] = useState(Boolean(kv.hasMore));
  // hash/set 的分页会话号：翻页期间带回，让引擎复用已切好的页
  const [sid, setSid] = useState(kv.sid ?? "");
  // 这一页是否来自引擎内存快照（快照按 TTL/写操作失效，翻页不再碰 Redis）
  const [cached, setCached] = useState(Boolean(kv.cached));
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
  // hash 字段名就地改名：点字段名进编辑态，回车提交（HDEL 旧 + HSET 新）
  const [fieldEdit, setFieldEdit] = useState<{ row: Row; text: string } | null>(null);
  // zset 的 score 就地改：点分数进编辑态，回车提交（ZADD key XX score member）
  const [scoreEdit, setScoreEdit] = useState<{ row: Row; text: string } | null>(null);
  // hash 新增字段：在列表顶部新起一行填字段名和值
  const [newField, setNewField] = useState<{ field: string; value: string } | null>(null);

  // 父组件给的 kv 就是第 0 页，换键/换库时按它的内容重置本地分页状态
  useEffect(() => {
    const first = buildRows(kv, 0);
    setPage(0);
    setPageSize(DEFAULT_PAGE_SIZE);
    setRows(first);
    setTotal(kv.size ?? 0);
    setHasMore(Boolean(kv.hasMore));
    setSid(kv.sid ?? "");
    setPanel(null);
    setQuick(null);
    setKeyword("");
    setHits(null);
    setSearchMeta(null);
    setFieldEdit(null);
    setNewField(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [kv.key, kv.type, db, reloadTick]);

  // 换键/换库/改搜索时都从第 0 页重新开始，sid 也丢掉，让引擎开新会话
  const applyPage = (nv: KeyValue, base: number) => {
    const next = buildRows(nv, base);
    setRows(next);
    setTotal(nv.size ?? 0);
    setHasMore(Boolean(nv.hasMore));
    setSid(nv.sid ?? "");
    setCached(Boolean(nv.cached));
    return next;
  };

  /**
   * 拉一页。p 页码，base 为本页之前的累计条数（list/hash/set 的序号靠它接上）。
   * 带 sid 时引擎直接读已切好的页；不带则从头开一个会话，顺序扫到这一页。
   */
  const fetchPage = async (p: number, size: number, id: string, base: number) => {
    setLoading(true);
    try {
      const nv = await getValue(connId, kv.key, db, {
        page: p,
        pageSize: size,
        ...(id ? { sid: id } : {}),
      });
      applyPage(nv, base);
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

  // 改过数据后这一页的内容可能变了，丢掉 sid 重新扫到当前页
  const reloadCurrent = () => fetchPage(page, pageSize, "", page * pageSize);

  const goPage = (target: number) => {
    if (target < 0 || (target > page && !hasMore)) return;
    void fetchPage(target, pageSize, sid, target * pageSize);
  };

  const changePageSize = (size: number) => {
    void fetchPage(0, size, "", 0);
    setHits(null);
    setSearchMeta(null);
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

  /** 就地改 zset 的分数：只接受十进制数字，改完只影响这一条 */
  const applyScore = async (r: Row, text: string) => {
    const v = text.trim();
    if (!v) {
      message.warning("分数不能为空");
      return;
    }
    if (!isScore(v)) {
      message.warning("分数只能是数字，比如 12、-3.5、1e3");
      return;
    }
    if (v === (r.score ?? "")) {
      setScoreEdit(null);
      return;
    }
    if (r.clipped) {
      message.warning("这个成员超过 64 KB 已被截断，在列表里改分数会写错成员，请用命令行 ZADD");
      return;
    }
    try {
      const res = await execRedis(connId, ["ZADD", kv.key, "XX", v, r.raw], db);
      if (!Number(res.result)) {
        message.warning("这个成员已不在集合里，刷新后再试");
      } else {
        message.success(`分数已改为 ${v}`);
      }
      setScoreEdit(null);
      void reloadCurrent();
      onRefresh();
    } catch (e) {
      toastError("改分数失败", e);
    }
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

  /** 字段改名：服务端 HGET→HSET→HDEL，值不经前端，所以单条多大都能改。 */
  const applyFieldRename = async (row: Row, nextName: string) => {
    const old = row.left;
    const name = nextName.trim();
    if (!name) {
      message.warning("字段名不能为空");
      return;
    }
    if (name === old) {
      setFieldEdit(null);
      return;
    }
    try {
      const dup = Number((await execRedis(connId, ["HEXISTS", kv.key, name], db)).result) === 1;
      if (dup) {
        const ok = await new Promise<boolean>((resolve) => {
          modal.confirm({
            title: `字段 ${name} 已存在`,
            content: "继续会用当前这条的值覆盖它，原字段被删除，且不可撤销。",
            okText: "覆盖",
            okType: "danger",
            cancelText: "取消",
            onOk: () => resolve(true),
            onCancel: () => resolve(false),
          });
        });
        if (!ok) return;
      }
      const r = await renameHashField(connId, kv.key, old, name, db);
      message.success(`字段已改名为 ${name}（搬迁 ${formatBytes(r.bytes)}）`);
      setFieldEdit(null);
      void reloadCurrent();
      onRefresh();
    } catch (e) {
      toastError("字段改名失败", e);
    }
  };

  const addHashField = async () => {
    if (!newField) return;
    const name = newField.field.trim();
    if (!name) {
      message.warning("请先填字段名");
      return;
    }
    try {
      const dup = Number((await execRedis(connId, ["HEXISTS", kv.key, name], db)).result) === 1;
      if (dup) {
        message.warning(`字段 ${name} 已存在，直接改它的值即可`);
        return;
      }
      await execRedis(connId, ["HSET", kv.key, name, newField.value], db);
      message.success(`已新增字段 ${name}`);
      setNewField(null);
      void reloadCurrent();
      onRefresh();
    } catch (e) {
      toastError("新增字段失败", e);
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
        clipped: h.value.endsWith(CLIP_MARK),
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
          placeholder="在值里搜索（子串，不分大小写），回车执行"
          value={keyword}
          onChange={(e) => {
            const v = e.target.value;
            setKeyword(v);
            // 清空输入框等于退出搜索：列表立刻回到全量，不用再点一次「搜索」
            if (!v) {
              setHits(null);
              setSearchMeta(null);
            }
          }}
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
        {hasField && (
          <Button
            size="small"
            icon={<Plus className="h-3.5 w-3.5" />}
            disabled={Boolean(newField) || Boolean(hits)}
            onClick={() => setNewField({ field: "", value: "" })}
          >
            新增字段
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
            {cached && (
              <span
                className="ml-1 cursor-help text-content-faint"
                title="来自引擎内存快照，翻页不再查 Redis；60 秒后或写入后自动失效"
              >
                · 快照
              </span>
            )}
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
      ) : panel ? (
        // 选中某一条时列表与编辑器左右并列：列表不被压扁，编辑器也能拿到整列高度
        <div className="flex min-h-0 flex-1 gap-2">
          <div className="min-h-0 min-w-0 flex-1 overflow-auto rounded-lg border border-line">
            {renderRows()}
          </div>
          <ElementPanel
            key={`${kv.key}:${kv.type}:${panel.index}:${panel.left}`}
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
        </div>
      ) : (
        <div className="min-h-0 flex-1 overflow-auto rounded-lg border border-line">{renderRows()}</div>
      )}
    </div>
  );

  function renderNewFieldRow() {
    if (!newField) return null;
    return (
      <div className="flex w-full items-center gap-3 border-b border-dashed border-primary/50 bg-primary/5 px-3 py-1.5">
        <span className="w-10 shrink-0 text-right font-mono text-2xs text-primary">新</span>
        <Input
          size="small"
          autoFocus
          placeholder="字段名"
          value={newField.field}
          className="w-[30%] min-w-[104px] max-w-[240px] shrink-0 font-mono"
          onChange={(e) => setNewField({ ...newField, field: e.target.value })}
          onPressEnter={() => void addHashField()}
          onKeyDown={(e) => {
            if (e.key === "Escape") setNewField(null);
          }}
        />
        <Input
          size="small"
          placeholder="值（长内容可以先留空，保存后在右侧面板里补）"
          value={newField.value}
          className="min-w-0 flex-1 font-mono"
          onChange={(e) => setNewField({ ...newField, value: e.target.value })}
          onPressEnter={() => void addHashField()}
          onKeyDown={(e) => {
            if (e.key === "Escape") setNewField(null);
          }}
        />
        <Button size="small" type="primary" onClick={() => void addHashField()}>
          保存
        </Button>
        <Button size="small" type="text" onClick={() => setNewField(null)}>
          取消
        </Button>
      </div>
    );
  }

  function renderRows() {
    const body = displayRows.map((r, i) => {
      const active = panel && panel.index === r.index && panel.left === r.left;
      const editingField = fieldEdit && fieldEdit.row.index === r.index && fieldEdit.row.left === r.left;
      return (
        <div
          key={`${r.index}-${r.left}-${i}`}
          className={`flex w-full items-start gap-3 border-b border-line-subtle px-3 py-1.5 text-left transition-colors last:border-b-0 ${
            active ? "bg-primary/10" : "hover:bg-surface-raised"
          }`}
        >
          <span className="w-10 shrink-0 pt-0.5 text-right font-mono text-2xs leading-5 text-content-faint">
            {r.index}
          </span>
          {hasScore &&
            (scoreEdit && scoreEdit.row.index === r.index && scoreEdit.row.left === r.left ? (
              <span className="w-20 shrink-0">
                <Input
                  size="small"
                  autoFocus
                  value={scoreEdit.text}
                  inputMode="decimal"
                  className="font-mono"
                  onChange={(e) => {
                    const v = e.target.value;
                    // 只放行数字、小数点、正负号，Redis 的 inf 不开放
                    if (v === "" || /^[+-]?[\d.eE+-]*$/.test(v)) setScoreEdit({ row: r, text: v });
                  }}
                  onPressEnter={() => void applyScore(r, scoreEdit.text)}
                  onBlur={() => setScoreEdit(null)}
                  onKeyDown={(e) => {
                    if (e.key === "Escape") setScoreEdit(null);
                  }}
                />
              </span>
            ) : (
              <button
                type="button"
                title={`${r.score ?? ""} · 点一下改分数（只能是数字）`}
                onClick={() => {
                  setScoreEdit({ row: r, text: r.score ?? "" });
                  setQuick(null);
                }}
                className="w-20 shrink-0 cursor-text truncate pt-0.5 text-right font-mono text-xs text-primary-light underline decoration-dotted decoration-primary-light/30 underline-offset-2 hover:decoration-primary-light"
              >
                {r.score}
              </button>
            ))}
          {hasField &&
            (editingField ? (
              <span className="w-[30%] min-w-[104px] max-w-[240px] shrink-0">
                <Input
                  size="small"
                  autoFocus
                  value={fieldEdit.text}
                  className="font-mono"
                  onChange={(e) => setFieldEdit({ row: r, text: e.target.value })}
                  onPressEnter={() => void applyFieldRename(r, fieldEdit.text)}
                  onBlur={() => setFieldEdit(null)}
                  onKeyDown={(e) => {
                    if (e.key === "Escape") setFieldEdit(null);
                  }}
                />
              </span>
            ) : (
              <button
                type="button"
                title={`${r.left} · 点一下改字段名`}
                onClick={() => {
                  // 只切到改名态，右侧值面板保持打开：两件事互不联动，由用户自己决定关不关
                  setFieldEdit({ row: r, text: r.left });
                  setQuick(null);
                }}
                className="w-[30%] min-w-[104px] max-w-[240px] shrink-0 cursor-text truncate pt-0.5 text-left font-mono text-xs text-content-muted underline decoration-dotted decoration-content-faint/50 underline-offset-2 hover:text-primary hover:decoration-primary"
              >
                {r.left}
              </button>
            ))}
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
            title={canQuickEdit(r) ? "单击在右侧编辑，双击行内改" : "点击在右侧编辑这一条"}
            className="flex min-w-0 flex-1 cursor-pointer items-start gap-3 text-left"
          >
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
                className="min-w-0 flex-1 truncate pt-0.5 font-mono text-xs leading-5 text-content"
                title={r.right}
              >
                {r.right}
              </span>
            )}
          </button>
        </div>
      );
    });
    return hasField && newField ? [renderNewFieldRow(), ...body] : body;
  }
}

/** 集合单条编辑：右侧并列面板，宽度可拖，长值铺满整列高度。 */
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
  const initial = row.clipped ? null : formatForEditor(row.raw);
  const [text, setText] = useState(initial?.value ?? row.raw);
  const [language, setLanguage] = useState<"json" | "plaintext">(initial?.language ?? "plaintext");
  const [note, setNote] = useState<string | null>(initial?.note ?? null);
  // 原值长度：格式化后比原文大时提示一下，免得静默把 2 MB 写成 2.6 MB
  const [rawSize, setRawSize] = useState(row.raw.length);
  const [score, setScore] = useState(row.score ?? "");
  const scoreOk = kv.type !== "zset" || isScore(score);
  const [saving, setSaving] = useState(false);
  const [fetching, setFetching] = useState(false);
  // 不允许保存的原因（截断内容写回 Redis 会毁数据）
  const [blocked, setBlocked] = useState<string | null>(null);

  const [width, setWidth] = useState(() => {
    const raw = Number(localStorage.getItem(PANEL_WIDTH_KEY));
    return Number.isFinite(raw) && raw >= PANEL_WIDTH_MIN && raw <= PANEL_WIDTH_MAX
      ? raw
      : PANEL_WIDTH_DEFAULT;
  });
  const panelRef = useRef<HTMLDivElement | null>(null);

  /** 面板能占多宽：受容器宽度约束，至少给列表留 LIST_MIN_WIDTH。 */
  const maxWidth = () => {
    const host = panelRef.current?.parentElement;
    const avail = host ? host.clientWidth : window.innerWidth;
    return Math.max(PANEL_WIDTH_MIN, Math.min(PANEL_WIDTH_MAX, avail - LIST_MIN_WIDTH));
  };

  // 挂载和窗口变化时把存下来的宽度夹回可用范围，别把列表挤没
  useEffect(() => {
    const clamp = () => setWidth((w) => Math.min(Math.max(w, PANEL_WIDTH_MIN), maxWidth()));
    clamp();
    window.addEventListener("resize", clamp);
    return () => window.removeEventListener("resize", clamp);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 列表里的单条被裁到 64 KB，编辑前先回读完整值；set/zset 没有按元素读取的通道，只能禁用保存
  useEffect(() => {
    if (!row.clipped) return;
    if (kv.type === "set" || kv.type === "zset") {
      setBlocked(
        "这条成员超过 64 KB，列表里已被截断，保存会把截断内容写回 Redis；请用命令行（SMEMBERS / ZRANGE）查看或修改"
      );
      return;
    }
    setFetching(true);
    getElementValue(
      connId,
      {
        key: kv.key,
        type: kv.type,
        index: kv.type === "list" ? row.index - 1 : undefined,
        field: kv.type === "hash" ? row.left : undefined,
      },
      db
    )
      .then((r) => {
        const f = formatForEditor(r.value);
        setRawSize(r.value.length);
        setText(f.value);
        setLanguage(f.language);
        setNote(f.note);
        if (r.truncated) {
          setBlocked(
            `单条 ${formatBytes(r.size)}，超过 ${formatBytes(8 << 20)} 读取上限，无法安全编辑`
          );
        }
      })
      .catch((e) => toastError("读取原值失败", e))
      .finally(() => setFetching(false));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 拖左边缘调宽，宽度记忆到 localStorage
  const onPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    e.preventDefault();
    const startX = e.clientX;
    const startW = width;
    let latest = startW;
    e.currentTarget.setPointerCapture(e.pointerId);
    const move = (ev: PointerEvent) => {
      const cap = maxWidth();
      latest = Math.min(Math.max(startW - (ev.clientX - startX), PANEL_WIDTH_MIN), cap);
      setWidth(latest);
    };
    const up = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
      localStorage.setItem(PANEL_WIDTH_KEY, String(latest));
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    // 拖分隔条时别把列表里的文字一起选中
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
  };

  const title =
    kv.type === "hash"
      ? `字段 ${row.left}`
      : kv.type === "zset"
        ? `第 ${row.index} 个成员`
        : `第 ${row.index} 项`;

  /** 手动格式化：不在输入时自动做，否则大文档每敲一个字符就要重排一遍 */
  const doFormat = () => {
    const f = formatForEditor(text);
    setText(f.value);
    setLanguage(f.language);
    setNote(f.note);
    if (f.language === "json") message.success("已格式化");
    else message.warning(f.note ?? "这段内容不是合法 JSON，未格式化");
  };

  const doSave = async () => {
    if (blocked) return;
    if (!scoreOk) {
      message.warning("分数只能是数字");
      return;
    }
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
    <div
      ref={panelRef}
      style={{ width }}
      className="relative flex shrink-0 flex-col gap-2 rounded-lg border border-line bg-surface-raised/40 p-3"
    >
      <div
        role="separator"
        aria-orientation="vertical"
        aria-label="拖动调整编辑面板宽度（双击复位）"
        title="拖动调整宽度，双击复位"
        onPointerDown={onPointerDown}
        onDoubleClick={() => {
          setWidth(PANEL_WIDTH_DEFAULT);
          localStorage.setItem(PANEL_WIDTH_KEY, String(PANEL_WIDTH_DEFAULT));
        }}
        className="group absolute inset-y-0 -left-1 z-10 flex w-2 cursor-col-resize items-center justify-center"
      >
        {/* 抓手上常驻一根细线：不给提示的话没人知道这里能拖 */}
        <span className="h-14 w-[3px] rounded-full bg-line transition-colors group-hover:bg-primary/70" />
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <span className="shrink-0 text-xs font-medium text-content">编辑 {title}</span>
        {kv.type === "zset" && (
          <>
            <span className="ml-2 shrink-0 text-2xs text-content-faint">score</span>
            <Input
              size="small"
              value={score}
              inputMode="decimal"
              status={scoreOk ? undefined : "error"}
              title="只能是数字"
              onChange={(e) => {
                const v = e.target.value;
                if (v === "" || /^[+-]?[\d.eE+-]*$/.test(v)) setScore(v);
              }}
              style={{ width: 110 }}
            />
            {!scoreOk && <span className="shrink-0 text-2xs text-danger">分数必须是数字</span>}
          </>
        )}
        <span className="ml-auto flex shrink-0 items-center gap-2">
          <span className="text-2xs text-content-faint">
            {language === "json" ? "JSON" : "纯文本"} · {formatBytes(text.length)}
            {text.length !== rawSize ? `（原文 ${formatBytes(rawSize)}）` : ""} · Ctrl+S 保存
          </span>
          <Button size="small" onClick={doFormat} disabled={fetching || Boolean(blocked)}>
            格式化
          </Button>
          <Button size="small" onClick={onCancel}>
            取消
          </Button>
          <Button
            size="small"
            type="primary"
            loading={saving}
            disabled={Boolean(blocked) || fetching || !scoreOk}
            onClick={() => void doSave()}
          >
            保存
          </Button>
        </span>
      </div>
      {blocked && (
        <div className="rounded-md border border-warning/40 bg-warning/10 px-2 py-1 text-2xs text-warning">
          {blocked}
        </div>
      )}
      {!blocked && note && <div className="text-2xs text-content-faint">{note}</div>}
      <div className="relative flex min-h-0 flex-1 flex-col">
        {fetching && (
          <div className="absolute inset-0 z-20 flex items-center justify-center gap-2 bg-surface/60">
            <Loader2 className="h-4 w-4 animate-spin text-primary-light" />
            <span className="text-2xs text-content-muted">正在读取完整内容…</span>
          </div>
        )}
        <CodeEditor
          path={`redis://db${db}/${kv.key}/elem-${kv.type}-${row.index}-${row.left}`}
          language={language}
          value={text}
          onChange={setText}
          onSave={() => void doSave()}
          // 大文档自动折行明显掉帧，格式化后的 JSON 本身按行组织，横向滚动就够了
          wordWrap={text.length <= 256 * 1024}
        />
      </div>
    </div>
  );
}

function clip(s: string, max = 2000): string {
  return s.length > max ? `${s.slice(0, max)}…` : s;
}

/** 集合里的一行：序号 + （hash 字段名 / zset score）+ 值。raw 是列表视图里的值，可能已被截断。 */
type Row = {
  index: number;
  left: string;
  right: string;
  raw: string;
  score?: string;
  /** raw 命中引擎的截断标记，不能拿它保存 */
  clipped?: boolean;
};

/** 引擎对超长单条的截断标记。 */
const CLIP_MARK = "…(已截断)";

/** zset 的 score 只认十进制数字：可带正负号、小数、科学计数，inf/nan 一律不收。 */
const SCORE_RE = /^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$/;

function isScore(s: string): boolean {
  const v = s.trim();
  return SCORE_RE.test(v) && Number.isFinite(Number(v));
}

/**
 * 编辑器初始内容：合法的 JSON 一律格式化后再交给 Monaco。
 * 只有超过 4 MB 输入 / 8 MB 输出才退回纯文本——那时卡的是编辑器渲染，不是解析。
 */
function formatForEditor(raw: string): {
  value: string;
  language: "json" | "plaintext";
  note: string | null;
} {
  if (raw.length > MAX_FORMAT_INPUT) {
    return {
      value: raw,
      language: "plaintext",
      note: `单条 ${formatBytes(raw.length)}，超过 ${formatBytes(MAX_FORMAT_INPUT)} 格式化上限，已按原文显示`,
    };
  }
  const pretty = prettyJson(raw);
  if (pretty === null) return { value: raw, language: "plaintext", note: null };
  if (pretty.length > MAX_FORMAT_OUTPUT) {
    return {
      value: raw,
      language: "plaintext",
      note: `格式化后约 ${formatBytes(pretty.length)}，超过上限，已按原文显示`,
    };
  }
  return { value: pretty, language: "json", note: null };
}

/** base 是本页之前已加载的条数：list 的绝对下标、hash/set 的累计序号都靠它算。 */
function buildRows(kv: KeyValue, base = 0): Row[] {
  const v = kv.value;
  const clippedOf = (raw: string) => raw.endsWith(CLIP_MARK);
  if (kv.type === "hash" && v && typeof v === "object") {
    return Object.entries(v as Record<string, unknown>).map(([k, val], i) => ({
      index: base + i + 1,
      left: k,
      right: clip(String(val)),
      raw: String(val),
      clipped: clippedOf(String(val)),
    }));
  }
  if (Array.isArray(v)) {
    if (kv.type === "zset") {
      return v.map((m, i) => {
        const member = String((m as ZMember).member ?? "");
        return {
          index: base + i + 1,
          left: member,
          right: clip(member),
          raw: member,
          clipped: clippedOf(member),
          score: String((m as ZMember).score ?? ""),
        };
      });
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
      clipped: clippedOf(String(item)),
    }));
  }
  if (v === null || v === undefined) return [];
  const raw = typeof v === "string" ? v : JSON.stringify(v, null, 2);
  return [{ index: base + 1, left: "", right: clip(raw), raw, clipped: clippedOf(raw) }];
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
