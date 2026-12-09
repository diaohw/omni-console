package capability

import (
	"context"
	"time"

	"github.com/go-zookeeper/zk"

	"omni-console/engine/internal/conn"
)

type zookeeperCapability struct{}

func (zookeeperCapability) Type() conn.ConnType { return conn.TypeZookeeper }

func (zookeeperCapability) Test(ctx context.Context, cfg *conn.ConnConfig) error {
	c, _, err := zk.Connect([]string{cfg.Address()}, 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	_, _, err = c.Get("/")
	return err
}

func (zookeeperCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterZookeeper 注册 Zookeeper 连接测试能力。
func RegisterZookeeper(r *Registry) {
	r.Register(zookeeperCapability{})
}
