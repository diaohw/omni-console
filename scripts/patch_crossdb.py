# -*- coding: utf-8 -*-
"""让 PostgreSQL 支持「按库名跨库」列出表/视图/存储过程（重连到目标库）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\sqlexec\executor.go"
src = io.open(P, encoding="utf-8").read()

HELPER = '''
// dialectDBFor 返回「指定库」的连接与方言。
// PostgreSQL 的连接绑定单库，跨库时克隆配置并以独立缓存键重连；
// MySQL/达梦无此概念，database 即 schema，直接复用原连接。
func (e *Executor) dialectDBFor(cfg *conn.ConnConfig, database string) (*sql.DB, dialect.Dialect, error) {
	if database == "" || database == cfg.Database || cfg.Type != conn.TypePostgres {
		return e.dialectDB(cfg)
	}
	cp := *cfg
	cp.Database = database
	cp.ID = cfg.ID + "#" + database // 独立缓存键，避免覆盖主连接
	db, err := e.GetDB(&cp)
	if err != nil {
		return nil, nil, err
	}
	d, err := dialect.MustGet(cfg.Type)
	if err != nil {
		return nil, nil, err
	}
	return db, d, nil
}

func (e *Executor) dialectDB(cfg *conn.ConnConfig) (*sql.DB, dialect.Dialect, error) {'''

src = src.replace("func (e *Executor) dialectDB(cfg *conn.ConnConfig) (*sql.DB, dialect.Dialect, error) {", HELPER, 1)

# Tables：PG 跨库时 schema 传空
src = src.replace(
    '''func (e *Executor) Tables(ctx context.Context, cfg *conn.ConnConfig, schema string) ([]dialect.TableMeta, error) {
	db, d, err := e.dialectDB(cfg)
	if err != nil {
		return nil, err
	}
	return d.Tables(ctx, db, schema)
}''',
    '''func (e *Executor) Tables(ctx context.Context, cfg *conn.ConnConfig, database string) ([]dialect.TableMeta, error) {
	db, d, err := e.dialectDBFor(cfg, database)
	if err != nil {
		return nil, err
	}
	// PostgreSQL 跨库后查该库全部非系统 schema
	schema := database
	if cfg.Type == conn.TypePostgres {
		schema = ""
	}
	return d.Tables(ctx, db, schema)
}''',
    1,
)

io.open(P, "w", encoding="utf-8").write(src)
print("ok")
