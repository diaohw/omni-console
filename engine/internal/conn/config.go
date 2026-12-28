// Package conn 定义统一连接配置模型与连接类型，是七大能力域共用的基础设施。
package conn

import (
	"strings"
	"time"
)

// ConnType 连接类型标识，对应七大能力域及其子协议。
type ConnType string

const (
	TypeMySQL      ConnType = "mysql"
	TypePostgres   ConnType = "postgresql"
	TypeDM         ConnType = "dm" // 达梦，专用协议
	TypeClickHouse ConnType = "clickhouse"
	TypeRedis      ConnType = "redis"
	TypeMongo      ConnType = "mongodb"
	TypeES         ConnType = "elasticsearch"
	TypeInfluxDB   ConnType = "influxdb"
	TypeKafka      ConnType = "kafka"
	TypeRabbitMQ   ConnType = "rabbitmq"
	TypeRocketMQ   ConnType = "rocketmq"
	TypeMQTT       ConnType = "mqtt"
	TypeZookeeper  ConnType = "zookeeper"
	TypeSSH        ConnType = "ssh"
)

// SSLConfig 数据库 SSL 配置。
type SSLConfig struct {
	Enabled  bool   `json:"enabled"`
	Mode     string `json:"mode"`             // disable / require / verify-ca / verify-full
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
	CategoryDatabase   ConnCategory = "database"
	CategoryRedis      ConnCategory = "redis"
	CategoryMongo      ConnCategory = "mongodb"
	CategoryES         ConnCategory = "elasticsearch"
	CategoryTimeseries ConnCategory = "timeseries"
	CategoryMQ         ConnCategory = "mq" // 消息队列大类：Kafka / RabbitMQ / RocketMQ / MQTT 等
	CategoryKafka      ConnCategory = "kafka"
	CategoryRabbitMQ   ConnCategory = "rabbitmq"
	CategoryZookeeper  ConnCategory = "zookeeper"
	CategorySSH        ConnCategory = "ssh"
)

// CategoryOf 返回具体类型所属的大类型（数据库类归为 database；消息队列归为 mq）。
func CategoryOf(t ConnType) ConnCategory {
	switch t {
	case TypeMySQL, TypePostgres, TypeDM, TypeClickHouse:
		return CategoryDatabase
	case TypeKafka, TypeRabbitMQ, TypeRocketMQ, TypeMQTT:
		return CategoryMQ
	case TypeInfluxDB:
		return CategoryTimeseries
	}
	return ConnCategory(t)
}

