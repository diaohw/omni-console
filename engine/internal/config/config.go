// Package config 提供引擎的配置加载、默认值与落盘。
//
// 配置文件默认位置：<用户配置目录>/omni-console/config.toml
// 优先级：命令行参数 > 环境变量（OMNI_*）> 配置文件 > 内置默认值
//
// 示例（SQLite，桌面端 / 单机默认）：
//
//	mode = "standalone"
//	addr = ":18000"
//
//	[store]
//	driver = "sqlite"
//	path   = ""            # 留空使用默认路径
//
// 示例（PostgreSQL）：
//
//	mode = "cluster"
//	addr = ":18000"
//
//	[store]
//	driver   = "postgres"
//	host     = "127.0.0.1"
//	port     = 5432
//	user     = "postgres"
//	password = "postgres"
//	dbname   = "omni_console"
//	sslmode  = "disable"
//
// 选 TOML 而不是 YAML 的原因：本项目最关键的配置值是数据库密码，
// 而 YAML 会把 123456、0123456、yes、on 这类值推断成数字或布尔，
// 导致「密码填对了却连不上」；TOML 要求字符串显式加引号，类型不会有歧义。
package config

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/go-sql-driver/mysql"
)

// StoreConfig 元数据存储配置。
type StoreConfig struct {
	Driver string `toml:"driver"` // sqlite | postgres | mysql

	// SQLite
	Path string `toml:"path"`

	// PostgreSQL / MySQL（分列配置，可读性更好）
	Host     string `toml:"host"`
	Port     int    `toml:"port"`
	User     string `toml:"user"`
	Password string `toml:"password"`
	Database string `toml:"dbname"`
	SSLMode  string `toml:"sslmode"`

	// DSN 高级覆盖：非空时直接使用（支持连接串里带额外参数）
	DSN string `toml:"dsn"`
}

// RuntimeConfig 运行期策略（可热更新，无需重启）。
type RuntimeConfig struct {
	// IdleTimeoutMinutes 连接缓存空闲回收阈值（分钟）。0 表示不自动回收。
	// 引擎按「最后一次使用时间 + 该阈值」关闭 Kafka/SSH/SQL/Redis/Mongo/ES/ZK
	// 的缓存客户端，避免关掉页面后端仍长期占着远程连接。
	IdleTimeoutMinutes int `toml:"idle_timeout_minutes"`
	// StatementTimeoutSeconds 单条 SQL 的执行时长上限（秒）。0 表示不限。
	// 用于兜底「客户端已经走了但语句还在跑」：到点由驱动取消语句并释放独占连接。
	// 默认 300 秒，慢报表/大批量导出可以调大。
	StatementTimeoutSeconds int `toml:"statement_timeout_seconds"`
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
	Mode  string `toml:"mode"` // standalone（单机，免登录） | cluster（集群，需登录）
	Addr  string `toml:"addr"` // HTTP 监听地址
	// WorkerID 雪花 ID 的机器号（0–1023）。单机部署用 0 或 1；
	// 多实例部署时必须各不相同，否则可能生成重复 ID。
	WorkerID int64         `toml:"worker_id"`
	Store    StoreConfig   `toml:"store"`
	Runtime  RuntimeConfig `toml:"runtime"`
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
			IdleTimeoutMinutes:      15,
			StatementTimeoutSeconds: 300,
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
	return filepath.Join(DefaultDir(), "config.toml")
}

