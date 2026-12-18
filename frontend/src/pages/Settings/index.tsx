import { useEffect, useState } from "react";
import {
  App,
  Button,
  Input,
  InputNumber,
  Segmented,
  Select,
  Switch,
  Tag,
} from "antd";
import {
  Palette,
  Table2,
  Info,
  Check,
  Database,
  HardDrive,
  UsersRound,
} from "lucide-react";
import AccountsPane from "./AccountsPane";
import {
  getEngineSettings,
  testEngineSettings,
  saveEngineSettings,
  getRuntimeSettings,
  saveRuntimeSettings,
} from "../../api/settings";
import type { EngineSettings, RuntimeSettings } from "../../api/settings";
import { ResizableAside } from "../../components/layout/WorkspaceSplit";
import { useThemeStore } from "../../stores/themeStore";
import { THEMES, getPalette } from "../../theme/palettes";
import {
  useSettingsStore,
  PAGE_SIZE_OPTIONS,
  NULL_DISPLAY_OPTIONS,
  INSERT_LIMIT_OPTIONS,
} from "../../stores/settingsStore";
import type { NullDisplay } from "../../stores/settingsStore";

const TABS = [
  { key: "appearance", label: "外观", icon: Palette },
  { key: "grid", label: "数据网格", icon: Table2 },
  { key: "storage", label: "数据存储", icon: HardDrive },
  { key: "accounts", label: "账号与安全", icon: UsersRound },
  { key: "about", label: "关于", icon: Info },
] as const;

type TabKey = (typeof TABS)[number]["key"];

const STORE_DRIVER_LABEL: Record<string, string> = {
  sqlite: "SQLite",
  postgres: "PostgreSQL",
  mysql: "MySQL",
};

function storeDriverLabel(driver: string): string {
  return STORE_DRIVER_LABEL[driver] || driver;
}

