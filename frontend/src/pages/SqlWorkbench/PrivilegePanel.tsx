import { useCallback, useEffect, useMemo, useState } from "react";
import {
  App,
  Button,
  Checkbox,
  Drawer,
  Empty,
  Input,
  Popconfirm,
  Select,
  Spin,
  Table,
} from "antd";
import { ShieldCheck, Trash2, UserRound } from "lucide-react";
import {
  changePrivilege,
  listPrivileges,
  type Grant,
  type Grantee,
} from "../../api/database";

interface Props {
  connId: string;
  dbType: string;
  open: boolean;
  onClose: () => void;
  /** 当前库（MySQL 授权时必须） */
  database?: string;
  /** 当前模式（达梦/PG） */
  schema?: string;
}

const PRIVILEGES = ["SELECT", "INSERT", "UPDATE", "DELETE", "ALL", "EXECUTE", "REFERENCES"];

/**
 * 权限管理：左侧选用户/角色，右侧看权限清单并授予/回收。
 * SQL 全部由后端按方言生成，前端只提交结构化参数。
 */
export default function PrivilegePanel({ connId, dbType, open, onClose, database, schema }: Props) {
  const { message } = App.useApp();
  const [loading, setLoading] = useState(false);
  const [grantees, setGrantees] = useState<Grantee[]>([]);
  const [grants, setGrants] = useState<Grant[]>([]);
  const [active, setActive] = useState<Grantee | null>(null);
  const [grantLoading, setGrantLoading] = useState(false);
  const [keyword, setKeyword] = useState("");

  // 授予表单
  const [privilege, setPrivilege] = useState("SELECT");
  const [scope, setScope] = useState<"table" | "schema">("table");
  const [objSchema, setObjSchema] = useState(schema ?? "");
  const [objTable, setObjTable] = useState("");
  const [withGrant, setWithGrant] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  // ClickHouse 权限清单同样以语句形式展示，表单只给到库/表粒度
  const isMySQL = dbType === "mysql" || dbType === "clickhouse";

  const loadGrantees = useCallback(async () => {
    setLoading(true);
    try {
      const info = await listPrivileges(connId);
      setGrantees(info.grantees);
    } catch {
      message.error("读取用户/角色列表失败");
    } finally {
      setLoading(false);
    }
  }, [connId, message]);

  const loadGrants = useCallback(
    async (g: Grantee) => {
      setGrantLoading(true);
      try {
        const info = await listPrivileges(connId, g.name, g.host);
        setGrants(info.grants);
      } catch {
        message.error("读取权限清单失败");
        setGrants([]);
      } finally {
        setGrantLoading(false);
      }
    },
    [connId, message]
  );

  useEffect(() => {
    if (!open) return;
    void loadGrantees();
  }, [open, loadGrantees]);

  useEffect(() => {
    setObjSchema(schema ?? "");
  }, [schema]);

  const pick = (g: Grantee) => {
    setActive(g);
    void loadGrants(g);
  };

  const submit = async (revoke: boolean) => {
    if (!active) {
      message.warning("请先在左侧选择用户或角色");
      return;
    }
    if (scope === "table" && !objTable.trim()) {
      message.warning("请选择要授权的表");
      return;
    }
    setSubmitting(true);
    try {
      const sql = await changePrivilege(connId, {
        grantee: active.name,
        host: active.host,
        privilege,
        database: database || undefined,
        schema: objSchema || undefined,
        table: scope === "table" ? objTable.trim() : undefined,
        withGrant,
        revoke,
      });
      message.success(
        <span>
          {revoke ? "已回收" : "已授予"}
          <code className="ml-1 font-mono text-xs">{sql}</code>
        </span>
      );
      void loadGrants(active);
    } catch {
      message.error(revoke ? "回收失败" : "授予失败");
    } finally {
      setSubmitting(false);
    }
  };

  const revokeOne = async (row: Grant) => {
    if (!active) return;
    // PG/达梦 的行是 模式.表 + 权限，直接按行回收
    const [sc, tb] = row.object.includes(".") ? row.object.split(".", 2) : ["", row.object];
    try {
      const sql = await changePrivilege(connId, {
        grantee: active.name,
        host: active.host,
        privilege: row.privilege || privilege,
        database: database || undefined,
        schema: objSchema || sc,
        table: tb,
        revoke: true,
      });
      message.success(
        <span>
          已回收
          <code className="ml-1 font-mono text-xs">{sql}</code>
        </span>
      );
      void loadGrants(active);
    } catch {
      message.error("回收失败");
    }
  };

  const filtered = useMemo(() => {
    const kw = keyword.trim().toLowerCase();
    if (!kw) return grantees;
    return grantees.filter((g) => g.name.toLowerCase().includes(kw));
  }, [grantees, keyword]);

  return (
    <Drawer
      open={open}
      onClose={onClose}
      width={880}
      title={
        <span className="flex items-center gap-2">
          <ShieldCheck className="h-4 w-4" />
          权限管理
        </span>
      }
      destroyOnHidden
    >
      <div className="flex h-full min-h-0 gap-4">
        {/* 左：授权对象 */}
        <div className="flex w-56 shrink-0 flex-col">
          <Input
            size="small"
            placeholder="搜索用户 / 角色"
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            allowClear
          />
          <div className="mt-2 min-h-0 flex-1 overflow-auto rounded-lg border border-line">
            {loading ? (
              <div className="flex justify-center py-8">
                <Spin size="small" />
              </div>
            ) : filtered.length === 0 ? (
              <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="没有可授权的用户" />
            ) : (
              filtered.map((g) => {
                const label = g.host ? `${g.name}@${g.host}` : g.name;
                const on = active?.name === g.name && active?.host === g.host;
                return (
                  <button
                    key={label}
                    type="button"
                    onClick={() => pick(g)}
                    className={`flex w-full cursor-pointer items-center gap-2 border-b border-line-subtle px-2.5 py-2 text-left text-xs transition-colors last:border-b-0 ${
                      on
                        ? "bg-primary-subtle text-primary-light"
                        : "text-content hover:bg-surface-raised"
                    }`}
                  >
                    <UserRound className="h-3.5 w-3.5 shrink-0" />
                    <span className="truncate">{label}</span>
                    {g.note && (
                      <span className="ml-auto shrink-0 text-[10px] text-content-faint">
                        {g.note}
                      </span>
                    )}
                  </button>
                );
              })
            )}
          </div>
        </div>

        {/* 右：权限清单 + 授予表单 */}
        <div className="flex min-w-0 flex-1 flex-col">
          <div className="flex items-center justify-between">
            <h4 className="text-sm font-medium text-content">
              {active ? `${active.name}${active.host ? "@" + active.host : ""} 的权限` : "选择左侧用户查看权限"}
            </h4>
            <Button size="small" onClick={() => active && loadGrants(active)} disabled={!active}>
              刷新
            </Button>
          </div>

          <div className="mt-2 min-h-0 flex-1 overflow-auto">
            {!active ? (
              <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="尚未选择用户" />
            ) : grantLoading ? (
              <div className="flex justify-center py-8">
                <Spin size="small" />
              </div>
            ) : grants.length === 0 ? (
              <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="该用户暂无表级权限" />
            ) : isMySQL ? (
              <div className="space-y-1.5">
                {grants.map((g, i) => (
                  <pre
                    key={i}
                    className="overflow-auto rounded border border-line bg-surface p-2 font-mono text-[11px] text-content"
                  >
                    {g.object}
                  </pre>
                ))}
                <p className="pt-1 text-xs text-content-faint">
                  该类型的权限以语句形式展示；回收请在下方表单里选择同一权限与对象后点「回收」。
                </p>
              </div>
            ) : (
              <Table<Grant>
                size="small"
                rowKey={(r, i) => `${r.object}-${r.privilege}-${i}`}
                dataSource={grants}
                pagination={{ pageSize: 20, size: "small" }}
                columns={[
                  { title: "对象", dataIndex: "object", ellipsis: true },
                  { title: "权限", dataIndex: "privilege", width: 110 },
                  {
                    title: "可转授",
                    dataIndex: "grantable",
                    width: 80,
                    render: (v: string) => (v === "YES" || v === "true" ? "是" : "否"),
                  },
                  {
                    title: "",
                    width: 60,
                    render: (_v, row) => (
                      <Popconfirm
                        title="回收该权限？"
                        okText="回收"
                        cancelText="取消"
                        onConfirm={() => revokeOne(row)}
                      >
                        <Button size="small" type="text" danger icon={<Trash2 className="h-3.5 w-3.5" />} />
                      </Popconfirm>
                    ),
                  },
                ]}
              />
            )}
          </div>

          {/* 授予 / 回收表单 */}
          <div className="mt-3 shrink-0 rounded-lg border border-line bg-surface-panel p-3">
            <p className="mb-2 text-xs font-medium text-content-secondary">授予 / 回收</p>
            <div className="flex flex-wrap items-center gap-2">
              <Select
                size="small"
                value={privilege}
                onChange={setPrivilege}
                options={PRIVILEGES.map((p) => ({ value: p, label: p }))}
                className="w-32"
              />
              <Select
                size="small"
                value={scope}
                onChange={(v) => setScope(v)}
                options={[
                  { value: "table", label: "表" },
                  { value: "schema", label: "整个模式" },
                ]}
                className="w-28"
                disabled={isMySQL}
              />
              <Input
                size="small"
                placeholder={isMySQL ? "库名（默认当前库）" : "模式"}
                value={objSchema}
                onChange={(e) => setObjSchema(e.target.value)}
                className="w-36"
                disabled={isMySQL && !!database}
              />
              {scope === "table" && (
                <Input
                  size="small"
                  placeholder="表名"
                  value={objTable}
                  onChange={(e) => setObjTable(e.target.value)}
                  className="w-44"
                />
              )}
              <label className="flex items-center gap-1.5 text-xs text-content-secondary">
                <Checkbox
                  checked={withGrant}
                  onChange={(e) => setWithGrant(e.target.checked)}
                />
                可转授
              </label>
              <div className="ml-auto flex items-center gap-2">
                <Button
                  size="small"
                  type="primary"
                  loading={submitting}
                  disabled={!active}
                  onClick={() => submit(false)}
                >
                  授予
                </Button>
                <Popconfirm
                  title="确认回收该权限？"
                  okText="回收"
                  cancelText="取消"
                  onConfirm={() => submit(true)}
                >
                  <Button size="small" danger disabled={!active} loading={submitting}>
                    回收
                  </Button>
                </Popconfirm>
              </div>
            </div>
            <p className="mt-2 text-[11px] text-content-faint">
              权限语句由后端按数据库类型生成并执行，同时写入审计日志。
            </p>
          </div>
        </div>
      </div>
    </Drawer>
  );
}
