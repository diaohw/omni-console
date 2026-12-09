# -*- coding: utf-8 -*-
"""snapshot.go：适配 Executor 方法签名（不含 database 变参）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\snapshot.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    "func (e *Executor) SnapshotTable(\n\tctx context.Context, cfg *conn.ConnConfig, schema, table string, database ...string,\n) (*TableDefinition, error) {",
    "func (e *Executor) SnapshotTable(\n\tctx context.Context, cfg *conn.ConnConfig, schema, table string,\n) (*TableDefinition, error) {",
)
s = s.replace("e.Columns(ctx, cfg, schema, table, database...)", "e.Columns(ctx, cfg, schema, table)")
s = s.replace("e.Indexes(ctx, cfg, schema, table, database...)", "e.Indexes(ctx, cfg, schema, table)")
s = s.replace("e.ForeignKeys(ctx, cfg, schema, table, database...)", "e.ForeignKeys(ctx, cfg, schema, table)")
s = s.replace("e.Checks(ctx, cfg, schema, table, database...)", "e.Checks(ctx, cfg, schema, table)")

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
