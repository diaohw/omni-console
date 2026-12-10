import { toastError } from "../../lib/toast";
import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, Plus, Save } from "lucide-react";
import {
  App,
  Button,
  Checkbox,
  Input,
  InputNumber,
  Modal,
  Select,
  Switch,
  Tabs,
  TreeSelect,
} from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import { useCreateConnection, useUpdateConnection } from "../../hooks/useConnections";
import { CONN_TYPE_OPTIONS } from "../../api/client";
import { createGroup, listGroups } from "../../api/groups";
import BrandIcon from "../../components/ui/BrandIcon";
import { CATEGORY_OPTIONS } from "../../components/ui/typeMeta";
import { cn } from "../../lib/cn";
import type {
  AdvancedConfig,
  ConnConfig,
  ConnType,
  GroupInfo,
  HTTPConfig,
  SSLConfig,
} from "../../types";

const DEFAULT_PORT: Record<string, number> = {
  mysql: 3306,
  postgresql: 5432,
  dm: 5236,
  redis: 6379,
  mongodb: 27017,
  elasticsearch: 9200,
  kafka: 9092,
  rabbitmq: 5672,
  zookeeper: 2181,
  ssh: 22,
};

// 数据库类：使用「常规 / 选项 / 高级」三组配置 + 独立表 db_connection
const DB_TYPES: ConnType[] = ["mysql", "postgresql", "dm"];

// 大类型 → 默认具体类型
const CATEGORY_DEFAULT_TYPE: Record<string, ConnType> = {
  database: "mysql",
  redis: "redis",
  mongodb: "mongodb",
  elasticsearch: "elasticsearch",
  kafka: "kafka",
  rabbitmq: "rabbitmq",
  zookeeper: "zookeeper",
  ssh: "ssh",
};

// 具体类型 → 大类型
function categoryOf(t: ConnType): string {
  return DB_TYPES.includes(t) ? "database" : t;
}

const emptySSL = (): SSLConfig => ({ enabled: false, mode: "preferred" });
const emptyHTTP = (): HTTPConfig => ({ enabled: false, host: "", port: 8080 });
const emptyAdvanced = (): AdvancedConfig => ({
  charset: "utf8mb4",
  connectTimeout: 30,
  readTimeout: 30,
  writeTimeout: 30,
  keepalive: 240,
});

const emptyForm = (type: ConnType = "mysql"): ConnConfig => ({
  id: "",
  name: "",
  category: categoryOf(type),
  type,
  host: "",
  port: DEFAULT_PORT[type] ?? 3306,
  user: "",
  password: "",
  database: "",
  groupId: "default",
  group: "默认分组",
  tags: [],
  rememberPassword: true,
  readOnly: false,
  sshEnabled: false,
  ssl: emptySSL(),
  http: emptyHTTP(),
  advanced: emptyAdvanced(),
});

