import { toastError } from "../../lib/toast";
import { useEffect, useState } from "react";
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
} from "lucide-react";
import { App, Button, Input, Modal, Select, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import ConnBar from "../../components/ui/ConnBar";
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
  getKeyDetail,
  getInfo,
  getSlowLog,
} from "../../api/redis";
import type { KeyValue, KeyDetail, SlowLogEntry, RedisDB } from "../../api/redis";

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

export default function RedisPage() {
  const { connId } = useParams<{ connId: string }>();
  const { message, modal: _modal } = App.useApp();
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
  const [editing, setEditing] = useState(false);
  const [editText, setEditText] = useState("");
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
    getValue(connId, k, db)
      .then((v) => {
        setKv(v);
        setTtlInput(v.ttl === -1 ? "-1" : String(v.ttl));
      })
      .catch((e) => toastError("获取值失败", e));
    getKeySize(connId, k, db)
      .then(setSize)
      .catch(() => setSize(null));
    getKeyDetail(connId, k, db)
      .then(setDetail)
      .catch(() => setDetail(null));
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
    } else {
      setEditText(JSON.stringify(kv.value, null, 2));
    }
    setEditing(true);
  };

  const saveEdit = () => {
    if (!selected || !kv) return;
    let val: unknown;
    if (kv.type === "hash") {
      const map: Record<string, string> = {};
      hashFields.forEach((f) => {
        if (f.field) map[f.field] = f.val;
      });
      val = map;
    } else {
      try {
        val = JSON.parse(editText);
      } catch {
        message.error("JSON 格式错误");
        return;
      }
    }
    setKeyValue(connId, selected, kv.type, val, activeDb)
      .then(() => {
        message.success("已保存");
        selectKey(selected);
      })
      .catch((e) => {
        toastError("保存失败", e);
      });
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
          <div className="min-h-0 flex-1 overflow-auto p-4">
            {kv ? (
              <div>
                <div className="mb-3 flex items-center gap-2">
                  <span className="font-mono text-base font-medium text-content">{kv.key}</span>
                  <Tag color="blue">{kv.type}</Tag>
                  {size !== null && (
                    <span className="text-xs text-content-faint">{size} 项</span>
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
                  <button
                    type="button"
                    onClick={startEdit}
                    className="flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-xs text-content-muted transition-colors hover:bg-surface-raised hover:text-content"
                  >
                    <Pencil className="h-3.5 w-3.5" /> 编辑
                  </button>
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

                {editing ? (
                  kv.type === "hash" ? (
                    <HashForm
                      fields={hashFields}
                      onChange={setHashFields}
                      onSave={saveEdit}
                      onCancel={() => setEditing(false)}
                    />
                  ) : (
                    <div className="flex flex-col gap-2">
                      <textarea
                        value={editText}
                        onChange={(e) => setEditText(e.target.value)}
                        className="h-64 resize-none rounded-lg border border-line bg-surface-panel p-3 font-mono text-sm text-content outline-none"
                        spellCheck={false}
                      />
                      <div className="flex gap-2">
                        <Button size="small" type="primary" onClick={saveEdit}>
                          保存
                        </Button>
                        <Button size="small" variant="outlined" onClick={() => setEditing(false)}>
                          取消
                        </Button>
                      </div>
                    </div>
                  )
                ) : (
                  <ValueView kv={kv} hexView={hexView} />
                )}
              </div>
            ) : (
              <div className="flex h-full items-center justify-center text-sm text-content-faint">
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

function ValueView({ kv, hexView }: { kv: KeyValue; hexView: boolean }) {
  if (kv.type === "string" || kv.type === "none") {
    const s = String(kv.value ?? "");
    if (hexView) {
      return (
        <pre className="whitespace-pre-wrap break-all rounded-lg bg-surface-panel p-4 font-mono text-sm text-content">
          {toHex(s)}
        </pre>
      );
    }
    try {
      const parsed = JSON.parse(s);
      return (
        <pre className="whitespace-pre-wrap break-all rounded-lg bg-surface-panel p-4 font-mono text-sm text-content">
          {JSON.stringify(parsed, null, 2)}
        </pre>
      );
    } catch {
      return (
        <pre className="whitespace-pre-wrap break-all rounded-lg bg-surface-panel p-4 font-mono text-sm text-content">
          {s}
        </pre>
      );
    }
  }
  return (
    <pre className="whitespace-pre-wrap break-all rounded-lg bg-surface-panel p-4 font-mono text-sm text-content">
      {JSON.stringify(kv.value, null, 2)}
    </pre>
  );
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
