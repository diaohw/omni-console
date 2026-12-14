package capability

import (
	"context"
	"time"

	"omni-console/engine/internal/conn"
	zkx "omni-console/engine/internal/zookeeper"
)

type zookeeperCapability struct{}

func (zookeeperCapability) Type() conn.ConnType { return conn.TypeZookeeper }

func (zookeeperCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	// 复用工作台的连接组装（TLS / SSH 隧道 / ACL 认证）
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return zkx.TestConnection(ctx, cfg, testTunnel)
}

func (zookeeperCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterZookeeper 注册 Zookeeper 连接测试能力。
func RegisterZookeeper(r *Registry) {
	r.Register(zookeeperCapability{})
}