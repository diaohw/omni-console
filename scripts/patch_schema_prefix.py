# -*- coding: utf-8 -*-
"""多 schema 时在对象名前显示 schema 前缀（安全的最小改动）。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\SchemaTree.tsx"
s = io.open(P, encoding="utf-8").read()

# 加一个辅助函数
s = s.replace(
    '  const isMySQL = conn?.type === "mysql";',
    """  /** 多模式库（PG）里给对象名加 schema 前缀，避免同名混淆 */
  const withSchema = (db: string, schema: string | undefined) => {
    const multi = (dbState[db]?.schemas?.length ?? 0) > 1;
    return multi && schema ? `${schema}.` : "";
  };

  const isMySQL = conn?.type === "mysql";""",
    1,
)

# 表名
s = s.replace(
    """                                      <Table className="h-4 w-4 shrink-0 text-primary-light" />
                                      <span className="truncate">{t.name}</span>""",
    """                                      <Table className="h-4 w-4 shrink-0 text-primary-light" />
                                      <span className="truncate">
                                        <span className="text-content-faint">
                                          {withSchema(db, t.schema)}
                                        </span>
                                        {t.name}
                                      </span>""",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
