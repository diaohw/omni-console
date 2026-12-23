// Package influxdb 封装 InfluxDB 2.x 的 HTTP API：健康检查、org/bucket 管理、
// measurement/schema 浏览、Flux 查询、line protocol 写入与按时间范围删除。
//
// 只使用标准库 net/http，不引入官方客户端；连接配置复用 conn.ConnConfig：
// API Token 放在 Password（落库加密），组织名放在 Extra["org"]。
package influxdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/idle"
	"omni-console/engine/internal/tlsutil"
)

const (
	influxDefaultPort    = 8086
	influxPageLimit      = 100
	influxMaxPages       = 100
	influxDefaultTimeout = 30 * time.Second
	influxQueryTimeout   = 60 * time.Second

	// influxMaxResponseBytes 是单次读取上游响应体的硬上限（16 MiB），
	// 防止异常或恶意的 InfluxDB 用超大响应体耗尽内存。
	influxMaxResponseBytes = 16 << 20
	// influxMaxQueryRows 是单次 Flux 查询结果允许的最大行数。
	influxMaxQueryRows = 100000
)

// ErrOrganizationRequired 表示连接配置里的 Extra["org"] 为空。
var ErrOrganizationRequired = errors.New("influxdb: organization is required")

// ValidationError 表示调用参数不合法；HTTP 层据 errors.As 映射为 400。
type ValidationError struct {
	Msg string
}

func (e *ValidationError) Error() string {
	if strings.HasPrefix(e.Msg, "influxdb: ") {
		return e.Msg
	}
	return "influxdb: " + e.Msg
}

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

// UpstreamError 表示 InfluxDB 返回了非 2xx 的 HTTP 响应。Status 是上游状态码，
// Error() 保持既有的 "influxdb: <operation>: <reason>" 文本。
// HTTP 层用它区分参数错误与上游状态；上游 401 不能原样返给前端，避免被误判为 Omni 登录失效。
type UpstreamError struct {
	Status  int
	Message string
}

func (e *UpstreamError) Error() string { return e.Message }

// HealthCheck 是 /health 响应 checks 数组中的一项。
type HealthCheck struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// Health 对应 InfluxDB GET /health 的主要字段。
type Health struct {
	Name    string        `json:"name"`
	Message string        `json:"message"`
	Status  string        `json:"status"`
	Checks  []HealthCheck `json:"checks"`
	Version string        `json:"version"`
	Commit  string        `json:"commit"`
}

// Overview 是连接健康信息与该 org bucket 统计的聚合。
type Overview struct {
	Name            string `json:"name"`
	Version         string `json:"version"`
	Commit          string `json:"commit"`
	Status          string `json:"status"`
	Message         string `json:"message"`
	Org             string `json:"org"`
	BucketCount     int    `json:"bucketCount"`
	UserBuckets     int    `json:"userBuckets"`
	SystemBuckets   int    `json:"systemBuckets"`
	FiniteRetention int    `json:"finiteRetention"`
}

