import { toastError, errText } from "../../lib/toast";
import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import {
  ArrowLeft,
  CheckCircle2,
  Loader2,
  Plus,
  PlugZap,
  Save,
  XCircle,
} from "lucide-react";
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
import { testConnection } from "../../api/connections";
import BrandIcon from "../../components/ui/BrandIcon";
import PageHeader from "../../components/ui/PageHeader";
import { CATEGORY_OPTIONS, MQ_SUBTYPES } from "../../components/ui/typeMeta";
import { cn } from "../../lib/cn";
import { hostWithPorts } from "../../lib/connAddr";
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
  clickhouse: 8123,
  dm: 5236,
  redis: 6379,
  mongodb: 27017,
  elasticsearch: 9200,
  influxdb: 8086,
  kafka: 9092,
  rabbitmq: 5672,
  rocketmq: 8081,
  mqtt: 18083,
  zookeeper: 2181,
  ssh: 22,
};

// 数据库类：使用「常规 / 选项 / 高级」三组配置 + 独立表 db_connection
const DB_TYPES: ConnType[] = ["mysql", "postgresql", "clickhouse", "dm"];

// 消息队列大类下的子类（与 typeMeta 的 MQ_SUBTYPES 对应）
const MQ_TYPES: ConnType[] = ["kafka", "rabbitmq", "rocketmq", "mqtt"];

/** 下拉选项标签：左侧品牌 logo + 右侧名称 */
function TypeOptionLabel({ type, label }: { type: string; label: string }) {
  return (
    <span className="flex items-center gap-2">
      <BrandIcon type={type} size={14} />
      <span>{label}</span>
    </span>
  );
}

// 大类型 → 默认具体类型
const CATEGORY_DEFAULT_TYPE: Record<string, ConnType> = {
  database: "mysql",
  redis: "redis",
  mongodb: "mongodb",
  elasticsearch: "elasticsearch",
  timeseries: "influxdb",
  mq: "kafka",
  zookeeper: "zookeeper",
  ssh: "ssh",
};

/** 具体类型 → 大类型 */
function categoryOf(t: ConnType): string {
  if (DB_TYPES.includes(t)) return "database";
  if (MQ_TYPES.includes(t)) return "mq";
  if (t === "influxdb") return "timeseries";
  return t;
}

/**
 * 「库名」这个字段在各能力域里含义完全不同，只有真正有意义的类型才显示：
 * Redis 是 DB 索引、MongoDB 是认证库、ES 是默认索引、RabbitMQ 是 VHost；
 * Kafka / ZooKeeper / SSH 没有对应概念，一律不显示（之前统一叫「数据库 / 索引 / VHost」是 bug）。
 */
const DATA_SCOPE: Partial<
  Record<ConnType, { label: string; placeholder: string; help?: string; numeric?: boolean }>
> = {
  redis: {
    label: "DB 索引",
    placeholder: "0",
    help: "0-15，留空默认 0；不同索引的数据互相隔离",
    numeric: true,
  },
  mongodb: {
    label: "认证数据库",
    placeholder: "admin",
    help: "用于校验账号的库，留空默认 admin",
  },
  elasticsearch: {
    label: "默认索引",
    placeholder: "my-index",
    help: "进入工作台后默认展开的索引，留空则不预选",
  },
  rabbitmq: {
    label: "VHost",
    placeholder: "/",
    help: "留空为默认虚拟主机 /",
  },
  rocketmq: {
    label: "默认消费组",
    placeholder: "omni-console-consumer",
    help: "消息浏览时使用的消费组，留空则用默认组",
  },
};

const SASL_MECHANISMS = [
  { label: "PLAIN（默认）", value: "plain" },
  { label: "SCRAM-SHA-256", value: "scram-sha-256" },
  { label: "SCRAM-SHA-512", value: "scram-sha-512" },
  { label: "OAUTHBEARER", value: "oauthbearer" },
  { label: "Kerberos (GSSAPI)", value: "kerberos" },
  { label: "无认证（免密码集群）", value: "none" },
];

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
  clearSecrets: [],
});

/** 服务端已保存密钥时输入框的统一提示：不回填明文/占位符，留空即保持不变。 */
const SECRET_HINT = "已设置，留空保持不变";

/** 请求中是否已标记清除某个敏感字段（password / sshPass / sslKey / httpPassword / extra:<key>）。 */
const isMarkedClear = (form: ConnConfig, name: string) => (form.clearSecrets ?? []).includes(name);

