import { useEffect, useMemo, useState } from "react";
import { Alert, App, Button, Input, InputNumber, Modal, Spin, Table, Tag } from "antd";
import { DatabaseZap, Play, RefreshCw } from "lucide-react";
import { generateTableData, type GeneratedDataResult } from "../../api/database";
import type { ConnConfig } from "../../types";

interface Props {
  connId: string;
  conn?: ConnConfig;
  open: boolean;
  onClose: () => void;
  database?: string;
  schema?: string;
  table: string;
  onApplied?: () => void;
}

/**
 * 测试数据生成器：按字段类型/命名生成确定性测试数据；先预览表数据与批量 INSERT，
 * 确认后再写入数据库（写入走统一写安全网关，支持只读解锁与高危二次确认）。
 */
export default function GenerateDataModal({
  connId,
  open,
  onClose,
  database,
  schema,
  table,
  onApplied,
}: Props) {
  const { message } = App.useApp();
  const [rows, setRows] = useState(10);
  const [seedText, setSeedText] = useState("");
  const [loading, setLoading] = useState(false);
  const [applying, setApplying] = useState(false);
  const [result, setResult] = useState<GeneratedDataResult | null>(null);

  useEffect(() => {
    if (!open) return;
    setResult(null);
    setRows(10);
    setSeedText("");
  }, [open, table, schema, connId]);

  const seedValue = () => {
    const s = seedText.trim();
    if (!s) return 0;
    const n = Number(s);
    return Number.isFinite(n) ? Math.trunc(n) : 0;
  };

  const generate = async () => {
    if (!table) return;
    setLoading(true);
    try {
      const res = await generateTableData(connId, {
        database,
        schema,
        table,
        rows: Math.max(1, Math.min(5000, rows || 10)),
        seed: seedValue(),
        apply: false,
      });
      setResult(res);
      if (!res.rows.length) message.warning("该表没有可生成的普通列");
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "生成测试数据失败");
      setResult(null);
    } finally {
      setLoading(false);
    }
  };

  const apply = async () => {
    if (!table) return;
    if (result && result.rows.length === 0) {
      message.warning("没有可写入的数据");
      return;
    }
    setApplying(true);
    try {
      const res = await generateTableData(connId, {
        database,
        schema,
        table,
        rows: Math.max(1, Math.min(5000, rows || 10)),
        seed: result?.seed || seedValue(),
        apply: true,
      });
      setResult(res);
      if (res.applied) {
        message.success(`已写入 ${res.inserted} 行测试数据到 ${res.schema ? `${res.schema}.` : ""}${res.table}`);
        onApplied?.();
      } else {
        message.warning(res.warnings?.join("；") || "写入未全部成功");
      }
    } catch (e: any) {
      message.error(e?.response?.data?.error ?? "写入测试数据失败");
    } finally {
      setApplying(false);
    }
  };

  const columns = useMemo(() => {
    if (!result) return [];
    return result.columns.map((name, idx) => ({
      title: (
        <div className="leading-tight">
          <div className="font-mono text-xs">{name}</div>
          <div className="text-[10px] font-normal text-content-faint">{result.columnTypes[idx]}</div>
        </div>
      ),
      dataIndex: name,
      key: name,
      ellipsis: true,
      width: 160,
      render: (v: unknown) => {
        if (v === null || v === undefined) return <span className="text-content-faint">NULL</span>;
        if (typeof v === "boolean") return v ? "true" : "false";
        if (typeof v === "object") return JSON.stringify(v);
        return String(v);
      },
    }));
  }, [result]);

  const tableData = useMemo(() => {
    if (!result) return [];
    return result.rows.map((row, ri) => {
      const rec: Record<string, unknown> = { __row: ri + 1 };
      result.columns.forEach((c, ci) => {
        rec[c] = row[ci];
      });
      return rec;
    });
  }, [result]);

  return (
    <Modal
      open={open}
      onCancel={onClose}
      footer={null}
      width={980}
      destroyOnHidden
      title={
        <span className="flex items-center gap-2">
          <DatabaseZap className="h-4 w-4" />
          生成测试数据 · {schema ? `${schema}.` : ""}
          {table}
        </span>
      }
    >
      <div className="space-y-3 pt-1">
        <div className="flex flex-wrap items-end gap-3 text-xs">
          <div>
            <div className="mb-1 text-content-faint">生成行数（1–5000）</div>
            <InputNumber
              size="small"
              min={1}
              max={5000}
              value={rows}
              onChange={(v) => setRows(Number(v) || 10)}
              className="w-32"
            />
          </div>
          <div>
            <div className="mb-1 text-content-faint">随机种子（可选，留空随机）</div>
            <Input
              size="small"
              className="w-44"
              placeholder="相同种子生成相同数据"
              value={seedText}
              onChange={(e) => setSeedText(e.target.value.replace(/[^\d-]/g, ""))}
            />
          </div>
          <Button
            size="small"
            type="primary"
            icon={<RefreshCw className="h-3.5 w-3.5" />}
            loading={loading}
            onClick={() => void generate()}
          >
            生成预览
          </Button>
          <Button
            size="small"
            danger
            type="primary"
            icon={<Play className="h-3.5 w-3.5" />}
            loading={applying}
            disabled={!result || result.rows.length === 0}
            onClick={() => void apply()}
          >
            写入数据库
          </Button>
          <span className="ml-auto text-[11px] text-content-faint">
            自动跳过自增列与生成列；写入前会弹出安全确认（生产/只读连接）
          </span>
        </div>

        {loading ? (
          <div className="flex items-center justify-center gap-2 py-12 text-sm text-content-secondary">
            <Spin size="small" />
            正在读取表结构并生成测试数据…
          </div>
        ) : !result ? (
          <div className="rounded-lg border border-dashed border-line py-10 text-center text-xs text-content-faint">
            点击「生成预览」查看将要写入的测试数据与批量 INSERT SQL
          </div>
        ) : (
          <div className="space-y-3">
            {result.warnings && result.warnings.length > 0 && (
              <Alert type="warning" showIcon message={result.warnings.join("；")} />
            )}
            {result.applied && (
              <Alert
                type="success"
                showIcon
                message={`写入成功：共 ${result.inserted} 行`}
              />
            )}
            <div className="flex flex-wrap items-center gap-2 text-xs text-content-secondary">
              <span>
                生成 <b>{result.rows.length}</b> 行 · {result.columns.length} 列
              </span>
              <span>种子：{result.seed}</span>
              <Tag color="blue">仅预览</Tag>
              {result.sql.length > 0 && <span>批量 INSERT {result.sql.length} 条</span>}
            </div>
            <Table
              size="small"
              rowKey="__row"
              dataSource={tableData}
              columns={columns}
              scroll={{ x: "max-content", y: 260 }}
              pagination={{ pageSize: 10, showSizeChanger: false, hideOnSinglePage: true }}
            />
            {result.sql.length > 0 && (
              <div>
                <div className="mb-1 text-xs text-content-faint">将执行的 SQL</div>
                <pre className="max-h-44 overflow-auto rounded-lg border border-line bg-surface p-2 font-mono text-[11px] text-content">
                  {result.sql.map((s) => s.replace(/;\s*$/, "") + ";").join("\n")}
                </pre>
              </div>
            )}
          </div>
        )}
      </div>
    </Modal>
  );
}