// ConnConfig 统一连接配置。密码仅以明文形式存在于内存，持久化时经 AES-GCM 加密。
type ConnConfig struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Category ConnCategory      `json:"category"`
	Type     ConnType          `json:"type"`
	Host     string            `json:"host"`
	Port     int               `json:"port"`
	User     string            `json:"user"`
	Password string            `json:"password"`          // 仅内存明文
	Database string            `json:"database"`          // 默认库/索引/主题
	GroupID  string            `json:"groupId"`           // 分组 ID（关联 connection_group）
	Group    string            `json:"group"`             // 分组名称
	Tags     []string          `json:"tags"`              // 标签
	SSHHost  string            `json:"sshHost,omitempty"` // SSH 跳板机主机
	SSHPort  int               `json:"sshPort,omitempty"` // SSH 跳板机端口
	SSHUser  string            `json:"sshUser,omitempty"` // SSH 跳板机用户
	SSHPass  string            `json:"sshPass,omitempty"` // SSH 跳板机密码
	Extra    map[string]string `json:"extra,omitempty"`   // 能力域扩展参数

	// 数据库类专属（持久化于独立表 db_connection）
	RememberPassword bool `json:"rememberPassword,omitempty"` // 记住密码
	ReadOnly         bool `json:"readOnly,omitempty"`         // 只读连接
	// Schema 运行时默认模式（不持久化）：PostgreSQL 执行前 SET search_path
	Schema string `json:"schema,omitempty"`
	// ForceWritable 运行时标记（不持久化）：只读连接在带有效解锁令牌的请求里置位。
	// 执行层据此显式把会话改回可写 —— 只读会话是会话级状态，连接归还池后仍带只读标记，
	// 不清掉会让解锁后的写入被数据库以只读事务拒绝。
	ForceWritable bool `json:"-"`

	SSL      *SSLConfig      `json:"ssl,omitempty"`      // SSL 配置
	HTTP     *HTTPConfig     `json:"http,omitempty"`     // HTTP 隧道
	Advanced *AdvancedConfig `json:"advanced,omitempty"` // 高级连接参数
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`

	// SecretsSet 仅用于响应：告诉前端哪些敏感字段已保存（绝不回传内容）。
	SecretsSet *SecretPresence `json:"secretsSet,omitempty"`
	// ClearSecrets 仅用于更新/测试请求：显式清除某个已保存的敏感字段。
	// 可选值：password、sshPass、sslKey、httpPassword、extra:<extra 键名>。
	// 未列出且请求中值为空/掩码占位时，沿用服务端已保存的密钥。
	ClearSecrets []string `json:"clearSecrets,omitempty"`
}

// SecretPresence 描述一条连接里"已保存"的敏感字段，只暴露布尔/键名，不暴露值。
type SecretPresence struct {
	Password     bool `json:"password,omitempty"`
	SSHPass      bool `json:"sshPass,omitempty"`
	SSLKey       bool `json:"sslKey,omitempty"`
	HTTPPassword bool `json:"httpPassword,omitempty"`
	// Extra 列出 extra 中已保存值的敏感键名。
	Extra []string `json:"extra,omitempty"`
}

// SensitiveExtraKeys 是 extra 里按密钥对待的键：OAuth token/secret 与 Schema Registry 密码。
// 这些值不随连接接口回传，落库时加密；旧数据里的明文值仍可读取。
var SensitiveExtraKeys = []string{"oauthToken", "oauthClientSecret", "schemaRegistryPass"}

// IsSensitiveExtraKey 判断 extra 键是否属于敏感字段。
func IsSensitiveExtraKey(key string) bool {
	for _, k := range SensitiveExtraKeys {
		if k == key {
			return true
		}
	}
	return false
}

// IsSecretPlaceholder 判断一个值是否是历史前端/API 客户端回传的掩码占位符
// （只由 * 或 • 组成、长度 >= 3）。这类值绝不能被当作新密钥保存。
func IsSecretPlaceholder(v string) bool {
	if len([]rune(v)) < 3 {
		return false
	}
	for _, r := range v {
		if r != '*' && r != '•' {
			return false
		}
	}
	return true
}

// String 判断清除列表里是否包含指定项。
func (c *ConnConfig) ShouldClearSecret(name string) bool {
	for _, s := range c.ClearSecrets {
		if strings.TrimSpace(s) == name {
			return true
		}
	}
	return false
}

// Address 返回 host:port 形式地址。
func (c *ConnConfig) Address() string {
	return joinHostPort(c.Host, c.Port)
}

// Masked 返回脱敏后的配置深拷贝：所有敏感字段（Password、SSHPass、SSL.Key、
// HTTP.Password、extra 中的敏感键）都会清空，并通过 SecretsSet 告诉调用方
// "已设置过"，既避免泄露，也避免编辑页把空值误当成"清除"。
// 返回值与接收者不共享任何指针、切片或 map。
func (c *ConnConfig) Masked() *ConnConfig {
	if c == nil {
		return nil
	}
	cp := *c
	if c.Tags != nil {
		cp.Tags = append(make([]string, 0, len(c.Tags)), c.Tags...)
	}
	if c.Extra != nil {
		cp.Extra = make(map[string]string, len(c.Extra))
		for k, v := range c.Extra {
			cp.Extra[k] = v
		}
	}
	if c.SSL != nil {
		ssl := *c.SSL
		cp.SSL = &ssl
	}
	if c.HTTP != nil {
		httpCfg := *c.HTTP
		cp.HTTP = &httpCfg
	}
	if c.Advanced != nil {
		adv := *c.Advanced
		cp.Advanced = &adv
	}

	set := &SecretPresence{
		Password: c.Password != "",
		SSHPass:  c.SSHPass != "",
	}
	if cp.SSL != nil {
		set.SSLKey = cp.SSL.Key != ""
		cp.SSL.Key = ""
	}
	if cp.HTTP != nil {
		set.HTTPPassword = cp.HTTP.Password != ""
		cp.HTTP.Password = ""
	}
	for _, k := range SensitiveExtraKeys {
		if v, ok := cp.Extra[k]; ok {
			if v != "" {
				set.Extra = append(set.Extra, k)
			}
			cp.Extra[k] = ""
		}
	}
	cp.Password = ""
	cp.SSHPass = ""
	cp.ClearSecrets = nil
	if set.Password || set.SSHPass || set.SSLKey || set.HTTPPassword || len(set.Extra) > 0 {
		cp.SecretsSet = set
	} else {
		cp.SecretsSet = nil
	}
	return &cp
}
