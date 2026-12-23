package capability

import (
	"context"
	"time"

	"omni-console/engine/internal/conn"
	influxx "omni-console/engine/internal/influxdb"
)

// influxCapability 时序数据库（InfluxDB 2.x）的连接测试能力。
type influxCapability struct{}

// Type 返回 InfluxDB 连接类型。
func (influxCapability) Type() conn.ConnType { return conn.TypeInfluxDB }

// Test 真实访问 /health、解析组织并读取 buckets 校验 Token 与 org 权限。
func (influxCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return influxx.TestConnection(ctx, cfg, testTunnel)
}

// Close InfluxDB 连接无会话态，无需清理。
func (influxCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterInfluxDB 注册 InfluxDB 连接测试能力。
func RegisterInfluxDB(r *Registry) {
	r.Register(influxCapability{})
}
