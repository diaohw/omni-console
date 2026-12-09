# -*- coding: utf-8 -*-
"""设计器：键列可点击切换主键 + Postgres 类型名映射下拉选项。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDesigner.tsx"
src = io.open(P, encoding="utf-8").read()

# 1) 类型别名字典（PG 的 data_type 与选项值不同）
ALIAS = '''
/** PostgreSQL / 达梦的 data_type 与下拉选项值的映射 */
const TYPE_ALIAS: Record<string, string> = {
  "character varying": "varchar",
  "character": "char",
  "integer": "int",
  "double precision": "double",
  "numeric": "decimal",
  "timestamp without time zone": "timestamp",
  "timestamp with time zone": "timestamptz",
  "time without time zone": "time",
  "time with time zone": "timetz",
  "boolean": "boolean",
  "bytea": "bytea",
  "jsonb": "json",
};
'''
src = src.replace("const LENGTH_TYPES = new Set([", ALIAS + "\nconst LENGTH_TYPES = new Set([", 1)

# 2) 补充选项
src = src.replace(
    '''  "json",
  "uuid",
  "bytea",
].map((t) => ({ label: t, value: t }));''',
    '''  "json",
  "jsonb",
  "uuid",
  "timestamptz",
  "serial",
  "bigserial",
  "bytea",
].map((t) => ({ label: t, value: t }));''',
)

# 3) parseType 做别名归一
src = src.replace(
    '''  return {
    type: m[1].trim().toLowerCase(),
    length: m[2] ?? "",
    scale: m[3] ?? "",
  };''',
    '''  const raw = m[1].trim().toLowerCase();
  return {
    type: TYPE_ALIAS[raw] ?? raw,
    length: m[2] ?? "",
    scale: m[3] ?? "",
  };''',
)

# 4) 键列可点击切换
OLD_KEY = '''                    <td className="border-b border-r border-line-subtle px-2 py-0.5 text-center">
                      {c.primaryKey ? (
                        <KeyRound className="mx-auto h-3.5 w-3.5 text-warning" />
                      ) : (
                        <span className="text-content-faint">—</span>
                      )}
                    </td>'''
NEW_KEY = '''                    <td
                      className="cursor-pointer border-b border-r border-line-subtle px-2 py-0.5 text-center hover:bg-warning/10"
                      title={c.primaryKey ? "点击取消主键" : "点击设为主键"}
                      onClick={(e) => {
                        e.stopPropagation();
                        update(i, { primaryKey: !c.primaryKey, nullable: !c.primaryKey ? false : c.nullable });
                      }}
                    >
                      {c.primaryKey ? (
                        <KeyRound className="mx-auto h-3.5 w-3.5 text-warning" />
                      ) : (
                        <span className="text-content-faint">—</span>
                      )}
                    </td>'''
assert OLD_KEY in src, "键列未匹配"
src = src.replace(OLD_KEY, NEW_KEY, 1)

io.open(P, "w", encoding="utf-8").write(src)
print("ok")