// LegacyPath 返回旧版 INI 配置文件路径（v0.8.0 及更早版本使用），仅用于兼容读取。
func LegacyPath() string {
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
		// 交给驱动的 Config 生成，避免手拼连接串时漏掉 parseTime / loc 等必需参数
		mc := mysql.NewConfig()
		mc.User = orDefault(s.User, "root")
		mc.Passwd = s.Password
		mc.Net = "tcp"
		mc.Addr = fmt.Sprintf("%s:%d", orDefault(s.Host, "127.0.0.1"), orDefaultInt(s.Port, 3306))
		mc.DBName = orDefault(s.Database, "omni_console")
		mc.ParseTime = true
		mc.Loc = time.UTC
		mc.Params = map[string]string{"charset": "utf8mb4"}
		return mc.FormatDSN()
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

// Load 读取配置文件；文件不存在时生成默认配置并落盘。
//
// 兼容处理：指定的文件不存在、但旧版 config.ini 存在时，按 INI 语法读取旧文件
// （不自动改写它），避免升级后配置丢失。扩展名为 .ini 的显式路径同样按 INI 解析。
func Load(path string) (*Config, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultPath()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		// 只有用默认路径、且旧版 config.ini 存在时才回落，
		// 显式指定 -config 却去读别的文件会让用户以为配置生效了。
		if path == DefaultPath() {
			if legacyData, lerr := os.ReadFile(LegacyPath()); lerr == nil {
				cfg, perr := ParseLegacyINI(string(legacyData))
				if perr != nil {
					return nil, perr
				}
				// 顺手升级成 TOML，旧文件保留不删
				if saveErr := Save(path, cfg); saveErr == nil {
					log.Printf("[config] 已把旧配置 %s 转换为 %s（旧文件保留）", LegacyPath(), path)
				}
				return cfg, nil
			}
		}
		cfg := Default()
		if err := Save(path, cfg); err != nil {
			return nil, err
		}
		return cfg, nil
	}
	if strings.EqualFold(filepath.Ext(path), ".ini") {
		return ParseLegacyINI(string(data))
	}
	return Parse(string(data))
}

// Parse 解析 TOML 配置文本。
func Parse(text string) (*Config, error) {
	cfg := Default()
	// 清空分列值，避免默认值掩盖「文件里没写」的情况
	cfg.Store.Password = ""
	cfg.Store.Database = ""
	cfg.Store.DSN = ""

	meta, err := toml.Decode(text, cfg)
	if err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}
	// 未识别的字段直接报错：拼错的 key 若被静默忽略，
	// 用户会以为配置生效了，实际仍在用默认值。
	if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("配置文件包含未知字段: %s", strings.Join(keys, ", "))
	}
	cfg.normalize()
	return cfg, nil
}

// ParseLegacyINI 解析旧版 INI 配置文本（仅用于兼容读取历史配置文件）。
func ParseLegacyINI(text string) (*Config, error) {
	cfg := Default()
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
	cfg.normalize()
	return cfg, nil
}

// normalize 补齐缺省值。
func (c *Config) normalize() {
	// 模式只有 standalone / cluster 两种：历史配置里的 sidecar 视为单机
	c.Mode = NormalizeMode(c.Mode)
	if c.Addr == "" {
		c.Addr = ":18000"
	}
	if c.Store.Driver == "" {
		c.Store.Driver = "sqlite"
	}
	if c.Store.Driver == "sqlite" && c.Store.Path == "" {
		c.Store.Path = DefaultDBPath()
	}
}

