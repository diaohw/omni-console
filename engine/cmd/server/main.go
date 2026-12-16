package main

import (
	"flag"
	"log"

	"omni-console/engine/internal/app"
	"omni-console/engine/internal/config"
)

func main() {
	configPath := flag.String("config", "", "配置文件路径（默认 <用户配置目录>/omni-console/config.ini）")
	addr := flag.String("addr", "", "覆盖配置：HTTP 监听地址")
	mode := flag.String("mode", "", "覆盖配置：部署模式 standalone/sidecar/cluster")
	driver := flag.String("store", "", "覆盖配置：存储驱动 sqlite|postgres|mysql")
	dsn := flag.String("store-dsn", "", "覆盖配置：存储连接串（sqlite 为文件路径）")
	flag.Parse()

	path := *configPath
	if path == "" {
		path = config.DefaultPath()
	}

	cfg, err := config.Load(path)
	if err != nil {
		log.Fatalf("[server] 读取配置失败: %v", err)
	}

	// 命令行参数优先级最高
	if *addr != "" {
		cfg.Addr = *addr
	}
	if *mode != "" {
		cfg.Mode = *mode
	}
	if *driver != "" {
		cfg.Store.Driver = *driver
	}
	if *dsn != "" {
		cfg.Store.DSN = *dsn
	}

	dsnValue := cfg.Store.ConnectionString()

	log.Printf("[server] 配置文件: %s", path)
	log.Printf("[server] 存储驱动: %s", cfg.Store.Driver)
	log.Printf("[server] 连接串  : %s", cfg.Store.Redacted())

	if err := app.Run(cfg.Mode, cfg.Addr, cfg.Store.Driver, dsnValue, cfg.WorkerID); err != nil {
		log.Fatalf("[server] 启动失败: %v", err)
	}
}