/** 服务端响应是否表明 extra 中的某个敏感键已保存。 */
const hasSavedExtra = (form: ConnConfig, key: string) =>
  !!form.secretsSet?.extra?.includes(key);

/** 在 clearSecrets 中增删一个清除标记，保留其它字段的标记。 */
function toggleClearSecret(
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>,
  name: string,
  clear: boolean
) {
  setForm((f) => {
    const rest = (f.clearSecrets ?? []).filter((k) => k !== name);
    return { ...f, clearSecrets: clear ? [...rest, name] : rest };
  });
}

/** 更新密码类输入框：输入了新值就撤销该字段的「清除已保存密钥」标记，避免界面自相矛盾。 */
function setSecretField(
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>,
  key: "password" | "sshPass",
  value: string
) {
  setForm((f) => ({
    ...f,
    [key]: value,
    clearSecrets: value ? (f.clearSecrets ?? []).filter((k) => k !== key) : f.clearSecrets,
  }));
}

/** 已保存密钥的提示行：告诉用户留空保持不变，并提供显式清除入口。 */
function SecretHint({
  saved,
  clear,
  clearLabel,
  disabled,
  onClearChange,
}: {
  saved?: boolean;
  clear: boolean;
  clearLabel: string;
  disabled?: boolean;
  onClearChange: (v: boolean) => void;
}) {
  if (!saved) return null;
  return (
    <div className="mt-1 flex items-center justify-between gap-2 text-[11px] leading-4 text-content-faint">
      <span>{SECRET_HINT}</span>
      <Checkbox
        checked={clear}
        disabled={disabled}
        onChange={(e) => onClearChange(e.target.checked)}
        className="text-xs"
      >
        {clearLabel}
      </Checkbox>
    </div>
  );
}

