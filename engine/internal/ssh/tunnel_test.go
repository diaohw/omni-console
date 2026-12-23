package ssh

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/idle"
)

// tunnelSSHServer 是只支持密码认证与 direct-tcpip 的最小 SSH 跳板机，用于隧道测试。
type tunnelSSHServer struct {
	listener net.Listener
	port     int
	config   *ssh.ServerConfig
	accepted atomic.Int32
}

func newTunnelSSHServer(t *testing.T) *tunnelSSHServer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatalf("create signer: %v", err)
	}
	cfg := &ssh.ServerConfig{
		ServerVersion: "SSH-2.0-omni-tunnel-test",
		PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if meta.User() == "tester" && string(password) == "secret" {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("invalid credentials")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen test ssh server: %v", err)
	}
	s := &tunnelSSHServer{listener: ln, port: ln.Addr().(*net.TCPAddr).Port, config: cfg}
	go s.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *tunnelSSHServer) serve() {
	for {
		raw, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.accepted.Add(1)
		go s.handle(raw)
	}
}

func (s *tunnelSSHServer) handle(raw net.Conn) {
	serverConn, channels, requests, err := ssh.NewServerConn(raw, s.config)
	if err != nil {
		_ = raw.Close()
		return
	}
	defer serverConn.Close()
	go ssh.DiscardRequests(requests)
	for newChannel := range channels {
		if newChannel.ChannelType() != "direct-tcpip" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "direct-tcpip only")
			continue
		}
		var payload struct {
			DestAddr   string
			DestPort   uint32
			OriginAddr string
			OriginPort uint32
		}
		if err := ssh.Unmarshal(newChannel.ExtraData(), &payload); err != nil {
			_ = newChannel.Reject(ssh.Prohibited, "invalid direct-tcpip payload")
			continue
		}
		target := net.JoinHostPort(payload.DestAddr, strconv.Itoa(int(payload.DestPort)))
		remote, err := net.DialTimeout("tcp", target, 2*time.Second)
		if err != nil {
			_ = newChannel.Reject(ssh.ConnectionFailed, err.Error())
			continue
		}
		channel, channelRequests, err := newChannel.Accept()
		if err != nil {
			_ = remote.Close()
			continue
		}
		go ssh.DiscardRequests(channelRequests)
		go func() {
			defer channel.Close()
			defer remote.Close()
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = io.Copy(channel, remote)
				_ = channel.CloseWrite()
			}()
			_, _ = io.Copy(remote, channel)
			if tcp, ok := remote.(*net.TCPConn); ok {
				_ = tcp.CloseWrite()
			}
			wg.Wait()
		}()
	}
}

func newEchoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo server: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(c)
		}
	}()
	return ln.Addr().String()
}

func tunnelTestConfig(server *tunnelSSHServer, id string) *conn.ConnConfig {
	return &conn.ConnConfig{
		ID:       id,
		Host:     "127.0.0.1",
		Port:     server.port,
		User:     "tester",
		Password: "secret",
	}
}

func assertEcho(t *testing.T, addr string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial tunnel %s: %v", addr, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	const message = "ping-through-ssh"
	if _, err := conn.Write([]byte(message)); err != nil {
		t.Fatalf("write tunnel: %v", err)
	}
	buf := make([]byte, len(message))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read tunnel echo: %v", err)
	}
	if string(buf) != message {
		t.Fatalf("echo = %q, want %q", string(buf), message)
	}
}

func assertDialFails(t *testing.T, addr string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatalf("tunnel listener %s is still reachable, want closed", addr)
	}
}

func managerCacheSizes(m *Manager) (clients, tunnels int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.clients), len(m.tunnels)
}

func TestTunnelCacheReuseAndInvalidate(t *testing.T) {
	server := newTunnelSSHServer(t)
	target := newEchoServer(t)
	m := NewManager()
	t.Cleanup(m.Close)
	cfg := tunnelTestConfig(server, "tunnel-cache-1")

	addr1, err := m.Tunnel(cfg, target)
	if err != nil {
		t.Fatalf("first Tunnel error: %v", err)
	}
	addr2, err := m.Tunnel(cfg, target)
	if err != nil {
		t.Fatalf("second Tunnel error: %v", err)
	}
	if addr2 != addr1 {
		t.Fatalf("cached tunnel address = %q, want %q", addr2, addr1)
	}
	if got := server.accepted.Load(); got != 1 {
		t.Fatalf("SSH connections = %d, want 1 (Tunnel should not redial on cache hit)", got)
	}
	if clients, tunnels := managerCacheSizes(m); clients != 1 || tunnels != 1 {
		t.Fatalf("cache sizes = clients:%d tunnels:%d, want 1/1", clients, tunnels)
	}
	assertEcho(t, addr1)

	m.Invalidate(cfg.ID)
	if clients, tunnels := managerCacheSizes(m); clients != 0 || tunnels != 0 {
		t.Fatalf("after Invalidate cache sizes = clients:%d tunnels:%d, want 0/0", clients, tunnels)
	}
	assertDialFails(t, addr1)

	addr3, err := m.Tunnel(cfg, target)
	if err != nil {
		t.Fatalf("Tunnel after Invalidate error: %v", err)
	}
	assertEcho(t, addr3)
	if got := server.accepted.Load(); got != 2 {
		t.Fatalf("SSH connections after rebuild = %d, want 2", got)
	}
}

