import { useEffect, useMemo, useState } from "react";
import { Alert, App, Button, Empty, Input, Select, Spin, Table, Tag } from "antd";
import { GitBranch, RefreshCw, Search } from "lucide-react";
import {
  getColumnLineage,
  type ColumnLineageEdge,
  type ColumnLineageNode,
  type ColumnLineageResult,
} from "../../api/database";
import type { ConnConfig } from "../../types";

interface Props {
  connId: string;
  conn?: ConnConfig;
  open: boolean;
  onClose: () => void;
  database?: string;
  schema?: string;
  /** 从某张表右键进入时聚焦该表相关的血缘关系 */
  focusTable?: string;
  focusColumn?: string;
}

const KIND_META: Record<string, { label: string; color: string }> = {
  fk: { label: "外键引用", color: "blue" },
  view: { label: "视图引用", color: "purple" },
  name: { label: "同名字段", color: "default" },
};

const CONF_META: Record<string, { label: string; color: string }> = {
  high: { label: "高置信度", color: "green" },
  medium: { label: "中置信度", color: "orange" },
  low: { label: "低置信度", color: "default" },
};

/**
 * 字段血缘：基于外键、视图定义和同名字段启发式推导列级关系（纯元数据，不扫描表数据）。
 */
export default function LineageModal({
  connId,
  open,
  onClose,
  database,
  schema,
  focusTable,
  focusColumn,
}: Props) {
  const { message } = App.useApp();
  const [loading, setLoading] = useState(false);
  const [data, setData] = useState<ColumnLineageResult | null>(null);
  const [tableFilter, setTableFilter] = useState<string>("");
  const [confFilter, setConfFilter] = useState<string>("");
  const [keyword, setKeyword] = useState("");

  const load = async () => {
    setLoading(true);
    try {
      const res = await getColumnLineage(connId, database, schema);
      setData(res);
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "读取字段血缘失败");
      setData(null);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (!open) return;
    setData(null);
    setTableFilter(focusTable ?? "");
    setConfFilter("");
    setKeyword(focusColumn ?? "");
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, connId, database, schema, focusTable, focusColumn]);

  const nodeMap = useMemo(() => {
    const m = new Map<string, ColumnLineageNode>();
    for (const n of data?.nodes ?? []) m.set(n.id, n);
    return m;
  }, [data]);

  const labelOf = (id: string) => {
    const n = nodeMap.get(id);
    if (!n) return id;
    return `${n.tableKind === "view" ? "视图 " : ""}${n.table}.${n.column}`;
  };

  const tableOptions = useMemo(() => {
    const names = new Set<string>();
    for (const n of data?.nodes ?? []) names.add(n.table);
    return [
      { value: "", label: "全部表 / 视图" },
      ...Array.from(names)
        .sort()
        .map((n) => ({ value: n, label: n })),
    ];
  }, [data]);

  const filteredEdges = useMemo(() => {
    const kw = keyword.trim().toLowerCase();
    return (data?.edges ?? []).filter((e) => {
      if (confFilter && e.confidence !== confFilter) return false;
      if (tableFilter) {
        const fromNode = nodeMap.get(e.from);
        const toNode = nodeMap.get(e.to);
        const hit =
          fromNode?.table.toLowerCase() === tableFilter.toLowerCase() ||
          toNode?.table.toLowerCase() === tableFilter.toLowerCase();
        if (!hit) return false;
      }
      if (kw) {
        const text = `${labelOf(e.from)} → ${labelOf(e.to)} ${e.evidence}`.toLowerCase();
        if (!text.includes(kw)) return false;
      }
      return true;
    });
  }, [data, confFilter, tableFilter, keyword, nodeMap]);

  const columns = [
    {
      title: "源字段",
      key: "from",
      width: 230,
      render: (_: unknown, r: ColumnLineageEdge) => {
        const n = nodeMap.get(r.from);
        return (
          <div className="leading-tight">
            <div className="font-mono text-xs text-content">{labelOf(r.from)}</div>
            {n && (
              <div className="text-[11px] text-content-faint">
                {n.dataType}
                {n.primaryKey ? " · 主键" : ""}
              </div>
            )}
          </div>
        );
      },
    },
    {
      title: "关系",
      key: "kind",
      width: 104,
      render: (_: unknown, r: ColumnLineageEdge) => {
        const meta = KIND_META[r.kind] ?? { label: r.kind, color: "default" };
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      title: "目标字段",
      key: "to",
      width: 230,
      render: (_: unknown, r: ColumnLineageEdge) => {
        const n = nodeMap.get(r.to);
        return (
          <div className="leading-tight">
            <div className="font-mono text-xs text-content">{labelOf(r.to)}</div>
            {n && (
              <div className="text-[11px] text-content-faint">
                {n.dataType}
                {n.primaryKey ? " · 主键" : ""}
              </div>
            )}
          </div>
        );
      },
    },
    {
      title: "置信度",
      key: "confidence",
      width: 130,
      render: (_: unknown, r: ColumnLineageEdge) => {
        const meta = CONF_META[r.confidence] ?? { label: r.confidence, color: "default" };
        return (
          <Tag color={meta.color}>
            {meta.label} {Math.round((r.score || 0) * 100)}%
          </Tag>
        );
      },
    },
    {
      title: "推导依据",
      dataIndex: "evidence",
      ellipsis: true,
    },
  ];

  // open 为 false 时必须整块不渲染。
  // 这里是自绘遮罩（fixed inset-0 z-50 bg-black/40），不是 antd Modal —— antd 的 Modal
  // 自己认 open，而这个组件是被父级无条件挂载的（useTableActions / ErDiagram 都直接写
  // <LineageModal open={...} />），漏掉这层判断就会在工作台一进来就盖一层半透明黑罩，
  // 表现为"弹窗关不掉"：点关闭只是把本来就是 false 的 state 再设一次。
  if (!open) return null;

  const summary = data?.summary;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4" onMouseDown={onClose}>
      <div
        className="flex max-h-[88vh] w-[min(1180px,96vw)] flex-col overflow-hidden rounded-xl border border-line bg-surface-panel shadow-2xl"
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2 border-b border-line px-4 py-3">
          <GitBranch className="h-4 w-4 text-primary" />
          <div className="text-sm font-medium text-content">字段血缘分析</div>
          {schema && <span className="text-xs text-content-faint">模式：{schema}</span>}
          <Button
            className="ml-auto"
            size="small"
            type="text"
            icon={<RefreshCw className="h-3.5 w-3.5" />}
            loading={loading}
            onClick={() => void load()}
          >
            刷新
          </Button>
          <Button size="small" onClick={onClose}>
            关闭
          </Button>
        </div>

        <div className="min-h-0 flex-1 overflow-auto p-4">
          {loading ? (
            <div className="flex items-center justify-center gap-2 py-16 text-sm text-content-secondary">
              <Spin size="small" />
              正在分析外键、视图与同名字段…
            </div>
          ) : !data ? (
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="未能读取字段血缘" />
          ) : (
            <div className="space-y-3">
              <div className="grid grid-cols-2 gap-2 sm:grid-cols-4 lg:grid-cols-7">
                {[
                  ["表", summary?.tables ?? 0],
                  ["视图", summary?.views ?? 0],
                  ["字段", summary?.columns ?? 0],
                  ["血缘边", summary?.edges ?? 0],
                  ["外键", summary?.foreignKeyEdges ?? 0],
                  ["视图引用", summary?.viewEdges ?? 0],
                  ["同名字段", summary?.nameEdges ?? 0],
                ].map(([label, value]) => (
                  <div key={String(label)} className="rounded-lg border border-line bg-surface px-3 py-2">
                    <div className="text-[11px] text-content-faint">{label}</div>
                    <div className="text-base font-semibold text-content">{value}</div>
                  </div>
                ))}
              </div>

              {data.warnings && data.warnings.length > 0 && (
                <Alert
                  type="warning"
                  showIcon
                  message="部分对象定义未能完整读取"
                  description={data.warnings.join("；")}
                />
              )}

              <div className="flex flex-wrap items-center gap-2">
                <Select
                  size="small"
                  className="w-48"
                  value={tableFilter}
                  options={tableOptions}
                  onChange={setTableFilter}
                />
                <Select
                  size="small"
                  className="w-36"
                  value={confFilter}
                  onChange={setConfFilter}
                  options={[
                    { value: "", label: "全部置信度" },
                    { value: "high", label: "高置信度" },
                    { value: "medium", label: "中置信度" },
                    { value: "low", label: "低置信度" },
                  ]}
                />
                <Input
                  size="small"
                  className="w-64"
                  allowClear
                  prefix={<Search className="h-3.5 w-3.5 text-content-faint" />}
                  placeholder="搜索表名 / 字段 / 推导依据"
                  value={keyword}
                  onChange={(e) => setKeyword(e.target.value)}
                />
                <span className="ml-auto text-[11px] text-content-faint">
                  共 {filteredEdges.length} 条关系 · 血缘为元数据启发式推导，低置信度关系请人工确认
                </span>
              </div>

              <Table<ColumnLineageEdge>
                size="small"
                rowKey="id"
                loading={loading}
                dataSource={filteredEdges}
                columns={columns}
                pagination={{ pageSize: 15, showSizeChanger: false, hideOnSinglePage: true }}
                locale={{ emptyText: "没有匹配的血缘关系（可尝试清除筛选）" }}
              />
            </div>
          )}
        </div>
      </div>
    </div>
  );
}