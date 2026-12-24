import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Modal, Input, Spin } from "antd";
import {
  Search,
  Database,
  CornerDownLeft,
  Bookmark,
  History,
  Terminal,
} from "lucide-react";
import { useConnectionStore } from "../../stores/connectionStore";
import { setConnDb } from "../../lib/currentDb";
import { listDatabases, listSchemas } from "../../api/database";
import type { ConnConfig } from "../../types";

const CONN_ROUTE: Record<string, string> = {
  database: "sql",
  mysql: "sql",
  postgresql: "sql",
  clickhouse: "sql",
  dm: "sql",
  redis: "redis",
  mongodb: "mongo",
  elasticsearch: "es",
  timeseries: "influxdb",
  influxdb: "influxdb",
  kafka: "kafka",
  rabbitmq: "rabbitmq",
  rocketmq: "rocketmq",
  mqtt: "mqtt",
  zookeeper: "zk",
  ssh: "terminal",
};

type Hit =
  | { kind: "conn"; conn: ConnConfig }
  | { kind: "db"; conn: ConnConfig; db: string }
  | { kind: "sql"; title: string; sql: string; source: "saved" | "history"; connId?: string }
  | { kind: "cmd"; id: string; title: string; sub: string };

type Category = "all" | "conn" | "db" | "sql" | "cmd";

interface SavedQuery {
  id: string;
  title: string;
  sql: string;
  connId?: string;
}

function loadSaved(): SavedQuery[] {
  try {
    const raw = JSON.parse(localStorage.getItem("omni.sql.saved") || "[]");
    return Array.isArray(raw) ? raw.filter((x) => typeof x?.sql === "string") : [];
  } catch {
    return [];
  }
}

function loadSqlHistory(): string[] {
  try {
    const raw = JSON.parse(localStorage.getItem("omni.sql.history") || "[]");
    return Array.isArray(raw) ? raw.filter((x) => typeof x === "string") : [];
  } catch {
    return [];
  }
}

const CATEGORY_LABELS: { key: Category; label: string }[] = [
  { key: "all", label: "全部" },
  { key: "conn", label: "连接" },
  { key: "db", label: "数据库" },
  { key: "sql", label: "SQL 库" },
  { key: "cmd", label: "命令" },
];

