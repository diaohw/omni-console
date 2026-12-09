package capability

import (
	"context"

	"golang.org/x/crypto/ssh"

	"omni-console/engine/internal/conn"
)

type sshCapability struct{}

func (sshCapability) Type() conn.ConnType { return conn.TypeSSH }

func (sshCapability) Test(_ context.Context, cfg *conn.ConnConfig) error {
	config := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            []ssh.AuthMethod{ssh.Password(cfg.Password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}
	client, err := ssh.Dial("tcp", cfg.Address(), config)
	if err != nil {
		return err
	}
	defer client.Close()
	return nil
}

func (sshCapability) Close(_ context.Context, _ string) error { return nil }

// RegisterSSH 注册 SSH 连接测试能力。
func RegisterSSH(r *Registry) {
	r.Register(sshCapability{})
}