func TestTunnelAnonymousCacheAndClose(t *testing.T) {
	server := newTunnelSSHServer(t)
	target := newEchoServer(t)
	m := NewManager()
	t.Cleanup(m.Close)
	cfg := tunnelTestConfig(server, "")

	addr1, err := m.Tunnel(cfg, target)
	if err != nil {
		t.Fatalf("first anonymous Tunnel error: %v", err)
	}
	addr2, err := m.Tunnel(cfg, target)
	if err != nil {
		t.Fatalf("second anonymous Tunnel error: %v", err)
	}
	if addr2 != addr1 {
		t.Fatalf("anonymous cached tunnel address = %q, want %q", addr2, addr1)
	}
	if clients, tunnels := managerCacheSizes(m); clients != 0 || tunnels != 1 {
		t.Fatalf("anonymous cache sizes = clients:%d tunnels:%d, want 0/1", clients, tunnels)
	}
	if got := server.accepted.Load(); got != 1 {
		t.Fatalf("anonymous SSH connections = %d, want 1", got)
	}
	assertEcho(t, addr1)

	m.Invalidate("") // 没有 ID 不能按连接失效
	assertEcho(t, addr1)

	m.Close()
	if clients, tunnels := managerCacheSizes(m); clients != 0 || tunnels != 0 {
		t.Fatalf("after Close cache sizes = clients:%d tunnels:%d, want 0/0", clients, tunnels)
	}
	assertDialFails(t, addr1)
}

func TestTunnelIdleReclaimsAndTouchRefreshes(t *testing.T) {
	oldIdle := idle.Default
	idle.Default = idle.New()
	t.Cleanup(func() { idle.Default = oldIdle })
	const timeout = 1500 * time.Millisecond
	idle.Default.SetTimeout(timeout)

	server := newTunnelSSHServer(t)
	target := newEchoServer(t)
	m := NewManager()
	t.Cleanup(m.Close)
	cfg := tunnelTestConfig(server, "tunnel-idle-1")

	addr, err := m.Tunnel(cfg, target)
	if err != nil {
		t.Fatalf("Tunnel error: %v", err)
	}

	// 睡到超过原登记时间但未超过刷新后的时间，验证缓存命中确实会刷新活跃时间。
	time.Sleep(900 * time.Millisecond)
	if again, err := m.Tunnel(cfg, target); err != nil || again != addr {
		t.Fatalf("Tunnel cache hit = %q, err=%v; want %q", again, err, addr)
	}
	time.Sleep(900 * time.Millisecond)
	if keys := idle.Default.Sweep(time.Now()); len(keys) != 0 {
		t.Fatalf("Sweep reclaimed active tunnels %v after cache hit refresh", keys)
	}

	time.Sleep(800 * time.Millisecond)
	if keys := idle.Default.Sweep(time.Now()); len(keys) < 2 {
		t.Fatalf("Sweep reclaimed %d idle entries, want tunnel and ssh client entries", len(keys))
	}
	if clients, tunnels := managerCacheSizes(m); clients != 0 || tunnels != 0 {
		t.Fatalf("after idle sweep cache sizes = clients:%d tunnels:%d, want 0/0", clients, tunnels)
	}
	assertDialFails(t, addr)

	rebuilt, err := m.Tunnel(cfg, target)
	if err != nil {
		t.Fatalf("Tunnel after idle expiry error: %v", err)
	}
	assertEcho(t, rebuilt)
	if got := server.accepted.Load(); got != 2 {
		t.Fatalf("SSH connections after idle rebuild = %d, want 2", got)
	}
}

func TestTunnelCacheKey(t *testing.T) {
	cfg := &conn.ConnConfig{ID: "id-1", Host: "host", Port: 22, User: "u", Password: "p"}
	if got, want := tunnelCacheKey(cfg, "db:5432"), "id-1|db:5432"; got != want {
		t.Fatalf("saved key = %q, want %q", got, want)
	}
	anon := *cfg
	anon.ID = ""
	first := tunnelCacheKey(&anon, "db:5432")
	if first != tunnelCacheKey(&anon, "db:5432") {
		t.Fatal("anonymous cache key is not deterministic")
	}
	if first == tunnelCacheKey(&anon, "db:5433") {
		t.Fatal("anonymous cache keys collide across targets")
	}
	changed := anon
	changed.Password = "other"
	if first == tunnelCacheKey(&changed, "db:5432") {
		t.Fatal("anonymous cache keys collide across SSH passwords")
	}
}
