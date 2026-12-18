// Package config 提供引擎的 INI 配置文件加载、默认值与落盘。
//
// 配置文件默认位置：<用户配置目录>/omni-console/config.ini
// 优先级：命令行参数 > 配置文件 > 内置默认值
//
// 示例（SQLite）：
//
//	mode = standalone
//	addr = :18000
//
//	[store]
//	driver = sqlite
//	path   =            # 留空使用默认路径
//
// 示例（PostgreSQL）：
//
//	mode = standalone
//	addr = :18000
//
//	[store]
//	driver   = postgres
//	host     = 127.0.0.1
//	port     = 5432
//	user     = postgres
//	password = postgres
//	dbname   = omni_console
//	sslmode  = disable
package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// StoreConfig 元数据存储配置。
type StoreConfig struct {
	Driver string // sqlite | postgres | mysql

	// SQLite
	Path string

	// PostgreSQL（分列配置，可读性更好）
	Host     string
	Port     int
	User     string
	Password string
	Database string
	SSLMode  string

	// DSN 高级覆盖：非空时直接使用（支持连接串里带额外参数）
	DSN string
}

// RuntimeConfig 运行期策略（可热更新，无需重启）。
type RuntimeConfig struct {
	// IdleTimeoutMinutes 连接缓存空闲回收阈值（分钟）。0 表示不自动回收。
	// 引擎按「最后一次使用时间 + 该阈值」关闭 Kafka/SSH/SQL/Redis/Mongo/ES/ZK
	// 的缓存客户端，避免关掉页面后端仍长期占着远程连接。
	IdleTimeoutMinutes int
}

// 支持的两种部署模式。模式只决定「要不要登录」，不决定前后端是否分离：
// 桌面端（Tauri 内嵌引擎）与 Web 单机自托管都是 standalone，同一份引擎入口。
const (
	// ModeStandalone 单机模式：本机或单人使用，不启用登录鉴权。
	ModeStandalone = "standalone"
	// ModeCluster 集群模式：集中部署、多用户，强制登录并记审计日志。
	ModeCluster = "cluster"
)

// NormalizeMode 把 mode 收敛到两种取值。
// 历史写法 sidecar（桌面内嵌）已并入 standalone，空值等同 standalone；
// 其余未知取值原样返回（小写），由调用方报错，避免拼写错误被静默降级成免登录。
func NormalizeMode(mode string) string {
	switch m := strings.ToLower(strings.TrimSpace(mode)); m {
	case "", "standalone", "sidecar":
		return ModeStandalone
	default:
		return m
	}
}

// ValidMode 判断归一后的 mode 是否为受支持的部署模式。
func ValidMode(mode string) bool {
	return mode == ModeStandalone || mode == ModeCluster
}

// Config 引擎配置。
type Config struct {
	Mode  string // standalone（单机，免登录） | cluster（集群，需登录）
	Addr  string // HTTP 监听地址
	// WorkerID 雪花 ID 的机器号（0–1023）。单机部署用 0 或 1；
	// 多实例部署时必须各不相同，否则可能生成重复 ID。
	WorkerID int64
	Store    StoreConfig
	Runtime  RuntimeConfig
}

// Default 返回内置默认配置。
func Default() *Config {
	return &Config{
		Mode: ModeStandalone,
		Addr: ":18000",
		Store: StoreConfig{
			Driver:  "sqlite",
			Path:    DefaultDBPath(),
			Host:    "127.0.0.1",
			Port:    5432,
			User:    "postgres",
			SSLMode: "disable",
		},
		Runtime: RuntimeConfig{
			IdleTimeoutMinutes: 15,
		},
	}
}

// DefaultDir 返回配置与数据的默认存放目录。
func DefaultDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	return filepath.Join(base, "omni-console")
}

// DefaultPath 返回默认配置文件路径。
func DefaultPath() string {
	return filepath.Join(DefaultDir(), "config.ini")
}

// DefaultDBPath 返回默认 SQLite 数据文件路径（与启动目录无关）。
func DefaultDBPath() string {
	return filepath.Join(DefaultDir(), "omni-console.db")
}