// ApplyEnv 用 OMNI_* 环境变量覆盖配置（优先于配置文件，低于命令行参数）。
//
// 容器部署时只需要给环境变量，不必挂配置文件：
//
//	OMNI_STORE_DRIVER=postgres
//	OMNI_STORE_HOST=db
//	OMNI_STORE_PORT=5432
//	OMNI_STORE_USER=omni
//	OMNI_STORE_PASSWORD=***
//	OMNI_STORE_DBNAME=omni_console
//	OMNI_STORE_SSLMODE=disable
//
// 非法值直接返回错误，不做静默降级——容器里悄悄退回默认配置远比启动失败难排查。
func ApplyEnv(cfg *Config) error {
	if cfg == nil {
		return errors.New("配置为空")
	}
	// 快照环境变量生效前的元数据库配置：两者不一致时打日志。
	// 静默改后端（典型是镜像里固化了 OMNI_STORE_DRIVER=sqlite）会让容器连到一个空库，
	// 从用户视角看就是「升级后数据全没了、账号登不上」，必须留下可排查的痕迹。
	storeBefore := cfg.Store
	if v, ok := lookupEnv("OMNI_MODE"); ok {
		cfg.Mode = v
	}
	if v, ok := lookupEnv("OMNI_ADDR"); ok {
		cfg.Addr = v
	}
	if v, ok := lookupEnv("OMNI_WORKER_ID"); ok {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("OMNI_WORKER_ID 不是合法整数: %q", v)
		}
		cfg.WorkerID = n
	}
	if v, ok := lookupEnv("OMNI_STORE_DRIVER"); ok {
		cfg.Store.Driver = strings.ToLower(v)
	}
	if v, ok := lookupEnv("OMNI_STORE_PATH"); ok {
		cfg.Store.Path = v
	}
	if v, ok := lookupEnv("OMNI_STORE_HOST"); ok {
		cfg.Store.Host = v
	}
	if v, ok := lookupEnv("OMNI_STORE_PORT"); ok {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > 65535 {
			return fmt.Errorf("OMNI_STORE_PORT 不是合法端口: %q", v)
		}
		cfg.Store.Port = n
	}
	if v, ok := lookupEnv("OMNI_STORE_USER"); ok {
		cfg.Store.User = v
	}
	if v, ok := lookupEnv("OMNI_STORE_PASSWORD"); ok {
		cfg.Store.Password = v
	}
	if v, ok := lookupEnv("OMNI_STORE_DBNAME"); ok {
		cfg.Store.Database = v
	}
	if v, ok := lookupEnv("OMNI_STORE_SSLMODE"); ok {
		cfg.Store.SSLMode = v
	}
	if v, ok := lookupEnv("OMNI_STORE_DSN"); ok {
		cfg.Store.DSN = v
	}
	if v, ok := lookupEnv("OMNI_IDLE_TIMEOUT_MINUTES"); ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("OMNI_IDLE_TIMEOUT_MINUTES 不是合法分钟数: %q", v)
		}
		cfg.Runtime.IdleTimeoutMinutes = n
	}
	if v, ok := lookupEnv("OMNI_STATEMENT_TIMEOUT_SECONDS"); ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("OMNI_STATEMENT_TIMEOUT_SECONDS 不是合法秒数: %q", v)
		}
		cfg.Runtime.StatementTimeoutSeconds = n
	}
	cfg.normalize()
	warnStoreOverridden(storeBefore, cfg.Store)
	return nil
}

// warnStoreOverridden 提示环境变量改写了元数据库配置。
//
// 只报告定位数据所需的字段，不输出口令。典型场景：镜像或编排里设置了 OMNI_STORE_DRIVER，
// 而挂载卷里的 config.toml 指向另一种后端 —— 引擎会静默连到另一个库，用户看到的是数据丢失。
func warnStoreOverridden(before, after StoreConfig) {
	if before.Driver == "" {
		return
	}
	var diff []string
	if before.Driver != after.Driver {
		diff = append(diff, "driver "+before.Driver+" → "+after.Driver)
	}
	if before.Host != after.Host {
		diff = append(diff, "host "+before.Host+" → "+after.Host)
	}
	if before.Port != after.Port {
		diff = append(diff, "port "+strconv.Itoa(before.Port)+" → "+strconv.Itoa(after.Port))
	}
	if before.Database != after.Database {
		diff = append(diff, "dbname "+before.Database+" → "+after.Database)
	}
	if before.Path != after.Path {
		diff = append(diff, "path "+before.Path+" → "+after.Path)
	}
	if len(diff) == 0 {
		return
	}
	log.Printf("[config] 环境变量改写了元数据库配置: %s", strings.Join(diff, "，"))
	if before.Driver != after.Driver {
		log.Printf("[config] 注意：存储后端已从 %s 切到 %s，若原数据还在 %s 上，将表现为「数据为空、账号不存在」",
			before.Driver, after.Driver, before.Driver)
	}
}

// lookupEnv 读取环境变量，空值视为未设置（容器编排常留空占位）。
func lookupEnv(key string) (string, bool) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return "", false
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return "", false
	}
	return v, true
}