/** 全局快速打开：Ctrl/Cmd+K，可搜连接、数据库、已保存 SQL、执行历史与命令。 */
export default function GlobalSearch({ compact = false }: { compact?: boolean }) {
  const connections = useConnectionStore((s) => s.connections);
  const navigate = useNavigate();

  const [open, setOpen] = useState(false);
  const [q, setQ] = useState("");
  const [category, setCategory] = useState<Category>("all");
  const [active, setActive] = useState(0);
  const [dbs, setDbs] = useState<Record<string, string[]>>({});
  const [loadingDb, setLoadingDb] = useState(false);
  const [saved, setSaved] = useState<SavedQuery[]>([]);
  const [sqlHistory, setSqlHistory] = useState<string[]>([]);

  // Ctrl/Cmd + K
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && (e.key === "k" || e.key === "K")) {
        e.preventDefault();
        setOpen((v) => !v);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // 打开时刷新本地 SQL 库/历史，并懒加载数据库类连接的库列表
  useEffect(() => {
    if (!open) return;
    setSaved(loadSaved());
    setSqlHistory(loadSqlHistory());
    const pending = connections.filter(
      (c) =>
        (c.category === "database" || ["mysql", "postgresql", "clickhouse", "dm"].includes(c.type)) &&
        !dbs[c.id]
    );
    if (!pending.length) return;
    setLoadingDb(true);
    Promise.all(
      pending.map(async (c) => {
        const list =
          c.type === "mysql" || c.type === "clickhouse"
            ? await listDatabases(c.id).catch(() => [])
            : await listSchemas(c.id).catch(() => []);
        return [c.id, list ?? []] as const;
      })
    )
      .then((all) => {
        setDbs((s) => {
          const next = { ...s };
          all.forEach(([id, list]) => (next[id] = list));
          return next;
        });
      })
      .finally(() => setLoadingDb(false));
  }, [open, connections, dbs]);

  useEffect(() => {
    if (!open) {
      setQ("");
      setCategory("all");
      setActive(0);
    }
  }, [open]);

  const connName = (id?: string) => connections.find((c) => c.id === id)?.name;

  const commands = useMemo(() => {
    const lastConn = localStorage.getItem("omni.lastConnId") || "";
    const list: Hit[] = [
      {
        kind: "cmd",
        id: "connections",
        title: "连接管理",
        sub: "查看、新建或编辑数据源连接",
      },
      {
        kind: "cmd",
        id: "settings",
        title: "打开设置",
        sub: "外观、编辑器、分页与连接池等偏好",
      },
      {
        kind: "cmd",
        id: "sql-new",
        title: "SQL 工作台 · 新建查询",
        sub: lastConn ? "在最近使用的连接中打开编辑器" : "先选择或创建一个数据库连接",
      },
    ];
    return list;
  }, []);

  const hits = useMemo<Hit[]>(() => {
    const kw = q.trim().toLowerCase();
    const match = (text: string) => !kw || text.toLowerCase().includes(kw);

    const connHits: Hit[] =
      category === "all" || category === "conn"
        ? connections
            .filter((c) => match(c.name) || match(c.host) || match(c.type))
            .slice(0, 8)
            .map((conn) => ({ kind: "conn", conn }))
        : [];

    const dbHits: Hit[] = [];
    if ((category === "all" || category === "db") && kw) {
      for (const c of connections) {
        if (dbHits.length >= 12) break;
        for (const db of dbs[c.id] ?? []) {
          if (db.toLowerCase().includes(kw)) {
            dbHits.push({ kind: "db", conn: c, db });
            if (dbHits.length >= 12) break;
          }
        }
      }
    }

    const sqlHits: Hit[] = [];
    if (category === "all" || category === "sql") {
      for (const s of saved) {
        if (sqlHits.length >= 8) break;
        if (match(s.title) || match(s.sql) || match(connName(s.connId) ?? "")) {
          sqlHits.push({
            kind: "sql",
            title: s.title,
            sql: s.sql,
            source: "saved",
            connId: s.connId,
          });
        }
      }
      if (!kw || category === "sql") {
        // 空查询时展示最近历史；有搜索词时匹配历史 SQL
        for (const h of sqlHistory) {
          if (sqlHits.length >= 12) break;
          if (match(h)) {
            sqlHits.push({
              kind: "sql",
              title: h.split(/\s+/).slice(0, 6).join(" "),
              sql: h,
              source: "history",
            });
          }
        }
      }
    }

    const cmdHits: Hit[] =
      category === "all" || category === "cmd"
        ? commands.filter((c) => c.kind === "cmd" && match(c.title + " " + c.sub))
        : [];

    return [...connHits, ...dbHits, ...sqlHits, ...cmdHits];
  }, [q, category, connections, dbs, saved, sqlHistory, commands, connName]);

  useEffect(() => {
    setActive(0);
  }, [q, category]);

  const openSql = (sql: string, connId?: string) => {
    const target = connId || localStorage.getItem("omni.lastConnId") || connections[0]?.id;
    if (!target) {
      navigate("/connections");
      return;
    }
    sessionStorage.setItem("omni.pendingSql", sql);
    navigate(`/sql/${target}`);
    // 若已经在该工作台页面（未重新挂载），通知编辑器直接载入
    setTimeout(() => {
      window.dispatchEvent(new CustomEvent("omni:load-sql", { detail: { sql } }));
    }, 30);
  };

  const go = (hit: Hit) => {
    setOpen(false);
    if (hit.kind === "sql") {
      openSql(hit.sql, hit.connId);
      return;
    }
    if (hit.kind === "cmd") {
      if (hit.id === "connections") navigate("/connections");
      else if (hit.id === "settings") navigate("/settings");
      else if (hit.id === "sql-new") {
        const lastConn = localStorage.getItem("omni.lastConnId") || "";
        if (lastConn) navigate(`/sql/${lastConn}`);
        else navigate("/connections");
      }
      return;
    }
    const route = CONN_ROUTE[hit.conn.category || hit.conn.type] ?? "connections";
    if (hit.kind === "db" && route === "sql") {
      // 打开该连接并定位到对应库（按连接写，避免影响其它连接）
      setConnDb(hit.conn.id, hit.db);
    }
    navigate(`/${route}/${hit.conn.id}`);
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((i) => Math.min(i + 1, hits.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((i) => Math.max(i - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      const hit = hits[active];
      if (hit) go(hit);
    }
  };

  const renderHit = (hit: Hit, i: number) => {
    let key = "";
    let icon: React.ReactNode = null;
    let title = "";
    let sub = "";
    if (hit.kind === "conn") {
      key = `conn-${hit.conn.id}`;
      icon = (
        <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded bg-primary-subtle">
          <span className="text-[10px] font-semibold text-primary">DB</span>
        </span>
      );
      title = hit.conn.name;
      sub = `${hit.conn.type} · ${hit.conn.host}:${hit.conn.port}`;
    } else if (hit.kind === "db") {
      key = `db-${hit.conn.id}-${hit.db}`;
      icon = <Database className="h-4 w-4 shrink-0 text-primary-light" />;
      title = hit.db;
      sub = `${hit.conn.name} · 数据库/模式`;
    } else if (hit.kind === "sql") {
      key = `sql-${hit.source}-${i}`;
      icon =
        hit.source === "saved" ? (
          <Bookmark className="h-4 w-4 shrink-0 text-primary-light" />
        ) : (
          <History className="h-4 w-4 shrink-0 text-content-muted" />
        );
      title = hit.title || "未命名 SQL";
      sub = `${hit.source === "saved" ? "已保存" : "执行历史"}${hit.connId ? ` · ${connName(hit.connId) ?? hit.connId}` : ""} · ${hit.sql.replace(/\s+/g, " ").slice(0, 90)}`;
    } else {
      key = `cmd-${hit.id}`;
      icon = <Terminal className="h-4 w-4 shrink-0 text-content-muted" />;
      title = hit.title;
      sub = hit.sub;
    }
    return (
      <button
        key={key}
        type="button"
        onMouseEnter={() => setActive(i)}
        onClick={() => go(hit)}
        className={`flex w-full cursor-pointer items-center gap-2 px-3 py-2 text-left transition-colors ${
          i === active ? "bg-surface-raised" : ""
        }`}
      >
        {icon}
        <span className="min-w-0 flex-1">
          <span className="block truncate text-sm text-content">{title}</span>
          <span className="block truncate font-mono text-[11px] text-content-faint">{sub}</span>
        </span>
        {i === active && <CornerDownLeft className="h-3.5 w-3.5 shrink-0 text-content-faint" />}
      </button>
    );
  };

  return (
    <>
      {compact ? (
        <button
          type="button"
          title="快速打开（Ctrl K）"
          aria-label="快速打开"
          onClick={() => setOpen(true)}
          className="flex h-8 w-8 shrink-0 cursor-pointer items-center justify-center rounded-md text-content-muted transition-colors hover:bg-surface-raised hover:text-content"
        >
          <Search className="h-4 w-4" />
        </button>
      ) : (
        <button
          type="button"
          onClick={() => setOpen(true)}
          className="flex h-8 w-full cursor-pointer items-center gap-2 rounded-md border border-line bg-surface px-2.5 text-[12px] text-content-faint transition-colors hover:border-primary-light hover:text-content-muted"
        >
          <Search className="h-3.5 w-3.5 shrink-0" />
          {/* 窄窗只留图标和快捷键，把宽度让给面包屑 */}
          <span className="truncate max-[720px]:hidden">快速打开：连接、库、SQL、命令…</span>
          <kbd className="omni-kbd ml-auto shrink-0 max-[520px]:hidden">Ctrl K</kbd>
        </button>
      )}

      <Modal
        open={open}
        onCancel={() => setOpen(false)}
        footer={null}
        closable={false}
        width={680}
        destroyOnHidden
        styles={{ body: { padding: 0 } }}
      >
        <div className="border-b border-line px-3 py-2">
          <Input
            autoFocus
            size="large"
            variant="borderless"
            prefix={<Search className="h-4 w-4 text-content-faint" />}
            placeholder="搜索连接、数据库、SQL 库、历史或命令…"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onKeyDown={onKeyDown}
            suffix={loadingDb ? <Spin size="small" /> : null}
          />
        </div>

        <div className="flex items-center gap-1 border-b border-line px-3 py-1.5">
          {CATEGORY_LABELS.map((c) => (
            <button
              key={c.key}
              type="button"
              onClick={() => setCategory(c.key)}
              className={`cursor-pointer rounded px-2 py-0.5 text-[11px] transition-colors ${
                category === c.key
                  ? "bg-primary-subtle text-primary-light"
                  : "text-content-muted hover:bg-surface-raised hover:text-content"
              }`}
            >
              {c.label}
            </button>
          ))}
          {selectedPreview(hits[active])}
        </div>

        <div className="max-h-[420px] overflow-auto py-1">
          {hits.length === 0 && (
            <p className="px-4 py-8 text-center text-xs text-content-faint">
              {q ? "没有匹配结果" : "输入关键词开始搜索，或从下方选择最近内容"}
            </p>
          )}
          {hits.map((hit, i) => renderHit(hit, i))}
        </div>

        <div className="flex items-center gap-3 border-t border-line px-3 py-1.5 text-[11px] text-content-faint">
          <span>↑↓ 选择</span>
          <span>↵ 打开</span>
          <span>Esc 关闭</span>
          <span className="ml-auto">SQL 库/历史来自本地持久化</span>
        </div>
      </Modal>
    </>
  );
}

/** 选中 SQL 命中时在右下角显示简短提示（副标题区）。 */
function selectedPreview(hit?: Hit): React.ReactNode {
  if (!hit || hit.kind !== "sql") return null;
  return (
    <span
      className="ml-auto max-w-[280px] truncate font-mono text-[10px] text-content-faint"
      title={hit.sql}
    >
      {hit.sql.replace(/\s+/g, " ").slice(0, 80)}
    </span>
  );
}