// ConnectionString 返回实际使用的连接串：
//   - DSN 非空：直接返回
//   - sqlite：返回数据文件路径
//   - postgres：由分列字段拼装 libpq 连接串
func (s StoreConfig) ConnectionString() string {
	if strings.TrimSpace(s.DSN) != "" {
		return strings.TrimSpace(s.DSN)
	}
	switch s.Driver {
	case "postgres", "postgresql":
		parts := []string{
			"host=" + orDefault(s.Host, "127.0.0.1"),
			"port=" + strconv.Itoa(orDefaultInt(s.Port, 5432)),
			"user=" + orDefault(s.User, "postgres"),
		}
		if s.Password != "" {
			parts = append(parts, "password="+s.Password)
		}
		parts = append(parts,
			"dbname="+orDefault(s.Database, "omni_console"),
			"sslmode="+orDefault(s.SSLMode, "disable"),
		)
		return strings.Join(parts, " ")
	case "mysql", "mariadb":
		user := orDefault(s.User, "root")
		pass := s.Password
		if pass != "" {
			pass = url.QueryEscape(pass)
		}
		return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=true&loc=UTC",
			user, pass,
			orDefault(s.Host, "127.0.0.1"), orDefaultInt(s.Port, 3306),
			orDefault(s.Database, "omni_console"))
	default:
		if s.Path != "" {
			return s.Path
		}
		return DefaultDBPath()
	}
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func orDefaultInt(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

// Load 读取 INI 配置文件；文件不存在时生成默认配置并落盘。
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		cfg := Default()
		_ = Save(path, cfg)
		return cfg, nil
	}
	return Parse(string(data)), nil
}

// Parse 解析 INI 文本（支持 [section]、key = value、# 与 ; 整行注释）。
func Parse(text string) *Config {
	cfg := Default()
	// 重新解析前把可能残留的分列值清空，避免默认值干扰判断
	cfg.Store.Password = ""
	cfg.Store.Database = ""

	section := ""
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		// 只按第一个 = 分割，值里允许出现 =
		idx := strings.Index(line, "=")
		if idx < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])

		switch section {
		case "":
			switch key {
			case "mode":
				cfg.Mode = val
			case "worker_id":
				if n, err := strconv.ParseInt(val, 10, 64); err == nil {
					cfg.WorkerID = n
				}
			case "addr":
				cfg.Addr = val
			}
		case "store":
			switch key {
			case "driver":
				cfg.Store.Driver = val
			case "path":
				cfg.Store.Path = val
			case "host":
				cfg.Store.Host = val
			case "port":
				if n, err := strconv.Atoi(val); err == nil {
					cfg.Store.Port = n
				}
			case "user":
				cfg.Store.User = val
			case "password":
				cfg.Store.Password = val
			case "dbname", "database":
				cfg.Store.Database = val
			case "sslmode", "ssl_mode":
				cfg.Store.SSLMode = val
			case "dsn":
				cfg.Store.DSN = val
			}
		case "runtime":
			switch key {
			case "idle_timeout_minutes", "idle_timeout":
				if n, err := strconv.Atoi(val); err == nil && n >= 0 {
					cfg.Runtime.IdleTimeoutMinutes = n
				}
			}
		}
	}

	// 补齐缺省值
	// 模式只有 standalone / cluster 两种：历史配置里的 sidecar 视为单机
	cfg.Mode = NormalizeMode(cfg.Mode)
	if cfg.Addr == "" {
		cfg.Addr = ":18000"
	}
	if cfg.Store.Driver == "" {
		cfg.Store.Driver = "sqlite"
	}
	if cfg.Store.Driver == "sqlite" && cfg.Store.Path == "" {
		cfg.Store.Path = DefaultDBPath()
	}
	return cfg
}