export default function ConnectionEditPage() {
  const { message } = App.useApp();
  const { id } = useParams<{ id: string }>();
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();
  const connections = useConnectionStore((s) => s.connections);
  const createConn = useCreateConnection();
  const updateConn = useUpdateConnection();

  const isEdit = !!id;
  const categoryParam = searchParams.get("category") || "";
  const typeParam =
    (searchParams.get("type") as ConnType) ||
    CATEGORY_DEFAULT_TYPE[categoryParam] ||
    "mysql";
  const existing = useMemo(
    () => (id ? connections.find((c) => c.id === id) : undefined),
    [id, connections]
  );

  const [form, setForm] = useState<ConnConfig>(() => emptyForm(typeParam));
  const [saving, setSaving] = useState(false);
  const [groups, setGroups] = useState<GroupInfo[]>([]);

  useEffect(() => {
    listGroups()
      .then(setGroups)
      .catch((e) => toastError("加载分组失败", e));
  }, []);

  // 编辑模式：回填表单（补齐数据库扩展默认值）
  useEffect(() => {
    if (existing) {
      setForm({
        ...existing,
        rememberPassword: existing.rememberPassword ?? true,
        readOnly: existing.readOnly ?? false,
        sshEnabled: existing.sshEnabled ?? !!existing.sshHost,
        ssl: existing.ssl ?? emptySSL(),
        http: existing.http ?? emptyHTTP(),
        advanced: existing.advanced ?? emptyAdvanced(),
      });
    }
  }, [existing]);

  const isDb = form.category === "database" || DB_TYPES.includes(form.type);

  // 切换大类（新建时在页头选，编辑时也允许换类型）：保留名称/主机/凭据，只换类型与默认端口
  const switchCategory = (cat: string) => {
    const t = (CATEGORY_DEFAULT_TYPE[cat] ?? "mysql") as ConnType;
    setForm((f) => ({ ...f, type: t, category: cat, port: DEFAULT_PORT[t] ?? f.port }));
  };
  const activeCategory = DB_TYPES.includes(form.type) ? "database" : form.category;

  const back = () => navigate("/connections");

  const onTypeChange = (v: string) => {
    const t = v as ConnType;
    setForm((f) => ({
      ...f,
      type: t,
      category: categoryOf(t),
      port: DEFAULT_PORT[v] ?? f.port,
    }));
  };

  const save = () => {
    if (!form.name.trim() || !form.host.trim()) {
      message.warning("请填写名称与主机地址");
      return;
    }
    const isNew = !form.id;
    const payload: ConnConfig = {
      ...form,
      id: form.id || `${Date.now()}`,
      createdAt: form.createdAt || new Date().toISOString(),
      updatedAt: new Date().toISOString(),
    };
    // SSH 未启用则清空，避免保存无效配置
    if (!payload.sshEnabled) {
      payload.sshHost = "";
      payload.sshPort = 0;
      payload.sshUser = "";
      payload.sshPass = "";
    }

    setSaving(true);

    const mutation = isNew ? createConn.mutateAsync(payload) : updateConn.mutateAsync(payload);
    mutation
      .then(() => {
        message.success("连接已保存");
        navigate("/connections");
      })
      .catch((e) => {
        toastError("同步到引擎失败", e);
        message.error(e?.response?.data?.error || "保存失败：引擎未就绪或连接参数不正确");
      })
      .finally(() => setSaving(false));
  };

  // 编辑模式下连接不存在
  if (isEdit && connections.length > 0 && !existing) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-4 p-8">
        <p className="text-sm text-content-muted">连接不存在或已被删除</p>
        <Button onClick={back}>返回列表</Button>
      </div>
    );
  }

  return (
    <div className="mx-auto max-w-4xl p-6">
      {/* 顶部：返回 + 标题 */}
      <div className="mb-6 flex items-center gap-3">
        <button
          type="button"
          onClick={back}
          className="flex h-9 w-9 cursor-pointer items-center justify-center rounded-lg border border-line text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
          aria-label="返回"
          title="返回连接列表"
        >
          <ArrowLeft className="h-4 w-4" />
        </button>
        <div>
          <h1 className="text-xl font-semibold text-content">
            {isEdit ? "编辑连接" : "新建连接"}
          </h1>
          <p className="mt-0.5 text-sm text-content-muted">
            {CONN_TYPE_OPTIONS.find((o) => o.value === form.type)?.label ?? form.type}
            {isDb ? " · 数据库连接（含 SSL / SSH / HTTP / 高级参数）" : ""}
          </p>
        </div>
      </div>

      {/* 连接类型：在这里选，不再靠前置弹窗，少一次跳转也不会有误触 */}
      <div className="mb-4 rounded-xl border border-line bg-surface-panel p-3">
        <div className="mb-2 text-[11px] font-medium uppercase tracking-[0.08em] text-content-faint">
          连接类型
        </div>
        <div className="grid grid-cols-4 gap-2 sm:grid-cols-8">
          {CATEGORY_OPTIONS.map((opt) => {
            const active = activeCategory === opt.value;
            return (
              <button
                key={opt.value}
                type="button"
                onClick={() => switchCategory(opt.value)}
                aria-pressed={active}
                className={cn(
                  "flex cursor-pointer flex-col items-center gap-1.5 rounded-lg border p-2 transition-colors",
                  active
                    ? "border-primary/50 bg-surface-raised ring-1 ring-primary/25"
                    : "border-line hover:border-primary/35 hover:bg-surface-raised"
                )}
              >
                <BrandIcon type={opt.value} size={20} />
                <span
                  className={cn(
                    "text-[11px] leading-4",
                    active ? "font-medium text-content" : "text-content-muted"
                  )}
                >
                  {opt.label}
                </span>
              </button>
            );
          })}
        </div>
      </div>

      <div className="rounded-xl border border-line bg-surface-panel p-6">
        {isDb ? (
          <Tabs
            destroyInactiveTabPane={false}
            items={[
              {
                key: "general",
                label: "常规",
                children: (
                  <GeneralTab
                    form={form}
                    setForm={setForm}
                    onTypeChange={onTypeChange}
                    groups={groups}
                    setGroups={setGroups}
                  />
                ),
              },
              {
                key: "ssl",
                label: "SSL",
                children: <SSLTab form={form} setForm={setForm} />,
              },
              {
                key: "ssh",
                label: "SSH",
                children: <SSHTab form={form} setForm={setForm} />,
              },
              {
                key: "http",
                label: "HTTP",
                children: <HTTPTab form={form} setForm={setForm} />,
              },
              {
                key: "advanced",
                label: "高级",
                children: <AdvancedTab form={form} setForm={setForm} />,
              },
            ]}
          />
        ) : (
          <StandardForm
            form={form}
            setForm={setForm}
            groups={groups}
            setGroups={setGroups}
          />
        )}

        {/* 底部操作 */}
        <div className="mt-6 flex items-center justify-end gap-2 border-t border-line pt-5">
          <Button onClick={back}>取消</Button>
          <Button
            type="primary"
            icon={<Save className="h-4 w-4" />}
            loading={saving}
            onClick={save}
          >
            保存
          </Button>
        </div>
      </div>
    </div>
  );
}

