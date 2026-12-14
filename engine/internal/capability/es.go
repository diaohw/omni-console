package capability

import (
	"context"
	"time"

	"omni-console/engine/internal/conn"
	esx "omni-console/engine/internal/es"
)

type esCapability struct{}

func (esCapability) Type() conn.ConnType { return conn.TypeES }

func (esCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	// 与工作台走同一套组装（TLS / ssh 隧道由 app 注入的隧道函数负责）
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return esx.TestConnection(ctx, cfg, testTunnel)
}

func (esCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterES 注册 Elasticsearch 连接测试能力。
func RegisterES(r *Registry) {
	r.Register(esCapability{})
}