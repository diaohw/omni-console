import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { App, Button, Empty, Input, Spin } from "antd";
import { Download, GitBranch, LayoutGrid, Maximize2, RefreshCw, Save, Search, ZoomIn, ZoomOut } from "lucide-react";
import LineageModal from "./LineageModal";
import {
  getERDiagram,
  getERLayout,
  resetERLayout,
  saveERLayout,
  type ERDiagram,
  type ERTable,
} from "../../api/database";

const NODE_W = 230;
const ROW_H = 18;
const HEADER_H = 30;
const MAX_ROWS = 12;
const GAP_X = 60;
const GAP_Y = 40;

interface Pos {
  x: number;
  y: number;
}

function nodeHeight(t: ERTable) {
  return HEADER_H + Math.min(t.columns.length, MAX_ROWS) * ROW_H + 8;
}

/** 简单网格布局：按列数开方排布，表多时先密集再靠拖拽微调。 */
function layout(tables: ERTable[]): Record<string, Pos> {
  const cols = Math.max(1, Math.ceil(Math.sqrt(tables.length)));
  const colWidth = NODE_W + GAP_X;
  const rowHeights: number[] = [];
  const pos: Record<string, Pos> = {};
  tables.forEach((t, i) => {
    const c = i % cols;
    const r = Math.floor(i / cols);
    rowHeights[r] = Math.max(rowHeights[r] ?? 0, nodeHeight(t) + GAP_Y);
    let y = 0;
    for (let k = 0; k < r; k++) y += rowHeights[k];
    pos[t.name] = { x: c * colWidth, y };
  });
  return pos;
}

/**
 * ER 图：表 + 字段 + 外键关系，自动布局、可拖拽、可缩放、可导出 PNG。
 * 数据由后端一次返回（GET /database/{id}/er），不逐表请求。
 */