// ---------------- 常规 ----------------
function GeneralTab({
  form,
  setForm,
  onTypeChange,
  groups,
  setGroups,
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
  onTypeChange: (v: string) => void;
  groups: GroupInfo[];
  setGroups: React.Dispatch<React.SetStateAction<GroupInfo[]>>;
}) {
  return (
    <div className="space-y-5">
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="名称">
          <Input
            value={form.name}
            placeholder="例如：生产 MySQL"
            onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
          />
        </Field>
        <Field label="数据库类型">
          <Select
            value={form.type}
            options={[
              { label: "MySQL", value: "mysql" },
              { label: "PostgreSQL", value: "postgresql" },
              { label: "达梦 DM", value: "dm" },
            ]}
            onChange={(v) => onTypeChange(v as string)}
            style={{ width: "100%" }}
          />
        </Field>
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="主机">
          <Input
            value={form.host}
            placeholder="127.0.0.1"
            onChange={(e) => setForm((f) => ({ ...f, host: e.target.value }))}
          />
        </Field>
        <Field label="端口">
          <InputNumber
            value={form.port}
            min={1}
            max={65535}
            onChange={(v) => setForm((f) => ({ ...f, port: v ?? f.port }))}
            style={{ width: "100%" }}
          />
        </Field>
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="用户名">
          <Input
            value={form.user}
            onChange={(e) => setForm((f) => ({ ...f, user: e.target.value }))}
          />
        </Field>
        <Field label="密码">
          <Input.Password
            value={form.password}
            onChange={(e) => setForm((f) => ({ ...f, password: e.target.value }))}
          />
        </Field>
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="数据库（可选）">
          <Input
            value={form.database}
            placeholder="默认数据库名"
            onChange={(e) => setForm((f) => ({ ...f, database: e.target.value }))}
          />
        </Field>
        <GroupField
          form={form}
          setForm={setForm}
          groups={groups}
          setGroups={setGroups}
        />
      </div>

      <Checkbox
        checked={form.rememberPassword ?? true}
        onChange={(e) => setForm((f) => ({ ...f, rememberPassword: e.target.checked }))}
      >
        记住密码
      </Checkbox>
      <Checkbox
        checked={form.readOnly ?? false}
        onChange={(e) => setForm((f) => ({ ...f, readOnly: e.target.checked }))}
      >
        只读连接（禁止执行写操作）
      </Checkbox>
    </div>
  );
}

// ---------------- 启用开关卡片 ----------------
function EnableCard({
  title,
  desc,
  checked,
  onChange,
}: {
  title: string;
  desc: string;
  checked: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <div className="flex items-center justify-between rounded-lg border border-line bg-surface p-4">
      <div>
        <div className="text-sm font-medium text-content">{title}</div>
        <div className="mt-0.5 text-xs text-content-muted">{desc}</div>
      </div>
      <Switch checked={checked} onChange={onChange} />
    </div>
  );
}

