package app

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"omni-console/engine/internal/config"
)

const (
	// logMaxBytes 单个日志文件上限，超过就轮转（10MB 足够放下几天的控制台日志）。
	logMaxBytes = 10 << 20
	// logKeepFiles 保留的历史文件数（engine.log.1 .. engine.log.3）。
	logKeepFiles = 3
)

// setupLogFile 让日志同时写到 stderr 与 <配置目录>/logs/engine.log。
//
// 之前的测里遇到过引擎进程静默退出、stderr 没留任何东西的情况 —— 在 Windows 上
// 用 ShellExecute / 双击启动时控制台输出根本没人接收。落盘后至少能回答
// 「它是怎么没的」这个问题。返回的 closer 由调用方 defer 关闭；拿不到文件时返回 nil，
// 不影响正常启动。
func setupLogFile() (io.Closer, string) {
	dir := filepath.Join(config.DefaultDir(), "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, ""
	}
	path := filepath.Join(dir, "engine.log")
	rotateLogFile(path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, ""
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	return f, path
}

// rotateLogFile 按大小轮转：超限时把 .log 挪成 .log.1，历史依次后移。
// 任何一步失败都忽略 —— 轮转失败不该阻止进程启动。
func rotateLogFile(path string) {
	st, err := os.Stat(path)
	if err != nil || st.Size() < logMaxBytes {
		return
	}
	for i := logKeepFiles - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", path, i), fmt.Sprintf("%s.%d", path, i+1))
	}
	_ = os.Rename(path, path+".1")
}