// Render 把配置渲染为 TOML 文本（带注释，便于手工编辑）。
func Render(cfg *Config) string {
	var b strings.Builder
	b.WriteString("# Omni Console 引擎配置（TOML）\n")
	b.WriteString("# 优先级：命令行参数 > 环境变量 OMNI_* > 本文件 > 内置默认值\n\n")

	b.WriteString("# 运行模式：standalone 单机·免登录 / cluster 集群·需登录\n")
	b.WriteString("mode = " + tomlString(cfg.Mode) + "\n\n")

	b.WriteString("# HTTP 监听地址\n")
	b.WriteString("addr = " + tomlString(cfg.Addr) + "\n\n")

	b.WriteString("# 雪花 ID 机器号（0–1023）：单机用 0；多实例必须各不相同\n")
	b.WriteString("worker_id = " + strconv.FormatInt(cfg.WorkerID, 10) + "\n\n")

	b.WriteString("[store]\n")
	b.WriteString("# 存储驱动: sqlite / postgres / mysql\n")
	b.WriteString("# 目标库不存在时引擎会自动创建（PostgreSQL 需要账号具备 CREATEDB 权限）\n")
	b.WriteString("driver = " + tomlString(cfg.Store.Driver) + "\n\n")

	switch cfg.Store.Driver {
	case "postgres", "postgresql":
		b.WriteString("# ---- PostgreSQL 连接参数 ----\n")
		b.WriteString("host     = " + tomlString(orDefault(cfg.Store.Host, "127.0.0.1")) + "\n")
		b.WriteString("port     = " + strconv.Itoa(orDefaultInt(cfg.Store.Port, 5432)) + "\n")
		b.WriteString("user     = " + tomlString(orDefault(cfg.Store.User, "postgres")) + "\n")
		b.WriteString("password = " + tomlString(cfg.Store.Password) + "\n")
		b.WriteString("dbname   = " + tomlString(orDefault(cfg.Store.Database, "omni_console")) + "\n")
		b.WriteString("sslmode  = " + tomlString(orDefault(cfg.Store.SSLMode, "disable")) + "\n\n")
		b.WriteString("# 高级：如需额外参数（如 connect_timeout=10），可填 dsn 覆盖上面的分列配置\n")
		b.WriteString("# dsn = \"\"\n")
	case "mysql", "mariadb":
		b.WriteString("# ---- MySQL 连接参数 ----\n")
		b.WriteString("host     = " + tomlString(orDefault(cfg.Store.Host, "127.0.0.1")) + "\n")
		b.WriteString("port     = " + strconv.Itoa(orDefaultInt(cfg.Store.Port, 3306)) + "\n")
		b.WriteString("user     = " + tomlString(orDefault(cfg.Store.User, "root")) + "\n")
		b.WriteString("password = " + tomlString(cfg.Store.Password) + "\n")
		b.WriteString("dbname   = " + tomlString(orDefault(cfg.Store.Database, "omni_console")) + "\n\n")
		b.WriteString("# 高级：如需额外参数（如 charset、tls 配置），可填 dsn 覆盖上面的分列配置\n")
		b.WriteString("# dsn = \"\"\n")
	default:
		b.WriteString("# SQLite 数据文件路径（留空使用默认路径）\n")
		b.WriteString("path = " + tomlString(cfg.Store.Path) + "\n")
	}

	b.WriteString("\n[runtime]\n")
	b.WriteString("# 缓存连接的空闲回收阈值（分钟）：超过该时长未使用的 Kafka/SSH/SQL/Redis/\n")
	b.WriteString("# Mongo/ES/ZooKeeper 客户端会被后端自动关闭；0 表示不自动回收\n")
	b.WriteString("idle_timeout_minutes = " + strconv.Itoa(cfg.Runtime.IdleTimeoutMinutes) + "\n")
	b.WriteString("# 单条 SQL 的执行时长上限（秒）：到点由后端取消语句并释放独占连接，\n")
	b.WriteString("# 避免客户端已经关掉页面、语句还在数据库里跑；0 表示不限\n")
	b.WriteString("statement_timeout_seconds = " + strconv.Itoa(cfg.Runtime.StatementTimeoutSeconds) + "\n")
	return b.String()
}

// tomlString 按 TOML basic string 规则转义（不接受 Go 特有的 \x 转义）。
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(fmt.Sprintf(`\u%04X`, r))
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Save 写入配置文件（自动创建目录）。
func Save(path string, cfg *Config) error {
	if strings.TrimSpace(path) == "" {
		path = DefaultPath()
	}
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
	// MySQL DSN：用驱动解析后清空口令再渲染，避免正则误伤
	if mc, err := mysql.ParseDSN(cs); err == nil {
		mc.Passwd = "***"
		return mc.FormatDSN()
	}
	return cs
}

// PostgresURL 返回解析后的主机信息（调试用）。
func (s StoreConfig) PostgresURL() string {
	return fmt.Sprintf("postgres://%s@%s:%d/%s",
		s.User,
		orDefault(s.Host, "127.0.0.1"),
		orDefaultInt(s.Port, 5432),
		orDefault(s.Database, "omni_console"),
	)
}