// ---------------- SSL ----------------
function SSLTab({
  form,
  setForm,
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
}) {
  const ssl = form.ssl ?? emptySSL();
  const patch = (p: Partial<SSLConfig>) =>
    setForm((f) => ({ ...f, ssl: { ...(f.ssl ?? emptySSL()), ...p } }));
  const disabled = !ssl.enabled;

  return (
    <div className="space-y-5">
      <EnableCard
        title="SSL 加密"
        desc="启用后使用 SSL/TLS 加密连接数据库"
        checked={ssl.enabled}
        onChange={(v) => patch({ enabled: v })}
      />
      <Field label="SSL 模式">
        <Select
          value={ssl.mode || "preferred"}
          onChange={(v) => patch({ mode: v })}
          disabled={disabled}
          style={{ width: "100%" }}
          options={[
            { label: "Preferred（优先）", value: "preferred" },
            { label: "Required（必需）", value: "required" },
            { label: "Verify CA（校验 CA）", value: "verify-ca" },
            { label: "Verify Full（完全校验）", value: "verify-full" },
            { label: "Disabled（禁用）", value: "disabled" },
          ]}
        />
      </Field>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <CertUpload
          label="CA 证书"
          value={ssl.ca}
          fileName={ssl.caName}
          disabled={disabled}
          onChange={(content, name) => patch({ ca: content, caName: name })}
        />
        <CertUpload
          label="客户端证书"
          value={ssl.cert}
          fileName={ssl.certName}
          disabled={disabled}
          onChange={(content, name) => patch({ cert: content, certName: name })}
        />
        <CertUpload
          label="客户端私钥"
          value={ssl.key}
          fileName={ssl.keyName}
          disabled={disabled}
          onChange={(content, name) => patch({ key: content, keyName: name })}
        />
      </div>
    </div>
  );
}

// ---------------- SSH ----------------
function SSHTab({
  form,
  setForm,
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
}) {
  const enabled = form.sshEnabled ?? !!form.sshHost;
  const disabled = !enabled;

  return (
    <div className="space-y-5">
      <EnableCard
        title="SSH 隧道"
        desc="通过跳板机转发连接数据库"
        checked={enabled}
        onChange={(v) => setForm((f) => ({ ...f, sshEnabled: v }))}
      />
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="跳板机主机">
          <Input
            value={form.sshHost}
            placeholder="192.168.1.1"
            onChange={(e) => setForm((f) => ({ ...f, sshHost: e.target.value }))}
            disabled={disabled}
          />
        </Field>
        <Field label="跳板机端口">
          <InputNumber
            value={form.sshPort}
            min={1}
            max={65535}
            onChange={(v) => setForm((f) => ({ ...f, sshPort: v ?? 22 }))}
            disabled={disabled}
            style={{ width: "100%" }}
          />
        </Field>
      </div>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="跳板机用户">
          <Input
            value={form.sshUser}
            onChange={(e) => setForm((f) => ({ ...f, sshUser: e.target.value }))}
            disabled={disabled}
          />
        </Field>
        <Field label="跳板机密码">
          <Input.Password
            value={form.sshPass}
            onChange={(e) => setForm((f) => ({ ...f, sshPass: e.target.value }))}
            disabled={disabled}
          />
        </Field>
      </div>
    </div>
  );
}

// ---------------- HTTP ----------------
function HTTPTab({
  form,
  setForm,
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
}) {
  const http = form.http ?? emptyHTTP();
  const patch = (p: Partial<HTTPConfig>) =>
    setForm((f) => ({ ...f, http: { ...(f.http ?? emptyHTTP()), ...p } }));
  const disabled = !http.enabled;

  return (
    <div className="space-y-5">
      <EnableCard
        title="HTTP 隧道"
        desc="通过 HTTP 代理隧道连接数据库"
        checked={http.enabled}
        onChange={(v) => patch({ enabled: v })}
      />
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="HTTP 主机">
          <Input
            value={http.host}
            placeholder="proxy.example.com"
            onChange={(e) => patch({ host: e.target.value })}
            disabled={disabled}
          />
        </Field>
        <Field label="HTTP 端口">
          <InputNumber
            value={http.port}
            min={1}
            max={65535}
            onChange={(v) => patch({ port: v ?? 8080 })}
            disabled={disabled}
            style={{ width: "100%" }}
          />
        </Field>
      </div>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="HTTP 用户">
          <Input
            value={http.user}
            onChange={(e) => patch({ user: e.target.value })}
            disabled={disabled}
          />
        </Field>
        <Field label="HTTP 密码">
          <Input.Password
            value={http.password}
            onChange={(e) => patch({ password: e.target.value })}
            disabled={disabled}
          />
        </Field>
      </div>
    </div>
  );
}

