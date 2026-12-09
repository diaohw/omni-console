# -*- coding: utf-8 -*-
"""给 schemadump 加表/列注释映射，导出时输出到 schema.sql。"""
import io

P = r"E:\Workspace\omni-console\engine\cmd\schemadump\main.go"
s = io.open(P, encoding="utf-8").read()

META = '''
// tableComments 元数据库表的用途说明。
var tableComments = map[string]string{
	"audit":            "操作审计日志：登录、DDL 等动作留痕",
	"connection":       "连接配置：左侧树的数据源（数据库 / 中间件 / NoSQL）",
	"connection_group": "连接分组：左侧树的文件夹层级",
	"db_connection":    "数据库连接专属参数：1:1 关联 connection.id",
	"ddl_history":      "表结构变更历史：记录变更前后快照与实际执行的 SQL",
	"user":             "登录用户（cluster 模式启用鉴权时使用）",
}

// columnComments 按「表.字段」给字段加说明。
var columnComments = map[string]string{
	// audit
	"audit.id":     "自增主键",
	"audit.time":   "操作时间（unix 秒）",
	"audit.user":   "操作者：cluster 模式为登录用户，否则为 local",
	"audit.action": "动作类型：login / login_failed / logout / ddl",
	"audit.detail": "详情：DDL 存 SQL，登录存用户名",

	// connection
	"connection.id":           "连接 ID（32 位 hex，稳定主键）",
	"connection.name":         "显示名称",
	"connection.category":     "分类：database / middleware / nosql 等",
	"connection.type":         "类型：mysql / postgresql / dm / redis / mongodb …",
	"connection.host":         "主机",
	"connection.port":         "端口",
	"connection.user":         "登录用户名",
	"connection.password_enc": "加密后的密码",
	"connection.database":     "默认库名",
	"connection.group_id":     "所属分组 ID",
	"connection.group_name":   "所属分组名（冗余，避免连表）",
	"connection.tags_json":    "标签数组（JSON）",
	"connection.extra_json":   "扩展参数（JSON）",
	"connection.ssh_host":     "SSH 隧道主机",
	"connection.ssh_port":     "SSH 隧道端口",
	"connection.ssh_user":     "SSH 隧道用户",
	"connection.ssh_pass":     "SSH 隧道密码（加密）",
	"connection.created_at":   "创建时间",
	"connection.updated_at":   "更新时间",

	// connection_group
	"connection_group.id":         "分组 ID",
	"connection_group.parent_id":  "父分组 ID（预留，当前为平铺一层）",
	"connection_group.name":       "分组名",
	"connection_group.created_at": "创建时间",
	"connection_group.updated_at": "更新时间",

	// db_connection
	"db_connection.connection_id":     "关联 connection.id",
	"db_connection.db_type":           "数据库类型（冗余，便于独立查询）",
	"db_connection.host":              "主机",
	"db_connection.port":              "端口",
	"db_connection.user":              "登录用户名",
	"db_connection.password_enc":      "加密后的密码",
	"db_connection.database":          "数据库名",
	"db_connection.remember_password": "是否记住密码（1/0）",
	"db_connection.ssl_json":          "SSL 配置（JSON）",
	"db_connection.http_json":         "HTTP 代理 / 超时配置（JSON）",
	"db_connection.advanced_json":     "高级参数（JSON）",
	"db_connection.created_at":        "创建时间",
	"db_connection.updated_at":        "更新时间",
	"db_connection.read_only":         "只读连接（1 = 拒绝一切写操作）",

	// ddl_history
	"ddl_history.id":            "自增主键",
	"ddl_history.ts":            "变更时间（unix 秒）",
	"ddl_history.user":          "操作者",
	"ddl_history.conn_id":       "连接 ID（不含库名）",
	"ddl_history.conn_name":     "当时的连接名快照",
	"ddl_history.schema_name":   "模式名（PG 的 public / MySQL 为库名）",
	"ddl_history.table_name":    "表名",
	"ddl_history.action":        "动作：create / alter",
	"ddl_history.before_ddl":    "[已废弃] 旧版存变更前的 DDL 文本，改用 before_json",
	"ddl_history.statements":    "本次实际执行的 SQL（多条以 ; 换行分隔）",
	"ddl_history.duration_ms":   "执行耗时（毫秒）",
	"ddl_history.database_name": "目标库名（PG 一个连接下有多库）",
	"ddl_history.result":        "执行结果：ok 或失败原因",
	"ddl_history.db_type":       "数据库类型：mysql / postgresql / dm",
	"ddl_history.before_json":   "变更前的表结构快照（TableDefinition JSON）",
	"ddl_history.after_json":    "变更后的表结构快照（仅成功时采集）",

	// user
	"user.id":            "用户 ID",
	"user.username":      "登录名（唯一）",
	"user.password_hash": "密码哈希（bcrypt）",
	"user.role":          "角色：admin / user",
	"user.created_at":    "创建时间（unix 秒）",
}
'''

s = s.replace("func listTables(db *sql.DB)", META + "\nfunc listTables(db *sql.DB)", 1)

# 列定义右侧追加注释
s = s.replace(
    """		line := fmt.Sprintf("  %-16s %s", quote(name), colType)
		if nullable == "NO" {
			line += " NOT NULL"
		}
		if def != "" {
			line += " DEFAULT " + def
		}
		defs = append(defs, line)""",
    """		line := fmt.Sprintf("  %-16s %s", quote(name), colType)
		if nullable == "NO" {
			line += " NOT NULL"
		}
		if def != "" {
			line += " DEFAULT " + def
		}
		if c, ok := columnComments[table+"."+name]; ok {
			line += "  -- " + c
		}
		defs = append(defs, line)""",
    1,
)

# 表头输出用途说明
s = s.replace(
    '''	var b strings.Builder
	fmt.Fprintf(&b, "CREATE TABLE %s (\\n%s\\n);\\n", quote(table), strings.Join(defs, ",\\n"))''',
    '''	var b strings.Builder
	if c, ok := tableComments[table]; ok {
		fmt.Fprintf(&b, "-- %s\\n", c)
	}
	fmt.Fprintf(&b, "CREATE TABLE %s (\\n%s\\n);\\n", quote(table), strings.Join(defs, ",\\n"))''',
    1,
)

io.open(P, "w", encoding="utf-8").write(s)
print("ok")
