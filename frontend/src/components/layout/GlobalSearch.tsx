import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Modal, Input, Spin } from "antd";
import { Search, Database, CornerDownLeft } from "lucide-react";
import { useConnectionStore } from "../../stores/connectionStore";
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
  | { kind: "db"; conn: ConnConfig; db: string };

/** 全局搜索：Ctrl+K 唤起，可搜「连接」与「数据库」。 */
export default function GlobalSearch({ compact = false }: { compact?: boolean }) {
  const connections = useConnectionStore((s) => s.connections);
  const navigate = useNavigate();

  const [open, setOpen] = useState(false);
  const [q, setQ] = useState("");
  const [active, setActive] = useState(0);
  const [dbs, setDbs] = useState<Record<string, string[]>>({});
  const [loadingDb, setLoadingDb] = useState(false);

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

  // 打开时懒加载数据库类连接的库列表
  useEffect(() => {
    if (!open) return;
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
      setActive(0);
    }
  }, [open]);

  const hits = useMemo<Hit[]>(() => {
    const kw = q.trim().toLowerCase();
    const connHits: Hit[] = connections
      .filter((c) => !kw || c.name.toLowerCase().includes(kw))
      .slice(0, 8)
      .map((conn) => ({ kind: "conn", conn }));

    const dbHits: Hit[] = [];
    if (kw) {
      for (const c of connections) {
        for (const db of dbs[c.id] ?? []) {
          if (db.toLowerCase().includes(kw)) {
            dbHits.push({ kind: "db", conn: c, db });
            if (dbHits.length >= 12) break;
          }
        }
        if (dbHits.length >= 12) break;
      }
    }
    return [...connHits, ...dbHits];
  }, [q, connections, dbs]);

  useEffect(() => {
    setActive(0);
  }, [q]);

  const go = (hit: Hit) => {
    setOpen(false);
    const route = CONN_ROUTE[hit.conn.category || hit.conn.type] ?? "connections";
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

  return (
    <>
      {compact ? (
        <button
          type="button"
          title="搜索连接、数据库（Ctrl K）"
          aria-label="搜索连接、数据库"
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
          <span className="truncate max-[720px]:hidden">搜索连接、数据库…</span>
          <kbd className="omni-kbd ml-auto shrink-0 max-[520px]:hidden">Ctrl K</kbd>
        </button>
      )}

      <Modal
        open={open}
        onCancel={() => setOpen(false)}
        footer={null}
        closable={false}
        width={620}
        destroyOnHidden
        styles={{ body: { padding: 0 } }}
      >
        <div className="border-b border-line px-3 py-2">
          <Input
            autoFocus
            size="large"
            variant="borderless"
            prefix={<Search className="h-4 w-4 text-content-faint" />}
            placeholder="搜索连接、数据库…"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onKeyDown={onKeyDown}
            suffix={loadingDb ? <Spin size="small" /> : null}
          />
        </div>

        <div className="max-h-[420px] overflow-auto py-1">
          {hits.length === 0 && (
            <p className="px-4 py-8 text-center text-xs text-content-faint">
              {q ? "没有匹配结果" : "输入关键词开始搜索"}
            </p>
          )}
          {hits.map((hit, i) => {
            const isConn = hit.kind === "conn";
            const title = isConn ? hit.conn.name : hit.db;
            const sub = isConn ? `${hit.conn.host}:${hit.conn.port}` : hit.conn.name;
            return (
              <button
                key={`${hit.kind}-${hit.conn.id}-${isConn ? "" : hit.db}`}
                type="button"
                onMouseEnter={() => setActive(i)}
                onClick={() => go(hit)}
                className={`flex w-full cursor-pointer items-center gap-2 px-3 py-2 text-left transition-colors ${
                  i === active ? "bg-surface-raised" : ""
                }`}
              >
                {isConn ? (
                  <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded bg-primary-subtle">
                    <span className="text-[10px] font-semibold text-primary">DB</span>
                  </span>
                ) : (
                  <Database className="h-4 w-4 shrink-0 text-primary-light" />
                )}
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm text-content">{title}</span>
                  <span className="block truncate font-mono text-[11px] text-content-faint">
                    {sub}
                  </span>
                </span>
                {i === active && (
                  <CornerDownLeft className="h-3.5 w-3.5 shrink-0 text-content-faint" />
                )}
              </button>
            );
          })}
        </div>

        <div className="flex items-center gap-3 border-t border-line px-3 py-1.5 text-[11px] text-content-faint">
          <span>↑↓ 选择</span>
          <span>↵ 打开</span>
          <span>Esc 关闭</span>
        </div>
      </Modal>
    </>
  );
}
