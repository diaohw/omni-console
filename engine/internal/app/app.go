// Package app 统一引擎初始化与启动逻辑，桌面端（cmd/sidecar）、Web 端（cmd/server）
// 与仅后端入口（cmd/backend）共用同一套模式语义：standalone 单机免登录、cluster 集群需登录。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"omni-console/engine/internal/api"
	"omni-console/engine/internal/auth"
	"omni-console/engine/internal/capability"
	"omni-console/engine/internal/config"
	"omni-console/engine/internal/conn"
	esx "omni-console/engine/internal/es"
	"omni-console/engine/internal/idgen"
	"omni-console/engine/internal/idle"
	influxx "omni-console/engine/internal/influxdb"
	kafkax "omni-console/engine/internal/kafka"
	mongox "omni-console/engine/internal/mongo"
	mqttx "omni-console/engine/internal/mqtt"
	mqx "omni-console/engine/internal/rabbitmq"
	"omni-console/engine/internal/policy"
	redisx "omni-console/engine/internal/redis"
	rmqx "omni-console/engine/internal/rocketmq"
	"omni-console/engine/internal/sqlexec"
	sshx "omni-console/engine/internal/ssh"
	"omni-console/engine/internal/store"
	"omni-console/engine/internal/web"
	zkx "omni-console/engine/internal/zookeeper"
)

// Options 入口级启动选项（只影响对外形态，不影响业务逻辑）。
type Options struct {
	// DisableWeb 不托管内嵌前端（internal/web/dist），只暴露 /api、/ws 与 /healthz。
	// cmd/backend 用它启动纯后端进程（前后端分离调试，或只调 API）。
	DisableWeb bool
	// ConfigPath 配置文件的实际路径（-config 传入）。
	// 设置页保存存储配置时要写回同一个文件；留空回落到默认路径。
	ConfigPath string
}

// Run 按配置初始化引擎（存储、能力域、连接服务、HTTP API）并阻塞启动。
// mode 只有两种：standalone（单机，免登录）与 cluster（集群，需登录）。
func Run(cfg *config.Config) error {
	return RunWithOptions(cfg, Options{})
}

