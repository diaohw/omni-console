# -*- coding: utf-8 -*-
"""前端：重命名/复制改走后端接口；qi 用能力表的 quote。"""
import io

# ---------- 1) api/database.ts ----------
P1 = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s1 = io.open(P1, encoding="utf-8").read()

if "renameTable" not in s1:
    s1 = s1.replace(
        "export async function execDatabase(",
        """export async function renameTable(
  id: string,
  body: { schema: string; table: string; newName: string },
  database?: string
): Promise<AlterResult> {
  const { data } = await http.post<AlterResult>(
    `/database/${id}/table/rename`,
    body,
    { params: database ? { database } : undefined }
  );
  return data;
}

export async function duplicateTable(
  id: string,
  body: { schema: string; table: string; newName: string; withData: boolean },
  database?: string
): Promise<AlterResult> {
  const { data } = await http.post<AlterResult>(
    `/database/${id}/table/duplicate`,
    body,
    { params: database ? { database } : undefined }
  );
  return data;
}

export async function execDatabase(""",
        1,
    )
io.open(P1, "w", encoding="utf-8").write(s1)

# ---------- 2) SchemaTree ----------
P2 = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s2 = io.open(P2, encoding="utf-8").read()

# 2a) 导入
s2 = s2.replace(
    "  execDatabase,",
    "  execDatabase,\n  renameTable,\n  duplicateTable,",
    1,
)

# 2b) qi 用 caps.quote
s2 = s2.replace(
    'const isMySQL = conn?.type === "mysql";\n  const qi = (name: string) => (isMySQL ? `\\`${name}\\`` : `"${name}"`);',
    'const isMySQL = conn?.type === "mysql";\n'
    '  // 标识符引用风格由后端下发（backtick / double）\n'
    '  const qi = (name: string) =>\n'
    '    caps.quote === "backtick" ? `\\`${name}\\`` : `"${name}"`;',
    1,
)

# 2c) 重命名：改调后端
OLD_RENAME = """    const { schema, table } = renameState;
    const sql = isMySQL
      ? `RENAME TABLE ${qualified(schema, table)} TO ${qualified(schema, name)}`
      : `ALTER TABLE ${qualified(schema, table)} RENAME TO ${qi(name)}`;
    try {
      await execDatabase(connId, sql);"""
NEW_RENAME = """    const { schema, table } = renameState;
    try {
      await renameTable(connId, { schema, table, newName: name }, localStorage.getItem("omni.currentDb") || undefined);"""
if OLD_RENAME in s2:
    s2 = s2.replace(OLD_RENAME, NEW_RENAME, 1)
    print("rename patched")
else:
    print("WARN rename 未匹配")

# 2d) 复制：改调后端
OLD_DUP_HEAD = """    const { schema, table } = copyState;
    try {
      if (isMySQL) {"""
NEW_DUP_HEAD = """    const { schema, table } = copyState;
    try {
      // 结构与数据都由后端按方言生成（MySQL: CREATE TABLE ... LIKE）
      await duplicateTable(
        connId,
        { schema, table, newName: name, withData: true },
        localStorage.getItem("omni.currentDb") || undefined
      );
      if (false) {"""
if OLD_DUP_HEAD in s2:
    s2 = s2.replace(OLD_DUP_HEAD, NEW_DUP_HEAD, 1)
    print("duplicate patched")
else:
    print("WARN duplicate 未匹配")

io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
