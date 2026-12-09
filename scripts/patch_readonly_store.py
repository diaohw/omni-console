# -*- coding: utf-8 -*-
"""db_connection 增加 read_only 列（只读连接）。"""
import io

# ---------- store.go：记录结构 ----------
P1 = r"E:\Workspace\omni-console\engine\internal\store\store.go"
s = io.open(P1, encoding="utf-8").read()
s = s.replace(
    """	RememberPassword bool
	SSLJSON          string""",
    """	RememberPassword bool
	// ReadOnly 只读连接：拒绝一切非查询语句
	ReadOnly bool
	SSLJSON  string""",
)
io.open(P1, "w", encoding="utf-8").write(s)

# ---------- sqlite.go ----------
P2 = r"E:\Workspace\omni-console\engine\internal\store\sqlite.go"
s = io.open(P2, encoding="utf-8").read()

# 1) 建表（SQLite + PG 共用同一段文本，两处都替换）
OLD_COL = """    remember_password INTEGER NOT NULL DEFAULT 0,
    ssl_json          TEXT NOT NULL DEFAULT '{}',"""
NEW_COL = """    remember_password INTEGER NOT NULL DEFAULT 0,
    read_only         INTEGER NOT NULL DEFAULT 0,
    ssl_json          TEXT NOT NULL DEFAULT '{}',"""
n = s.count(OLD_COL)
s = s.replace(OLD_COL, NEW_COL)

# 2) 列清单
s = s.replace(
    '''const dbConnColumns = `connection_id,db_type,host,port,"user",password_enc,database,remember_password,ssl_json,http_json,advanced_json,created_at,updated_at`''',
    '''const dbConnColumns = `connection_id,db_type,host,port,"user",password_enc,database,remember_password,read_only,ssl_json,http_json,advanced_json,created_at,updated_at`''',
)

# 3) upsert
s = s.replace(
    """	remember := 0
	if r.RememberPassword {
		remember = 1
	}
	const upsert = `
INSERT INTO db_connection (connection_id,db_type,host,port,user,password_enc,database,remember_password,ssl_json,http_json,advanced_json,created_at,updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(connection_id) DO UPDATE SET
    db_type=excluded.db_type, host=excluded.host, port=excluded.port,
    user=excluded.user, password_enc=excluded.password_enc, database=excluded.database,
    remember_password=excluded.remember_password,
    ssl_json=excluded.ssl_json, http_json=excluded.http_json, advanced_json=excluded.advanced_json,
    updated_at=excluded.updated_at`
	_, err := s.Exec(upsert,
		r.ConnectionID, r.DBType, r.Host, r.Port, r.User, r.PasswordEnc, r.Database,
		remember, r.SSLJSON, r.HTTPJSON, r.AdvancedJSON,
		r.CreatedAt.UTC().Format(timeLayout), r.UpdatedAt.UTC().Format(timeLayout),
	)""",
    """	remember := 0
	if r.RememberPassword {
		remember = 1
	}
	readOnly := 0
	if r.ReadOnly {
		readOnly = 1
	}
	const upsert = `
INSERT INTO db_connection (connection_id,db_type,host,port,user,password_enc,database,remember_password,read_only,ssl_json,http_json,advanced_json,created_at,updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(connection_id) DO UPDATE SET
    db_type=excluded.db_type, host=excluded.host, port=excluded.port,
    user=excluded.user, password_enc=excluded.password_enc, database=excluded.database,
    remember_password=excluded.remember_password, read_only=excluded.read_only,
    ssl_json=excluded.ssl_json, http_json=excluded.http_json, advanced_json=excluded.advanced_json,
    updated_at=excluded.updated_at`
	_, err := s.Exec(upsert,
		r.ConnectionID, r.DBType, r.Host, r.Port, r.User, r.PasswordEnc, r.Database,
		remember, readOnly, r.SSLJSON, r.HTTPJSON, r.AdvancedJSON,
		r.CreatedAt.UTC().Format(timeLayout), r.UpdatedAt.UTC().Format(timeLayout),
	)""",
)

# 4) scanDBConn
s = s.replace(
    """	var remember int
	var createdAt, updatedAt string
	err := sc.Scan(
		&r.ConnectionID, &r.DBType, &r.Host, &r.Port, &r.User, &r.PasswordEnc, &r.Database,
		&remember, &r.SSLJSON, &r.HTTPJSON, &r.AdvancedJSON,
		&createdAt, &updatedAt,
	)""",
    """	var remember, readOnly int
	var createdAt, updatedAt string
	err := sc.Scan(
		&r.ConnectionID, &r.DBType, &r.Host, &r.Port, &r.User, &r.PasswordEnc, &r.Database,
		&remember, &readOnly, &r.SSLJSON, &r.HTTPJSON, &r.AdvancedJSON,
		&createdAt, &updatedAt,
	)""",
)
s = s.replace(
    "	r.RememberPassword = remember != 0\n",
    "	r.RememberPassword = remember != 0\n	r.ReadOnly = readOnly != 0\n",
)

# 5) 老库升级
s = s.replace(
    '	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN created_at TEXT NOT NULL DEFAULT \'\'")',
    '	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN created_at TEXT NOT NULL DEFAULT \'\'")\n'
    '	_, _ = s.Exec("ALTER TABLE db_connection ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0")',
)

io.open(P2, "w", encoding="utf-8").write(s)
print("ok: ddl blocks patched =", n)
