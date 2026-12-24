package main

import (
	"flag"
	"log"

	"omni-console/engine/internal/app"
	"omni-console/engine/internal/config"
)

func main() {
	addr := flag.String("addr", "", "覆盖配置：监听地址")
	dbPath := flag.String("db", "", "覆盖配置：SQLite 数据文件路径（等价于 store.path）")
	// 兼容旧桌面壳会传 --mode：桌面端恒为单机模式，这里只做接收与提示，不影响取值
	mode := flag.String("mode", "", "兼容参数：桌面端固定为单机模式 standalone")
	flag.Parse()

	cfg, err := config.Load(config.DefaultPath())
	if err != nil {
		log.Fatalf("[sidecar] 读取配置失败: %v", err)
	}
	// 环境变量优先于配置文件（桌面端一般用不到，但与 server 入口保持一致）
	if err := config.ApplyEnv(cfg); err != nil {
		log.Fatalf("[sidecar] 环境变量配置非法: %v", err)
	}
	if *addr != "" {
		cfg.Addr = *addr
	}
	if *dbPath != "" {
		cfg.Store.Driver = "sqlite"
		cfg.Store.Path = *dbPath
	}
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:18000"
	}
	if *mode != "" && config.NormalizeMode(*mode) != config.ModeStandalone {
		log.Printf("[sidecar] 忽略 -mode %q：桌面端固定单机模式（standalone，免登录）", *mode)
	}

	log.Printf("[sidecar] 存储驱动: %s", cfg.Store.Driver)
	// 桌面端就是单机模式（本机单人使用、免登录），入口不同但模式只有两种
	cfg.Mode = config.ModeStandalone
	if err := app.Run(cfg); err != nil {
		log.Fatalf("[sidecar] 启动失败: %v", err)
	}
}
