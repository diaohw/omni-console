package dialect

import (
	"fmt"
	"strings"

	"omni-console/engine/internal/conn"
)

// Grantee 授权对象（MySQL 是 用户@主机；PG/达梦 是角色名）。
type Grantee struct {
	Name string `json:"name"`
	Host string `json:"host,omitempty"`
	Role bool   `json:"role"`
	Note string `json:"note,omitempty"`
}

// Grant 一条权限记录。
type Grant struct {
	Object    string `json:"object"`    // 库.表 / 模式.表 / 整库
	Privilege string `json:"privilege"` // SELECT / INSERT / ... / ALL
	Grantable string `json:"grantable"` // YES / NO
	Grantor   string `json:"grantor,omitempty"`
}

// PrivReq 授予/回收权限请求。
type PrivReq struct {
	Grantee   string `json:"grantee"`
	Host      string `json:"host"`
	Privilege string `json:"privilege"`
	Database  string `json:"database"`
	Schema    string `json:"schema"`
	Table     string `json:"table"`
	WithGrant bool   `json:"withGrant"`
}

// privilegeWhitelist 允许授予的权限（白名单，避免拼接任意 SQL）。
var privilegeWhitelist = map[string]bool{
	"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true,
	"ALL": true, "ALL PRIVILEGES": true,
	"EXECUTE": true, "REFERENCES": true,
}

func privIdent(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for i, r := range name {
		ok := r == '_' || r == '$' || r == '#' || r == '-' || r == '.' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9' && i > 0)
		if !ok {
			return false
		}
	}
	return true
}

// hostIdent 主机名校验：允许字母数字、点、短横、下划线与 % 通配（MySQL）。
func hostIdent(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for _, r := range name {
		ok := r == '.' || r == '-' || r == '_' || r == '%' || r == ':' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			return false
		}
	}
	return true
}

func quotePriv(typ conn.ConnType, name string) string {
	if typ == conn.TypeMySQL || typ == conn.TypeClickHouse {
		return "`" + name + "`"
	}
	return `"` + name + `"`
}

// GranteesSQL 列出可授权的用户/角色。
func GranteesSQL(typ conn.ConnType) (string, error) {
	switch typ {
	case conn.TypeMySQL:
		return "SELECT user, host FROM mysql.user ORDER BY user, host", nil
	case conn.TypePostgres:
		return "SELECT rolname, rolcanlogin FROM pg_roles WHERE rolname NOT LIKE 'pg\\_%' ORDER BY rolname", nil
	case conn.TypeDM:
		return "SELECT USERNAME FROM DBA_USERS ORDER BY USERNAME", nil
	case conn.TypeClickHouse:
		// ClickHouse 用户不带 host，用户/角色均在 system.users
		return "SELECT name FROM system.users ORDER BY name", nil
	}
	return "", fmt.Errorf("连接类型 %s 不支持权限管理", typ)
}

// ParseGrantees 把查询结果转成授权对象列表。
func ParseGrantees(typ conn.ConnType, rows [][]any) []Grantee {
	out := make([]Grantee, 0, len(rows))
	for _, r := range rows {
		if len(r) == 0 || r[0] == nil {
			continue
		}
		g := Grantee{Name: fmt.Sprint(r[0])}
		switch typ {
		case conn.TypeMySQL:
			if len(r) > 1 && r[1] != nil {
				g.Host = fmt.Sprint(r[1])
			}
			// MySQL 的 root@localhost 之类，把系统账号标出来，避免误操作
			if g.Name == "root" || g.Name == "mysql.sys" || g.Name == "mysql.session" {
				g.Note = "系统账号"
			}
		case conn.TypePostgres:
			if len(r) > 1 {
				g.Role = fmt.Sprint(r[1]) != "true" && fmt.Sprint(r[1]) != "t"
			}
		case conn.TypeClickHouse:
			// default 为内置管理员账号，标出系统账号避免误操作
			if g.Name == "default" {
				g.Note = "系统账号"
			}
		}
		out = append(out, g)
	}
	return out
}