// RunWithOptions 同 Run，额外接受入口级选项（例如仅后端模式不托管前端）。
func RunWithOptions(cfg *config.Config, opts Options) error {
	// 日志先落盘：进程被静默杀掉（桌面端退出、OOM、服务被停）时，
	// 只靠 stderr 在 Windows 上等于没有记录，事后无法定位。
	if closer, logPath := setupLogFile(); closer != nil {
		defer closer.Close()
		log.Printf("[omni-engine] 日志文件: %s", logPath)
	}
	mode := config.NormalizeMode(cfg.Mode)
	if !config.ValidMode(mode) {
		return fmt.Errorf("不支持的部署模式 %q：只支持 standalone（单机）或 cluster（集群）", cfg.Mode)
	}
	// 是否需要登录只有这一个口径，鉴权与用户偏好的归属都跟着它走
	authRequired := mode == config.ModeCluster
	// 主密钥在打开存储之前确定：集群缺少/使用过弱的 OMNI_MASTER_KEY 时立即报错退出，
	// 不静默回退内置默认值；单机未设置时沿用旧默认值以兼容已有本地数据。
	masterKeyValue, keyErr := resolveMasterKey(authRequired)
	if keyErr != nil {
		return keyErr
	}
	if !authRequired && os.Getenv("OMNI_MASTER_KEY") == "" {
		log.Printf("[omni-security] 警告：单机模式未设置 OMNI_MASTER_KEY，沿用内置兼容密钥；请勿在集群/共享部署中使用此模式，集群模式会强制要求显式强密钥")
	}
	addr, workerID := cfg.Addr, cfg.WorkerID
	storeDriver, storeDSN := cfg.Store.Driver, cfg.Store.ConnectionString()

	// 缓存连接的空闲回收：阈值来自 config.toml [runtime]，设置页保存后热更新
	idle.Default.SetTimeout(time.Duration(cfg.Runtime.IdleTimeoutMinutes) * time.Minute)
	go idle.Default.Run(context.Background(), 30*time.Second)
	if cfg.Runtime.IdleTimeoutMinutes > 0 {
		log.Printf("[omni-engine] 空闲连接回收: %d 分钟内未使用即关闭", cfg.Runtime.IdleTimeoutMinutes)
	} else {
		log.Printf("[omni-engine] 空闲连接回收: 已关闭（连接只在删除连接或退出时释放）")
	}

	// 初始化雪花 ID 生成器（worker 由配置指定，多实例必须各不相同）
	if idErr := idgen.Init(workerID); idErr != nil {
		return fmt.Errorf("初始化 ID 生成器失败: %w", idErr)
	}

	raw, err := store.Open(storeDriver, storeDSN)
	if err != nil {
		return err
	}
	// 包装为可热切换代理：设置页保存后可在线切换元数据库
	st := store.NewSwappable(raw)
	defer st.Close()

	reg := capability.NewRegistry()
	capability.RegisterDatabase(reg)
	capability.RegisterRedis(reg)
	capability.RegisterMongo(reg)
	capability.RegisterES(reg)
	capability.RegisterInfluxDB(reg)
	capability.RegisterKafka(reg)
	capability.RegisterRabbitMQ(reg)
	capability.RegisterMQTT(reg)
	capability.RegisterRocketMQ(reg)
	capability.RegisterZookeeper(reg)
	capability.RegisterSSH(reg)

	key := conn.DeriveMasterKey(masterKeyValue)
	connSvc := conn.NewService(st, reg.Test, key)

	sshMgr := sshx.NewManager()
	defer sshMgr.Close()

	tunnel := func(cfg *conn.ConnConfig, target string) (string, error) {
		sshCfg := &conn.ConnConfig{
			ID:       cfg.ID,
			Host:     cfg.SSHHost,
			Port:     cfg.SSHPort,
			User:     cfg.SSHUser,
			Password: cfg.SSHPass,
		}
		return sshMgr.Tunnel(sshCfg, target)
	}

	exec := sqlexec.NewExecutor(tunnel)
	defer exec.Close()

	// 单条 SQL 的硬上限：客户端已经走了、语句还在跑的情况靠它兜底取消，
	// 否则一条卡住的语句会一直占着独占连接（QA 实测 pg_sleep(10) 断连后仍挂着）。
	sqlexec.SetStatementTimeout(time.Duration(cfg.Runtime.StatementTimeoutSeconds) * time.Second)
	if d := sqlexec.StatementTimeout(); d > 0 {
		log.Printf("[omni-engine] SQL 语句超时: %s（超过即取消语句并释放连接）", d)
	} else {
		log.Printf("[omni-engine] SQL 语句超时: 已关闭（语句会一直执行到数据库自己结束）")
	}

	// 过期安全令牌（只读解锁 / 二次确认挑战）除了签发新令牌时顺带清一次，
	// 还需要一个兜底清扫：长时间没人操作的控制台不会走到签发路径，
	// 过期令牌就会一直留在表里。
	go purgeSafetyTokensLoop(st)

	// 连接测试与工作台共用同一套参数组装（TLS / SSH 隧道），
	// 否则会出现「测试连接通过、进工作台读不到数据」的假绿灯。
	// 测试表单可能携带已保存连接的 ID 和尚未保存的 SSH 修改，且可能使用不同密钥；
	// 测试走匿名隧道，避免命中按 ID 缓存的旧客户端/旧隧道。
	capability.SetTunnel(func(cfg *conn.ConnConfig, target string) (string, error) {
		probe := *cfg
		probe.ID = ""
		return tunnel(&probe, target)
	})

	redisMgr := redisx.NewManager(tunnel)
	defer redisMgr.Close()

	mongoMgr := mongox.NewManager(tunnel)
	defer mongoMgr.Close(context.Background())

	esMgr := esx.NewManager(tunnel)
	defer esMgr.Close()

	influxMgr := influxx.NewManager(tunnel)
	defer influxMgr.Close()

	kafkaMgr := kafkax.NewManager(tunnel)
	defer kafkaMgr.Close()

	mqMgr := mqx.NewManager(tunnel)
	mqttMgr := mqttx.NewManager(tunnel)
	rmqMgr := rmqx.NewManager(tunnel)
	zkMgr := zkx.NewManager(tunnel)
	defer zkMgr.Close()

	// 连接被改动/删除后丢弃各能力域的缓存客户端：
	// 改了地址/账号/证书还复用旧客户端，表现就是配置已经正确却一直连不上。
	for _, invalidate := range []func(string){
		redisMgr.Invalidate, mongoMgr.Invalidate, esMgr.Invalidate, influxMgr.Invalidate,
		kafkaMgr.Invalidate, zkMgr.Invalidate, sshMgr.Invalidate, exec.Invalidate,
	} {
		connSvc.OnChange(invalidate)
	}

	var authSvc *auth.Service
	if authRequired {
		// 集群初始化：首个管理员口令必须强（OMNI_ADMIN_PASSWORD）或由系统安全随机生成；
		// 已有用户数据时绝不改写。随机口令只在首次创建时打印到 stderr 一次，不写日志/审计。
		svc, bootstrap, bootErr := auth.NewClusterService(st)
		if bootErr != nil {
			return fmt.Errorf("初始化集群管理员失败: %w", bootErr)
		}
		authSvc = svc
		if bootstrap.GeneratedPassword != "" {
			fmt.Fprintf(os.Stderr, "\n[omni-console] 已创建集群初始管理员 %q。以下随机初始口令仅显示这一次，请立即保存并在登录后修改：\n  %s\n\n", bootstrap.Username, bootstrap.GeneratedPassword)
		} else if bootstrap.Created {
			log.Printf("[omni-console] 已按 OMNI_ADMIN_PASSWORD 创建集群初始管理员 %q", bootstrap.Username)
		}
	} else {
		authSvc = auth.NewService(st)
	}

	mux := http.NewServeMux()
	// 配置文件路径以 -config 为准：设置页保存存储配置必须写回同一个文件，
	// 否则用 -config 起了独立实例时会把默认路径下的配置改掉。
	configPath := opts.ConfigPath
	if strings.TrimSpace(configPath) == "" {
		configPath = config.DefaultPath()
	}
	api.NewHandler(connSvc).Register(mux)
	// 登录鉴权只在集群模式启用；用户管理接口的权限校验跟着这个开关走
	api.NewAuthHandler(authSvc, authRequired).Register(mux)
	api.NewSettingsHandler(configPath, storeDriver, storeDSN, st).Register(mux)
	// 用户偏好：集群按账号落库，单机落到固定主体 local
	api.NewPreferencesHandler(st, authSvc, authRequired).Register(mux)
	api.NewDatabaseHandler(exec, connSvc, st).Register(mux)
	api.NewBackupHandler(exec, connSvc, st, filepath.Dir(configPath), mode).Register(mux)
	api.NewRedisHandler(redisMgr, connSvc).Register(mux)
	api.NewMongoHandler(mongoMgr, connSvc).Register(mux)
	api.NewESHandler(esMgr, connSvc).Register(mux)
	api.NewInfluxDBHandler(influxMgr, connSvc).Register(mux)
	api.NewKafkaHandler(kafkaMgr, connSvc).Register(mux)
	api.NewRabbitMQHandler(mqMgr, connSvc).Register(mux)
	api.NewMQTTHandler(mqttMgr, connSvc).Register(mux)
	api.NewRocketMQHandler(rmqMgr, connSvc).Register(mux)
	api.NewZookeeperHandler(zkMgr, connSvc).Register(mux)
	api.NewSSHHandler(sshMgr, connSvc).Register(mux)
	api.NewTerminalHandler(sshMgr, connSvc).Register(mux)
	api.NewLSPHandler(connSvc, exec).Register(mux)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	ln, actualAddr, err := listen(addr)
	if err != nil {
		return err
	}
	writeRuntime(actualAddr)
	log.Printf("[omni-engine] 引擎启动 mode=%s addr=%s store=%s", mode, actualAddr, storeDriver)
	// 鉴权规则：只有集群模式（多用户集中部署）启用登录鉴权/RBAC；
	// 单机模式（桌面端、Web 自托管）为个人/本地使用，不拦截登录。
	// 顺序：CORS（最外层，先应答 OPTIONS 预检）→ withAuth（401/403 JSON + 集中 RBAC）→ mux。
	var handler http.Handler = mux
	// 集群/持久化元数据存储：写入安全令牌（解锁/挑战/一次性确认）落共享存储，多副本共享
	policy.SetSharedTokenStore(st)
	// 中间件/NoSQL/SSH 写接口统一写入网关（读接口白名单放行；SQL 数据库在 handler 内按文本分析）
	handler = api.WriteSafetyMiddleware(connSvc, st, handler)
	if authRequired {
		handler = withAuth(authSvc, handler)
	}
	handler = withCORS(handler, authRequired, parseAllowedOrigins(os.Getenv("OMNI_CORS_ORIGINS")))

	// 同域托管前端（已 embed dist 时）：/api/* 走后端，其余交给 SPA。
	// cmd/backend 传 DisableWeb 时跳过，只保留 API 路由（其余路径由 mux 返回 404）。
	if opts.DisableWeb {
		log.Printf("[omni-engine] 仅后端模式：不托管前端静态资源，只提供 /api、/ws、/healthz")
	} else if web.Enabled() {
		if spa, spaErr := web.Handler(); spaErr == nil {
			apiHandler := handler
			handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// /api 走 REST，/ws 走 WebSocket（终端、SQL 语言服务），其余交给 SPA。
				// /healthz 必须走后端：落到 SPA 就会返回 index.html，
				// 容器健康检查永远 200，进程假死也判不出来。
				if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/") || r.URL.Path == "/healthz" {
					apiHandler.ServeHTTP(w, r)
					return
				}
				spa.ServeHTTP(w, r)
			})
			// actualAddr 有两种形态：":18000"（监听全部网卡）与 "127.0.0.1:18000"（指定网卡）。
			// 只有前者才需要补 127.0.0.1，否则会打印出 http://127.0.0.1127.0.0.1:18000/ 这种拼错的地址。
			host := actualAddr
			if strings.HasPrefix(actualAddr, ":") {
				host = "127.0.0.1" + actualAddr
			}
			log.Printf("[omni-engine] 已启用内置前端托管（访问 http://%s/）", host)
		}
	}
	// 安全响应头 + 入站身份头净化放最外层：SPA 页面、静态资源、/api 响应都带上。
	// 不能更早包——SPA 托管是在上面重新包了一层 handler，早包会让 index.html 漏掉这些头。
	handler = withSecurityHeaders(handler)
	// 超时只设「读请求头」与「空闲」：SSE 进度流、WebSocket 终端、长查询不能被整体读写超时切断。
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return srv.Serve(ln)
}

