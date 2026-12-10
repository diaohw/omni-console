import { useState } from "react";
import type { ReactNode } from "react";
import { App, Dropdown, Input, Modal } from "antd";
import { useSettingsStore } from "../../stores/settingsStore";
import {
  ClipboardPaste,
  Copy,
  CopyPlus,
  Eraser,
  FileCode,
  Pencil,
  Play,
  Trash,
  Trash2,
} from "lucide-react";
import { execDatabase, queryDatabase, tableDDL } from "../../api/database";
import type { ConnConfig } from "../../types";

interface Options {
  connId: string;
  conn?: ConnConfig;
  /** 打开数据 */
  onOpen?: (schema: string, table: string) => void;
  /** 打开表设计器 */
  onDesign?: (schema: string, table: string) => void;
  /** 表结构/数据变更后回调（用于刷新列表） */
  onChanged?: (schema: string) => void;
}

const emptyDlg = { open: false, schema: "", table: "", name: "" };

/**
 * 表右键操作（打开数据 / 设计表 / DDL / 复制 / 重命名 / 复制表 / 截断 / 删除）。
 * 返回 withMenu（包裹节点）与 modals（需挂载到组件树）。
 */
export function useTableActions({ connId, conn, onOpen, onDesign, onChanged }: Options) {
  const { message, modal } = App.useApp();
  const limit = useSettingsStore((s) => s.copyInsertLimit);

  // 操作后刷新：用「当前库」而不是 schema（PostgreSQL 的 schema 与库不同）
  const refreshScope = () => localStorage.getItem("omni.currentDb") || "";
  const [ddl, setDdl] = useState({ open: false, title: "", content: "" });
  const [renameDlg, setRenameDlg] = useState(emptyDlg);
  const [copyDlg, setCopyDlg] = useState(emptyDlg);

  const isMySQL = conn?.type === "mysql";
  const qi = (name: string) => (isMySQL ? `\`${name}\`` : `"${name}"`);
  const qn = (schema: string, table: string) => `${qi(schema)}.${qi(table)}`;

  const copyText = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success("已复制到剪贴板");
    } catch {
      message.error("复制失败，请检查浏览器权限");
    }
  };

  /** 查询前 100 行并生成 INSERT 语句复制到剪贴板 */
  const copyInsert = async (schema: string, table: string) => {
    try {
      const res = await queryDatabase(
        connId,
        `SELECT * FROM ${qn(schema, table)} LIMIT ${limit}`
      );
      if (!res.rows.length) {
        message.warning("该表暂无数据");
        return;
      }
      const cols = res.columns.map((c) => qi(c.name)).join(", ");
      const quote = (v: unknown): string => {
        if (v === null || v === undefined) return "NULL";
        if (typeof v === "number" || typeof v === "bigint") return String(v);
        if (typeof v === "boolean") return v ? "1" : "0";
        return `'${String(v).replace(/'/g, "''")}'`;
      };
      const values = res.rows.map((row) => `(${row.map(quote).join(", ")})`).join(",\n");
      const sql = `INSERT INTO ${qn(schema, table)} (${cols}) VALUES\n${values};`;
      await navigator.clipboard.writeText(sql);
      message.success(`已复制 ${res.rows.length} 行 INSERT 语句`);
    } catch {
      message.error("生成 INSERT 语句失败");
    }
  };

  const showDDL = async (schema: string, table: string) => {
    try {
      const content = await tableDDL(connId, schema, table);
      setDdl({ open: true, title: `${schema}.${table}`, content });
    } catch {
      message.error("获取建表语句失败");
    }
  };

  const confirmClear = (schema: string, table: string) => {
    modal.confirm({
      title: `清空表「${table}」`,
      content: "将删除所有数据行（保留表结构、自增计数器与触发器，事务内可回滚）。",
      okText: "清空",
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          const res = await execDatabase(connId, `DELETE FROM ${qn(schema, table)}`);
          message.success(`已清空 ${res.affected} 行`);
          onChanged?.(refreshScope());
        } catch {
          message.error("清空失败");
        }
      },
    });
  };

  const confirmTruncate = (schema: string, table: string) => {
    modal.confirm({
      title: `截断表「${table}」`,
      content: "将清空所有数据并重置自增，此操作不可恢复。",
      okText: "截断",
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await execDatabase(connId, `TRUNCATE TABLE ${qn(schema, table)}`);
          message.success("已截断");
          onChanged?.(refreshScope());
        } catch {
          message.error("截断失败");
        }
      },
    });
  };

  const confirmDrop = (schema: string, table: string) => {
    modal.confirm({
      title: `删除表「${table}」`,
      content: "表结构和数据都将被删除，此操作不可恢复。",
      okText: "删除",
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await execDatabase(connId, `DROP TABLE ${qn(schema, table)}`);
          message.success("已删除");
          onChanged?.(refreshScope());
        } catch {
          message.error("删除失败");
        }
      },
    });
  };

  const doRename = async () => {
    const name = renameDlg.name.trim();
    if (!name || name === renameDlg.table) {
      setRenameDlg(emptyDlg);
      return;
    }
    const { schema, table } = renameDlg;
    const sql = isMySQL
      ? `RENAME TABLE ${qn(schema, table)} TO ${qn(schema, name)}`
      : `ALTER TABLE ${qn(schema, table)} RENAME TO ${qi(name)}`;
    try {
      await execDatabase(connId, sql);
      message.success("已重命名");
      setRenameDlg(emptyDlg);
      onChanged?.(refreshScope());
    } catch {
      message.error("重命名失败");
    }
  };

  const doDuplicate = async () => {
    const name = copyDlg.name.trim();
    if (!name) {
      message.warning("请输入新表名");
      return;
    }
    const { schema, table } = copyDlg;
    try {
      if (isMySQL) {
        await execDatabase(connId, `CREATE TABLE ${qn(schema, name)} LIKE ${qn(schema, table)}`);
        await execDatabase(
          connId,
          `INSERT INTO ${qn(schema, name)} SELECT * FROM ${qn(schema, table)}`
        );
      } else {
        await execDatabase(
          connId,
          `CREATE TABLE ${qn(schema, name)} AS SELECT * FROM ${qn(schema, table)}`
        );
      }
      message.success("已复制表");
      setCopyDlg(emptyDlg);
      onChanged?.(refreshScope());
    } catch {
      message.error("复制表失败");
    }
  };

  /** 用右键菜单包裹任意节点 */
  const withMenu = (schema: string, table: string, children: ReactNode) => (
    <Dropdown
      key={`${schema}.${table}`}
      trigger={["contextMenu"]}
      menu={{
        items: [
          { key: "open", label: "浏览数据", icon: <Play className="h-3.5 w-3.5" /> },
          { key: "design", label: "设计表", icon: <Pencil className="h-3.5 w-3.5" /> },
          { key: "ddl", label: "查看建表语句", icon: <FileCode className="h-3.5 w-3.5" /> },
          { type: "divider" as const },
          { key: "copyName", label: "复制表名", icon: <Copy className="h-3.5 w-3.5" /> },
          { key: "copySelect", label: "复制为 SELECT", icon: <Copy className="h-3.5 w-3.5" /> },
          {
            key: "copyInsert",
            label: "复制为 INSERT",
            icon: <ClipboardPaste className="h-3.5 w-3.5" />,
          },
          { type: "divider" as const },
          { key: "rename", label: "重命名表", icon: <Pencil className="h-3.5 w-3.5" /> },
          { key: "duplicate", label: "复制表", icon: <CopyPlus className="h-3.5 w-3.5" /> },
          { type: "divider" as const },
          {
            key: "clear",
            label: "清空表",
            danger: true,
            icon: <Trash className="h-3.5 w-3.5" />,
          },
          {
            key: "truncate",
            label: "截断表",
            danger: true,
            icon: <Eraser className="h-3.5 w-3.5" />,
          },
          { key: "drop", label: "删除表", danger: true, icon: <Trash2 className="h-3.5 w-3.5" /> },
        ],
        onClick: ({ key, domEvent }) => {
          domEvent.stopPropagation();
          if (key === "open") onOpen?.(schema, table);
          else if (key === "design") onDesign?.(schema, table);
          else if (key === "ddl") void showDDL(schema, table);
          else if (key === "copyName") void copyText(table);
          else if (key === "copySelect")
            void copyText(`SELECT * FROM ${qn(schema, table)} LIMIT ${limit};`);
          else if (key === "copyInsert") void copyInsert(schema, table);
          else if (key === "rename")
            setRenameDlg({ open: true, schema, table, name: table });
          else if (key === "duplicate")
            setCopyDlg({ open: true, schema, table, name: `${table}_copy` });
          else if (key === "clear") confirmClear(schema, table);
          else if (key === "truncate") confirmTruncate(schema, table);
          else if (key === "drop") confirmDrop(schema, table);
        },
      }}
    >
      {children}
    </Dropdown>
  );

  const modals = (
    <>
      <Modal
        open={ddl.open}
        title={`建表语句 · ${ddl.title}`}
        onCancel={() => setDdl({ open: false, title: "", content: "" })}
        footer={null}
        width={720}
        destroyOnHidden
      >
        <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap rounded-lg border border-line bg-surface p-3 font-mono text-xs text-content">
          {ddl.content}
        </pre>
      </Modal>

      <Modal
        open={renameDlg.open}
        title={`重命名表「${renameDlg.table}」`}
        onCancel={() => setRenameDlg(emptyDlg)}
        onOk={doRename}
        okText="重命名"
        destroyOnHidden
      >
        <div className="space-y-3 pt-2">
          <label className="block text-sm text-content-secondary">新表名</label>
          <Input
            value={renameDlg.name}
            onChange={(e) => setRenameDlg((s) => ({ ...s, name: e.target.value }))}
            onPressEnter={doRename}
          />
        </div>
      </Modal>

      <Modal
        open={copyDlg.open}
        title={`复制表「${copyDlg.table}」`}
        onCancel={() => setCopyDlg(emptyDlg)}
        onOk={doDuplicate}
        okText="复制"
        destroyOnHidden
      >
        <div className="space-y-3 pt-2">
          <label className="block text-sm text-content-secondary">新表名</label>
          <Input
            value={copyDlg.name}
            onChange={(e) => setCopyDlg((s) => ({ ...s, name: e.target.value }))}
            onPressEnter={doDuplicate}
          />
          <p className="text-xs text-content-faint">
            {isMySQL
              ? "将复制表结构与数据（索引、外键等随 LIKE 一同复制）"
              : "将复制表结构与数据（不含索引与约束）"}
          </p>
        </div>
      </Modal>
    </>
  );

  return { withMenu, modals };
}