export default function SettingsPage() {
  const [tab, setTab] = useState<TabKey>("appearance");
  const { message, modal } = App.useApp();

  // 数据存储
  const [engine, setEngine] = useState<EngineSettings | null>(null);
  const [testing, setTesting] = useState(false);
  const [saving, setSaving] = useState(false);
  const [advanced, setAdvanced] = useState(false);

  useEffect(() => {
    if (tab !== "storage" || engine) return;
    getEngineSettings()
      .then(setEngine)
      .catch(() => message.error("读取存储配置失败"));
  }, [tab, engine, message]);

  // 运行期策略：连接空闲回收
  const [runtime, setRuntime] = useState<RuntimeSettings | null>(null);
  const [savingRuntime, setSavingRuntime] = useState(false);
  useEffect(() => {
    if (tab !== "storage" || runtime) return;
    getRuntimeSettings()
      .then(setRuntime)
      .catch(() => message.error("读取运行期设置失败"));
  }, [tab, runtime, message]);

  const patchRuntime = (p: Partial<RuntimeSettings>) =>
    setRuntime((s) => (s ? { ...s, ...p } : s));

  const doSaveRuntime = () => {
    if (!runtime) return;
    setSavingRuntime(true);
    saveRuntimeSettings({ idleTimeoutMinutes: runtime.idleTimeoutMinutes })
      .then((saved) => {
        setRuntime(saved);
        message.success(
          saved.idleTimeoutMinutes === 0
            ? "已关闭自动回收"
            : `已保存：空闲超过 ${saved.idleTimeoutMinutes} 分钟即关闭缓存连接`,
        );
      })
      .catch((e) => message.error(e?.response?.data?.error || "保存失败"))
      .finally(() => setSavingRuntime(false));
  };

  const patchEngine = (p: Partial<EngineSettings>) =>
    setEngine((s) => (s ? { ...s, ...p } : s));

  const doTest = () => {
    if (!engine) return;
    setTesting(true);
    testEngineSettings(engine)
      .then((r) => message.success(r.message))
      .catch((e) => message.error(e?.response?.data?.error || "连接失败"))
      .finally(() => setTesting(false));
  };

  const doSave = () => {
    if (!engine) return;
    const changingDriver = engine.driver !== engine.currentDriver;
    const run = () => {
      setSaving(true);
      saveEngineSettings(engine)
        .then((saved) => {
          setEngine(saved);
          if (saved.switched) {
            message.success("已保存并切换数据源，页面即将刷新");
            // 元数据库变了，连接/分组等全部重载
            window.setTimeout(() => window.location.reload(), 800);
          } else {
            message.success("已保存");
          }
        })
        .catch((e) => message.error(e?.response?.data?.error || "保存失败"))
        .finally(() => setSaving(false));
    };
    if (changingDriver) {
      modal.confirm({
        title: "确认切换存储驱动",
        content:
          "切换驱动不会自动迁移已有数据（连接配置、分组、审计）。确认继续？",
        okText: "继续保存",
        okButtonProps: { danger: true },
        onOk: run,
      });
      return;
    }
    run();
  };

  const mode = useThemeStore((s) => s.mode);
  const setMode = useThemeStore((s) => s.setMode);
  const active = useThemeStore((s) => s.active);
  const activePalette = getPalette(active);

  const pageSize = useSettingsStore((s) => s.pageSize);
  const setPageSize = useSettingsStore((s) => s.setPageSize);
  const nullDisplay = useSettingsStore((s) => s.nullDisplay);
  const setNullDisplay = useSettingsStore((s) => s.setNullDisplay);
  const copyInsertLimit = useSettingsStore((s) => s.copyInsertLimit);
  const setCopyInsertLimit = useSettingsStore((s) => s.setCopyInsertLimit);

  return (
    <div className="flex h-full">
      {/* 左侧分组 */}
      <ResizableAside
        defaultWidth={208}
        persistKey="omni.pane.settings"
        className="p-2"
      >
        <p className="px-2 py-1.5 text-[11px] font-semibold uppercase tracking-wider text-content-faint">
          设置
        </p>
        {TABS.map((t) => {
          const Icon = t.icon;
          return (
            <button
              key={t.key}
              type="button"
              onClick={() => setTab(t.key)}
              className={`flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-sm transition-colors ${
                tab === t.key
                  ? "bg-primary-subtle font-medium text-primary"
                  : "text-content-secondary hover:bg-surface-raised hover:text-content"
              }`}
            >
              <Icon className="h-4 w-4 shrink-0" />
              {t.label}
            </button>
          );
        })}
      </ResizableAside>

      {/* 右侧内容 */}
      <div className="min-h-0 flex-1 overflow-auto p-6">
        <div className="mx-auto max-w-3xl space-y-6">
          {tab === "appearance" && (
            <>
              <Section
                title="主题"
                desc="每套主题自带底色、边框与主色，点击即时生效"
              >
                <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3">
                  {THEMES.map((t) => {
                    const selected = mode === t.id;
                    return (
                      <button
                        key={t.id}
                        type="button"
                        onClick={() => setMode(t.id)}
                        title={t.desc}
                        className={`rounded-lg border p-2 text-left transition-colors ${
                          selected
                            ? "border-primary bg-primary-subtle"
                            : "border-line bg-surface hover:bg-surface-raised"
                        }`}
                      >
                        <span
                          className="relative block h-12 w-full overflow-hidden rounded-md border border-line"
                          style={{ background: t.preview[0] }}
                        >
                          <span
                            className="absolute inset-y-0 left-0 w-4"
                            style={{ background: t.preview[1], opacity: 0.9 }}
                          />
                          <span
                            className="absolute left-6 top-2 h-1.5 w-12 rounded-full"
                            style={{ background: t.preview[2] }}
                          />
                          <span
                            className="absolute left-6 top-5 h-1 w-16 rounded-full"
                            style={{ background: t.preview[2], opacity: 0.35 }}
                          />
                          <span
                            className="absolute left-6 top-8 h-1 w-10 rounded-full"
                            style={{ background: t.preview[2], opacity: 0.35 }}
                          />
                          {selected && (
                            <span className="absolute right-1.5 top-1.5 flex h-4 w-4 items-center justify-center rounded-full bg-primary">
                              <Check
                                className="h-2.5 w-2.5 text-white"
                                strokeWidth={3}
                              />
                            </span>
                          )}
                        </span>
                        <span className="mt-1.5 flex items-baseline justify-between gap-1">
                          <span
                            className={`text-[13px] ${
                              selected
                                ? "font-medium text-primary"
                                : "text-content"
                            }`}
                          >
                            {t.name}
                          </span>
                          <span className="shrink-0 text-[10px] text-content-faint">
                            {t.dark ? "深色" : "浅色"}
                          </span>
                        </span>
                      </button>
                    );
                  })}
                </div>
                <p className="text-xs text-content-faint">
                  当前生效：{activePalette.name}
                  。主题随账号偏好保存，换设备登录后保持一致。
                </p>
              </Section>

              <Section
                title="跟随系统"
                desc="按操作系统的深浅色设置，在经典浅色与经典深色之间自动切换"
              >
                <Field label="跟随系统">
                  <Switch
                    checked={mode === "system"}
                    onChange={(on) => setMode(on ? "system" : active)}
                  />
                </Field>
                <p className="text-xs text-content-faint">
                  开启后手动选择的主题会被暂时忽略；关闭时固定回当前的「
                  {activePalette.name}」。
                </p>
              </Section>
            </>
          )}

          {tab === "grid" && (
            <>
              <Section title="数据网格" desc="影响表数据浏览与导出的默认行为">
                <Field label="每页行数">
                  <Select
                    value={pageSize}
                    onChange={setPageSize}
                    options={PAGE_SIZE_OPTIONS.map((n) => ({
                      label: `${n} 行`,
                      value: n,
                    }))}
                    style={{ width: 160 }}
                  />
                </Field>
                <Field label="NULL 显示为">
                  <Select
                    value={nullDisplay}
                    onChange={(v) => setNullDisplay(v as NullDisplay)}
                    options={NULL_DISPLAY_OPTIONS.map((v) => ({
                      label: v || "（空）",
                      value: v,
                    }))}
                    style={{ width: 160 }}
                  />
                </Field>
                <Field label="复制为 INSERT 上限">
                  <Select
                    value={copyInsertLimit}
                    onChange={setCopyInsertLimit}
                    options={INSERT_LIMIT_OPTIONS.map((n) => ({
                      label: `${n} 行`,
                      value: n,
                    }))}
                    style={{ width: 160 }}
                  />
                </Field>
                <p className="text-xs text-content-faint">
                  修改后立即生效（数据网格重新打开时应用新的每页行数）。
                </p>
              </Section>
            </>
          )}

          {tab === "storage" && (
            <Section
              title="数据存储"
              desc="引擎自身的元数据（连接、分组、审计）保存在哪里"
            >
              {!engine ? (
                <p className="py-6 text-center text-xs text-content-faint">
                  加载中…
                </p>
              ) : (
                <>
                  {/* 只读摘要 */}
                  <div className="space-y-2 rounded-md bg-surface-raised p-3">
                    <div className="flex items-center gap-2">
                      <span className="w-20 shrink-0 text-xs text-content-muted">
                        当前驱动
                      </span>
                      <Tag
                        color={
                          engine.currentDriver === "sqlite" ? "default" : "blue"
                        }
                      >
                        {storeDriverLabel(engine.currentDriver)}
                      </Tag>
                    </div>
                    <div className="flex items-start gap-2">
                      <span className="w-20 shrink-0 text-xs text-content-muted">
                        配置文件
                      </span>
                      <code className="break-all font-mono text-[11px] text-content-faint">
                        {engine.configPath}
                      </code>
                    </div>
                  </div>

                  {/* 高级设置开关 */}
                  <button
                    type="button"
                    onClick={() => setAdvanced((v) => !v)}
                    className="flex w-full cursor-pointer items-center justify-center gap-1 rounded-md border border-line py-1.5 text-xs text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
                  >
                    {"高级设置"}
                  </button>

                  {advanced && (
                    <div className="space-y-3 rounded-md border border-warning/40 bg-warning/5 p-3">
                      <p className="text-xs text-warning">
                        保存后立即切换数据源（无需重启），页面会自动刷新。切换驱动不会自动迁移已有数据。
                      </p>

                      <Field label="存储驱动">
                        <Segmented
                          value={engine.driver}
                          onChange={(v) => patchEngine({ driver: v as string })}
                          options={[
                            {
                              label: "SQLite",
                              value: "sqlite",
                              icon: <HardDrive className="h-3.5 w-3.5" />,
                            },
                            {
                              label: "PostgreSQL",
                              value: "postgres",
                              icon: <Database className="h-3.5 w-3.5" />,
                            },
                            {
                              label: "MySQL",
                              value: "mysql",
                              icon: <Database className="h-3.5 w-3.5" />,
                            },
                          ]}
                        />
                      </Field>

                      {engine.driver === "sqlite" ? (
                        <Field label="数据文件">
                          <Input
                            value={engine.path}
                            onChange={(e) =>
                              patchEngine({ path: e.target.value })
                            }
                            placeholder="留空使用默认路径"
                            style={{ width: 380 }}
                          />
                        </Field>
                      ) : (
                        <div className="space-y-2 rounded-md border border-line-subtle p-3">
                          <Field label="主机">
                            <Input
                              value={engine.host}
                              onChange={(e) =>
                                patchEngine({ host: e.target.value })
                              }
                              placeholder="127.0.0.1"
                              style={{ width: 260 }}
                            />
                          </Field>
                          <Field label="端口">
                            <Input
                              type="number"
                              value={engine.port}
                              onChange={(e) =>
                                patchEngine({ port: Number(e.target.value) })
                              }
                              placeholder={
                                engine.driver === "postgres" ? "5432" : "3306"
                              }
                              style={{ width: 260 }}
                            />
                          </Field>
                          <Field label="用户">
                            <Input
                              value={engine.user}
                              onChange={(e) =>
                                patchEngine({ user: e.target.value })
                              }
                              placeholder={
                                engine.driver === "postgres"
                                  ? "postgres"
                                  : "root"
                              }
                              style={{ width: 260 }}
                            />
                          </Field>
                          <Field label="密码">
                            <Input.Password
                              value={engine.password}
                              onChange={(e) =>
                                patchEngine({ password: e.target.value })
                              }
                              placeholder="***"
                              style={{ width: 260 }}
                            />
                          </Field>
                          <Field label="数据库">
                            <Input
                              value={engine.database}
                              onChange={(e) =>
                                patchEngine({ database: e.target.value })
                              }
                              placeholder="omni_console"
                              style={{ width: 260 }}
                            />
                          </Field>
                          {engine.driver === "postgres" && (
                            <Field label="SSL 模式">
                              <Select
                                value={engine.sslMode || "disable"}
                                onChange={(v) => patchEngine({ sslMode: v })}
                                options={[
                                  "disable",
                                  "require",
                                  "verify-ca",
                                  "verify-full",
                                ].map((v) => ({
                                  label: v,
                                  value: v,
                                }))}
                                style={{ width: 260 }}
                              />
                            </Field>
                          )}
                        </div>
                      )}

                      <div className="flex items-center gap-2 pt-1">
                        <Button onClick={doTest} loading={testing}>
                          测试连接
                        </Button>
                        <Button
                          type="primary"
                          onClick={doSave}
                          loading={saving}
                        >
                          保存
                        </Button>
                        <span className="text-xs text-content-faint">
                          保存前会自动验证连通性，旧配置自动备份
                        </span>
                      </div>
                    </div>
                  )}
                </>
              )}
            </Section>
          )}

          {tab === "storage" && (
            <Section
              title="连接空闲回收"
              desc="关掉页面后后端不会立刻断开远程连接；超过阈值未使用就自动关闭，避免长期占用 broker 会话与数据库连接"
            >
              {!runtime ? (
                <p className="py-4 text-center text-xs text-content-faint">
                  加载中…
                </p>
              ) : (
                <>
                  <Field label="空闲阈值">
                    <InputNumber
                      min={0}
                      max={10080}
                      value={runtime.idleTimeoutMinutes}
                      onChange={(v) =>
                        patchRuntime({ idleTimeoutMinutes: Number(v ?? 0) })
                      }
                      addonAfter="分钟"
                      style={{ width: 180 }}
                    />
                  </Field>
                  <p className="text-xs text-content-faint">
                    对 Kafka、SSH、SQL、Redis、MongoDB、Elasticsearch、ZooKeeper
                    生效； 0
                    表示不自动回收（连接只在删除连接或引擎退出时关闭）。默认{" "}
                    {runtime.defaultIdleTimeoutMinutes} 分钟。
                  </p>
                  <div className="flex items-center gap-3">
                    <Button
                      type="primary"
                      size="small"
                      onClick={doSaveRuntime}
                      loading={savingRuntime}
                    >
                      保存
                    </Button>
                    <span className="text-xs text-content-faint">
                      当前已登记 {runtime.cachedConnections}{" "}
                      个缓存连接（保存后立即生效，无需重启）
                    </span>
                  </div>
                </>
              )}
            </Section>
          )}

          {tab === "accounts" && <AccountsPane />}

          {tab === "about" && (
            <Section title="关于" desc="Omni Console 统一运维管理工具">
              <div className="space-y-3 text-sm">
                <Row label="产品名称">Omni Console</Row>
                <Row label="前端版本">
                  <span className="font-mono text-xs">1.0.0</span>
                </Row>
                <Row label="技术栈">
                  <span className="text-xs text-content-secondary">
                    React 18 · TypeScript · Vite · Ant Design 5
                  </span>
                </Row>
                <Row label="后端">
                  <span className="text-xs text-content-secondary">
                    Go 1.22 · SQLite / PostgreSQL / MySQL（可选）
                  </span>
                </Row>
                <Row label="快捷键">
                  <Tag className="font-mono">Ctrl K</Tag>
                  <span className="text-xs text-content-faint">全局搜索</span>
                </Row>
              </div>
            </Section>
          )}
        </div>
      </div>
    </div>
  );
}

function Section({
  title,
  desc,
  children,
}: {
  title: string;
  desc?: string;
  children: React.ReactNode;
}) {
  return (
    <div className="rounded-lg border border-line bg-surface-panel p-4">
      <h3 className="text-sm font-semibold text-content">{title}</h3>
      {desc && <p className="mt-0.5 text-xs text-content-faint">{desc}</p>}
      <div className="mt-3 space-y-3">{children}</div>
    </div>
  );
}

function Field({
  label,
  children,
}: {
  label: string;
  children: React.ReactNode;
}) {
  return (
    <div className="flex items-center justify-between gap-4">
      <span className="text-sm text-content-secondary">{label}</span>
      {children}
    </div>
  );
}

function Row({
  label,
  children,
}: {
  label: string;
  children: React.ReactNode;
}) {
  return (
    <div className="flex items-center gap-3">
      <span className="w-24 shrink-0 text-xs text-content-muted">{label}</span>
      <span className="flex items-center gap-2 text-content">{children}</span>
    </div>
  );
}
