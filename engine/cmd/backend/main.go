// 仅后端入口：只启动引擎 API（/api、/ws、/healthz），不托管内嵌前端静态资源。
// 适用于前后端分离调试（前端走 vite dev）或只调接口/跑自动化测试的场景。
//
// 用法（engine 目录下）：
//
//	go run ./cmd/backend -mode standalone -addr 127.0.0.1:18000
//
// 如需同时把内嵌 dist 从二进制里去掉（进一步减小体积），可加 -tags nodist：
//
//	go run -tags nodist ./cmd/backend
package main

import (
	"flag"
	"log"

	"omni-console/engine/internal/app"
	"omni-console/engine/internal/config"
)

func main() {
	configPath := flag.String("config", "", "配置文件路径（默认 <用户配置目录>/omni-console/config.toml）")
	addr := flag.String("addr", "", "覆盖配置：HTTP 监听地址")
	mode := flag.String("mode", "", "覆盖配置：部署模式 standalone 单机(免登录) | cluster 集群(需登录)")
	driver := flag.String("store", "", "覆盖配置：存储驱动 sqlite|postgres|mysql")
	dsn := flag.String("store-dsn", "", "覆盖配置：存储连接串（sqlite 为文件路径）")
	flag.Parse()

	path := *configPath
	if path == "" {
		path = config.DefaultPath()
	}

	cfg, err := config.Load(path)
	if err != nil {
		log.Fatalf("[backend] 读取配置失败: %v", err)
	}

	// 环境变量优先于配置文件
	if err := config.ApplyEnv(cfg); err != nil {
		log.Fatalf("[backend] 环境变量配置非法: %v", err)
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

	log.Printf("[backend] 配置文件: %s", path)
	log.Printf("[backend] 存储驱动: %s", cfg.Store.Driver)

	if err := app.RunWithOptions(cfg, app.Options{DisableWeb: true, ConfigPath: path}); err != nil {
		log.Fatalf("[backend] 启动失败: %v", err)
	}
}