// ---------------- 高级（连接参数）----------------
function AdvancedTab({
  form,
  setForm,
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
}) {
  const adv = form.advanced ?? emptyAdvanced();
  const patch = (p: Partial<AdvancedConfig>) =>
    setForm((f) => ({ ...f, advanced: { ...(f.advanced ?? emptyAdvanced()), ...p } }));

  return (
    <div className="space-y-5">
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="客户端字符集">
          <Select
            value={adv.charset || "utf8mb4"}
            onChange={(v) => patch({ charset: v })}
            style={{ width: "100%" }}
            options={[
              { label: "utf8mb4（推荐）", value: "utf8mb4" },
              { label: "utf8", value: "utf8" },
              { label: "gbk", value: "gbk" },
              { label: "latin1", value: "latin1" },
            ]}
          />
        </Field>
        <Field label="保持连接间隔（秒）">
          <InputNumber
            value={adv.keepalive}
            min={0}
            max={86400}
            onChange={(v) => patch({ keepalive: v ?? 0 })}
            style={{ width: "100%" }}
          />
        </Field>
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <Field label="连接超时（秒）">
          <InputNumber
            value={adv.connectTimeout}
            min={0}
            max={3600}
            onChange={(v) => patch({ connectTimeout: v ?? 0 })}
            style={{ width: "100%" }}
          />
        </Field>
        <Field label="读取超时（秒）">
          <InputNumber
            value={adv.readTimeout}
            min={0}
            max={3600}
            onChange={(v) => patch({ readTimeout: v ?? 0 })}
            style={{ width: "100%" }}
          />
        </Field>
        <Field label="写入超时（秒）">
          <InputNumber
            value={adv.writeTimeout}
            min={0}
            max={3600}
            onChange={(v) => patch({ writeTimeout: v ?? 0 })}
            style={{ width: "100%" }}
          />
        </Field>
      </div>

      </div>
  );
}

// ---------------- 非数据库类型（简版）----------------
function StandardForm({
  form,
  setForm,
  groups,
  setGroups,
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
  groups: GroupInfo[];
  setGroups: React.Dispatch<React.SetStateAction<GroupInfo[]>>;
}) {
  return (
    <div className="space-y-5">
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="名称">
          <Input
            value={form.name}
            onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
          />
        </Field>
        {/* 类型只由页头那行图标决定，这里只做只读回显，避免两个入口互相打架 */}
        <Field label="类型">
          <div className="flex h-8 items-center gap-2 rounded-lg border border-line bg-surface-sunken px-2.5 text-[13px] text-content-muted">
            <BrandIcon type={form.type} size={14} />
            {CONN_TYPE_OPTIONS.find((o) => o.value === form.type)?.label ?? form.type}
          </div>
        </Field>
      </div>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="主机">
          <Input
            value={form.host}
            placeholder="127.0.0.1"
            onChange={(e) => setForm((f) => ({ ...f, host: e.target.value }))}
          />
        </Field>
        <Field label="端口">
          <InputNumber
            value={form.port}
            min={1}
            max={65535}
            onChange={(v) => setForm((f) => ({ ...f, port: v ?? f.port }))}
            style={{ width: "100%" }}
          />
        </Field>
      </div>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="用户名">
          <Input
            value={form.user}
            onChange={(e) => setForm((f) => ({ ...f, user: e.target.value }))}
          />
        </Field>
        <Field label="密码">
          <Input.Password
            value={form.password}
            onChange={(e) => setForm((f) => ({ ...f, password: e.target.value }))}
          />
        </Field>
      </div>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="数据库 / 索引 / VHost（可选）">
          <Input
            value={form.database}
            onChange={(e) => setForm((f) => ({ ...f, database: e.target.value }))}
          />
        </Field>
        <GroupField
          form={form}
          setForm={setForm}
          groups={groups}
          setGroups={setGroups}
        />
      </div>
      <Checkbox
        checked={form.rememberPassword ?? true}
        onChange={(e) => setForm((f) => ({ ...f, rememberPassword: e.target.checked }))}
      >
        记住密码
      </Checkbox>
      <Checkbox
        checked={form.readOnly ?? false}
        onChange={(e) => setForm((f) => ({ ...f, readOnly: e.target.checked }))}
      >
        只读连接（禁止执行写操作）
      </Checkbox>
    </div>
  );
}