// GrantsSQL 查询某个授权对象当前的权限。
func GrantsSQL(typ conn.ConnType, g Grantee) (string, error) {
	esc := strings.ReplaceAll
	switch typ {
	case conn.TypeMySQL:
		return fmt.Sprintf("SHOW GRANTS FOR '%s'@'%s'", esc(g.Name, "'", "''"), esc(g.Host, "'", "''")), nil
	case conn.TypePostgres:
		return fmt.Sprintf(`SELECT table_schema || '.' || table_name AS object,
       privilege_type,
       is_grantable,
       grantor
  FROM information_schema.role_table_grants
 WHERE grantee = '%s'
 ORDER BY table_schema, table_name, privilege_type`, esc(g.Name, "'", "''")), nil
	case conn.TypeDM:
		// 注意：object 是达梦的保留字，别名换成 obj_name
		return fmt.Sprintf(`SELECT OWNER || '.' || TABLE_NAME AS obj_name,
       PRIVILEGE,
       GRANTABLE
  FROM DBA_TAB_PRIVS
 WHERE GRANTEE = '%s'
 ORDER BY OWNER, TABLE_NAME, PRIVILEGE`, strings.ToUpper(esc(g.Name, "'", "''"))), nil
	case conn.TypeClickHouse:
		// system.grants 按 (database, table) 粒度记录授权；库级授权的 table 为空。
		// database/table 是保留字，统一加反引号；is_partial_revoke=1 的记录是撤销标记，不展示。
		return fmt.Sprintf("SELECT concat(if(ifNull(`database`, '') = '', '*', ifNull(`database`, '')), '.', "+
			"if(ifNull(`table`, '') = '', '*', ifNull(`table`, ''))) AS obj_name, "+
			"ifNull(toString(access_type), '') AS priv_name, "+
			"if(ifNull(grant_option, 0) = 0, 'NO', 'YES') AS grantable "+
			"FROM system.grants WHERE ifNull(user_name, '') = '%s' AND ifNull(is_partial_revoke, 0) = 0 "+
			"ORDER BY obj_name, priv_name", esc(g.Name, "'", "''")), nil
	}
	return "", fmt.Errorf("连接类型 %s 不支持权限管理", typ)
}

// ParseGrants 解析权限查询结果。
// MySQL 的 SHOW GRANTS 返回的是整句授权语句，这里原样放进 Object 供界面展示。
func ParseGrants(typ conn.ConnType, rows [][]any) []Grant {
	out := make([]Grant, 0, len(rows))
	for _, r := range rows {
		switch typ {
		case conn.TypeMySQL:
			if len(r) > 0 && r[0] != nil {
				s := fmt.Sprint(r[0])
				out = append(out, Grant{Object: s, Privilege: "", Grantable: ""})
			}
		default:
			g := Grant{}
			if len(r) > 0 && r[0] != nil {
				g.Object = fmt.Sprint(r[0])
			}
			if len(r) > 1 && r[1] != nil {
				g.Privilege = fmt.Sprint(r[1])
			}
			if len(r) > 2 && r[2] != nil {
				g.Grantable = fmt.Sprint(r[2])
			}
			if len(r) > 3 && r[3] != nil {
				g.Grantor = fmt.Sprint(r[3])
			}
			out = append(out, g)
		}
	}
	return out
}

