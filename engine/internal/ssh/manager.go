// Package ssh 提供 SSH 会话与 SFTP 文件管理能力。
package ssh

import (
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"omni-console/engine/internal/conn"
)

// FileInfo 文件/目录信息。
type FileInfo struct {
	Name    string `json:"name"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"modTime"`
}

// Manager SSH 管理器，按连接 ID 缓存客户端。
// 引擎单例、被多个 HTTP 请求并发调用，缓存必须加锁。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*ssh.Client
}

// NewManager 构造 SSH 管理器。
func NewManager() *Manager {
	return &Manager{clients: map[string]*ssh.Client{}}
}

const (
	// defaultDialTimeout TCP 建连上限，避免不可达主机把请求挂到系统超时（20s+）。
	defaultDialTimeout = 5 * time.Second
	// defaultHandshakeTimeout 密钥交换与认证上限。
	defaultHandshakeTimeout = 10 * time.Second
)

// dialTimeoutOf 解析连接级拨号超时：extra.dialTimeoutSeconds 覆盖默认值（1~120 秒）。
func dialTimeoutOf(cfg *conn.ConnConfig) time.Duration {
	if v := strings.TrimSpace(cfg.Extra["dialTimeoutSeconds"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 120 {
			return time.Duration(n) * time.Second
		}
	}
	return defaultDialTimeout
}

// dialSSH 带超时建连：TCP 拨号与 SSH 握手各有上限，失败信息区分"网络不通"与"认证/协议失败"。
func dialSSH(cfg *conn.ConnConfig, config *ssh.ClientConfig) (*ssh.Client, error) {
	addr := cfg.Address()
	timeout := dialTimeoutOf(cfg)
	raw, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, fmt.Errorf("ssh: 连接 %s 失败（超时 %s）: %w", addr, timeout, err)
	}
	handshake := defaultHandshakeTimeout
	if handshake < timeout {
		handshake = timeout
	}
	_ = raw.SetDeadline(time.Now().Add(handshake))
	cc, chans, reqs, err := ssh.NewClientConn(raw, addr, config)
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("ssh: %s 协议握手或认证失败（超时 %s）: %w", addr, handshake, err)
	}
	_ = raw.SetDeadline(time.Time{}) // 会话期不设读写截止时间
	return ssh.NewClient(cc, chans, reqs), nil
}

func (m *Manager) getClient(cfg *conn.ConnConfig) (*ssh.Client, error) {
	if cfg.ID != "" {
		m.mu.RLock()
		c, ok := m.clients[cfg.ID]
		m.mu.RUnlock()
		if ok {
			return c, nil
		}
	}
	config := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            []ssh.AuthMethod{ssh.Password(cfg.Password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         dialTimeoutOf(cfg),
	}
	client, err := dialSSH(cfg, config)
	if err != nil {
		return nil, err
	}
	if cfg.ID == "" {
		return client, nil
	}
	// 并发首连可能已写入缓存，复用已有连接并关掉本次多余的
	m.mu.Lock()
	defer m.mu.Unlock()
	if existed, ok := m.clients[cfg.ID]; ok {
		_ = client.Close()
		return existed, nil
	}
	m.clients[cfg.ID] = client
	return client, nil
}

// NewSession 建立 SSH 会话（用于终端）。
func (m *Manager) NewSession(cfg *conn.ConnConfig) (*ssh.Session, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	return client.NewSession()
}

// ListFiles 列出目录内容。
func (m *Manager) ListFiles(cfg *conn.ConnConfig, path string) ([]FileInfo, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return nil, err
	}
	defer sc.Close()
	if path == "" {
		path = "."
	}
	entries, err := sc.ReadDir(path)
	if err != nil {
		return nil, err
	}
	out := make([]FileInfo, 0, len(entries))
	for _, e := range entries {
		out = append(out, FileInfo{
			Name:    e.Name(),
			IsDir:   e.IsDir(),
			Size:    e.Size(),
			ModTime: e.ModTime().UnixMilli(),
		})
	}
	return out, nil
}

