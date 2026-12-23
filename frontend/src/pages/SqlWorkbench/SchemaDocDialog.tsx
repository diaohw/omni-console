import { useCallback, useEffect, useMemo, useState } from "react";
import { App, Button, Modal, Radio, Select, Space, Typography } from "antd";
import { Download, FileCode2, FileText, FileType2 } from "lucide-react";
import { downloadSchemaDoc, listDatabases, listSchemas, type SchemaDocFormat } from "../../api/database";
import { useConnectionStore } from "../../stores/connectionStore";
import type { ConnConfig } from "../../types";

interface Props {
  open: boolean;
  onClose: () => void;
  /** 当前连接（默认导出目标） */
  connId: string;
  /** 当前库（默认值） */
  database?: string;
  /** 当前模式（默认值）；为空表示"全部模式" */
  schema?: string;
  connName?: string;
}

const TYPE_LABEL: Record<string, string> = {
  mysql: "MySQL",
  postgresql: "PostgreSQL",
  clickhouse: "ClickHouse",
  dm: "达梦",
};

/** MySQL / ClickHouse 没有独立的模式概念（库即模式），达梦 / PG 才有 */
function hasSchemaLayer(type: string | undefined): boolean {
  return type !== "mysql" && type !== "clickhouse";
}

/**
 * 数据库设计文档导出：格式（md / html / docx）+ 导出范围（连接 / 库 / 模式三层下拉，默认当前上下文）。
 * 模式留空 = 整个库（按模式分章节）。
 */