export default function ErDiagram() {
  const { connId = "" } = useParams();
  const [sp] = useSearchParams();
  const navigate = useNavigate();
  const { message } = App.useApp();

  const schema = sp.get("schema") ?? "";
  const [loading, setLoading] = useState(true);
  const [data, setData] = useState<ERDiagram | null>(null);
  const [pos, setPos] = useState<Record<string, Pos>>({});
  const [scale, setScale] = useState(1);
  const [offset, setOffset] = useState<Pos>({ x: 24, y: 24 });
  const [keyword, setKeyword] = useState("");
  const [selected, setSelected] = useState<string | null>(null);
  const [showComments, setShowComments] = useState(false);
  const [lineageOpen, setLineageOpen] = useState(false);
  /** 布局是否与已保存版本有差异（拖拽/缩放后置脏） */
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [savedAt, setSavedAt] = useState("");

  const svgRef = useRef<SVGSVGElement | null>(null);
  const dragRef = useRef<{ name: string; dx: number; dy: number } | null>(null);
  const panRef = useRef<{ x: number; y: number; ox: number; oy: number } | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      // 图和布局并行取：布局存在元数据库（er_layout），取不到就退回自动网格
      const [res, layoutRes] = await Promise.all([
        getERDiagram(connId, schema),
        getERLayout(connId, schema).catch(() => null),
      ]);
      setData(res);
      const auto = layout(res.tables);
      const saved = layoutRes?.layout;
      if (saved?.pos) {
        const merged: Record<string, Pos> = { ...auto };
        for (const t of res.tables) {
          const p = saved.pos[t.name];
          if (p && Number.isFinite(p.x) && Number.isFinite(p.y)) merged[t.name] = { x: p.x, y: p.y };
        }
        setPos(merged);
        if (typeof saved.scale === "number") setScale(saved.scale);
        if (saved.offset) setOffset(saved.offset);
        setSavedAt(layoutRes?.updatedAt ?? saved.savedAt ?? "");
      } else {
        setPos(auto);
        setScale(1);
        setOffset({ x: 24, y: 24 });
        setSavedAt("");
      }
      setDirty(false);
      setSelected(null);
    } catch {
      message.error("读取 ER 图失败");
      setData(null);
    } finally {
      setLoading(false);
    }
  }, [connId, schema, message]);

  /** 保存当前布局到元数据库（同 连接 + 库.模式 覆盖） */
  const saveLayout = async () => {
    setSaving(true);
    try {
      const res = await saveERLayout(connId, { pos, scale, offset }, schema);
      setSavedAt(res.updatedAt);
      setDirty(false);
      message.success("布局已保存");
    } catch {
      message.error("保存布局失败");
    } finally {
      setSaving(false);
    }
  };

  /** 放弃手工布局：回到自动网格，同时清掉服务端记录 */
  const resetLayout = async () => {
    setPos(layout(tables));
    setScale(1);
    setOffset({ x: 24, y: 24 });
    setDirty(false);
    try {
      await resetERLayout(connId, schema);
      setSavedAt("");
      message.success("已恢复自动布局");
    } catch {
      message.error("清除已保存布局失败");
    }
  };

  useEffect(() => {
    void load();
  }, [load]);

  const tables = data?.tables ?? [];
  const relations = data?.relations ?? [];

  const byName = useMemo(() => {
    const m = new Map<string, ERTable>();
    for (const t of tables) m.set(t.name, t);
    return m;
  }, [tables]);

  // 选中表的关联边高亮
  const related = useMemo(() => {
    if (!selected) return new Set<string>();
    const s = new Set<string>();
    for (const r of relations) {
      if (r.fromTable === selected) s.add(r.toTable);
      if (r.toTable === selected) s.add(r.fromTable);
    }
    return s;
  }, [relations, selected]);

  const toSvg = (e: React.MouseEvent | MouseEvent): Pos => {
    const rect = svgRef.current?.getBoundingClientRect();
    if (!rect) return { x: 0, y: 0 };
    return {
      x: (e.clientX - rect.left - offset.x) / scale,
      y: (e.clientY - rect.top - offset.y) / scale,
    };
  };

  const onNodeDown = (e: React.MouseEvent, name: string) => {
    e.stopPropagation();
    const p = toSvg(e);
    dragRef.current = { name, dx: p.x - pos[name].x, dy: p.y - pos[name].y };
  };

  const onSvgMove = (e: React.MouseEvent) => {
    if (dragRef.current) {
      const p = toSvg(e);
      const { name, dx, dy } = dragRef.current;
      setPos((prev) => ({ ...prev, [name]: { x: p.x - dx, y: p.y - dy } }));
      return;
    }
    if (panRef.current) {
      const { x, y, ox, oy } = panRef.current;
      setOffset({ x: ox + (e.clientX - x), y: oy + (e.clientY - y) });
    }
  };

  const onSvgUp = () => {
    if (dragRef.current || panRef.current) setDirty(true);
    dragRef.current = null;
    panRef.current = null;
  };

  const onSvgDown = (e: React.MouseEvent) => {
    panRef.current = { x: e.clientX, y: e.clientY, ox: offset.x, oy: offset.y };
  };

  const onWheel = (e: React.WheelEvent) => {
    if (!e.ctrlKey && !e.metaKey) return;
    e.preventDefault();
    setScale((s) => Math.min(2.5, Math.max(0.3, s * (e.deltaY < 0 ? 1.1 : 0.9))));
    setDirty(true);
  };

  const fit = () => {
    if (!tables.length) return;
    const rect = svgRef.current?.getBoundingClientRect();
    if (!rect) return;
    let maxX = 0;
    let maxY = 0;
    for (const t of tables) {
      const p = pos[t.name];
      maxX = Math.max(maxX, p.x + NODE_W);
      maxY = Math.max(maxY, p.y + nodeHeight(t));
    }
    const s = Math.min(1, Math.min(rect.width / (maxX + 48), rect.height / (maxY + 48)));
    setScale(s);
    setOffset({ x: 24, y: 24 });
  };

  const exportPng = () => {
    const svg = svgRef.current;
    if (!svg) return;
    const clone = svg.cloneNode(true) as SVGSVGElement;
    clone.setAttribute("xmlns", "http://www.w3.org/2000/svg");
    const rect = svg.getBoundingClientRect();
    clone.setAttribute("width", String(rect.width));
    clone.setAttribute("height", String(rect.height));
    const bg = document.createElementNS("http://www.w3.org/2000/svg", "rect");
    bg.setAttribute("width", "100%");
    bg.setAttribute("height", "100%");
    bg.setAttribute("fill", "#ffffff");
    clone.insertBefore(bg, clone.firstChild);

    const xml = new XMLSerializer().serializeToString(clone);
    const img = new Image();
    img.onload = () => {
      const canvas = document.createElement("canvas");
      canvas.width = rect.width * 2;
      canvas.height = rect.height * 2;
      const ctx = canvas.getContext("2d");
      if (!ctx) return;
      ctx.scale(2, 2);
      ctx.drawImage(img, 0, 0);
      canvas.toBlob((blob) => {
        if (!blob) return;
        const url = URL.createObjectURL(blob);
        const a = document.createElement("a");
        a.href = url;
        const ts = new Date();
        const pad = (n: number) => String(n).padStart(2, "0");
        const stamp = `${ts.getFullYear()}${pad(ts.getMonth() + 1)}${pad(ts.getDate())}-${pad(ts.getHours())}${pad(ts.getMinutes())}${pad(ts.getSeconds())}`;
        a.download = `er-${schema || connId.slice(-6)}-${stamp}.png`;
        a.click();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
      });
      message.success("已导出 PNG");
    };
    img.onerror = () => message.error("导出失败");
    img.src = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(xml);
  };

  const kw = keyword.trim().toLowerCase();
  const matches = (t: ERTable) => !kw || t.name.toLowerCase().includes(kw);

  const edgePath = (from: string, to: string) => {
    const a = pos[from];
    const b = pos[to];
    const ta = byName.get(from);
    const tb = byName.get(to);
    if (!a || !b || !ta || !tb) return "";
    const ax = a.x + NODE_W;
    const ay = a.y + nodeHeight(ta) / 2;
    const bx = b.x;
    const by = b.y + nodeHeight(tb) / 2;
    const dx = Math.max(40, Math.abs(bx - ax) / 2);
    return `M ${ax} ${ay} C ${ax + dx} ${ay}, ${bx - dx} ${by}, ${bx} ${by}`;
  };

  return (
    <div className="flex h-full flex-col">
      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-line bg-surface-panel px-2 py-1">
        <Button size="small" type="text" onClick={() => navigate(`/sql/${connId}`)}>
          返回工作台
        </Button>
        <Input
          size="small"
          className="w-56"
          allowClear
          prefix={<Search className="h-3.5 w-3.5 text-content-faint" />}
          placeholder="搜索表名"
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
        />
        <Button size="small" type="text" icon={<ZoomIn className="h-3.5 w-3.5" />} onClick={() => setScale((s) => Math.min(2.5, s * 1.15))} />
        <Button size="small" type="text" icon={<ZoomOut className="h-3.5 w-3.5" />} onClick={() => setScale((s) => Math.max(0.3, s / 1.15))} />
        <Button size="small" type="text" icon={<Maximize2 className="h-3.5 w-3.5" />} onClick={fit}>
          适应窗口
        </Button>
        <Button
          size="small"
          type="text"
          onClick={() => setShowComments((v) => !v)}
        >
          {showComments ? "隐藏注释" : "显示注释"}
        </Button>
        <Button
          size="small"
          type="text"
          icon={<GitBranch className="h-3.5 w-3.5" />}
          onClick={() => setLineageOpen(true)}
        >
          字段血缘
        </Button>
        <Button size="small" type="text" icon={<Download className="h-3.5 w-3.5" />} onClick={exportPng}>
          导出 PNG
        </Button>
        <Button
          size="small"
          type="text"
          icon={<Save className="h-3.5 w-3.5" />}
          loading={saving}
          disabled={!dirty || !tables.length}
          onClick={() => void saveLayout()}
        >
          保存布局{dirty ? " *" : ""}
        </Button>
        <Button
          size="small"
          type="text"
          icon={<LayoutGrid className="h-3.5 w-3.5" />}
          disabled={!tables.length}
          onClick={() => void resetLayout()}
        >
          重新布局
        </Button>
        <Button size="small" type="text" icon={<RefreshCw className="h-3.5 w-3.5" />} onClick={() => void load()}>
          刷新
        </Button>
        <span className="ml-auto text-[11px] text-content-faint">
          {tables.length} 张表 · {relations.length} 条外键
          {data?.truncated ? "（表过多，仅显示行数最多的 200 张）" : ""}
          {savedAt ? ` · 布局保存于 ${new Date(savedAt).toLocaleString()}` : ""}
          {" · "}Ctrl/⌘ + 滚轮缩放，拖背景平移
        </span>
      </div>

      <div className="relative min-h-0 flex-1 bg-surface">
        {loading ? (
          <div className="flex h-full items-center justify-center gap-2 text-sm text-content-secondary">
            <Spin size="small" />
            正在读取表结构…
          </div>
        ) : !tables.length ? (
          <div className="flex h-full items-center justify-center">
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="该模式下没有可画的表" />
          </div>
        ) : (
          <svg
            ref={svgRef}
            className="h-full w-full cursor-grab active:cursor-grabbing"
            onMouseDown={onSvgDown}
            onMouseMove={onSvgMove}
            onMouseUp={onSvgUp}
            onMouseLeave={onSvgUp}
            onWheel={onWheel}
          >
            <defs>
              <marker
                id="er-arrow"
                viewBox="0 0 10 10"
                refX="9"
                refY="5"
                markerWidth="6"
                markerHeight="6"
                orient="auto-start-reverse"
              >
                <path d="M 0 0 L 10 5 L 0 10 z" fill="rgb(var(--color-primary-light))" />
              </marker>
            </defs>
            <g transform={`translate(${offset.x},${offset.y}) scale(${scale})`}>
              {relations.map((r, i) => {
                const d = edgePath(r.fromTable, r.toTable);
                if (!d) return null;
                const hot =
                  !selected || r.fromTable === selected || r.toTable === selected;
                return (
                  <path
                    key={`${r.name}-${i}`}
                    d={d}
                    fill="none"
                    stroke="rgb(var(--color-primary-light))"
                    strokeWidth={hot && selected ? 1.8 : 1}
                    strokeOpacity={hot ? 0.75 : 0.18}
                    markerEnd="url(#er-arrow)"
                  />
                );
              })}

              {tables.map((t) => {
                const p = pos[t.name];
                if (!p) return null;
                const h = nodeHeight(t);
                const dim = kw && !matches(t);
                const linked = selected ? t.name === selected || related.has(t.name) : true;
                return (
                  <g
                    key={t.name}
                    transform={`translate(${p.x},${p.y})`}
                    opacity={dim ? 0.28 : linked ? 1 : 0.42}
                    className="cursor-move"
                    onMouseDown={(e) => onNodeDown(e, t.name)}
                    onClick={(e) => {
                      e.stopPropagation();
                      setSelected((s) => (s === t.name ? null : t.name));
                    }}
                  >
                    <rect
                      width={NODE_W}
                      height={h}
                      rx={8}
                      fill="rgb(var(--color-surface-panel))"
                      stroke={
                        t.name === selected
                          ? "rgb(var(--color-primary-light))"
                          : "rgb(var(--color-line))"
                      }
                      strokeWidth={t.name === selected ? 1.6 : 1}
                    />
                    <rect
                      width={NODE_W}
                      height={HEADER_H}
                      rx={8}
                      fill="rgb(var(--color-surface-raised))"
                    />
                    <text x={10} y={19} fontSize={12} fontWeight={600} fill="rgb(var(--color-content))">
                      {t.name.length > 24 ? t.name.slice(0, 23) + "…" : t.name}
                    </text>
                    <text x={NODE_W - 8} y={19} fontSize={10} textAnchor="end" fill="rgb(var(--color-content-faint))">
                      {t.rows > 0 ? t.rows : ""}
                    </text>
                    {t.columns.slice(0, MAX_ROWS).map((c, ci) => {
                      const y = HEADER_H + ci * ROW_H + 13;
                      return (
                        <g key={c.name}>
                          {c.pk && (
                            <circle cx={13} cy={y - 3.5} r={3} fill="#d97706" />
                          )}
                          <text
                            x={c.pk ? 22 : 10}
                            y={y}
                            fontSize={10.5}
                            fill="rgb(var(--color-content))"
                          >
                            {c.name}
                          </text>
                          <text
                            x={NODE_W - 10}
                            y={y}
                            fontSize={9.5}
                            textAnchor="end"
                            fill="rgb(var(--color-content-faint))"
                          >
                            {showComments && c.comment
                              ? c.comment.slice(0, 14)
                              : c.dataType.slice(0, 18)}
                          </text>
                        </g>
                      );
                    })}
                    {t.columns.length > MAX_ROWS && (
                      <text
                        x={10}
                        y={HEADER_H + MAX_ROWS * ROW_H + 6}
                        fontSize={9.5}
                        fill="rgb(var(--color-content-faint))"
                      >
                        还有 {t.columns.length - MAX_ROWS} 个字段…
                      </text>
                    )}
                  </g>
                );
              })}
            </g>
          </svg>
        )}
      </div>
      <LineageModal
        connId={connId}
        open={lineageOpen}
        onClose={() => setLineageOpen(false)}
        database={
          data?.dbType === "mysql" || data?.dbType === "clickhouse"
            ? schema || data?.schema
            : undefined
        }
        schema={schema || data?.schema || ""}
      />
    </div>
  );
}
