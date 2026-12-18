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
	flag.Parse()

	cfg, err := config.Load(config.DefaultPath())
	if err != nil {
		log.Fatalf("[sidecar] 读取配置失败: %v", err)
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

	log.Printf("[sidecar] 存储驱动: %s", cfg.Store.Driver)
	// 桌面端就是单机模式（本机单人使用、免登录），入口不同但模式只有两种
	cfg.Mode = config.ModeStandalone
	if err := app.Run(cfg); err != nil {
		log.Fatalf("[sidecar] 启动失败: %v", err)
	}
}
