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
	"omni-console/engine/internal/idgen"
	"omni-console/engine/internal/idle"
	esx "omni-console/engine/internal/es"
	kafkax "omni-console/engine/internal/kafka"
	mongox "omni-console/engine/internal/mongo"
	mqttx "omni-console/engine/internal/mqtt"
	mqx "omni-console/engine/internal/rabbitmq"
	rmqx "omni-console/engine/internal/rocketmq"
	redisx "omni-console/engine/internal/redis"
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
}

// Run 按配置初始化引擎（存储、能力域、连接服务、HTTP API）并阻塞启动。
// mode 只有两种：standalone（单机，免登录）与 cluster（集群，需登录）。
func Run(cfg *config.Config) error {
	return RunWithOptions(cfg, Options{})
}

// RunWithOptions 同 Run，额外接受入口级选项（例如仅后端模式不托管前端）。
func RunWithOptions(cfg *config.Config, opts Options) error {
	mode := config.NormalizeMode(cfg.Mode)
	if !config.ValidMode(mode) {
		return fmt.Errorf("不支持的部署模式 %q：只支持 standalone（单机）或 cluster（集群）", cfg.Mode)
	}
	// 是否需要登录只有这一个口径，鉴权与用户偏好的归属都跟着它走
	authRequired := mode == config.ModeCluster
	addr, workerID := cfg.Addr, cfg.WorkerID
	storeDriver, storeDSN := cfg.Store.Driver, cfg.Store.ConnectionString()

	// 缓存连接的空闲回收：阈值来自 config.ini [runtime]，设置页保存后热更新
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
	capability.RegisterKafka(reg)
	capability.RegisterRabbitMQ(reg)
	capability.RegisterMQTT(reg)
	capability.RegisterRocketMQ(reg)
	capability.RegisterZookeeper(reg)
	capability.RegisterSSH(reg)

	key := conn.DeriveMasterKey(masterKey())
	connSvc := conn.NewService(st, reg.Test, key)

	sshMgr := sshx.NewManager()
	defer sshMgr.Close()

	tunnel := func(cfg *conn.ConnConfig, target string) (string, error) {
		sshCfg := &conn.ConnConfig{
			Host:     cfg.SSHHost,
			Port:     cfg.SSHPort,
			User:     cfg.SSHUser,
			Password: cfg.SSHPass,
		}
		return sshMgr.Tunnel(sshCfg, target)
	}

	exec := sqlexec.NewExecutor(tunnel)
	defer exec.Close()

	// 连接测试与工作台共用同一套参数组装（TLS / SSH 隧道），
	// 否则会出现「测试连接通过、进工作台读不到数据」的假绿灯。
	capability.SetTunnel(tunnel)

	redisMgr := redisx.NewManager(tunnel)
	defer redisMgr.Close()

	mongoMgr := mongox.NewManager(tunnel)
	defer mongoMgr.Close(context.Background())

	esMgr := esx.NewManager(tunnel)
	defer esMgr.Close()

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
		redisMgr.Invalidate, mongoMgr.Invalidate, esMgr.Invalidate,
		kafkaMgr.Invalidate, zkMgr.Invalidate, sshMgr.Invalidate, exec.Invalidate,
	} {
		connSvc.OnChange(invalidate)
	}

	authSvc := auth.NewService(st)

	mux := http.NewServeMux()
	api.NewHandler(connSvc).Register(mux)
	// 登录鉴权只在集群模式启用；用户管理接口的权限校验跟着这个开关走
	api.NewAuthHandler(authSvc, authRequired).Register(mux)
	api.NewSettingsHandler(config.DefaultPath(), storeDriver, storeDSN, st).Register(mux)
	// 用户偏好：集群按账号落库，单机落到固定主体 local
	api.NewPreferencesHandler(st, authSvc, authRequired).Register(mux)
	api.NewDatabaseHandler(exec, connSvc, st).Register(mux)
	api.NewRedisHandler(redisMgr, connSvc).Register(mux)
	api.NewMongoHandler(mongoMgr, connSvc).Register(mux)
	api.NewESHandler(esMgr, connSvc).Register(mux)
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
	// 鉴权规则：只有集群模式（多用户集中部署）启用登录鉴权；
	// 单机模式（桌面端、Web 自托管）为个人/本地使用，不拦截登录。
	var handler http.Handler = withCORS(mux)
	if authRequired {
		handler = withAuth(authSvc, handler)
	}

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
			log.Printf("[omni-engine] 已启用内置前端托管（访问 http://127.0.0.1%s/）", actualAddr)
		}
	}
	return http.Serve(ln, handler)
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

// withAuth 校验 Authorization: Bearer <token>；登录接口与健康检查放行。
func withAuth(a *auth.Service, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/api/auth/login" || r.URL.Path == "/api/auth/mode" {
			next.ServeHTTP(w, r)
			return
		}
		authHeader := r.Header.Get("Authorization")
		token := ""
		if len(authHeader) > 7 && authHeader[:7] == "Bearer " {
			token = authHeader[7:]
		}
		// 下载直链（<a href>）带不了请求头，只在这类场景用 ?token= 兜底。
		if token == "" {
			token = r.URL.Query().Get("token")
		}
		if token != "" {
			if _, ok := a.Validate(token); ok {
				next.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"未授权"}`))
	})
}

// withCORS 允许桌面端 WebView 与 Web 端跨域访问引擎 API。
func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// masterKey 返回主密码派生的密钥来源，优先环境变量，否则默认值。
func masterKey() string {
	if k := os.Getenv("OMNI_MASTER_KEY"); k != "" {
		return k
	}
	return "omni-console"
}
