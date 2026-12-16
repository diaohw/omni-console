// Package store 定义连接配置的持久化抽象。
// 本地（桌面 sidecar / 单机自托管）用 SQLite，服务端集中部署可替换为 PostgreSQL。
package store

import (
	"fmt"
	"time"
)

// ConnRecord 连接配置的持久化记录（总表 connection：记录大类型与公共元信息）。
// 数据库类连接的连接信息保存在独立表 db_connection。
type ConnRecord struct {
	ID          string
	Name        string
	Category    string // 大类型：database/redis/mongodb/elasticsearch/kafka/rabbitmq/zookeeper/ssh
	Type        string // 具体类型（非数据库使用；数据库具体类型见 db_connection.db_type）
	Host        string
	Port        int
	User        string
	PasswordEnc string
	Database    string
	GroupID     string // 关联 connection_group.id
	GroupName   string // 分组名称（冗余便于展示/兼容旧数据）
	TagsJSON    string
	ExtraJSON   string
	SSHHost     string
	SSHPort     int
	SSHUser     string
	SSHPassEnc  string
	// SSLJSON 非数据库连接的 TLS 配置（Redis / MongoDB / ES / Kafka / RabbitMQ / ZooKeeper）
	SSLJSON   string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// UserRecord 用户持久化记录。密码为 bcrypt 哈希。
type UserRecord struct {
	ID           string
	Username     string
	PasswordHash string
	Role         string // admin / user
	CreatedAt    int64  // unix 秒
}

// SessionRecord 登录会话。落库保存，保证引擎重启后登录态不丢。
type SessionRecord struct {
	Token     string
	Username  string
	CreatedAt int64 // unix 秒
	ExpiresAt int64 // unix 秒
	LastSeen  int64 // unix 秒
}

// Open 按驱动类型打开元数据存储。
//   - sqlite（默认）：dsn 为数据库文件路径
//   - postgres：dsn 为 libpq 连接串
//   - mysql：dsn 为 go-sql-driver 连接串
func Open(driver, dsn string) (Store, error) {
	switch driver {
	case "", "sqlite":
		return OpenSQLite(dsn)
	case "postgres", "postgresql":
		return OpenPostgres(dsn)
	case "mysql", "mariadb":
		return OpenMySQL(dsn)
	default:
		return nil, fmt.Errorf("不支持的存储驱动: %s（可选 sqlite / postgres / mysql）", driver)
	}
}

// GroupRecord 连接分组持久化记录（独立表 connection_group）。
// 默认分组 id 固定为 DefaultGroupID。
type GroupRecord struct {
	ID        string    `json:"id"`
	ParentID  string    `json:"parentId"` // 父分组 ID（空 = 根级节点）
	Name      string    `json:"name"`
	Sort      int       `json:"sort"` // 同级排序号（小的在前，拖拽排序写入）
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// DefaultGroupID 默认分组固定 ID。
const DefaultGroupID = "default"

// DefaultGroupName 默认分组名称。
const DefaultGroupName = "默认分组"

// AuditRecord 审计日志持久化记录。
type AuditRecord struct {
	Time   int64 // unix 秒
	User   string
	Action string
	Detail string
}

// DDLHistoryRecord 表结构变更历史（独立表 ddl_history）。
// 同时保存「变更前的建表语句」与「本次实际执行的 SQL」，便于审计与回滚。
type DDLHistoryRecord struct {
	ID   int64  `json:"id"`
	Time int64  `json:"time"` // unix 秒
	User string `json:"user"`
	// ConnID 连接 ID（稳定主键，不含库名）
	ConnID string `json:"connId"`
	// ConnName 当时的连接名快照（连接改名后历史仍显示旧名）
	ConnName string `json:"connName"`
	// Database 目标库名（PostgreSQL 一个连接下可有多个库）
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
	Action   string `json:"action"` // create / alter
	// DBType 数据库类型（mysql / postgresql / dm）
	DBType string `json:"dbType"`
	// BeforeJSON 变更前的表结构快照（TableDefinition JSON，新建表为空）
	BeforeJSON string `json:"beforeJson"`
	// AfterJSON 变更后的表结构快照（仅成功时采集）
	AfterJSON  string `json:"afterJson"`
	Statements string `json:"statements"` // 实际执行的 SQL（多条以 ; 换行分隔）
	// Result 执行结果：成功为 "ok"，失败为失败原因（如 PG 原始报错）
	Result     string `json:"result"`
	DurationMs int64  `json:"durationMs"`
}

// ResultOK 成功标识。
const ResultOK = "ok"

// DBConnectionRecord 数据库连接的完整配置（独立表 db_connection，1:1 关联 connection.id）。
// 承载：具体子类型（mysql/postgresql/dm）+ 连接信息 + SSL / HTTP / 高级参数 / 记住密码。
type DBConnectionRecord struct {
	ConnectionID     string
	DBType           string // mysql / postgresql / dm
	Host             string
	Port             int
	User             string
	PasswordEnc      string
	Database         string
	RememberPassword bool
	// ReadOnly 只读连接：拒绝一切非查询语句
	ReadOnly bool
	SSLJSON  string
	HTTPJSON         string
	AdvancedJSON     string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// ERLayoutRecord ER 图的布局（独立表 er_layout）。
// 一张图 = 一个连接的某个模式，同一 (conn_id, schema) 只有一条记录。
type ERLayoutRecord struct {
	ConnID     string    `json:"connId"`
	Schema     string    `json:"schema"`
	LayoutJSON string    `json:"layoutJson"` // 前端序列化的节点坐标/缩放/平移
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Store 存储接口：连接配置 + 用户 + 审计日志。
type Store interface {
	ListConnections() ([]*ConnRecord, error)
	GetConnection(id string) (*ConnRecord, error)
	SaveConnection(r *ConnRecord) error
	DeleteConnection(id string) error

	// 数据库连接完整配置（独立表 db_connection）
	GetDBConnection(id string) (*DBConnectionRecord, error)
	ListDBConnections() ([]*DBConnectionRecord, error)
	SaveDBConnection(r *DBConnectionRecord) error
	DeleteDBConnection(id string) error

	// 连接分组（独立表 connection_group）
	ListGroups() ([]*GroupRecord, error)
	GetGroup(id string) (*GroupRecord, error)
	GetGroupByName(name string) (*GroupRecord, error)
	SaveGroup(r *GroupRecord) error
	DeleteGroup(id string) error
	// CountConnectionsInGroup 统计某分组下的连接数量。
	CountConnectionsInGroup(groupID string) (int, error)
	// MoveConnectionsToGroup 把某分组下的连接迁移到另一个分组。
	MoveConnectionsToGroup(fromID, toID string) error
	// ReorderGroups 按 ids 的顺序重写同父级分组的排序号。
	ReorderGroups(parentID string, ids []string) error

	ListUsers() ([]*UserRecord, error)
	GetUser(username string) (*UserRecord, error)
	SaveUser(r *UserRecord) error
	DeleteUser(username string) error

	// ---- 登录会话（独立表 session）----
	// 会话落库而不是只放内存：进程/容器重启后 token 仍然有效，不用重新登录。
	SaveSession(r *SessionRecord) error
	GetSession(token string) (*SessionRecord, error)
	// TouchSession 记录最近使用时间（顺带做滑动过期时可更新 expires_at）。
	TouchSession(token string, lastSeen, expiresAt int64) error
	DeleteSession(token string) error
	// DeleteUserSessions 清空某账号的全部会话（改密码、删账号时踢下线）。
	DeleteUserSessions(username string) error
	// PurgeExpiredSessions 清理已过期会话。
	PurgeExpiredSessions(now int64) error

	ListAudits() ([]*AuditRecord, error)
	AppendAudit(r *AuditRecord) error

	// ---- DDL 变更历史 ----
	AppendDDLHistory(r *DDLHistoryRecord) error
	ListDDLHistory(connID, table string, limit int) ([]*DDLHistoryRecord, error)

	// ---- ER 图布局（独立表 er_layout）----
	GetERLayout(connID, schema string) (*ERLayoutRecord, error)
	SaveERLayout(r *ERLayoutRecord) error
	DeleteERLayout(connID, schema string) error

	// ---- 用户偏好（独立表 user_pref，按账号隔离）----
	// ListPrefs 读取某用户的全部偏好（key → value）。
	ListPrefs(userID string) (map[string]string, error)
	// SavePrefs 批量写入偏好；value 为空串表示删除该键。
	SavePrefs(userID string, kv map[string]string) error
	// DeletePrefs 清空某用户的全部偏好。
	DeletePrefs(userID string) error

	Close() error
}