// GrantSQL 生成授予/回收权限的语句（SQL 由后端拼，前端不传 SQL）。
func GrantSQL(typ conn.ConnType, req *PrivReq, revoke bool) (string, error) {
	if !privIdent(req.Grantee) {
		return "", fmt.Errorf("非法授权对象：%s", req.Grantee)
	}
	if req.Host != "" && !hostIdent(req.Host) {
		return "", fmt.Errorf("非法主机：%s", req.Host)
	}
	priv := strings.ToUpper(strings.TrimSpace(req.Privilege))
	if priv == "" {
		return "", fmt.Errorf("缺少权限类型")
	}
	if !privilegeWhitelist[priv] {
		return "", fmt.Errorf("不支持的权限类型：%s", priv)
	}
	if priv == "ALL" && typ == conn.TypePostgres {
		priv = "ALL PRIVILEGES"
	}

	switch typ {
	case conn.TypeMySQL:
		db := req.Database
		tbl := req.Table
		if db == "" {
			return "", fmt.Errorf("缺少库名")
		}
		if !privIdent(db) || (tbl != "" && !privIdent(tbl)) {
			return "", fmt.Errorf("非法的库/表名")
		}
		if tbl == "" {
			tbl = "*"
		}
		target := fmt.Sprintf("`%s`.%s", db, quotePriv(typ, tbl))
		if tbl == "*" {
			target = fmt.Sprintf("`%s`.*", db)
		}
		user := fmt.Sprintf("'%s'@'%s'", req.Grantee, req.Host)
		if revoke {
			return fmt.Sprintf("REVOKE %s ON %s FROM %s", priv, target, user), nil
		}
		sqlText := fmt.Sprintf("GRANT %s ON %s TO %s", priv, target, user)
		if req.WithGrant {
			sqlText += " WITH GRANT OPTION"
		}
		return sqlText, nil
	case conn.TypePostgres:
		role := quotePriv(typ, req.Grantee)
		if req.Table != "" {
			if !privIdent(req.Schema) || !privIdent(req.Table) {
				return "", fmt.Errorf("非法的模式/表名")
			}
			target := fmt.Sprintf("TABLE %s.%s", quotePriv(typ, req.Schema), quotePriv(typ, req.Table))
			if revoke {
				return fmt.Sprintf("REVOKE %s ON %s FROM %s", priv, target, role), nil
			}
			sqlText := fmt.Sprintf("GRANT %s ON %s TO %s", priv, target, role)
			if req.WithGrant {
				sqlText += " WITH GRANT OPTION"
			}
			return sqlText, nil
		}
		if req.Schema != "" {
			if !privIdent(req.Schema) {
				return "", fmt.Errorf("非法的模式名")
			}
			target := fmt.Sprintf("ALL TABLES IN SCHEMA %s", quotePriv(typ, req.Schema))
			if revoke {
				return fmt.Sprintf("REVOKE %s ON %s FROM %s", priv, target, role), nil
			}
			sqlText := fmt.Sprintf("GRANT %s ON %s TO %s", priv, target, role)
			if req.WithGrant {
				sqlText += " WITH GRANT OPTION"
			}
			return sqlText, nil
		}
		return "", fmt.Errorf("请选择模式或表")
	case conn.TypeDM:
		role := quotePriv(typ, strings.ToUpper(req.Grantee))
		if req.Table != "" {
			if !privIdent(req.Schema) || !privIdent(req.Table) {
				return "", fmt.Errorf("非法的模式/表名")
			}
			target := fmt.Sprintf("%s.%s", quotePriv(typ, strings.ToUpper(req.Schema)), quotePriv(typ, req.Table))
			if revoke {
				return fmt.Sprintf("REVOKE %s ON %s FROM %s", priv, target, role), nil
			}
			sqlText := fmt.Sprintf("GRANT %s ON %s TO %s", priv, target, role)
			if req.WithGrant {
				sqlText += " WITH GRANT OPTION"
			}
			return sqlText, nil
		}
		return "", fmt.Errorf("请选择模式与表")
	case conn.TypeClickHouse:
		// 权限类型转换：ClickHouse 的 UPDATE / DELETE 需要写成 ALTER UPDATE / ALTER DELETE
		privSQL := priv
		switch priv {
		case "UPDATE":
			privSQL = "ALTER UPDATE"
		case "DELETE":
			privSQL = "ALTER DELETE"
		case "EXECUTE", "REFERENCES":
			return "", fmt.Errorf("ClickHouse 不支持权限类型：%s", priv)
		}
		db := req.Database
		if db == "" {
			db = req.Schema
		}
		if db == "" {
			return "", fmt.Errorf("缺少库名")
		}
		if db != "*" && !privIdent(db) {
			return "", fmt.Errorf("非法的库名")
		}
		if req.Table != "" && req.Table != "*" && !privIdent(req.Table) {
			return "", fmt.Errorf("非法表名")
		}
		var target string
		switch {
		case db == "*" || req.Table == "*":
			if db == "*" {
				target = "*.*"
			} else {
				target = quotePriv(typ, db) + ".*"
			}
		case req.Table != "":
			target = quotePriv(typ, db) + "." + quotePriv(typ, req.Table)
		default:
			target = quotePriv(typ, db) + ".*"
		}
		role := quotePriv(typ, req.Grantee)
		if revoke {
			return fmt.Sprintf("REVOKE %s ON %s FROM %s", privSQL, target, role), nil
		}
		sqlText := fmt.Sprintf("GRANT %s ON %s TO %s", privSQL, target, role)
		if req.WithGrant {
			sqlText += " WITH GRANT OPTION"
		}
		return sqlText, nil
	}
	return "", fmt.Errorf("连接类型 %s 不支持权限管理", typ)
}
