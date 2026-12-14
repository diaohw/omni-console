import type { ReactNode } from "react";
import {
  Copy,
  Download,
  FileCode,
  FolderInput,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  TableProperties,
  Trash2,
} from "lucide-react";

/**
 * 右键 / 下拉菜单的图标口径。
 *
 * 规则：菜单里只要有一项带图标，其余项就必须都带（否则 antd 不给无图标项留位，
 * 同一菜单内文字左边缘会错开）。同一语义在所有页面用同一个图标，别各写各的。
 * 「数据列表」型子菜单（如移动到分组下列出的分组名、表名）按约定不加图标。
 */
const SIZE = "h-3.5 w-3.5";

export const MI: Record<
  | "open"
  | "edit"
  | "design"
  | "delete"
  | "copy"
  | "refresh"
  | "create"
  | "ddl"
  | "export"
  | "move",
  ReactNode
> = {
  /** 打开 / 浏览数据 / 执行 */
  open: <Play className={SIZE} />,
  /** 编辑 / 重命名 */
  edit: <Pencil className={SIZE} />,
  /** 设计表结构（与「重命名」区分开，不要共用铅笔） */
  design: <TableProperties className={SIZE} />,
  /** 删除（配合 danger 使用颜色区分危险度，不换图标） */
  delete: <Trash2 className={SIZE} />,
  /** 复制类 */
  copy: <Copy className={SIZE} />,
  /** 刷新 / 重载 */
  refresh: <RefreshCw className={SIZE} />,
  /** 新建 / 新建子分组 / 新建模式 */
  create: <Plus className={SIZE} />,
  /** 建表语句 / SQL 模板 */
  ddl: <FileCode className={SIZE} />,
  /** 导出 */
  export: <Download className={SIZE} />,
  /** 移动 / 归属调整 */
  move: <FolderInput className={SIZE} />,
};
