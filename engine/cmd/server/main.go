package main

import (
	"flag"
	"log"

	"omni-console/engine/internal/app"
	"omni-console/engine/internal/config"
	"omni-console/engine/internal/store"
)

func main() {
	configPath := flag.String("config", "", "配置文件路径（默认 <用户配置目录>/omni-console/config.toml）")
	addr := flag.String("addr", "", "覆盖配置：HTTP 监听地址")
	mode := flag.String("mode", "", "覆盖配置：部署模式 standalone 单机(免登录) | cluster 集群(需登录)")
	driver := flag.String("store", "", "覆盖配置：存储驱动 sqlite|postgres|mysql")
	dsn := flag.String("store-dsn", "", "覆盖配置：存储连接串（sqlite 为文件路径）")
	migrateOnly := flag.Bool("migrate-only", false, "只执行元数据库结构迁移后退出（部署前置 Job 用）")
	flag.Parse()

	path := *configPath
	if path == "" {
		path = config.DefaultPath()
	}

	cfg, err := config.Load(path)
	if err != nil {
		log.Fatalf("[server] 读取配置失败: %v", err)
	}

	// 环境变量优先于配置文件：容器部署只给 -e，不必挂配置文件
	if err := config.ApplyEnv(cfg); err != nil {
		log.Fatalf("[server] 环境变量配置非法: %v", err)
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

	log.Printf("[server] 配置文件: %s", path)
	log.Printf("[server] 存储驱动: %s", cfg.Store.Driver)
	log.Printf("[server] 连接串  : %s", cfg.Store.Redacted())

	// 只迁移不服务：给 K8s Job / init container 用
	if *migrateOnly {
		if err := store.Migrate(cfg.Store.Driver, cfg.Store.ConnectionString()); err != nil {
			log.Fatalf("[server] 数据库迁移失败: %v", err)
		}
		log.Printf("[server] 数据库迁移完成")
		return
	}

	if err := app.RunWithOptions(cfg, app.Options{ConfigPath: path}); err != nil {
		log.Fatalf("[server] 启动失败: %v", err)
	}
}
