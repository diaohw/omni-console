// Package conn 定义统一连接配置模型与连接类型，是七大能力域共用的基础设施。
package conn

import "time"

// ConnType 连接类型标识，对应七大能力域及其子协议。
type ConnType string

const (
	TypeMySQL     ConnType = "mysql"
	TypePostgres  ConnType = "postgresql"
	TypeDM        ConnType = "dm" // 达梦，专用协议
	TypeRedis     ConnType = "redis"
	TypeMongo     ConnType = "mongodb"
	TypeES        ConnType = "elasticsearch"
	TypeKafka     ConnType = "kafka"
	TypeRabbitMQ  ConnType = "rabbitmq"
	TypeRocketMQ  ConnType = "rocketmq"
	TypeMQTT      ConnType = "mqtt"
	TypeZookeeper ConnType = "zookeeper"
	TypeSSH       ConnType = "ssh"
)

// SSLConfig 数据库 SSL 配置。
type SSLConfig struct {
	Enabled  bool   `json:"enabled"`
	Mode     string `json:"mode"` // disable / require / verify-ca / verify-full
	CA       string `json:"ca,omitempty"`     // CA 证书（PEM 内容）
	CAName   string `json:"caName,omitempty"` // CA 文件名（展示）
	Cert     string `json:"cert,omitempty"`   // 客户端证书（PEM 内容）
	CertName string `json:"certName,omitempty"`
	Key      string `json:"key,omitempty"` // 客户端私钥（PEM 内容，加密落库）
	KeyName  string `json:"keyName,omitempty"`
}

// HTTPConfig 数据库 HTTP 隧道配置（对标 Navicat 的 HTTP 隧道）。
type HTTPConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
}

// AdvancedConfig 数据库高级配置（连接参数）。
type AdvancedConfig struct {
	Charset        string `json:"charset,omitempty"`
	ConnectTimeout int    `json:"connectTimeout,omitempty"` // 秒
	ReadTimeout    int    `json:"readTimeout,omitempty"`    // 秒
	WriteTimeout   int    `json:"writeTimeout,omitempty"`   // 秒
	Keepalive      int    `json:"keepalive,omitempty"`      // 秒
}

// ConnCategory 连接大类型（总表 connection.category）。
type ConnCategory string

const (
	CategoryDatabase  ConnCategory = "database"
	CategoryRedis     ConnCategory = "redis"
	CategoryMongo     ConnCategory = "mongodb"
	CategoryES        ConnCategory = "elasticsearch"
	CategoryMQ        ConnCategory = "mq" // 消息队列大类：Kafka / RabbitMQ / RocketMQ / MQTT 等
	CategoryKafka     ConnCategory = "kafka"
	CategoryRabbitMQ  ConnCategory = "rabbitmq"
	CategoryZookeeper ConnCategory = "zookeeper"
	CategorySSH       ConnCategory = "ssh"
)

// CategoryOf 返回具体类型所属的大类型（数据库类归为 database；消息队列归为 mq）。
func CategoryOf(t ConnType) ConnCategory {
	switch t {
	case TypeMySQL, TypePostgres, TypeDM:
		return CategoryDatabase
	case TypeKafka, TypeRabbitMQ, TypeRocketMQ, TypeMQTT:
		return CategoryMQ
	}
	return ConnCategory(t)
}

// ConnConfig 统一连接配置。密码仅以明文形式存在于内存，持久化时经 AES-GCM 加密。
type ConnConfig struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Category  ConnCategory      `json:"category"`
	Type      ConnType          `json:"type"`
	Host      string            `json:"host"`
	Port      int               `json:"port"`
	User      string            `json:"user"`
	Password  string            `json:"password"`           // 仅内存明文
	Database  string            `json:"database"`           // 默认库/索引/主题
	GroupID   string            `json:"groupId"`            // 分组 ID（关联 connection_group）
	Group     string            `json:"group"`              // 分组名称
	Tags      []string          `json:"tags"`               // 标签
	SSHHost   string            `json:"sshHost,omitempty"`  // SSH 跳板机主机
	SSHPort   int               `json:"sshPort,omitempty"`  // SSH 跳板机端口
	SSHUser   string            `json:"sshUser,omitempty"`  // SSH 跳板机用户
	SSHPass   string            `json:"sshPass,omitempty"`  // SSH 跳板机密码
	Extra     map[string]string `json:"extra,omitempty"`    // 能力域扩展参数

	// 数据库类专属（持久化于独立表 db_connection）
	RememberPassword bool            `json:"rememberPassword,omitempty"` // 记住密码
	ReadOnly         bool            `json:"readOnly,omitempty"`         // 只读连接
	// Schema 运行时默认模式（不持久化）：PostgreSQL 执行前 SET search_path
	Schema           string          `json:"schema,omitempty"`
	SSL              *SSLConfig      `json:"ssl,omitempty"`              // SSL 配置
	HTTP             *HTTPConfig     `json:"http,omitempty"`             // HTTP 隧道
	Advanced         *AdvancedConfig `json:"advanced,omitempty"`         // 高级连接参数
	CreatedAt time.Time         `json:"createdAt"`
	UpdatedAt time.Time         `json:"updatedAt"`
}

// Address 返回 host:port 形式地址。
func (c *ConnConfig) Address() string {
	return joinHostPort(c.Host, c.Port)
}

// Masked 返回脱敏后的配置副本，避免日志/序列化泄露密码。
func (c *ConnConfig) Masked() *ConnConfig {
	cp := *c
	cp.Password = ""
	return &cp
}
