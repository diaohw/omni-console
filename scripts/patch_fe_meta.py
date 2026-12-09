# -*- coding: utf-8 -*-
"""前端类型同步新增的采集字段。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    """export interface TableMeta {
  schema: string;
  name: string;
  type: string;
  comment?: string;
  rows: number;
}""",
    """export interface TableMeta {
  schema: string;
  name: string;
  type: string;
  comment?: string;
  rows: number;
  /** 存储引擎（MySQL：InnoDB / MyISAM） */
  engine?: string;
  /** 字符集（MySQL 从 collation 推导） */
  charset?: string;
  /** 排序规则 */
  collation?: string;
}""",
)

s = s.replace(
    """  /** 字符/数字类型的长度（character_maximum_length / numeric_precision） */
  length?: number;
  /** 小数位数（numeric_scale） */
  scale?: number;
}""",
    """  /** 字符/数字类型的长度（character_maximum_length / numeric_precision） */
  length?: number;
  /** 小数位数（numeric_scale） */
  scale?: number;
  /** 自增列（MySQL AUTO_INCREMENT / PG IDENTITY 或 nextval） */
  autoIncrement?: boolean;
  /** 生成列表达式 */
  generated?: string;
}""",
)

s = s.replace(
    """export interface IndexMeta {
  name: string;
  columns: string[];
  unique: boolean;
  /** 是否为主键自动创建的索引（PG 的 xxx_pkey / MySQL 的 PRIMARY） */
  primary?: boolean;
}""",
    """export interface IndexMeta {
  name: string;
  columns: string[];
  unique: boolean;
  /** 是否为主键自动创建的索引（PG 的 xxx_pkey / MySQL 的 PRIMARY） */
  primary?: boolean;
  /** 索引类型：btree / hash / gin / gist / brin（PG）；BTREE / HASH / FULLTEXT / SPATIAL（MySQL） */
  method?: string;
  /** 部分索引条件（PG） */
  where?: string;
  /** 原始索引定义（PG：pg_get_indexdef，含表达式/排序/WHERE） */
  rawDef?: string;
}""",
)

# ForeignKeyMeta / CheckMeta
s = s.replace(
    """export interface ForeignKeyMeta {
  name: string;
  column: string;
  refTable: string;
  refColumn: string;
}""",
    """export interface ForeignKeyMeta {
  name: string;
  column: string;
  refTable: string;
  refColumn: string;
  /** CASCADE / SET NULL / SET DEFAULT / RESTRICT */
  onDelete?: string;
  onUpdate?: string;
}""",
)

s = s.replace(
    """export interface CheckMeta {
  name: string;
  expression: string;
}""",
    """export interface CheckMeta {
  name: string;
  expression: string;
  /** 约束未校验存量数据（PG: NOT VALID） */
  notValid?: boolean;
}""",
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