// BucketStat 是 bucket 列表项（retentionSeconds=0 表示永久保留）。
type BucketStat struct {
	ID               string `json:"id"`
	OrgID            string `json:"orgId"`
	Type             string `json:"type"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	RetentionSeconds int64  `json:"retentionSeconds"`
	CreatedAt        string `json:"createdAt"`
}

// CreateBucketRequest 是 POST /api/influxdb/{id}/buckets 的请求体。
type CreateBucketRequest struct {
	Name             string `json:"name"`
	RetentionSeconds int64  `json:"retentionSeconds"`
	Description      string `json:"description,omitempty"`
}

// Schema 是一个 measurement 的字段与标签键列表。
type Schema struct {
	Measurement string   `json:"measurement"`
	Fields      []string `json:"fields"`
	Tags        []string `json:"tags"`
}

// WriteRequest 是 POST /api/influxdb/{id}/write 的请求体（Data 为原始 line protocol）。
type WriteRequest struct {
	Bucket    string `json:"bucket"`
	Data      string `json:"data"`
	Precision string `json:"precision,omitempty"`
}

// DeleteRequest 是 POST /api/influxdb/{id}/delete 的请求体。
type DeleteRequest struct {
	Bucket    string `json:"bucket"`
	Start     string `json:"start"`
	Stop      string `json:"stop"`
	Predicate string `json:"predicate,omitempty"`
}

// Manager 缓存并复用每个连接（连接 ID + TLS 指纹）的 HTTP 客户端，
// 行为类比 es.Manager：SSH 隧道由 app 注入的 tunnel 回调建立。
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*client
	tunnel  func(cfg *conn.ConnConfig, target string) (string, error)
}

// NewManager 构造 InfluxDB 管理器。tunnel 为可选 SSH 隧道函数。
func NewManager(tunnel func(cfg *conn.ConnConfig, target string) (string, error)) *Manager {
	return &Manager{clients: make(map[string]*client), tunnel: tunnel}
}

// client 是一次 InfluxDB HTTP 客户端；token 只放在请求头里，不写入 URL、日志或错误。
type client struct {
	baseURL   string
	token     string
	http      *http.Client
	transport *http.Transport
	// maxResponseBytes 是单次响应体上限；<=0 时使用 influxMaxResponseBytes。
	maxResponseBytes int64
}

func (c *client) closeIdle() {
	if c != nil && c.transport != nil {
		c.transport.CloseIdleConnections()
	}
}

func idleKey(key string) string { return "influxdb:" + key }

func cacheKeyOf(cfg *conn.ConnConfig) string {
	return cfg.ID + "#" + tlsutil.Fingerprint(cfg)
}

// getClient 取缓存客户端；没有则按当前配置重建。cfg.ID 为空时永不缓存。
func (m *Manager) getClient(cfg *conn.ConnConfig) (*client, error) {
	key := cacheKeyOf(cfg)
	if cfg.ID != "" {
		m.mu.RLock()
		c := m.clients[key]
		m.mu.RUnlock()
		if c != nil {
			idle.Touch(idleKey(key))
			m.touchTunnel(cfg)
			return c, nil
		}
	}
	c, err := buildClient(cfg, m.tunnel)
	if err != nil {
		return nil, err
	}
	if cfg.ID == "" {
		return c, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.clients == nil {
		m.clients = make(map[string]*client)
	}
	if existed := m.clients[key]; existed != nil {
		// 并发重建时丢掉本次多出来的客户端，避免泄漏空闲连接。
		c.closeIdle()
		idle.Touch(idleKey(key))
		m.touchTunnel(cfg)
		return existed, nil
	}
	m.clients[key] = c
	idle.Track(idleKey(key), func() error {
		m.evict(key)
		return nil
	})
	return c, nil
}

// touchTunnel 在客户端缓存命中时刷新 SSH 隧道的空闲时间。
func (m *Manager) touchTunnel(cfg *conn.ConnConfig) {
	if cfg.SSHHost != "" && m.tunnel != nil {
		_, _ = m.tunnel(cfg, influxTunnelTarget(cfg))
	}
}

// evict 移除缓存客户端并关闭其空闲连接（idle 回收与失效共用）。
// 删除缓存、Drop 空闲登记必须在同一临界区，避免误删刚注册的新客户端。
func (m *Manager) evict(key string) {
	m.mu.Lock()
	c := m.clients[key]
	delete(m.clients, key)
	idle.Drop(idleKey(key))
	m.mu.Unlock()
	if c != nil {
		c.closeIdle()
	}
}

// Invalidate 丢弃某连接的所有缓存客户端（保存/删除连接后由 conn.Service.OnChange 调用）。
func (m *Manager) Invalidate(connID string) {
	if connID == "" {
		return
	}
	m.mu.Lock()
	var removed []*client
	for k, c := range m.clients {
		if k == connID || strings.HasPrefix(k, connID+"#") {
			delete(m.clients, k)
			idle.Drop(idleKey(k))
			removed = append(removed, c)
		}
	}
	m.mu.Unlock()
	for _, c := range removed {
		c.closeIdle()
	}
}

// Close 关闭所有缓存客户端与空闲连接；可重复调用。
func (m *Manager) Close() {
	m.mu.Lock()
	clients := m.clients
	m.clients = make(map[string]*client)
	for k := range clients {
		idle.Drop(idleKey(k))
	}
	m.mu.Unlock()
	for _, c := range clients {
		c.closeIdle()
	}
}

// normalizeToken 去掉粘贴 API Token 时可能带入的首尾空白，并拒绝仍含控制字符的 Token：
// 换行等字符不能安全写入 Authorization 头，提前返回明确的 ValidationError。
func normalizeToken(raw string) (string, error) {
	token := strings.TrimSpace(raw)
	for _, r := range token {
		if r < 0x20 || r == 0x7f {
			return "", invalid("API token contains control characters")
		}
	}
	return token, nil
}

// influxTunnelHostPort 规范化连接主机与端口：去掉 IPv6 方括号，port<=0 时补默认 8086。
func influxTunnelHostPort(cfg *conn.ConnConfig) (string, int) {
	host := strings.TrimSpace(cfg.Host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	port := cfg.Port
	if port <= 0 {
		port = influxDefaultPort
	}
	return host, port
}

func influxTunnelTarget(cfg *conn.ConnConfig) string {
	host, port := influxTunnelHostPort(cfg)
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// buildClient 按与 ES 相同的策略组装地址：cfg.Host/Port（port<=0 默认 8086）、
// SSHHost 存在且注入了 tunnel 时用本地转发地址、TLS 用 tlsutil.Config(cfg, cfg.Host)。
func buildClient(cfg *conn.ConnConfig, tunnel func(cfg *conn.ConnConfig, target string) (string, error)) (*client, error) {
	token, err := normalizeToken(cfg.Password)
	if err != nil {
		return nil, err
	}
	host, port := influxTunnelHostPort(cfg)
	if cfg.SSHHost != "" && tunnel != nil {
		// 不能直接用 cfg.Address()：port<=0 时它只有 host，且 IPv6 没有方括号。
		// 统一补默认端口后用 net.JoinHostPort 规范化。
		target := influxTunnelTarget(cfg)
		local, err := tunnel(cfg, target)
		if err != nil {
			return nil, fmt.Errorf("influxdb: ssh tunnel failed: %w", err)
		}
		h, p, err := net.SplitHostPort(local)
		if err != nil {
			return nil, fmt.Errorf("influxdb: invalid ssh tunnel address %q: %w", local, err)
		}
		n, err := strconv.Atoi(p)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("influxdb: invalid ssh tunnel address %q", local)
		}
		host, port = h, n
	}
	tlsCfg, enabled, err := tlsutil.Config(cfg, host)
	if err != nil {
		return nil, fmt.Errorf("influxdb: %w", err)
	}
	scheme := "http"
	if enabled {
		scheme = "https"
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = 100
	transport.MaxIdleConnsPerHost = 16
	transport.IdleConnTimeout = 90 * time.Second
	if enabled {
		transport.TLSClientConfig = tlsCfg
	}
	return &client{
		baseURL:   scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port)),
		token:     token,
		http:      &http.Client{Transport: transport},
		transport: transport,
	}, nil
}

// apiResponse 是已读完响应体的最小响应对象。
type apiResponse struct {
	status int
	body   []byte
}

// do 发一次带 Token 的请求并读完响应体；timeout<=0 用默认 30s。
func (c *client) do(ctx context.Context, method, path string, query url.Values, body []byte, contentType, accept string, timeout time.Duration) (*apiResponse, error) {
	if timeout <= 0 {
		timeout = influxDefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Token "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	limit := c.maxResponseBytes
	if limit <= 0 {
		limit = influxMaxResponseBytes
	}
	// 多读 1 字节用于判断是否超过上限，避免把超大响应体一次性读入内存。
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response body too large (limit %d bytes)", limit)
	}
	return &apiResponse{status: resp.StatusCode, body: data}, nil
}

// failureReason 从 Influx 的错误响应里取可读原因（支持 {code,message}、{error} 与纯文本），
// 不包含任何请求头（尤其 Authorization）内容。
func failureReason(status int, body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed != "" {
		var payload struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if json.Unmarshal(body, &payload) == nil {
			if m := strings.TrimSpace(payload.Message); m != "" {
				return truncateReason(m)
			}
			if e := strings.TrimSpace(payload.Error); e != "" {
				return truncateReason(e)
			}
			if c := strings.TrimSpace(payload.Code); c != "" {
				return truncateReason(c)
			}
		}
		return truncateReason(trimmed)
	}
	if text := http.StatusText(status); text != "" {
		return fmt.Sprintf("HTTP %d %s", status, text)
	}
	return fmt.Sprintf("HTTP %d", status)
}

// upstreamFailure 构造带状态码的上游 HTTP 错误，Error() 文本与既有格式一致。
func upstreamFailure(status int, operation string, body []byte) error {
	return &UpstreamError{
		Status:  status,
		Message: "influxdb: " + operation + ": " + failureReason(status, body),
	}
}

func truncateReason(s string) string {
	const maxRunes = 1024
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func orgOf(cfg *conn.ConnConfig) string {
	if cfg == nil || cfg.Extra == nil {
		return ""
	}
	return strings.TrimSpace(cfg.Extra["org"])
}

// Health 返回 InfluxDB /health 的主要字段。503 但响应体仍是合法 health JSON 时照常返回
// 数据（status 可能为 fail），由前端按 status 展示；网络/解析失败才返回 error。
func (m *Manager) Health(ctx context.Context, cfg *conn.ConnConfig) (*Health, error) {
	c, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	return c.health(ctx)
}

func (c *client) health(ctx context.Context) (*Health, error) {
	resp, err := c.do(ctx, http.MethodGet, "/health", nil, nil, "", "application/json", influxDefaultTimeout)
	if err != nil {
		return nil, fmt.Errorf("influxdb: health check failed: %w", err)
	}
	switch resp.status {
	case http.StatusOK, http.StatusServiceUnavailable:
		var h Health
		if err := json.Unmarshal(resp.body, &h); err != nil {
			if resp.status == http.StatusServiceUnavailable {
				return nil, &UpstreamError{
					Status: resp.status,
					Message: fmt.Sprintf("influxdb: health check failed: invalid JSON response (HTTP %d): %v",
						resp.status, err),
				}
			}
			return nil, fmt.Errorf("influxdb: health check failed: invalid JSON response (HTTP %d): %v", resp.status, err)
		}
		if resp.status == http.StatusServiceUnavailable && strings.TrimSpace(h.Status) == "" {
			return nil, upstreamFailure(resp.status, "health check failed", resp.body)
		}
		if h.Checks == nil {
			h.Checks = []HealthCheck{}
		}
		return &h, nil
	default:
		return nil, upstreamFailure(resp.status, "health check failed", resp.body)
	}
}

type influxOrg struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type influxOrgsResponse struct {
	Orgs []influxOrg `json:"orgs"`
}

// resolveOrg 按名称或 ID 分页查找 org ID：精确 ID > 精确名称 > 大小写不敏感名称。
// 分页参数 limit=100&offset=N，最多查 100 页，避免服务端忽略 offset 导致死循环。
func (c *client) resolveOrg(ctx context.Context, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", ErrOrganizationRequired
	}
	var exactNameID, foldedID string
	complete := false
	offset := 0
	for page := 0; page < influxMaxPages; page++ {
		q := url.Values{}
		q.Set("limit", strconv.Itoa(influxPageLimit))
		q.Set("offset", strconv.Itoa(offset))
		resp, err := c.do(ctx, http.MethodGet, "/api/v2/orgs", q, nil, "", "application/json", influxDefaultTimeout)
		if err != nil {
			return "", fmt.Errorf("influxdb: list organizations failed: %w", err)
		}
		if resp.status < 200 || resp.status >= 300 {
			return "", upstreamFailure(resp.status, "list organizations failed", resp.body)
		}
		var payload influxOrgsResponse
		if err := json.Unmarshal(resp.body, &payload); err != nil {
			return "", fmt.Errorf("influxdb: list organizations failed: invalid JSON response: %w", err)
		}
		for _, o := range payload.Orgs {
			// 精确 ID 优先级最高，可在后续页出现，因此找到也不能提前返回。
			// 精确名称同样可能被更后面页的 ID 命中压过，先记录继续翻页。
			if o.ID == ref {
				return o.ID, nil
			}
			if exactNameID == "" && o.Name == ref {
				exactNameID = o.ID
			}
			if foldedID == "" && strings.EqualFold(o.Name, ref) {
				foldedID = o.ID
			}
		}
		if len(payload.Orgs) < influxPageLimit {
			complete = true
			break
		}
		offset += len(payload.Orgs)
	}
	if !complete {
		return "", fmt.Errorf("influxdb: list organizations exceeded %d pages", influxMaxPages)
	}
	if exactNameID != "" {
		return exactNameID, nil
	}
	if foldedID != "" {
		return foldedID, nil
	}
	return "", fmt.Errorf("influxdb: organization %q not found", ref)
}

type influxRetentionRule struct {
	Type         string `json:"type"`
	EverySeconds int64  `json:"everySeconds"`
}

type influxBucket struct {
	ID             string                `json:"id"`
	OrgID          string                `json:"orgID"`
	Type           string                `json:"type"`
	Name           string                `json:"name"`
	Description    string                `json:"description"`
	RetentionRules []influxRetentionRule `json:"retentionRules"`
	CreatedAt      string                `json:"createdAt"`
}

type influxBucketsResponse struct {
	Buckets []influxBucket `json:"buckets"`
}

func (c *client) bucketsPage(ctx context.Context, orgID string, limit, offset int) ([]influxBucket, error) {
	q := url.Values{}
	q.Set("orgID", orgID)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("offset", strconv.Itoa(offset))
	resp, err := c.do(ctx, http.MethodGet, "/api/v2/buckets", q, nil, "", "application/json", influxDefaultTimeout)
	if err != nil {
		return nil, fmt.Errorf("influxdb: list buckets failed: %w", err)
	}
	if resp.status < 200 || resp.status >= 300 {
		return nil, upstreamFailure(resp.status, "list buckets failed", resp.body)
	}
	var payload influxBucketsResponse
	if err := json.Unmarshal(resp.body, &payload); err != nil {
		return nil, fmt.Errorf("influxdb: list buckets failed: invalid JSON response: %w", err)
	}
	return payload.Buckets, nil
}

// listBuckets 按 offset 翻页拉取指定 org 的全部 bucket，最多 100 页。
func (c *client) listBuckets(ctx context.Context, orgID string) ([]influxBucket, error) {
	all := make([]influxBucket, 0, 8)
	offset := 0
	for page := 0; page < influxMaxPages; page++ {
		batch, err := c.bucketsPage(ctx, orgID, influxPageLimit, offset)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < influxPageLimit {
			return all, nil
		}
		offset += len(batch)
	}
	return nil, fmt.Errorf("influxdb: list buckets exceeded %d pages", influxMaxPages)
}

// retentionSecondsOf 取 retentionRules 里 type=="expire" 的最大 everySeconds；
// 没有 expire 规则或值为 0 表示永久保留（返回 0）。
func retentionSecondsOf(rules []influxRetentionRule) int64 {
	var max int64
	for _, r := range rules {
		if strings.EqualFold(strings.TrimSpace(r.Type), "expire") && r.EverySeconds > max {
			max = r.EverySeconds
		}
	}
	return max
}

// Buckets 返回配置 org 的 bucket 列表（只保留 OrgID 与 org 匹配的条目），按 name 排序。
// 空结果永远是空切片 []（非 nil）。
func (m *Manager) Buckets(ctx context.Context, cfg *conn.ConnConfig) ([]BucketStat, error) {
	c, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	orgID, err := c.resolveOrg(ctx, orgOf(cfg))
	if err != nil {
		return nil, err
	}
	raw, err := c.listBuckets(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]BucketStat, 0, len(raw))
	for _, b := range raw {
		if b.OrgID != "" && b.OrgID != orgID {
			continue
		}
		out = append(out, BucketStat{
			ID:               b.ID,
			OrgID:            b.OrgID,
			Type:             b.Type,
			Name:             b.Name,
			Description:      b.Description,
			RetentionSeconds: retentionSecondsOf(b.RetentionRules),
			CreatedAt:        b.CreatedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Overview 聚合 /health 与 org 内 bucket 统计。user/system 按 type 大小写容错计数；
// finiteRetention 只统计 user bucket 中 retentionSeconds>0 的数量（系统 bucket 不计入）。
func (m *Manager) Overview(ctx context.Context, cfg *conn.ConnConfig) (*Overview, error) {
	org := orgOf(cfg)
	if org == "" {
		return nil, ErrOrganizationRequired
	}
	h, err := m.Health(ctx, cfg)
	if err != nil {
		return nil, err
	}
	buckets, err := m.Buckets(ctx, cfg)
	if err != nil {
		return nil, err
	}
	ov := &Overview{
		Name:        h.Name,
		Version:     h.Version,
		Commit:      h.Commit,
		Status:      h.Status,
		Message:     h.Message,
		Org:         org,
		BucketCount: len(buckets),
	}
	for _, b := range buckets {
		switch {
		case strings.EqualFold(strings.TrimSpace(b.Type), "system"):
			ov.SystemBuckets++
		case strings.EqualFold(strings.TrimSpace(b.Type), "user"):
			ov.UserBuckets++
			if b.RetentionSeconds > 0 {
				ov.FiniteRetention++
			}
		}
	}
	return ov, nil
}

// CreateBucket 在配置 org 下新建 bucket；retentionSeconds=0 时不发送 retentionRules（永久保留）。
func (m *Manager) CreateBucket(ctx context.Context, cfg *conn.ConnConfig, req CreateBucketRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return invalid("bucket name is required")
	}
	if req.RetentionSeconds < 0 {
		return invalid("retentionSeconds must be >= 0")
	}
	c, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	orgID, err := c.resolveOrg(ctx, orgOf(cfg))
	if err != nil {
		return err
	}
	body := struct {
		OrgID          string                `json:"orgID"`
		Name           string                `json:"name"`
		Description    string                `json:"description,omitempty"`
		RetentionRules []influxRetentionRule `json:"retentionRules,omitempty"`
	}{
		OrgID:       orgID,
		Name:        name,
		Description: req.Description,
	}
	if req.RetentionSeconds > 0 {
		body.RetentionRules = []influxRetentionRule{{Type: "expire", EverySeconds: req.RetentionSeconds}}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("influxdb: create bucket failed: %w", err)
	}
	resp, err := c.do(ctx, http.MethodPost, "/api/v2/buckets", nil, payload, "application/json", "application/json", influxDefaultTimeout)
	if err != nil {
		return fmt.Errorf("influxdb: create bucket failed: %w", err)
	}
	if resp.status < 200 || resp.status >= 300 {
		return upstreamFailure(resp.status, "create bucket failed", resp.body)
	}
	return nil
}

// Measurements 用 schema.measurements 列出 bucket 中的 measurement，去重排序。
// 加 start: -100y，避免默认时间范围（近 30 天）漏掉历史 measurement。
func (m *Manager) Measurements(ctx context.Context, cfg *conn.ConnConfig, bucket string) ([]string, error) {
	bucket = strings.TrimSpace(bucket)
	if bucket == "" {
		return nil, invalid("bucket is required")
	}
	flux := fmt.Sprintf("import \"influxdata/influxdb/schema\"\n\nschema.measurements(bucket: %s, start: -100y)", strconv.Quote(bucket))
	res, err := m.Query(ctx, cfg, flux)
	if err != nil {
		return nil, err
	}
	return stringColumnValues(res, "_value", false), nil
}

// schemaKeys 执行一个 schema.* 列键查询并返回去重排序后的键；过滤 "_" 开头的内部列。
func (m *Manager) schemaKeys(ctx context.Context, cfg *conn.ConnConfig, flux string) ([]string, error) {
	res, err := m.Query(ctx, cfg, flux)
	if err != nil {
		return nil, err
	}
	return stringColumnValues(res, "_value", true), nil
}

// Schema 返回一个 measurement 的 fields 与 tags（各自去重排序、过滤内部 "_" 列，空数组非 nil）。
func (m *Manager) Schema(ctx context.Context, cfg *conn.ConnConfig, bucket, measurement string) (*Schema, error) {
	bucket = strings.TrimSpace(bucket)
	measurement = strings.TrimSpace(measurement)
	if bucket == "" {
		return nil, invalid("bucket is required")
	}
	if measurement == "" {
		return nil, invalid("measurement is required")
	}
	prefix := "import \"influxdata/influxdb/schema\"\n\n"
	fieldsFlux := fmt.Sprintf("%sschema.measurementFieldKeys(bucket: %s, measurement: %s, start: -100y)",
		prefix, strconv.Quote(bucket), strconv.Quote(measurement))
	tagsFlux := fmt.Sprintf("%sschema.measurementTagKeys(bucket: %s, measurement: %s, start: -100y)",
		prefix, strconv.Quote(bucket), strconv.Quote(measurement))
	fields, err := m.schemaKeys(ctx, cfg, fieldsFlux)
	if err != nil {
		return nil, err
	}
	tags, err := m.schemaKeys(ctx, cfg, tagsFlux)
	if err != nil {
		return nil, err
	}
	return &Schema{Measurement: measurement, Fields: fields, Tags: tags}, nil
}

// stringColumnValues 从查询结果指定列提取得去重排序后的字符串值。
// skipUnderscore=true 时过滤 Influx 内部列（_start/_stop/_field/_measurement等）。
func stringColumnValues(res *QueryResult, column string, skipUnderscore bool) []string {
	out := make([]string, 0, 8)
	if res == nil {
		return out
	}
	seen := make(map[string]struct{}, len(res.Rows))
	for _, row := range res.Rows {
		v, ok := row[column]
		if !ok || v == nil {
			continue
		}
		var s string
		switch tv := v.(type) {
		case string:
			s = tv
		case []byte:
			s = string(tv)
		default:
			s = fmt.Sprint(tv)
		}
		if s == "" {
			continue
		}
		if skipUnderscore && strings.HasPrefix(s, "_") {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// Query 以 Flux 查询并把 annotated CSV 解析成列并集 + 行对象。
// 错误统一为 "influxdb: query failed: <reason>"（HTTP 响应体/error 表/CSV 解析原因）。
func (m *Manager) Query(ctx context.Context, cfg *conn.ConnConfig, flux string) (*QueryResult, error) {
	started := time.Now()
	if strings.TrimSpace(flux) == "" {
		return nil, invalid("query is required")
	}
	c, err := m.getClient(cfg)
	if err != nil {
		return nil, err
	}
	orgID, err := c.resolveOrg(ctx, orgOf(cfg))
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(struct {
		Query   string `json:"query"`
		Dialect struct {
			Header      bool     `json:"header"`
			Delimiter   string   `json:"delimiter"`
			Annotations []string `json:"annotations"`
		} `json:"dialect"`
	}{
		Query: flux,
		Dialect: struct {
			Header      bool     `json:"header"`
			Delimiter   string   `json:"delimiter"`
			Annotations []string `json:"annotations"`
		}{Header: true, Delimiter: ",", Annotations: []string{"datatype", "group", "default"}},
	})
	if err != nil {
		return nil, fmt.Errorf("influxdb: query failed: %w", err)
	}
	q := url.Values{}
	q.Set("org", orgID)
	resp, err := c.do(ctx, http.MethodPost, "/api/v2/query", q, payload, "application/json", "application/csv", influxQueryTimeout)
	if err != nil {
		return nil, fmt.Errorf("influxdb: query failed: %w", err)
	}
	if resp.status < 200 || resp.status >= 300 {
		return nil, upstreamFailure(resp.status, "query failed", resp.body)
	}
	columns, rows, err := parseAnnotatedCSV(resp.body)
	if err != nil {
		return nil, fmt.Errorf("influxdb: query failed: %v", err)
	}
	return &QueryResult{
		Columns:    columns,
		Rows:       rows,
		RowCount:   len(rows),
		DurationMs: time.Since(started).Milliseconds(),
	}, nil
}

// normalizeLineProtocol 统一换行符并让请求体以恰好一个 "\n" 结尾；
// 不 trim 行内内容（包括内部空行）。Windows 浏览器编辑器给出的 CRLF 若不转换，
// InfluxDB 会把行尾的 '\r' 算进 timestamp 并报 bad timestamp。
func normalizeLineProtocol(data string) string {
	data = strings.ReplaceAll(data, "\r\n", "\n")
	data = strings.ReplaceAll(data, "\r", "\n")
	return strings.TrimRight(data, "\n") + "\n"
}

// normalizePrecision 把空 precision 视为 ns；只允许 ns/us/ms/s。
func normalizePrecision(precision string) (string, error) {
	if precision == "" {
		return "ns", nil
	}
	switch precision {
	case "ns", "us", "ms", "s":
		return precision, nil
	default:
		return "", invalid("invalid precision %q (allowed: ns, us, ms, s)", precision)
	}
}

// Write 写 line protocol 到指定 bucket；默认 precision=ns，错误体拼进 error。
func (m *Manager) Write(ctx context.Context, cfg *conn.ConnConfig, req WriteRequest) error {
	bucket := strings.TrimSpace(req.Bucket)
	if bucket == "" {
		return invalid("bucket is required")
	}
	if strings.TrimSpace(req.Data) == "" {
		return invalid("data is required")
	}
	precision, err := normalizePrecision(req.Precision)
	if err != nil {
		return err
	}
	c, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	orgID, err := c.resolveOrg(ctx, orgOf(cfg))
	if err != nil {
		return err
	}
	q := url.Values{}
	q.Set("org", orgID)
	q.Set("bucket", bucket)
	q.Set("precision", precision)
	payload := []byte(normalizeLineProtocol(req.Data))
	resp, err := c.do(ctx, http.MethodPost, "/api/v2/write", q, payload, "text/plain; charset=utf-8", "application/json", influxDefaultTimeout)
	if err != nil {
		return fmt.Errorf("influxdb: write failed: %w", err)
	}
	if resp.status < 200 || resp.status >= 300 {
		return upstreamFailure(resp.status, "write failed", resp.body)
	}
	return nil
}

// Delete 按时间范围（可带 predicate）删除数据，直接透传 Influx DELETE API 的结果。
func (m *Manager) Delete(ctx context.Context, cfg *conn.ConnConfig, req DeleteRequest) error {
	bucket := strings.TrimSpace(req.Bucket)
	start := strings.TrimSpace(req.Start)
	stop := strings.TrimSpace(req.Stop)
	if bucket == "" {
		return invalid("bucket is required")
	}
	if start == "" {
		return invalid("start is required")
	}
	if stop == "" {
		return invalid("stop is required")
	}
	c, err := m.getClient(cfg)
	if err != nil {
		return err
	}
	orgID, err := c.resolveOrg(ctx, orgOf(cfg))
	if err != nil {
		return err
	}
	body := struct {
		Start     string `json:"start"`
		Stop      string `json:"stop"`
		Predicate string `json:"predicate,omitempty"`
	}{Start: start, Stop: stop, Predicate: strings.TrimSpace(req.Predicate)}
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("influxdb: delete failed: %w", err)
	}
	q := url.Values{}
	q.Set("org", orgID)
	q.Set("bucket", bucket)
	resp, err := c.do(ctx, http.MethodPost, "/api/v2/delete", q, payload, "application/json", "application/json", influxDefaultTimeout)
	if err != nil {
		return fmt.Errorf("influxdb: delete failed: %w", err)
	}
	if resp.status < 200 || resp.status >= 300 {
		return upstreamFailure(resp.status, "delete failed", resp.body)
	}
	return nil
}

// TestConnection 用与工作台一致的参数真实探测 InfluxDB：/health → 组织存在 →
// 读取一个 bucket 校验 token 对目标 org 的权限（/health 本身不需要认证，单测它不够）。
// 它不经过 manager 缓存，避免把测试配置留进缓存。
func TestConnection(ctx context.Context, cfg *conn.ConnConfig, tunnel func(cfg *conn.ConnConfig, target string) (string, error)) error {
	c, err := buildClient(cfg, tunnel)
	if err != nil {
		return err
	}
	defer c.closeIdle()
	org := orgOf(cfg)
	if org == "" {
		return ErrOrganizationRequired
	}
	h, err := c.health(ctx)
	if err != nil {
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(h.Status), "pass") {
		msg := strings.TrimSpace(h.Message)
		if msg == "" {
			msg = fmt.Sprintf("health status %q", h.Status)
		}
		return fmt.Errorf("influxdb: unhealthy: %s", msg)
	}
	orgID, err := c.resolveOrg(ctx, org)
	if err != nil {
		return err
	}
	if _, err := c.bucketsPage(ctx, orgID, 1, 0); err != nil {
		return err
	}
	return nil
}

// TestConnection 同包级 TestConnection，复用 Manager 的 SSH 隧道配置。
func (m *Manager) TestConnection(ctx context.Context, cfg *conn.ConnConfig) error {
	return TestConnection(ctx, cfg, m.tunnel)
}