export default function SchemaDocDialog({ open, onClose, connId, database, schema, connName }: Props) {
  const { message } = App.useApp();
  const allConnections = useConnectionStore((s) => s.connections);

  const dbConns = useMemo(
    () =>
      (allConnections ?? []).filter(
        (c: ConnConfig) => c.category === "database" && ["mysql", "postgresql", "clickhouse", "dm"].includes(c.type)
      ),
    [allConnections]
  );

  const [format, setFormat] = useState<SchemaDocFormat>("md");
  const [targetConn, setTargetConn] = useState(connId);
  const [targetDb, setTargetDb] = useState(database ?? "");
  const [targetSchema, setTargetSchema] = useState<string>(schema ?? "");
  const [dbs, setDbs] = useState<string[]>([]);
  const [schemas, setSchemas] = useState<string[]>([]);
  const [loadingDb, setLoadingDb] = useState(false);
  const [loadingSchema, setLoadingSchema] = useState(false);
  const [busy, setBusy] = useState(false);

  const connType = useMemo(
    () => dbConns.find((c) => c.id === targetConn)?.type,
    [dbConns, targetConn]
  );
  const showSchema = hasSchemaLayer(connType);

  // 每次打开按当前上下文重置（连接 / 库 / 模式都回到"当前"）
  useEffect(() => {
    if (!open) return;
    setTargetConn(connId);
    setTargetDb(database ?? "");
    setTargetSchema(schema ?? "");
  }, [open, connId, database, schema]);

  const loadSchemas = useCallback((cid: string, db: string) => {
    if (!cid) return;
    setLoadingSchema(true);
    listSchemas(cid, db || undefined)
      .then((list) => setSchemas(list ?? []))
      .catch(() => setSchemas([]))
      .finally(() => setLoadingSchema(false));
  }, []);

  // 连接或库变化时刷新库 / 模式候选
  useEffect(() => {
    if (!open || !targetConn) return;
    let alive = true;
    setLoadingDb(true);
    listDatabases(targetConn)
      .then((list) => {
        if (!alive) return;
        const arr = list ?? [];
        setDbs(arr);
        // 当前库不在候选里（比如切了连接）→ 回退到连接默认库或第一个
        setTargetDb((prev) => {
          if (prev && arr.includes(prev)) return prev;
          const def = dbConns.find((c) => c.id === targetConn)?.database ?? "";
          return arr.includes(def) ? def : arr[0] ?? "";
        });
      })
      .catch(() => alive && setDbs([]))
      .finally(() => alive && setLoadingDb(false));
    return () => {
      alive = false;
    };
  }, [open, targetConn, dbConns]);

  useEffect(() => {
    if (!open || !targetConn) return;
    if (!hasSchemaLayer(dbConns.find((c) => c.id === targetConn)?.type)) {
      setSchemas([]);
      setTargetSchema("");
      return;
    }
    loadSchemas(targetConn, targetDb);
  }, [open, targetConn, targetDb, dbConns, loadSchemas]);

  // 切连接时把模式重置为"全部"，避免上个库的模式名残留
  const onConnChange = (v: string) => {
    if (v === targetConn) return;
    setTargetConn(v);
    setTargetSchema("");
    setTargetDb("");
  };

  const run = async () => {
    setBusy(true);
    try {
      const name = await downloadSchemaDoc(targetConn, {
        format,
        schema: showSchema && targetSchema ? targetSchema : undefined,
        database: targetDb || undefined,
      });
      message.success(`已导出 ${name}`);
      onClose();
    } catch (e) {
      console.error("[schema-doc] 导出失败", e);
      message.error("导出设计文档失败，请查看服务端日志");
    } finally {
      setBusy(false);
    }
  };

  const connLabel = useMemo(() => {
    const c = dbConns.find((x) => x.id === targetConn);
    if (!c) return connName ?? targetConn;
    const tl = TYPE_LABEL[c.type] ?? c.type;
    // 连接名本身就叫「达梦 / MySQL」时不再重复拼类型
    return c.name.toUpperCase().includes(tl.toUpperCase()) ? c.name : `${c.name} · ${tl}`;
  }, [dbConns, targetConn, connName]);

  return (
    <Modal
      open={open}
      title="导出数据库设计文档"
      onCancel={onClose}
      footer={null}
      width={560}
      destroyOnHidden
    >
      <div className="space-y-4 pt-1">
        <Typography.Text type="secondary" className="text-xs">
          {connLabel}
          {targetDb ? ` · 库 ${targetDb}` : ""}
          {showSchema && targetSchema ? ` · 模式 ${targetSchema}` : " · 全部模式"}
          ：生成含字段类型 / 注释 / 索引 / 外键的设计文档
        </Typography.Text>

        <div>
          <div className="mb-1.5 text-xs text-content-secondary">文档格式</div>
          <Radio.Group value={format} onChange={(e) => setFormat(e.target.value)}>
            <Space direction="vertical" size={6}>
              <Radio value="md">
                <span className="inline-flex items-center gap-1.5">
                  <FileCode2 className="h-3.5 w-3.5" /> Markdown（.md）
                  <span className="text-xs text-content-faint">适合进 Git / 知识库</span>
                </span>
              </Radio>
              <Radio value="html">
                <span className="inline-flex items-center gap-1.5">
                  <FileText className="h-3.5 w-3.5" /> HTML 单页（可打印成 PDF）
                  <span className="text-xs text-content-faint">带目录与样式，浏览器直接看</span>
                </span>
              </Radio>
              <Radio value="docx">
                <span className="inline-flex items-center gap-1.5">
                  <FileType2 className="h-3.5 w-3.5" /> Word（.docx）
                  <span className="text-xs text-content-faint">正式设计文档归档</span>
                </span>
              </Radio>
            </Space>
          </Radio.Group>
        </div>

        <div>
          <div className="mb-1.5 text-xs text-content-secondary">导出范围</div>
          <div className="space-y-2">
            <div className="flex items-center gap-2">
              <span className="w-12 shrink-0 text-xs text-content-faint">连接</span>
              <Select
                className="min-w-0 flex-1"
                value={targetConn || undefined}
                showSearch
                optionFilterProp="label"
                onChange={onConnChange}
                options={dbConns.map((c) => {
                  const tl = TYPE_LABEL[c.type] ?? c.type;
                  return {
                    value: c.id,
                    label: c.name.toUpperCase().includes(tl.toUpperCase()) ? c.name : `${c.name} · ${tl}`,
                  };
                })}
              />
            </div>

            <div className="flex items-center gap-2">
              <span className="w-12 shrink-0 text-xs text-content-faint">数据库</span>
              <Select
                className="min-w-0 flex-1"
                value={targetDb || undefined}
                loading={loadingDb}
                showSearch
                optionFilterProp="label"
                onChange={(v) => {
                  setTargetDb(v);
                  setTargetSchema("");
                }}
                placeholder="选择数据库"
                options={dbs.map((d) => ({ value: d, label: d }))}
              />
            </div>

            {showSchema && (
              <div className="flex items-center gap-2">
                <span className="w-12 shrink-0 text-xs text-content-faint">模式</span>
                <Select
                  className="min-w-0 flex-1"
                  value={targetSchema}
                  loading={loadingSchema}
                  showSearch
                  optionFilterProp="label"
                  onChange={(v) => setTargetSchema(v ?? "")}
                  options={[
                    { value: "", label: "全部模式（整库，按模式分章节）" },
                    ...schemas.map((s) => ({ value: s, label: s })),
                  ]}
                />
              </div>
            )}
          </div>
        </div>

        <div className="flex items-center justify-end gap-2 pt-1">
          {busy && <span className="mr-auto text-xs text-content-faint">正在生成，表多时可能要几十秒…</span>}
          <Button onClick={onClose}>取消</Button>
          <Button
            type="primary"
            icon={<Download className="h-3.5 w-3.5" />}
            loading={busy}
            disabled={!targetConn || !targetDb}
            onClick={() => void run()}
          >
            开始导出
          </Button>
        </div>
      </div>
    </Modal>
  );
}