// Render 把配置渲染为 INI 文本（带注释，便于手工编辑）。
func Render(cfg *Config) string {
	var b strings.Builder
	b.WriteString("# Omni Console 引擎配置\n")
	b.WriteString("# 优先级：命令行参数 > 本文件 > 内置默认值\n\n")

	b.WriteString("# 运行模式（只有两种）：standalone 单机·免登录 / cluster 集群·需登录\n")
	b.WriteString("mode = " + cfg.Mode + "\n\n")

	b.WriteString("# HTTP 监听地址\n")
	b.WriteString("addr = " + cfg.Addr + "\n\n")
	b.WriteString("# 雪花 ID 机器号（0–1023）：单机用 0；多实例必须各不相同\n")
	b.WriteString("worker_id = " + strconv.FormatInt(cfg.WorkerID, 10) + "\n\n")

	b.WriteString("[store]\n")
	b.WriteString("# 存储驱动: sqlite / postgres / mysql\n")
	b.WriteString("driver = " + cfg.Store.Driver + "\n\n")

	switch cfg.Store.Driver {
	case "postgres", "postgresql":
		b.WriteString("# ---- PostgreSQL 连接参数 ----\n")
		b.WriteString("host     = " + orDefault(cfg.Store.Host, "127.0.0.1") + "\n")
		b.WriteString("port     = " + strconv.Itoa(orDefaultInt(cfg.Store.Port, 5432)) + "\n")
		b.WriteString("user     = " + orDefault(cfg.Store.User, "postgres") + "\n")
		b.WriteString("password = " + cfg.Store.Password + "\n")
		b.WriteString("dbname   = " + orDefault(cfg.Store.Database, "omni_console") + "\n")
		b.WriteString("sslmode  = " + orDefault(cfg.Store.SSLMode, "disable") + "\n\n")
		b.WriteString("# 高级：如需额外参数（如 connect_timeout=10），可填 dsn 覆盖上面的分列配置\n")
		b.WriteString("# dsn = \n")
	case "mysql", "mariadb":
		b.WriteString("# ---- MySQL 连接参数 ----\n")
		b.WriteString("host     = " + orDefault(cfg.Store.Host, "127.0.0.1") + "\n")
		b.WriteString("port     = " + strconv.Itoa(orDefaultInt(cfg.Store.Port, 3306)) + "\n")
		b.WriteString("user     = " + orDefault(cfg.Store.User, "root") + "\n")
		b.WriteString("password = " + cfg.Store.Password + "\n")
		b.WriteString("dbname   = " + orDefault(cfg.Store.Database, "omni_console") + "\n\n")
		b.WriteString("# 高级：如需额外参数（如 charset、tls 配置），可填 dsn 覆盖上面的分列配置\n")
		b.WriteString("# dsn = \n")
	default:
		b.WriteString("# SQLite 数据文件路径（留空使用默认路径）\n")
		b.WriteString("path = " + cfg.Store.Path + "\n")
	}

	b.WriteString("\n[runtime]\n")
	b.WriteString("# 缓存连接的空闲回收阈值（分钟）：超过该时长未使用的 Kafka/SSH/SQL/Redis/\n")
	b.WriteString("# Mongo/ES/ZooKeeper 客户端会被后端自动关闭；0 表示不自动回收\n")
	b.WriteString("idle_timeout_minutes = " + strconv.Itoa(cfg.Runtime.IdleTimeoutMinutes) + "\n")
	return b.String()
}

// Save 写入 INI 配置文件（自动创建目录）。
func Save(path string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(Render(cfg)), 0o644)
}

// Redacted 返回脱敏后的连接串（用于日志）。
func (s StoreConfig) Redacted() string {
	cs := s.ConnectionString()
	if s.Driver == "sqlite" {
		return cs
	}
	// PostgreSQL：password=xxx
	if strings.Contains(cs, "password=") {
		parts := strings.Fields(cs)
		for i, p := range parts {
			if strings.HasPrefix(p, "password=") {
				parts[i] = "password=***"
			}
		}
		return strings.Join(parts, " ")
	}
	// MySQL DSN：user:pass@tcp(host:port)
	re := regexp.MustCompile(`:[^:@]*(@tcp)`)
	return re.ReplaceAllString(cs, ":***$1")
}

// PostgresURL 返回解析后的主机信息（调试用）。
func (s StoreConfig) PostgresURL() string {
	return fmt.Sprintf("postgres://%s@%s:%d/%s",
		url.QueryEscape(orDefault(s.User, "postgres")),
		orDefault(s.Host, "127.0.0.1"),
		orDefaultInt(s.Port, 5432),
		orDefault(s.Database, "omni_console"),
	)
}