// ReadFile 读取文本文件内容。
func (m *Manager) ReadFile(cfg *conn.ConnConfig, path string) (string, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return "", err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return "", err
	}
	defer sc.Close()
	f, err := sc.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	return string(data), err
}

// WriteFile 写入文本文件（覆盖）。
func (m *Manager) WriteFile(cfg *conn.ConnConfig, path, content string) error {
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return err
	}
	defer sc.Close()
	f, err := sc.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write([]byte(content))
	return err
}

// Delete 删除文件或空目录。
func (m *Manager) Delete(cfg *conn.ConnConfig, path string) error {
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return err
	}
	defer sc.Close()
	return removeAll(sc, path)
}

// removeAll 递归删除：目录要先把子项清空再 RemoveDirectory，
// sftp 的 Remove 对非空目录只会回一个 "Failure"。
func removeAll(sc *sftp.Client, path string) error {
	path = strings.TrimRight(path, "/")
	if path == "" {
		return fmt.Errorf("拒绝删除根目录")
	}
	fi, err := sc.Stat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return sc.Remove(path)
	}
	entries, err := sc.ReadDir(path)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := removeAll(sc, path+"/"+e.Name()); err != nil {
			return err
		}
	}
	return sc.RemoveDirectory(path)
}

// Mkdir 新建目录。目录上传时要一次补多级父目录，所以走 MkdirAll：
// 已存在的目录直接跳过，末尾不带「已存在」报错。
func (m *Manager) Mkdir(cfg *conn.ConnConfig, path string) error {
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return err
	}
	defer sc.Close()
	return sc.MkdirAll(path)
}

// Rename 重命名文件/目录。
func (m *Manager) Rename(cfg *conn.ConnConfig, oldPath, newPath string) error {
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return err
	}
	defer sc.Close()
	return sc.Rename(oldPath, newPath)
}

// Chmod 修改文件权限（mode 为八进制，如 0755）。
func (m *Manager) Chmod(cfg *conn.ConnConfig, path string, mode uint32) error {
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return err
	}
	defer sc.Close()
	return sc.Chmod(path, os.FileMode(mode))
}

// Upload 上传文件（content 为 base64 编码的二进制内容）。
func (m *Manager) Upload(cfg *conn.ConnConfig, path, base64Content string) error {
	data, err := base64.StdEncoding.DecodeString(base64Content)
	if err != nil {
		return err
	}
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return err
	}
	defer sc.Close()
	f, err := sc.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(data)
	return err
}

// Download 下载文件，返回 base64 编码内容。
func (m *Manager) Download(cfg *conn.ConnConfig, path string) (string, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return "", err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return "", err
	}
	defer sc.Close()
	f, err := sc.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

// Tunnel 建立到跳板机的 SSH 隧道：本地监听随机端口，转发到 targetAddr。
// 返回本地监听地址（127.0.0.1:port），调用方用该地址连接目标服务。
func (m *Manager) Tunnel(sshCfg *conn.ConnConfig, targetAddr string) (string, error) {
	client, err := m.getClient(sshCfg)
	if err != nil {
		return "", err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	go func() {
		for {
			local, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer local.Close()
				remote, err := client.Dial("tcp", targetAddr)
				if err != nil {
					return
				}
				defer remote.Close()
				go func() {
					_, _ = io.Copy(remote, local)
					_ = remote.Close()
				}()
				_, _ = io.Copy(local, remote)
			}()
		}
	}()
	return listener.Addr().String(), nil
}

// Close 关闭所有连接。
func (m *Manager) Close() {
	m.mu.Lock()
	clients := m.clients
	m.clients = map[string]*ssh.Client{}
	m.mu.Unlock()
	for _, c := range clients {
		_ = c.Close()
	}
}