// 构建分组树（TreeSelect 用）
interface GroupTreeNode {
  title: string;
  value: string;
  children?: GroupTreeNode[];
}

function buildGroupTree(groups: GroupInfo[], parentID = ""): GroupTreeNode[] {
  return groups
    .filter((g) => (g.parentId ?? "") === parentID)
    .map<GroupTreeNode>((g) => {
      const kids = buildGroupTree(groups, g.id);
      const node: GroupTreeNode = { title: g.name, value: g.id };
      if (kids.length) node.children = kids;
      return node;
    });
}

// 证书文件上传（读取为 PEM 文本，存到配置中而非文件路径）
function CertUpload({
  label,
  value,
  fileName,
  onChange,
  disabled,
}: {
  label: string;
  value?: string;
  fileName?: string;
  onChange: (content: string, name: string) => void;
  disabled?: boolean;
}) {
  const ref = useRef<HTMLInputElement>(null);

  const onFile = (e: React.ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0];
    if (!f) return;
    const reader = new FileReader();
    reader.onload = () => onChange(String(reader.result ?? ""), f.name);
    reader.readAsText(f);
    e.target.value = ""; // 允许重复选择同一文件
  };

  return (
    <div>
      <label className="mb-1.5 block text-sm text-content-secondary">{label}</label>
      <input
        ref={ref}
        type="file"
        accept=".pem,.crt,.cer,.key,.txt"
        className="hidden"
        onChange={onFile}
      />
      <div className="flex items-center gap-2">
        <Button size="small" disabled={disabled} onClick={() => ref.current?.click()}>
          选择文件
        </Button>
        {value && (
          <Button
            size="small"
            type="text"
            danger
            disabled={disabled}
            onClick={() => onChange("", "")}
          >
            清除
          </Button>
        )}
      </div>
      <div
        className="mt-1 truncate text-xs text-content-muted"
        title={fileName || undefined}
      >
        {value
          ? `${fileName || "已加载"}（${value.length} 字符）`
          : "未选择文件"}
      </div>
    </div>
  );
}

// 分组选择（树形）+ 新建分组
function GroupField({
  form,
  setForm,
  groups,
  setGroups,
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
  groups: GroupInfo[];
  setGroups: React.Dispatch<React.SetStateAction<GroupInfo[]>>;
}) {
  const { message } = App.useApp();
  const [visible, setVisible] = useState(false);
  const [name, setName] = useState("");
  const [parent, setParent] = useState("");

  const create = () => {
    const n = name.trim();
    if (!n) {
      message.warning("请输入分组名称");
      return;
    }
    createGroup(n, parent)
      .then((g) => {
        message.success("分组已创建");
        setGroups((s) => [...s, g]);
        setForm((f) => ({ ...f, groupId: g.id, group: g.name }));
        setVisible(false);
        setName("");
        setParent("");
      })
      .catch((e) => {
        toastError("创建分组失败", e);
      });
  };

  return (
    <div>
      <label className="mb-1.5 block text-sm text-content-secondary">分组</label>
      <div className="flex gap-2">
        <TreeSelect
          value={form.groupId || "default"}
          treeData={buildGroupTree(groups)}
          treeDefaultExpandAll
          onChange={(v) => {
            const g = groups.find((x) => x.id === v);
            setForm((f) => ({ ...f, groupId: v as string, group: g?.name ?? "" }));
          }}
          style={{ flex: 1 }}
        />
        <Button
          icon={<Plus className="h-4 w-4" />}
          onClick={() => setVisible(true)}
          title="新建分组"
        />
      </div>

      <Modal
        open={visible}
        title="新建分组"
        onCancel={() => setVisible(false)}
        onOk={create}
        okText="创建"
        destroyOnHidden
      >
        <div className="space-y-4 pt-2">
          <div>
            <label className="mb-1.5 block text-sm text-content-secondary">分组名称</label>
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="如：生产环境"
            />
          </div>
          <div>
            <label className="mb-1.5 block text-sm text-content-secondary">
              父分组（可选）
            </label>
            <TreeSelect
              value={parent}
              treeData={buildGroupTree(groups)}
              treeDefaultExpandAll
              allowClear
              placeholder="不选则为根级分组"
              onChange={(v) => setParent(v ?? "")}
              style={{ width: "100%" }}
            />
          </div>
        </div>
      </Modal>
    </div>
  );
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <label className="mb-1.5 block text-sm text-content-secondary">{label}</label>
      {children}
    </div>
  );
}