// listen 建立监听。
//   - addr 形如 ":18000" / "127.0.0.1:18000"：固定端口，占用则直接报错（开发模式）
//   - addr 为 "auto"：从 18000 起递增寻找可用端口（生产/多实例场景）
func listen(addr string) (net.Listener, string, error) {
	if addr != "auto" {
		ln, err := net.Listen("tcp", addr)
		return ln, addr, err
	}
	for port := 18000; port <= 18099; port++ {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err == nil {
			return ln, fmt.Sprintf(":%d", port), nil
		}
	}
	return nil, "", errors.New("18000-18099 端口均被占用")
}

// writeRuntime 把实际监听地址写入 runtime.json，便于前端/桌面端发现端口。
func writeRuntime(addr string) {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return
	}
	full := filepath.Join(dir, "omni-console")
	if err := os.MkdirAll(full, 0o755); err != nil {
		return
	}
	port := 0
	if _, p, err := net.SplitHostPort(addr); err == nil {
		port, _ = strconv.Atoi(p)
	}
	data, err := json.MarshalIndent(map[string]any{
		"addr":      addr,
		"port":      port,
		"pid":       os.Getpid(),
		"startedAt": time.Now().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(full, "runtime.json"), data, 0o644)
}

// purgeSafetyTokensLoop 定期清掉过期的写入安全令牌（只读解锁、二次确认挑战）。
// 签发新令牌时也会顺带清扫一次，但长时间无人操作的控制台不会走到那条路径，
// 过期令牌就会一直躺在表里。
func purgeSafetyTokensLoop(st *store.Swappable) {
	purgeSafetyTokensEvery(st, time.Hour)
}

// purgeSafetyTokensEvery 是上面的可测试版本：间隔由调用方给，测试用毫秒级。
func purgeSafetyTokensEvery(st *store.Swappable, every time.Duration) {
	if every <= 0 {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for range t.C {
		if err := st.PurgeSafetyTokens(time.Now().Unix()); err != nil {
			log.Printf("[omni-engine] 清理过期安全令牌失败: %v", err)
		}
	}
}

// 鉴权/RBAC、CORS 与主密钥解析的实现见 security.go（为可测试性集中在该文件）。
