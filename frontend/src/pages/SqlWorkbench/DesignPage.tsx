import { useMemo } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { Table2, X } from "lucide-react";
import TableDesigner from "./TableDesigner";
import SchemaTree from "./SchemaTree";
import { ResizableAside } from "../../components/layout/WorkspaceSplit";

/** 表设计器独立页面（替代原弹窗）。 */
export default function DesignPage() {
  const { connId = "" } = useParams();
  const [sp] = useSearchParams();
  const navigate = useNavigate();

  const schema = sp.get("schema") ?? "";
  const table = sp.get("table") ?? undefined;
  // 打开设计页时所在的库，用于返回时定位到该库的表列表
  const database = sp.get("database") ?? "";

  // 关闭设计页 → 固定回到该库的表列表
  const close = () => {
    const qs = new URLSearchParams();
    if (database) qs.set("db", database);
    const s = qs.toString();
    navigate(`/sql/${connId}${s ? `?${s}` : ""}`);
  };

  const title = useMemo(
    () => (table ? `设计表 · ${schema ? `${schema}.` : ""}${table}` : `新建表${schema ? ` · ${schema}` : ""}`),
    [schema, table]
  );

  // 切到另一张表的设计（左侧树双击/右键「设计表」）
  const gotoTable = (s: string, t: string) => {
    const qs = new URLSearchParams();
    if (s) qs.set("schema", s);
    if (t) qs.set("table", t);
    if (database) qs.set("database", database);
    navigate(`/sql/${connId}/design?${qs.toString()}`, { replace: true });
  };

  // 点库 → 回工作台该库的表列表
  const gotoDb = (db: string) => {
    navigate(`/sql/${connId}?db=${encodeURIComponent(db)}`);
  };

  return (
    <div className="flex h-full">
      {/* 左侧对象树：与工作台一致，便于切表/切库 */}
      <ResizableAside defaultWidth={240} persistKey="omni.pane.design">
        <SchemaTree
          connId={connId}
          database={database}
          activeDb={database}
          onSelectTable={gotoTable}
          onSelectDatabase={gotoDb}
          onDesignTable={gotoTable}
        />
      </ResizableAside>

      <div className="flex min-w-0 flex-1 flex-col">
        <div className="flex shrink-0 items-center gap-2 border-b border-line bg-surface-panel px-3 py-1.5">
          <Table2 className="h-4 w-4 shrink-0 text-primary-light" />
          <span className="truncate text-sm font-medium text-content">{title}</span>
          <button
            type="button"
            onClick={close}
            className="ml-auto flex h-7 w-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-content-secondary transition-colors hover:bg-danger/10 hover:text-danger"
            title="关闭，返回表列表"
            aria-label="关闭，返回表列表"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="min-h-0 flex-1 overflow-hidden p-3">
          <TableDesigner
            connId={connId}
            schema={schema}
            editTable={table}
            onSaved={(name) => {
              // 新建成功后切到编辑态（replace 不产生历史记录），仍停留在设计页
              const qs = new URLSearchParams();
              if (schema) qs.set("schema", schema);
              qs.set("table", name);
              if (database) qs.set("database", database);
              navigate(`/sql/${connId}/design?${qs.toString()}`, { replace: true });
            }}
          />
        </div>
      </div>
    </div>
  );
}
