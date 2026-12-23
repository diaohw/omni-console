// Package ssh 提供 SSH 会话与 SFTP 文件管理能力。
package ssh

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/idle"
)

// FileInfo 文件/目录信息。
type FileInfo struct {
	Name    string `json:"name"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	Mode    uint32 `json:"mode"`
	ModTime int64  `json:"modTime"`
}

// Manager SSH 管理器，按连接 ID 缓存客户端。
// 引擎单例、被多个 HTTP 请求并发调用，缓存必须加锁。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*ssh.Client
	tunnels map[string]*sshTunnel
	// 运行状态采样的上一次快照：CPU 与网卡速率都要靠两次采样求差
	statsMu sync.Mutex
	stats   map[string]*rawSnapshot
}

// sshTunnel 是一个缓存的本地转发监听器。
// 有连接 ID 的隧道复用该 ID 的 SSH 客户端；ID 为空的临时连接（例如新建连接时的测试）
// 没有 SSH 客户端缓存，由隧道自己持有 client 并在回收时关闭。
type sshTunnel struct {
	key        string
	ownerID    string
	target     string
	address    string
	listener   net.Listener
	client     *ssh.Client
	ownsClient bool
	closeOnce  sync.Once
}

func (t *sshTunnel) close() {
	t.closeOnce.Do(func() {
		_ = t.listener.Close()
		if t.ownsClient && t.client != nil {
			_ = t.client.Close()
		}
	})
}

func (t *sshTunnel) serve() {
	for {
		local, err := t.listener.Accept()
		if err != nil {
			return
		}
		go func(local net.Conn) {
			defer local.Close()
			remote, err := t.client.Dial("tcp", t.target)
			if err != nil {
				return
			}
			defer remote.Close()
			go func() {
				_, _ = io.Copy(remote, local)
				_ = remote.Close()
			}()
			_, _ = io.Copy(local, remote)
		}(local)
	}
}

// NewManager 构造 SSH 管理器。
func NewManager() *Manager {
	return &Manager{
		clients: map[string]*ssh.Client{},
		tunnels: map[string]*sshTunnel{},
		stats:   map[string]*rawSnapshot{},
	}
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
			idle.Touch(idleKey(cfg.ID))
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
		idle.Touch(idleKey(cfg.ID))
		return existed, nil
	}
	m.clients[cfg.ID] = client
	// 登记空闲回收：终端页关掉后不再有请求，超时由 janitor 关闭
	id := cfg.ID
	idle.Track(idleKey(id), func() error {
		m.Invalidate(id)
		return nil
	})
	go m.watch(cfg.ID, client)
	return client, nil
}

// idleKey 空闲登记表的键，跨域共用一张表，用域名做前缀。
func idleKey(id string) string { return "ssh:" + id }

// watch 连接断开后自动摘掉缓存。否则服务端重启 sshd、网络闪断之后，
// 后续请求会一直复用这条死连接（表现为 rejected: connect failed (open failed)）。
func (m *Manager) watch(id string, client *ssh.Client) {
	_ = client.Wait()
	m.drop(id, client)
}

// drop 摘除缓存：只有缓存里还是同一个 client 才删，避免误删并发重建的新连接。
func (m *Manager) drop(id string, client *ssh.Client) {
	if id == "" {
		return
	}
	m.mu.Lock()
	if cur, ok := m.clients[id]; !ok || cur != client {
		m.mu.Unlock()
		return
	}
	delete(m.clients, id)
	tunnels := m.detachTunnelsLocked(id)
	m.mu.Unlock()
	idle.Drop(idleKey(id))
	for _, t := range tunnels {
		idle.Drop(tunnelIdleKey(t.key))
		t.close()
	}
}

// isConnBroken 判断错误是否属于「连接已不可用」：这类错误剔缓存后重连一次可以恢复；
// 认证失败、权限不足等确定性错误不该重试。
func isConnBroken(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	msg := err.Error()
	for _, s := range []string{
		"connection lost",
		"use of closed network connection",
		"ssh: rejected",
		"ssh: disconnect",
		"channel open failure",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// NewSession 建立 SSH 会话（用于终端）。
func (m *Manager) NewSession(cfg *conn.ConnConfig) (*ssh.Session, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	session, err := client.NewSession()
	if err == nil {
		return session, nil
	}
	if !isConnBroken(err) {
		return nil, err
	}
	// 缓存的连接已经不可用（对端重启、闪断）：摘掉它重连再试一次
	m.drop(cfg.ID, client)
	client, derr := m.getClient(cfg)
	if derr != nil {
		return nil, derr
	}
	return client.NewSession()
}

// ExecOutput 执行一条只读命令并返回标准输出（运行状态采样、进程列表用）。
// 与 NewSession 共用同一份死连接重试策略。
func (m *Manager) ExecOutput(cfg *conn.ConnConfig, cmd string) (string, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return "", err
	}
	session, err := client.NewSession()
	if err != nil {
		if !isConnBroken(err) {
			return "", err
		}
		m.drop(cfg.ID, client)
		if client, err = m.getClient(cfg); err != nil {
			return "", err
		}
		if session, err = client.NewSession(); err != nil {
			return "", err
		}
	}
	defer session.Close()
	out, err := session.Output(cmd)
	return string(out), err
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
			Mode:    uint32(e.Mode().Perm()),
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
	// mode 为前端传入的原始权限位掩码（同旧契约 parseInt("755", 8) 的结果），
	// 只取低 9 位读写执行位，剔除文件类型等高位。
	return sc.Chmod(path, os.FileMode(mode&0o777))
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

// ErrOffsetMismatch 分块上传时远端已写字节数与请求声明的 offset 不一致：
// 上一次请求写了一半、或两个客户端同时写同一个文件时会走到这里，
// 调用方拿到 409 后应重新查远端大小再对齐。
var ErrOffsetMismatch = errors.New("远端文件大小与 offset 不一致")

// StatSize 查远端文件大小；文件不存在时返回 -1，不当作错误。
func (m *Manager) StatSize(cfg *conn.ConnConfig, path string) (int64, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return 0, err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return 0, err
	}
	defer sc.Close()
	fi, err := sc.Stat(path)
	if err != nil {
		var se *sftp.StatusError
		if errors.As(err, &se) && se.FxCode() == sftp.ErrSSHFxNoSuchFile {
			return -1, nil
		}
		return 0, err
	}
	return fi.Size(), nil
}

// UploadChunk 把 r 追加写到远端 path 的第 offset 字节处，返回写完后的大小。
// offset 为 0 时覆盖重建；offset > 0 时要求远端当前大小恰好等于 offset。
// 用 io.CopyBuffer 把请求体直通到 sftp 写入器，8MB 分块也只占 64KB 中转内存，
// 不再有 base64 膨胀和全量缓冲。
func (m *Manager) UploadChunk(cfg *conn.ConnConfig, path string, offset int64, r io.Reader) (int64, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return 0, err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return 0, err
	}
	defer sc.Close()

	flags := os.O_WRONLY | os.O_CREATE
	if offset == 0 {
		flags |= os.O_TRUNC
	} else {
		fi, err := sc.Stat(path)
		if err != nil {
			return 0, err
		}
		if fi.Size() != offset {
			return 0, fmt.Errorf("%w：远端 %d 字节，请求 offset %d", ErrOffsetMismatch, fi.Size(), offset)
		}
		flags |= os.O_APPEND
	}
	f, err := sc.OpenFile(path, flags)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.CopyBuffer(f, r, make([]byte, 64*1024))
	closeErr := f.Close()
	if copyErr != nil {
		return offset + n, copyErr
	}
	if closeErr != nil {
		return offset + n, closeErr
	}
	return offset + n, nil
}

// FinishUpload 原子收尾：先写 x.part，全部字节到齐后再换名，
// 中途失败不会留下半截文件冒充成品。posix-rename 会直接覆盖已存在目标，
// 服务端不支持该扩展时退回「先删再改名」。
func (m *Manager) FinishUpload(cfg *conn.ConnConfig, tmpPath, dstPath string) error {
	client, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return err
	}
	defer sc.Close()
	if err := sc.PosixRename(tmpPath, dstPath); err == nil {
		return nil
	}
	_ = sc.Remove(dstPath)
	return sc.Rename(tmpPath, dstPath)
}

// DownloadStream 把远端文件流式写到 w，返回字节数。
// 全程 io.CopyBuffer 直通，64KB 中转，几 GB 的文件也不会进内存。
func (m *Manager) DownloadStream(cfg *conn.ConnConfig, path string, w io.Writer) (int64, error) {
	return m.DownloadStreamRange(cfg, path, w, 0, -1)
}

// DownloadStreamRange 从远端文件的 offset 处开始，最多写 length 字节（length < 0 表示到文件末尾）。
// 浏览器下载器的 Range 续传和桌面端断点下载都走这里。
func (m *Manager) DownloadStreamRange(cfg *conn.ConnConfig, path string, w io.Writer, offset, length int64) (int64, error) {
	client, err := m.getClient(cfg)
	if err != nil {
		return 0, err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return 0, err
	}
	defer sc.Close()
	f, err := sc.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return 0, err
		}
	}
	var src io.Reader = f
	if length >= 0 {
		src = io.LimitReader(f, length)
	}
	return io.CopyBuffer(w, src, make([]byte, 64*1024))
}

// DownloadResult 一次落盘下载的结果。
type DownloadResult struct {
	Path    string // 最终文件路径
	Size    int64  // 文件总字节数
	Resumed int64  // 从已有 .part 续上的字节数，0 表示全新下载
}

// DownloadTo 把远端文件落到本机磁盘（桌面端专用：引擎就在本机，能写任意路径）。
// 先写 <dst>.part，字节全部到齐再换名，中途失败保留 .part 供下次续传。
// 续传判定靠旁边的 .part.meta：远端路径与远端大小都对得上才接着写，避免不同文件同名拼错。
func (m *Manager) DownloadTo(cfg *conn.ConnConfig, remotePath, dstPath string) (DownloadResult, error) {
	if dstPath == "" {
		name := filepath.Base(strings.TrimRight(remotePath, "/"))
		dstPath = filepath.Join(downloadsDir(), name)
	}
	remoteSize, err := m.StatSize(cfg, remotePath)
	if err != nil {
		return DownloadResult{}, err
	}
	if remoteSize < 0 {
		return DownloadResult{}, errors.New("文件不存在")
	}

	partPath := dstPath + ".part"
	metaPath := dstPath + ".part.meta"
	var resumed int64
	if st, err := os.Stat(partPath); err == nil && st.Size() > 0 && st.Size() < remoteSize {
		if meta, err := os.ReadFile(metaPath); err == nil {
			var mm struct {
				Size int64  `json:"size"`
				Path string `json:"path"`
			}
			if json.Unmarshal(meta, &mm) == nil && mm.Size == remoteSize && mm.Path == remotePath {
				resumed = st.Size()
			}
		}
	}
	if resumed == 0 {
		// 没有可续的残片就重新定名，避免覆盖用户已有文件。
		dstPath = uniquePath(dstPath)
		partPath = dstPath + ".part"
		metaPath = dstPath + ".part.meta"
		_ = os.Remove(partPath)
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return DownloadResult{}, err
		}
		meta, _ := json.Marshal(map[string]any{"size": remoteSize, "path": remotePath})
		if err := os.WriteFile(metaPath, meta, 0o644); err != nil {
			return DownloadResult{}, err
		}
	}

	f, err := os.OpenFile(partPath, os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return DownloadResult{}, err
	}
	if resumed > 0 {
		if _, err := f.Seek(resumed, io.SeekStart); err != nil {
			_ = f.Close()
			return DownloadResult{}, err
		}
	}
	_, copyErr := m.DownloadStreamRange(cfg, remotePath, f, resumed, remoteSize-resumed)
	closeErr := f.Close()
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		// 保留 .part 与 meta，下次点下载自动续传。
		return DownloadResult{Path: dstPath, Size: remoteSize, Resumed: resumed}, copyErr
	}
	_ = os.Remove(metaPath)
	if err := os.Rename(partPath, dstPath); err != nil {
		return DownloadResult{}, err
	}
	return DownloadResult{Path: dstPath, Size: remoteSize, Resumed: resumed}, nil
}

// downloadsDir 返回用户下载目录，取不到就退回主目录。
func downloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "."
	}
	dl := filepath.Join(home, "Downloads")
	if st, err := os.Stat(dl); err == nil && st.IsDir() {
		return dl
	}
	return home
}

// uniquePath 若 path 已存在，按 name (1).ext、name (2).ext 递增找空位。
func uniquePath(path string) string {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	dir := filepath.Dir(path)
	name := filepath.Base(path)
	ext := filepath.Ext(name)
	// .bashrc 这类隐藏文件没有扩展名，filepath.Ext 会把整个文件名当成扩展名。
	if strings.HasPrefix(name, ".") && strings.Count(name, ".") == 1 {
		ext = ""
	}
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
	return path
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

// tunnelCacheKey 生成隧道缓存键。有连接 ID 时按「连接 + 目标」复用，并由
// Invalidate(id) 统一失效；新建连接测试时 ID 为空，用 SSH 参数与目标的指纹缓存，
// 避免每次测试都新建本地监听器和 SSH 连接。
func tunnelCacheKey(cfg *conn.ConnConfig, targetAddr string) string {
	if cfg.ID != "" {
		return cfg.ID + "|" + targetAddr
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s\x00%s\x00%s\x00%s",
		cfg.Host, cfg.Port, cfg.User, cfg.Password, cfg.Extra["dialTimeoutSeconds"], targetAddr)))
	return fmt.Sprintf("anon:%x", sum[:16])
}

func tunnelIdleKey(cacheKey string) string { return "ssh-tunnel:" + cacheKey }

// Tunnel 返回缓存的 SSH 隧道本地监听地址（127.0.0.1:port），没有缓存才建立。
// 命中缓存会刷新隧道和所属 SSH 客户端的空闲时间，避免活跃连接被 janitor 提前回收。
func (m *Manager) Tunnel(sshCfg *conn.ConnConfig, targetAddr string) (string, error) {
	key := tunnelCacheKey(sshCfg, targetAddr)
	m.mu.RLock()
	cached := m.tunnels[key]
	m.mu.RUnlock()
	if cached != nil {
		idle.Touch(tunnelIdleKey(key))
		if sshCfg.ID != "" {
			idle.Touch(idleKey(sshCfg.ID))
		}
		return cached.address, nil
	}

	client, err := m.getClient(sshCfg)
	if err != nil {
		return "", err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		// 有 ID 的 client 属于共享缓存，监听失败时不能关掉；匿名临时 client 由本次调用持有。
		if sshCfg.ID == "" {
			_ = client.Close()
		}
		return "", err
	}
	entry := &sshTunnel{
		key:        key,
		ownerID:    sshCfg.ID,
		target:     targetAddr,
		address:    listener.Addr().String(),
		listener:   listener,
		client:     client,
		ownsClient: sshCfg.ID == "",
	}

	m.mu.Lock()
	if m.tunnels == nil {
		m.tunnels = map[string]*sshTunnel{}
	}
	if existing := m.tunnels[key]; existing != nil {
		m.mu.Unlock()
		_ = listener.Close()
		if entry.ownsClient {
			_ = client.Close()
		}
		// 另一并发请求已完成建连并登记；本次同样算一次使用。
		idle.Touch(tunnelIdleKey(key))
		if sshCfg.ID != "" {
			idle.Touch(idleKey(sshCfg.ID))
		}
		return existing.address, nil
	}
	m.tunnels[key] = entry
	idle.Track(tunnelIdleKey(key), func() error {
		m.evictTunnel(key, entry)
		return nil
	})
	m.mu.Unlock()
	go entry.serve()
	return entry.address, nil
}

// detachTunnelsLocked 摘除某个 SSH 连接 ID 下的全部隧道，调用方需持有 m.mu 写锁。
func (m *Manager) detachTunnelsLocked(id string) []*sshTunnel {
	var tunnels []*sshTunnel
	for key, t := range m.tunnels {
		if t.ownerID == id {
			delete(m.tunnels, key)
			tunnels = append(tunnels, t)
		}
	}
	return tunnels
}

// evictTunnel 是空闲回收回调：只删除仍是同一个 entry 的缓存项，
// 避免误删同 key 下并发新建的隧道，然后关闭监听器（以及匿名 tunnel 持有的 client）。
func (m *Manager) evictTunnel(key string, entry *sshTunnel) {
	m.mu.Lock()
	if m.tunnels[key] == entry {
		delete(m.tunnels, key)
	}
	m.mu.Unlock()
	entry.close()
}

// Invalidate 丢弃指定连接的缓存客户端：地址/账号/密码被修改后，
// 不能继续复用旧连接，否则配置已改正却一直连不上。
func (m *Manager) Invalidate(id string) {
	if id == "" {
		return
	}
	m.mu.Lock()
	client, ok := m.clients[id]
	if ok {
		delete(m.clients, id)
	}
	tunnels := m.detachTunnelsLocked(id)
	m.mu.Unlock()
	idle.Drop(idleKey(id))
	for _, t := range tunnels {
		idle.Drop(tunnelIdleKey(t.key))
		t.close()
	}
	if client != nil {
		_ = client.Close()
	}
}

// Close 关闭所有连接。
func (m *Manager) Close() {
	m.mu.Lock()
	clients := m.clients
	m.clients = map[string]*ssh.Client{}
	tunnels := m.tunnels
	m.tunnels = map[string]*sshTunnel{}
	m.mu.Unlock()
	for key, t := range tunnels {
		idle.Drop(tunnelIdleKey(key))
		t.close()
	}
	for id, c := range clients {
		idle.Drop(idleKey(id))
		_ = c.Close()
	}
}