type TestState = { ok: boolean; text: string; ms: number };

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
  const [testing, setTesting] = useState(false);
  const [testState, setTestState] = useState<TestState | null>(null);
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
        // 老数据 category 可能还是 kafka/rabbitmq，回填时归一到 mq 大类
        category: categoryOf(existing.type),
        // Kafka 的老配置把端口存在 port 里，回填时并进地址，免得一进来就提示缺端口
        host: existing.type === "kafka" ? hostWithPorts(existing.host, existing.port, ",") : existing.host,
        rememberPassword: existing.rememberPassword ?? true,
        readOnly: existing.readOnly ?? false,
        sshEnabled: existing.sshEnabled ?? !!existing.sshHost,
        ssl: existing.ssl ?? emptySSL(),
        http: existing.http ?? emptyHTTP(),
        advanced: existing.advanced ?? emptyAdvanced(),
        // 每次进入编辑页都从「保留已存密钥」开始；响应中的 secretsSet 随之保留。
        clearSecrets: [],
      });
    }
  }, [existing]);

  const isDb = form.category === "database" || DB_TYPES.includes(form.type);
  const isKafka = form.type === "kafka";
  // 非数据库类型里，除 SSH 本身外都支持 TLS 与 SSH 隧道（Redis / MongoDB / ES / Kafka / RabbitMQ / ZooKeeper）
  const hasNetTabs = !isDb && form.type !== "ssh";
  const typeLabel =
    CONN_TYPE_OPTIONS.find((o) => o.value === form.type)?.label ?? form.type;
  const activeCategory = DB_TYPES.includes(form.type)
    ? "database"
    : MQ_TYPES.includes(form.type)
      ? "mq"
      : form.category;

  const back = () => navigate("/connections");

  // 切换大类（新建时在页头选，编辑时也允许换类型）：保留名称/主机/凭据，
  // 只换类型与默认端口；库名/索引/VHost 的语义随类型变化，必须清空避免张冠李戴。
  const switchCategory = (cat: string) => {
    const t = (CATEGORY_DEFAULT_TYPE[cat] ?? "mysql") as ConnType;
    setTestState(null);
    setForm((f) => ({
      ...f,
      type: t,
      category: cat,
      port: DEFAULT_PORT[t] ?? f.port,
      database: "",
    }));
  };

  const onTypeChange = (v: string) => {
    const t = v as ConnType;
    setTestState(null);
    setForm((f) => ({
      ...f,
      type: t,
      category: categoryOf(t),
      port: DEFAULT_PORT[v] ?? f.port,
      database: "",
    }));
  };

  const setExtra = (key: string, value: string) =>
    setForm((f) => {
      const clear = f.clearSecrets ?? [];
      return {
        ...f,
        extra: { ...(f.extra ?? {}), [key]: value },
        // 输入了新值就以新值优先；否则仍可在下方单独勾选「清除已保存密钥」。
        clearSecrets: value ? clear.filter((k) => k !== `extra:${key}`) : clear,
      };
    });

  /** 测试失败文案统一为「连接失败：原因」；原因里已有的“连接 XX 失败：”前缀先去掉，避免重复。 */
  const failText = (detail?: string) => {
    const d = (detail ?? "").replace(/^\s*连接[\u4e00-\u9fa5]{0,8}?失败\s*[：:]\s*/, "").trim();
    return d ? `连接失败：${d}` : "连接失败";
  };

  /**
   * Kafka 的端口写在每个 broker 地址里（表单不再单独给端口框），
   * 所以少写端口必须在这里挡住：后端会退回补默认端口，从报错里根本看不出是漏写。
   */
  const kafkaHostError = () => {
    if (!isKafka) return "";
    const lacks = form.host
      .split(/[,;，；\s]+/)
      .filter(Boolean)
      .filter((p) => !/^\[[^\]]*\]:\d+$/.test(p) && !/^[^:[\]]+:\d+$/.test(p));
    return lacks.length
      ? `每个 broker 都要带端口，例如 10.0.0.11:9092（缺端口：${lacks.join("、")}）`
      : "";
  };

  /** InfluxDB 的 Bucket 访问范围由组织决定；未填 org 时请求无法定位到具体组织。 */
  const influxOrgError = () => {
    if (form.type !== "influxdb") return "";
    return (form.extra?.org ?? "").trim() ? "" : "请填写组织 (org)";
  };

  /** 测试连接：直接用当前表单（未保存也能测），失败原因原样展示 */
  const runTest = () => {
    if (!form.host.trim()) {
      message.warning("请先填写主机地址");
      return;
    }
    const kerr = kafkaHostError();
    if (kerr) {
      message.warning(kerr);
      return;
    }
    const oerr = influxOrgError();
    if (oerr) {
      message.warning(oerr);
      return;
    }
    setTesting(true);
    setTestState(null);
    const started = performance.now();
    // 未保存的连接不带 ID，服务端不会为它缓存客户端
    testConnection({ ...form, id: isEdit ? form.id : "" })
      .then((r) => {
        const ms = Math.round(performance.now() - started);
        const ok = !!r.success;
        const text = ok ? r.message || "连接成功" : failText(r.message);
        setTestState({ ok, text, ms });
        if (ok) message.success(`连接成功（${ms} ms）`);
        else message.error(text);
      })
      .catch((e) => {
        const ms = Math.round(performance.now() - started);
        const text = failText(errText(e));
        setTestState({ ok: false, text, ms });
        message.error(text);
      })
      .finally(() => setTesting(false));
  };

  const save = () => {
    if (!form.name.trim() || !form.host.trim()) {
      message.warning("请填写名称与主机地址");
      return;
    }
    const kerr = kafkaHostError();
    if (kerr) {
      message.warning(kerr);
      return;
    }
    const oerr = influxOrgError();
    if (oerr) {
      message.warning(oerr);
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
      // 空值默认表示「保留已存密钥」；关闭 SSH 时必须显式要求服务端清除已保存的隧道密码
      if (!(payload.clearSecrets ?? []).includes("sshPass")) {
        payload.clearSecrets = [...(payload.clearSecrets ?? []), "sshPass"];
      }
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
    <div className="mx-auto w-full max-w-5xl pb-10">
      <PageHeader
        leading={
          <button
            type="button"
            onClick={back}
            aria-label="返回连接列表"
            title="返回连接列表"
            className="mt-1 flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-content-muted transition-colors hover:bg-surface-raised hover:text-content"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
          </button>
        }
        title={isEdit ? "编辑连接" : "新建连接"}
        description={
          <>
            {typeLabel}
            {!isKafka && (
              <>
                <span className="mx-1.5 text-content-faint">·</span>
                默认端口 {DEFAULT_PORT[form.type] ?? "—"}
              </>
            )}
            {isDb && (
              <>
                <span className="mx-1.5 text-content-faint">·</span>
                支持 SSL / SSH / HTTP 隧道与高级连接参数
              </>
            )}
            {!isDb && hasNetTabs && (
              <>
                <span className="mx-1.5 text-content-faint">·</span>
                支持 TLS 与 SSH 隧道
              </>
            )}
          </>
        }
        extra={
          isEdit && form.id ? (
            <span className="hidden font-mono text-[11px] text-content-faint sm:inline">
              ID {form.id}
            </span>
          ) : null
        }
      />

      <div className="px-5">
        {/* 连接类型：与连接管理页的磁贴同一套卡片语言（1px 边框 + 抬升悬停） */}
        <div className="rounded-lg border border-line bg-surface-panel">
          <div className="border-b border-line-subtle px-4 py-2.5 text-[11px] font-medium uppercase tracking-[0.08em] text-content-faint">
            连接类型
          </div>
          <div className="grid grid-cols-4 gap-1.5 p-3 sm:grid-cols-8">
            {CATEGORY_OPTIONS.map((opt) => {
              const active = activeCategory === opt.value;
              return (
                <button
                  key={opt.value}
                  type="button"
                  onClick={() => switchCategory(opt.value)}
                  aria-pressed={active}
                  className={cn(
                    "flex cursor-pointer flex-col items-center gap-1.5 rounded-md border px-1 py-2 transition-colors",
                    active
                      ? "border-primary/50 bg-primary-subtle text-primary"
                      : "border-transparent text-content-muted hover:border-line hover:bg-surface-raised hover:text-content"
                  )}
                >
                  <BrandIcon type={opt.value} size={20} />
                  <span className={cn("text-[11px] leading-4", active && "font-medium")}>
                    {opt.label}
                  </span>
                </button>
              );
            })}
          </div>
        </div>

        <div className="mt-3 rounded-lg border border-line bg-surface-panel">
          <div className={cn(isDb || hasNetTabs ? "px-4 pt-1" : "p-4 sm:p-5")}>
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
                        onChange={() => setTestState(null)}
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
            ) : hasNetTabs ? (
              <Tabs
                destroyInactiveTabPane={false}
                items={[
                  {
                    key: "general",
                    label: "常规",
                    children: (
                      <StandardForm
                        form={form}
                        setForm={setForm}
                        groups={groups}
                        setGroups={setGroups}
                        setExtra={setExtra}
                        onChange={() => setTestState(null)}
                        onTypeChange={onTypeChange}
                      />
                    ),
                  },
                  {
                    key: "tls",
                    label: "TLS",
                    children: <SSLTab form={form} setForm={setForm} variant="generic" />,
                  },
                  {
                    key: "ssh",
                    label: "SSH",
                    children: (
                      <SSHTab
                        form={form}
                        setForm={setForm}
                        desc="通过跳板机转发连接（内网实例没有公网入口时使用）"
                      />
                    ),
                  },
                ]}
              />
            ) : (
              <StandardForm
                form={form}
                setForm={setForm}
                groups={groups}
                setGroups={setGroups}
                setExtra={setExtra}
                onChange={() => setTestState(null)}
                onTypeChange={onTypeChange}
              />
            )}
          </div>

          {/* 底部操作：左侧测试（含结果回显），右侧取消/保存 */}
          <div className="flex flex-wrap items-center gap-2 border-t border-line px-4 py-3">
            <Button
              icon={
                testing ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <PlugZap className="h-4 w-4" />
                )
              }
              onClick={runTest}
              loading={testing}
            >
              测试连接
            </Button>
            {testState && (
              <span
                className={cn(
                  "flex min-w-0 max-w-[320px] items-center gap-1.5 text-xs sm:max-w-[520px]",
                  testState.ok ? "text-success" : "text-danger"
                )}
              >
                {testState.ok ? (
                  <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />
                ) : (
                  <XCircle className="h-3.5 w-3.5 shrink-0" />
                )}
                <span className="truncate" title={testState.text}>
                  {testState.text}
                </span>
                <span className="shrink-0 font-mono text-content-faint">
                  {testState.ms} ms
                </span>
              </span>
            )}
            <div className="ml-auto flex items-center gap-2">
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
  onChange,
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
  onTypeChange: (v: string) => void;
  groups: GroupInfo[];
  setGroups: React.Dispatch<React.SetStateAction<GroupInfo[]>>;
  onChange: () => void;
}) {
  return (
    <div className="space-y-5 pb-1">
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="名称">
          <Input
            value={form.name}
            placeholder="例如：生产 MySQL"
            onChange={(e) => {
              onChange();
              setForm((f) => ({ ...f, name: e.target.value }));
            }}
          />
        </Field>
        <Field label="数据库类型">
          <Select
            value={form.type}
            options={[
              { label: <TypeOptionLabel type="mysql" label="MySQL" />, value: "mysql" },
              { label: <TypeOptionLabel type="postgresql" label="PostgreSQL" />, value: "postgresql" },
              { label: <TypeOptionLabel type="clickhouse" label="ClickHouse" />, value: "clickhouse" },
              { label: <TypeOptionLabel type="dm" label="达梦 DM" />, value: "dm" },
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
            placeholder={form.secretsSet?.password ? SECRET_HINT : undefined}
            onChange={(e) => setSecretField(setForm, "password", e.target.value)}
          />
          <SecretHint
            saved={form.secretsSet?.password}
            clear={isMarkedClear(form, "password")}
            clearLabel="清除已保存的密码"
            onClearChange={(v) => toggleClearSecret(setForm, "password", v)}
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

      <div className="flex flex-col gap-2">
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
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-content-muted">环境标识</span>
          <Select
            size="small"
            style={{ width: 150 }}
            value={form.extra?.environment || "development"}
            onChange={(v) =>
              setForm((f) => {
                const extra = { ...(f.extra ?? {}) };
                if (v === "development") delete extra.environment;
                else extra.environment = v;
                return { ...f, extra };
              })
            }
            options={[
              { label: "开发 / 测试", value: "development" },
              { label: "生产环境", value: "production" },
            ]}
          />
          <Input
            size="small"
            style={{ width: 240 }}
            placeholder="指定生产库（逗号分隔，可选）"
            value={form.extra?.productionDatabases ?? ""}
            onChange={(e) => {
              const v = e.target.value;
              setForm((f) => {
                const extra = { ...(f.extra ?? {}) };
                if (v.trim() === "") delete extra.productionDatabases;
                else extra.productionDatabases = v;
                return { ...f, extra };
              });
            }}
          />
          <span className="text-[11px] text-content-faint">
            标记为生产后写操作需逐次确认；「指定生产库」可只标记部分库为生产（如共享连接中的 prod 库），高危 SQL/DDL 在任意环境都需要确认
          </span>
        </div>
      </div>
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

// ---------------- SSL / TLS ----------------
// 数据库方言有完整的 pg 风格模式（preferred / required / verify-*）；
// 中间件客户端只有「加不加密」和「校不校验证书」两件事，所以通用类型用简化选项。
const GENERIC_TLS_MODES = [
  { label: "加密，不校验证书（自签证书常用）", value: "require" },
  { label: "加密并校验证书", value: "verify-full" },
];

function SSLTab({
  form,
  setForm,
  variant = "db",
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
  variant?: "db" | "generic";
}) {
  const ssl = form.ssl ?? emptySSL();
  const patch = (p: Partial<SSLConfig>) =>
    setForm((f) => ({ ...f, ssl: { ...(f.ssl ?? emptySSL()), ...p } }));
  const disabled = !ssl.enabled;
  const generic = variant === "generic";
  // 通用类型：把 verify* 统一显示成「校验」，其余显示成「不校验」
  const genericMode = (ssl.mode || "").startsWith("verify") ? "verify-full" : "require";

  return (
    <div className="space-y-5 py-1">
      <EnableCard
        title={generic ? "TLS 加密" : "SSL 加密"}
        desc={
          generic
            ? "启用后使用 TLS 加密连接（云上实例通常要求加密）"
            : "启用后使用 SSL/TLS 加密连接数据库"
        }
        checked={ssl.enabled}
        onChange={(v) => patch({ enabled: v, mode: generic ? "require" : ssl.mode })}
      />
      <Field label={generic ? "证书校验" : "SSL 模式"}>
        {generic ? (
          <Select
            value={genericMode}
            onChange={(v) => patch({ mode: v })}
            disabled={disabled}
            style={{ width: "100%" }}
            options={GENERIC_TLS_MODES}
          />
        ) : (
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
        )}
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
          secretSaved={form.secretsSet?.sslKey}
          secretClear={isMarkedClear(form, "sslKey")}
          onClearSecret={(v) => toggleClearSecret(setForm, "sslKey", v)}
          onChange={(content, name) => {
            patch({ key: content, keyName: name });
            // 选了新私钥后以新值优先，撤销「清除已保存私钥」标记
            if (content) toggleClearSecret(setForm, "sslKey", false);
          }}
        />
      </div>
    </div>
  );
}

// ---------------- SSH ----------------
function SSHTab({
  form,
  setForm,
  desc = "通过跳板机转发连接数据库",
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
  desc?: string;
}) {
  const enabled = form.sshEnabled ?? !!form.sshHost;
  const disabled = !enabled;

  return (
    <div className="space-y-5 py-1">
      <EnableCard
        title="SSH 隧道"
        desc={desc}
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
            placeholder={form.secretsSet?.sshPass ? SECRET_HINT : undefined}
            onChange={(e) => setSecretField(setForm, "sshPass", e.target.value)}
            disabled={disabled}
          />
          <SecretHint
            saved={form.secretsSet?.sshPass}
            clear={isMarkedClear(form, "sshPass")}
            clearLabel="清除已保存的密码"
            disabled={disabled}
            onClearChange={(v) => toggleClearSecret(setForm, "sshPass", v)}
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
    <div className="space-y-5 py-1">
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
            placeholder={form.secretsSet?.httpPassword ? SECRET_HINT : undefined}
            onChange={(e) => {
              const v = e.target.value;
              patch({ password: v });
              // 输入了新密码就以新值优先，撤销「清除已保存密码」标记
              if (v) toggleClearSecret(setForm, "httpPassword", false);
            }}
            disabled={disabled}
          />
          <SecretHint
            saved={form.secretsSet?.httpPassword}
            clear={isMarkedClear(form, "httpPassword")}
            clearLabel="清除已保存的密码"
            disabled={disabled}
            onClearChange={(v) => toggleClearSecret(setForm, "httpPassword", v)}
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
    <div className="space-y-5 py-1">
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
  setExtra,
  onChange,
  onTypeChange,
}: {
  form: ConnConfig;
  setForm: React.Dispatch<React.SetStateAction<ConnConfig>>;
  groups: GroupInfo[];
  setGroups: React.Dispatch<React.SetStateAction<GroupInfo[]>>;
  setExtra: (key: string, value: string) => void;
  onChange: () => void;
  onTypeChange: (v: string) => void;
}) {
  const scope = DATA_SCOPE[form.type];
  const isKafka = form.type === "kafka";
  const isMq = MQ_TYPES.includes(form.type);
  const isInflux = form.type === "influxdb";

  return (
    <div className="space-y-5">
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="名称">
          <Input
            value={form.name}
            placeholder={`例如：生产 ${CONN_TYPE_OPTIONS.find((o) => o.value === form.type)?.label ?? ""}`}
            onChange={(e) => {
              onChange();
              setForm((f) => ({ ...f, name: e.target.value }));
            }}
          />
        </Field>
        {/* 消息队列子类在名称后方选择；其余类型只由页头图标决定，这里只读回显 */}
        <Field label="类型">
          {isMq ? (
            <Select
              value={form.type}
              options={MQ_SUBTYPES.map((o) => ({
                label: <TypeOptionLabel type={o.value} label={o.label} />,
                value: o.value,
              }))}
              onChange={(v) => onTypeChange(v)}
              style={{ width: "100%" }}
            />
          ) : (
            <div className="flex h-8 items-center gap-2 rounded-lg border border-line bg-surface-sunken px-2.5 text-[13px] text-content-muted">
              <BrandIcon type={form.type} size={14} />
              {CONN_TYPE_OPTIONS.find((o) => o.value === form.type)?.label ?? form.type}
            </div>
          )}
        </Field>
      </div>

      {/* Kafka 的端口跟着每个 broker 走，不再单独留一个端口框：各 broker 端口本来就可能不同 */}
      <div className={isKafka ? "grid grid-cols-1 gap-4" : "grid grid-cols-1 gap-4 sm:grid-cols-2"}>
        <Field label={isKafka ? "Broker 地址" : "主机"}>
          <Input
            value={form.host}
            placeholder={isKafka ? "10.0.0.11:9092,10.0.0.12:9093" : "127.0.0.1"}
            onChange={(e) => setForm((f) => ({ ...f, host: e.target.value }))}
          />
        </Field>
        {!isKafka && (
          <Field label="端口">
            <InputNumber
              value={form.port}
              min={1}
              max={65535}
              onChange={(v) => setForm((f) => ({ ...f, port: v ?? f.port }))}
              style={{ width: "100%" }}
            />
          </Field>
        )}
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        {isInflux ? (
          <Field label="组织 (org)" help="InfluxDB 组织名称或 ID，必填">
            <Input
              value={form.extra?.org ?? ""}
              placeholder="例如：my-org"
              onChange={(e) => setExtra("org", e.target.value)}
            />
          </Field>
        ) : (
          <Field label={isKafka ? "SASL 用户名" : "用户名"}>
            <Input
              value={form.user}
              placeholder={isKafka ? "留空表示免认证集群" : undefined}
              onChange={(e) => setForm((f) => ({ ...f, user: e.target.value }))}
            />
          </Field>
        )}
        <Field label={isInflux ? "API Token" : isKafka ? "SASL 密码" : "密码"}>
          <Input.Password
            value={form.password}
            placeholder={form.secretsSet?.password ? SECRET_HINT : undefined}
            onChange={(e) => setSecretField(setForm, "password", e.target.value)}
          />
          <SecretHint
            saved={form.secretsSet?.password}
            clear={isMarkedClear(form, "password")}
            clearLabel={isInflux ? "清除已保存的 API Token" : "清除已保存的密码"}
            onClearChange={(v) => toggleClearSecret(setForm, "password", v)}
          />
        </Field>
      </div>

      {isKafka && (
        <>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <Field label="SASL 认证机制">
              <Select
                value={form.extra?.saslMechanism || (form.user ? "plain" : "none")}
                options={SASL_MECHANISMS}
                onChange={(v) => setExtra("saslMechanism", v)}
                style={{ width: "100%" }}
              />
            </Field>
            <Field label="连接超时（秒）">
              <InputNumber
                value={Number(form.extra?.connectTimeout ?? 8)}
                min={1}
                max={30}
                onChange={(v) => setExtra("connectTimeout", String(v ?? 8))}
                style={{ width: "100%" }}
              />
            </Field>
          </div>

          {(form.extra?.saslMechanism === "oauthbearer" ||
            form.extra?.saslMechanism === "oauth") && (
            <div className="space-y-3 rounded-lg border border-line-subtle bg-surface-panel p-3">
             
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field label="静态 Token" help="从 OIDC 平台拿到的 access_token，可留空">
                  <Input.Password
                    value={form.extra?.oauthToken ?? ""}
                    placeholder={hasSavedExtra(form, "oauthToken") ? SECRET_HINT : undefined}
                    onChange={(e) => setExtra("oauthToken", e.target.value)}
                    className="font-mono"
                  />
                  <SecretHint
                    saved={hasSavedExtra(form, "oauthToken")}
                    clear={isMarkedClear(form, "extra:oauthToken")}
                    clearLabel="清除已保存的 Token"
                    onClearChange={(v) => toggleClearSecret(setForm, "extra:oauthToken", v)}
                  />
                </Field>
                <Field label="Token 端点" help="例如 https://idp/realms/x/protocol/openid-connect/token">
                  <Input
                    value={form.extra?.oauthTokenUrl ?? ""}
                    onChange={(e) => setExtra("oauthTokenUrl", e.target.value)}
                  />
                </Field>
                <Field label="Client ID">
                  <Input
                    value={form.extra?.oauthClientId ?? ""}
                    onChange={(e) => setExtra("oauthClientId", e.target.value)}
                  />
                </Field>
                <Field label="Client Secret">
                  <Input.Password
                    value={form.extra?.oauthClientSecret ?? ""}
                    placeholder={hasSavedExtra(form, "oauthClientSecret") ? SECRET_HINT : undefined}
                    onChange={(e) => setExtra("oauthClientSecret", e.target.value)}
                  />
                  <SecretHint
                    saved={hasSavedExtra(form, "oauthClientSecret")}
                    clear={isMarkedClear(form, "extra:oauthClientSecret")}
                    clearLabel="清除已保存的 Secret"
                    onClearChange={(v) => toggleClearSecret(setForm, "extra:oauthClientSecret", v)}
                  />
                </Field>
                <Field label="Scope（可选）">
                  <Input
                    value={form.extra?.oauthScope ?? ""}
                    onChange={(e) => setExtra("oauthScope", e.target.value)}
                  />
                </Field>
              </div>
            </div>
          )}

          {(form.extra?.saslMechanism === "kerberos" ||
            form.extra?.saslMechanism === "gssapi") && (
            <div className="space-y-3 rounded-lg border border-line-subtle bg-surface-panel p-3">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field label="krb5.conf 路径">
                  <Input
                    value={form.extra?.krb5ConfPath ?? ""}
                    placeholder="C:\kerberos\krb5.conf"
                    onChange={(e) => setExtra("krb5ConfPath", e.target.value)}
                    className="font-mono"
                  />
                </Field>
                <Field label="Keytab 路径" help="留空则用上方 SASL 密码登录">
                  <Input
                    value={form.extra?.krb5KeytabPath ?? ""}
                    placeholder="C:\kerberos\user.keytab"
                    onChange={(e) => setExtra("krb5KeytabPath", e.target.value)}
                    className="font-mono"
                  />
                </Field>
                <Field label="Principal" help="例如 kafka-user@EXAMPLE.COM">
                  <Input
                    value={form.extra?.krb5Principal ?? ""}
                    onChange={(e) => setExtra("krb5Principal", e.target.value)}
                    className="font-mono"
                  />
                </Field>
                <Field label="Realm">
                  <Input
                    value={form.extra?.krb5Realm ?? ""}
                    placeholder="EXAMPLE.COM"
                    onChange={(e) => setExtra("krb5Realm", e.target.value)}
                    className="font-mono"
                  />
                </Field>
                <Field label="服务名" help="broker 的 Kerberos 服务名，默认 kafka">
                  <Input
                    value={form.extra?.krb5Service ?? ""}
                    placeholder="kafka"
                    onChange={(e) => setExtra("krb5Service", e.target.value)}
                  />
                </Field>
              </div>
            </div>
          )}

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
            <Field label="Schema Registry（可选）" help="填了之后在 Kafka 页面出现「Schema」页签">
              <Input
                value={form.extra?.schemaRegistry ?? ""}
                placeholder="http://127.0.0.1:8081"
                onChange={(e) => setExtra("schemaRegistry", e.target.value)}
              />
            </Field>
            <Field label="SR 用户名（可选）">
              <Input
                value={form.extra?.schemaRegistryUser ?? ""}
                onChange={(e) => setExtra("schemaRegistryUser", e.target.value)}
              />
            </Field>
            <Field label="SR 密码（可选）">
              <Input.Password
                value={form.extra?.schemaRegistryPass ?? ""}
                placeholder={hasSavedExtra(form, "schemaRegistryPass") ? SECRET_HINT : undefined}
                onChange={(e) => setExtra("schemaRegistryPass", e.target.value)}
              />
              <SecretHint
                saved={hasSavedExtra(form, "schemaRegistryPass")}
                clear={isMarkedClear(form, "extra:schemaRegistryPass")}
                clearLabel="清除已保存的密码"
                onClearChange={(v) => toggleClearSecret(setForm, "extra:schemaRegistryPass", v)}
              />
            </Field>
          </div>
        </>
      )}

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        {scope && (
          <Field label={`${scope.label}（可选）`} help={scope.help}>
            {scope.numeric ? (
              <InputNumber
                value={form.database ? Number(form.database) : null}
                min={0}
                max={15}
                placeholder={scope.placeholder}
                onChange={(v) => setForm((f) => ({ ...f, database: v == null ? "" : String(v) }))}
                style={{ width: "100%" }}
              />
            ) : (
              <Input
                value={form.database}
                placeholder={scope.placeholder}
                onChange={(e) => setForm((f) => ({ ...f, database: e.target.value }))}
              />
            )}
          </Field>
        )}
        <GroupField form={form} setForm={setForm} groups={groups} setGroups={setGroups} />
      </div>

      <Checkbox
        checked={form.rememberPassword ?? true}
        onChange={(e) => setForm((f) => ({ ...f, rememberPassword: e.target.checked }))}
      >
        记住密码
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
  secretSaved,
  secretClear,
  onClearSecret,
}: {
  label: string;
  value?: string;
  fileName?: string;
  onChange: (content: string, name: string) => void;
  disabled?: boolean;
  /** 服务端已保存该私钥（响应只给标记，不回传内容）。 */
  secretSaved?: boolean;
  secretClear?: boolean;
  onClearSecret?: (v: boolean) => void;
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
      {secretSaved && !value ? (
        <SecretHint
          saved={secretSaved}
          clear={!!secretClear}
          clearLabel="清除已保存的私钥"
          disabled={disabled}
          onClearChange={(v) => onClearSecret?.(v)}
        />
      ) : (
        <div
          className="mt-1 truncate text-xs text-content-muted"
          title={fileName || undefined}
        >
          {value
            ? `${fileName || "已加载"}（${value.length} 字符）`
            : "未选择文件"}
        </div>
      )}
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

function Field({
  label,
  help,
  children,
}: {
  label: string;
  help?: string;
  children: React.ReactNode;
}) {
  return (
    <div>
      <label className="mb-1.5 block text-sm text-content-secondary">{label}</label>
      {children}
      {help && <p className="mt-1 text-[11px] leading-4 text-content-faint">{help}</p>}
    </div>
  );
}
