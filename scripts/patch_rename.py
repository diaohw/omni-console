# -*- coding: utf-8 -*-
"""支持字段改名（RENAME COLUMN），并修正「删除后同名添加」的 diff 语义。"""
import io

# ---------------- 前端 ----------------
P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDesigner.tsx"
s = io.open(P, encoding="utf-8").read()

# 1) ColumnDef 记原始名
s = s.replace(
    """interface ColumnDef {
  name: string;
  type: string;""",
    """interface ColumnDef {
  name: string;
  /** 来自服务端的原始字段名；为空表示本次新增的行（用于识别改名） */
  origName?: string;
  type: string;""",
)

# 2) reload 时回填 origName
s = s.replace(
    """        return {
          name: c.name,
          type: p.type,""",
    """        return {
          name: c.name,
          origName: c.name,
          type: p.type,""",
)

# 3) save 的 diff 改为按 origName 匹配
OLD = """    } else {
      const orig = new Map(originals.map((o) => [o.name, o]));
      payload = {
        schema,
        table: tableName.trim(),
        addColumns: valid.filter((c) => !orig.has(c.name)).map(spec),
        modifyColumns: valid
          .filter((c) => {
            const o = orig.get(c.name);
            if (!o) return false;
            return (
              o.type !== c.type ||
              o.length !== c.length ||
              o.scale !== c.scale ||
              o.nullable !== c.nullable ||
              o.defaultValue !== c.defaultValue ||
              o.comment !== c.comment
            );
          })
          .map(spec),
        dropColumns: originals.filter((o) => !valid.some((c) => c.name === o.name)).map((o) => o.name),
        addIndexes,
        dropIndexes: droppedIdx,
        addForeignKeys,
        dropForeignKeys: droppedFk,
        addChecks,
        dropChecks: droppedCk,
      };
    }"""

NEW = """    } else {
      const orig = new Map(originals.map((o) => [o.name, o]));

      // 改名：有 origName 且与当前 name 不同
      const renameColumns = valid
        .filter((c) => c.origName && c.origName !== c.name)
        .map((c) => ({ from: c.origName as string, to: c.name }));

      // 改名后的字段用「原定义」对比，避免把改名误判为新增
      const matchOrig = (c: ColumnDef) =>
        c.origName ? orig.get(c.origName) : orig.get(c.name);

      payload = {
        schema,
        table: tableName.trim(),
        // 1) 改名先执行，后续语句都用新名
        renameColumns,
        // 2) 真正的新增：不在原始列表里、也不是改名来的
        addColumns: valid.filter((c) => !matchOrig(c)).map(spec),
        // 3) 修改：按原定义比较；改名不变义的不参与
        modifyColumns: valid
          .filter((c) => {
            const o = matchOrig(c);
            if (!o) return false;
            return (
              o.type !== c.type ||
              o.length !== c.length ||
              o.scale !== c.scale ||
              o.nullable !== c.nullable ||
              o.defaultValue !== c.defaultValue ||
              o.comment !== c.comment
            );
          })
          .map(spec),
        // 4) 删除：原字段既没被同名保留，也没被改名
        dropColumns: originals
          .filter((o) => !valid.some((c) => (c.origName ?? c.name) === o.name))
          .map((o) => o.name),
        addIndexes,
        dropIndexes: droppedIdx,
        addForeignKeys,
        dropForeignKeys: droppedFk,
        addChecks,
        dropChecks: droppedCk,
      };
    }"""
assert OLD in s, "diff 段未匹配"
s = s.replace(OLD, NEW, 1)

# 4) 变更计数加上改名
s = s.replace(
    "    const count =\n      (payload.addColumns?.length ?? 0) +",
    "    const count =\n      (payload.renameColumns?.length ?? 0) +\n      (payload.addColumns?.length ?? 0) +",
)

# 5) 新增行不带 origName（emptyColumn 保持原样即可，因为 origName 是可选）
io.open(P, "w", encoding="utf-8").write(s)

# ---------------- 前端 API 类型 ----------------
P2 = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    """  create?: boolean;
  addColumns?: ColumnSpec[];""",
    """  create?: boolean;
  /** 字段改名（先于其它列操作执行） */
  renameColumns?: { from: string; to: string }[];
  addColumns?: ColumnSpec[];""",
)
io.open(P2, "w", encoding="utf-8").write(s2)

# ---------------- 后端 ----------------
P3 = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s3 = io.open(P3, encoding="utf-8").read()

s3 = s3.replace(
    """// TableAlterReq 表结构变更请求。""",
    """// RenameColumn 字段改名。
type RenameColumn struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// TableAlterReq 表结构变更请求。""",
)

s3 = s3.replace(
    """	AddColumns    []ColumnSpec `json:"addColumns"`""",
    """	// RenameColumns 必须在其它列操作之前执行（后续语句都用新名）
	RenameColumns []RenameColumn `json:"renameColumns"`

	AddColumns    []ColumnSpec `json:"addColumns"`""",
)

# 在「// ---- 字段 ----」前插入改名处理
s3 = s3.replace(
    """	// ---- 字段 ----
	for _, c := range req.AddColumns {""",
    """	// ---- 字段改名（必须先于其它列操作）----
	for _, rn := range req.RenameColumns {
		if err := checkIdent("原字段名", rn.From); err != nil {
			return nil, err
		}
		if err := checkIdent("新字段名", rn.To); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s",
			tbl, quote(typ, rn.From), quote(typ, rn.To)))
	}

	// ---- 字段 ----
	for _, c := range req.AddColumns {""",
    1,
)

io.open(P3, "w", encoding="utf-8").write(s3)
print("ok")
