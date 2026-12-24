import { useEffect } from "react";
import { App } from "antd";
import { ShieldAlert, Unlock } from "lucide-react";
import { bindSafetyConfirm, type SafetyConfirmRequest } from "../lib/safetyConfirm";

const RISK_TEXT: Record<string, { text: string; cls: string }> = {
  high: { text: "高危", cls: "border-danger/40 text-danger" },
  medium: { text: "中风险", cls: "border-warning/40 text-warning" },
  low: { text: "低风险", cls: "border-line text-content-secondary" },
};

/** 服务端动作标识 → 界面文案，未收录的原样显示，避免出现空白。 */
const ACTION_TEXT: Record<string, string> = {
  maintain_table: "表维护",
  exec: "执行 SQL",
  exec_confirm: "执行 SQL",
  ddl: "结构变更",
  drop_table: "删除表",
  truncate_table: "截断表",
  clear_table: "清空表",
  rename_table: "重命名表",
  create_table: "新建表",
  alter_table: "修改表结构",
  import_data: "导入数据",
  unlock: "临时解锁",
};

/** 服务端给的风险原因多为英文标识，这里翻成中文；未收录的原样显示。 */
const REASON_TEXT: Record<string, string> = {
  "DDL statement": "DDL 语句（改结构）",
  "DML statement": "DML 语句（改数据）",
  "DDL statements": "DDL 语句（改结构）",
  "redis command": "Redis 命令",
  "非查询写入操作": "非查询写入操作",
};

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <>
      <span className="pt-0.5 text-xs text-content-faint">{label}</span>
      <div className="min-w-0 text-sm text-content">{children}</div>
    </>
  );
}

function ConfirmBody({ req }: { req: SafetyConfirmRequest }) {
  const risk = req.risk ? RISK_TEXT[req.risk] : undefined;
  const actionLabel = req.action ? ACTION_TEXT[req.action] ?? req.action : undefined;
  return (
    <div className="space-y-3">
      {(req.production || risk?.text) && (
        <div className="flex flex-wrap items-center gap-1.5">
          {req.production && (
            <span className="rounded border border-danger/40 px-1.5 py-0.5 text-[11px] font-medium text-danger">
              生产环境
            </span>
          )}
          {risk && (
            <span className={`rounded border px-1.5 py-0.5 text-[11px] font-medium ${risk.cls}`}>
              {risk.text}
            </span>
          )}
          {req.reason && (
            <span className="text-xs text-content-faint">{REASON_TEXT[req.reason] ?? req.reason}</span>
          )}
        </div>
      )}

      <div className="grid grid-cols-[3.25rem_1fr] items-start gap-x-3 gap-y-2">
        <Field label="连接">
          <span className="break-all">
            {req.connName ?? req.connId}
            {req.connName && (
              <span className="ml-1.5 font-mono text-[11px] text-content-faint">
                {req.connId.slice(0, 8)}
              </span>
            )}
          </span>
        </Field>
        {actionLabel && <Field label="动作">{actionLabel}</Field>}
        {req.detail && (
          <Field label={req.detailLabel ?? "内容"}>
            <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-all rounded-md border border-line bg-surface-2 px-2 py-1.5 font-mono text-[11px] leading-relaxed text-content-secondary">
              {req.detail}
            </pre>
          </Field>
        )}
      </div>

      {req.note && <p className="text-xs text-content-faint">{req.note}</p>}
    </div>
  );
}

/** 把 antd modal 交给 lib/safetyConfirm，供 axios 拦截器在非组件代码里弹确认框。 */
export default function SafetyConfirmBridge() {
  const { modal } = App.useApp();

  useEffect(() => {
    bindSafetyConfirm(
      (req) =>
        new Promise<boolean>((resolve) => {
          let settled = false;
          const done = (v: boolean) => {
            if (settled) return;
            settled = true;
            resolve(v);
          };
          modal.confirm({
            title: req.title,
            icon: req.kind === "unlock" ? <Unlock className="h-5 w-5 text-primary" /> : <ShieldAlert className="h-5 w-5 text-warning" />,
            width: 560,
            centered: true,
            okText: req.okText ?? (req.kind === "unlock" ? "临时解锁" : "确认执行"),
            cancelText: "取消",
            okButtonProps: { danger: !!req.danger },
            content: <ConfirmBody req={req} />,
            onOk: () => done(true),
            onCancel: () => done(false),
            afterClose: () => done(false),
          });
        })
    );
    return () => bindSafetyConfirm(null);
  }, [modal]);

  return null;
}
