// Package capability 定义能力域统一接口与注册表，是引擎的核心扩展点。
// 数据库、Redis、MongoDB、ES、Kafka、RabbitMQ、ZK、SSH 七大能力域均实现 Capability 并注册。
package capability

import (
	"context"
	"fmt"

	"omni-console/engine/internal/conn"
)

// Capability 能力域统一接口。
type Capability interface {
	// Type 返回该能力域处理的连接类型。
	Type() conn.ConnType
	// Test 建立一次真实连接以校验配置可用性。
	Test(ctx context.Context, cfg *conn.ConnConfig) error
	// Close 关闭指定会话占用的资源。
	Close(ctx context.Context, sessionID string) error
}

// Registry 能力域注册表。
type Registry struct {
	capabilities map[conn.ConnType]Capability
}

// NewRegistry 创建空注册表。
func NewRegistry() *Registry {
	return &Registry{capabilities: make(map[conn.ConnType]Capability)}
}

// Register 注册一个能力域实现，同类型后者覆盖前者。
func (r *Registry) Register(c Capability) {
	r.capabilities[c.Type()] = c
}

// Get 按类型获取能力域实现。
func (r *Registry) Get(t conn.ConnType) (Capability, bool) {
	c, ok := r.capabilities[t]
	return c, ok
}

// Test 按连接配置类型分发连接测试。
func (r *Registry) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	c, ok := r.capabilities[cfg.Type]
	if !ok {
		return fmt.Errorf("capability: 未注册的能力域 %q", cfg.Type)
	}
	return c.Test(ctx, cfg)
}
