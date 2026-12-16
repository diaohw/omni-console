// Package auth 提供多用户登录、token 会话与审计日志。
// 用户、会话与审计日志都持久化到 store：引擎/容器重启后登录态不丢。
package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"omni-console/engine/internal/store"
)

// 首次初始化内置管理员的默认账号。
//
// 这两个是 var 而不是 const：Docker 构建时用
//   go build -ldflags "-X omni-console/engine/internal/auth.DefaultAdminPassword=xxx"
// 可以把默认密码烤进镜像（--build-arg），运行时再用环境变量覆盖（优先级更高）。
var (
	DefaultAdminUser     = "admin"
	DefaultAdminPassword = "admin123"
)

// DefaultCredential 返回首次初始化管理员时使用的账号密码。
// 优先级：环境变量 OMNI_ADMIN_USER / OMNI_ADMIN_PASSWORD > 编译期默认值。
func DefaultCredential() (string, string) {
	user := strings.TrimSpace(os.Getenv("OMNI_ADMIN_USER"))
	if user == "" {
		user = DefaultAdminUser
	}
	pass := os.Getenv("OMNI_ADMIN_PASSWORD")
	if pass == "" {
		pass = DefaultAdminPassword
	}
	return user, pass
}

// User 用户信息。
type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"` // admin / user
	CreatedAt    int64  `json:"createdAt"`
}

// AuditEntry 审计日志条目。
type AuditEntry struct {
	Time   int64  `json:"time"`
	User   string `json:"user"`
	Action string `json:"action"`
	Detail string `json:"detail"`
}

// sessionEntry 内存里的会话缓存（库中有权威副本）。
type sessionEntry struct {
	username  string
	expiresAt int64 // unix 秒
}

// Service 鉴权服务。
type Service struct {
	mu     sync.RWMutex
	store  store.Store
	tokens map[string]sessionEntry
	ttl    time.Duration
}

// DefaultSessionTTL 会话默认有效期（30 天）。
const DefaultSessionTTL = 720 * time.Hour

// sessionTTL 会话有效期：环境变量 OMNI_SESSION_TTL_HOURS（小时）> 默认 30 天。
func sessionTTL() time.Duration {
	raw := strings.TrimSpace(os.Getenv("OMNI_SESSION_TTL_HOURS"))
	if raw != "" {
		if h, err := strconv.Atoi(raw); err == nil && h > 0 {
			return time.Duration(h) * time.Hour
		}
	}
	return DefaultSessionTTL
}

// NewService 构造鉴权服务；若用户表为空则写入默认 admin 用户。
func NewService(st store.Store) *Service {
	s := &Service{
		store:  st,
		tokens: map[string]sessionEntry{},
		ttl:    sessionTTL(),
	}
	s.ensureAdmin()
	// 启动时清掉过期会话，避免表无限增长
	_ = st.PurgeExpiredSessions(time.Now().Unix())
	return s
}

// ensureAdmin 在用户表为空时写入内置管理员（账号密码见 DefaultCredential）。
// 只在「一个用户都没有」时执行，重启不会覆盖已改过的密码。
func (s *Service) ensureAdmin() {
	users, err := s.store.ListUsers()
	if err != nil || len(users) > 0 {
		return
	}
	user, pass := DefaultCredential()
	hash, _ := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	_ = s.store.SaveUser(&store.UserRecord{
		ID:           newID(),
		Username:     user,
		PasswordHash: string(hash),
		Role:         "admin",
		CreatedAt:    time.Now().Unix(),
	})
}

var errInvalidLogin = errors.New("用户名或密码错误")

// Login 校验用户名密码，返回 token 与用户信息。
func (s *Service) Login(username, password string) (string, *User, error) {
	rec, err := s.store.GetUser(username)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(rec.PasswordHash), []byte(password)) != nil {
		_ = s.store.AppendAudit(&store.AuditRecord{Time: time.Now().Unix(), User: username, Action: "login_failed", Detail: username})
		return "", nil, errInvalidLogin
	}
	token := newID()
	now := time.Now()
	expires := now.Add(s.ttl).Unix()
	s.mu.Lock()
	s.tokens[token] = sessionEntry{username: username, expiresAt: expires}
	s.mu.Unlock()
	// 落库：重启后还能用同一个 token 继续访问
	_ = s.store.SaveSession(&store.SessionRecord{
		Token:     token,
		Username:  username,
		CreatedAt: now.Unix(),
		ExpiresAt: expires,
		LastSeen:  now.Unix(),
	})
	_ = s.store.AppendAudit(&store.AuditRecord{Time: now.Unix(), User: username, Action: "login", Detail: username})
	return token, &User{
		ID:        rec.ID,
		Username:  rec.Username,
		Role:      rec.Role,
		CreatedAt: rec.CreatedAt,
	}, nil
}

// Validate 校验 token，返回用户名。
// 内存命中走缓存；未命中（进程刚重启、或多实例共享库）回落到库，命中后回填缓存。
func (s *Service) Validate(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	now := time.Now().Unix()
	s.mu.RLock()
	e, cached := s.tokens[token]
	s.mu.RUnlock()
	if cached {
		if e.expiresAt <= now {
			s.forget(token)
			return "", false
		}
		s.maybeRenew(token, e.username, e.expiresAt, now)
		return e.username, true
	}

	rec, err := s.store.GetSession(token)
	if err != nil || rec == nil {
		return "", false
	}
	if rec.ExpiresAt <= now {
		_ = s.store.DeleteSession(token)
		return "", false
	}
	// 账号可能已被删除，会话随之作废
	if _, err := s.store.GetUser(rec.Username); err != nil {
		_ = s.store.DeleteSession(token)
		return "", false
	}
	s.mu.Lock()
	s.tokens[token] = sessionEntry{username: rec.Username, expiresAt: rec.ExpiresAt}
	s.mu.Unlock()
	s.maybeRenew(token, rec.Username, rec.ExpiresAt, now)
	return rec.Username, true
}

// maybeRenew 滑动续期：剩余不足一半有效期时续到 now+ttl。
// 这样常登录的用户不会因为 30 天到期被踢，长期不用的会话会自然过期。
func (s *Service) maybeRenew(token, username string, expiresAt, now int64) {
	half := int64(s.ttl.Seconds()) / 2
	if expiresAt-now > half {
		return
	}
	expires := now + int64(s.ttl.Seconds())
	s.mu.Lock()
	s.tokens[token] = sessionEntry{username: username, expiresAt: expires}
	s.mu.Unlock()
	// 同步写库：续期很稀疏（每半个 TTL 一次），同步更可靠
	_ = s.store.TouchSession(token, now, expires)
}

// forget 清掉一个会话（缓存 + 库）。
// 同步删库：退出登录后立刻重启/被杀进程，也不能留下仍然可用的 token。
func (s *Service) forget(token string) {
	s.mu.Lock()
	delete(s.tokens, token)
	s.mu.Unlock()
	_ = s.store.DeleteSession(token)
}

// dropSessions 让某账号的全部会话立即失效（改密码、删账号时踢下线）。
func (s *Service) dropSessions(username string) {
	s.mu.Lock()
	for tok, e := range s.tokens {
		if e.username == username {
			delete(s.tokens, tok)
		}
	}
	s.mu.Unlock()
	_ = s.store.DeleteUserSessions(username)
}

// CurrentUser 由 token 反查用户（含角色），供接口鉴权使用。
func (s *Service) CurrentUser(token string) (*User, bool) {
	name, ok := s.Validate(token)
	if !ok {
		return nil, false
	}
	rec, err := s.store.GetUser(name)
	if err != nil {
		return nil, false
	}
	return &User{ID: rec.ID, Username: rec.Username, Role: rec.Role, CreatedAt: rec.CreatedAt}, true
}

// Logout 注销 token。
func (s *Service) Logout(token string) {
	s.forget(token)
}

// ListUsers 返回用户列表。
func (s *Service) ListUsers() []*User {
	recs, err := s.store.ListUsers()
	if err != nil {
		return nil
	}
	out := make([]*User, 0, len(recs))
	for _, r := range recs {
		out = append(out, &User{
			ID:           r.ID,
			Username:     r.Username,
			PasswordHash: r.PasswordHash,
			Role:         r.Role,
			CreatedAt:    r.CreatedAt,
		})
	}
	return out
}

// CreateUser 创建用户。
func (s *Service) CreateUser(username, password, role string) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("用户名不能为空")
	}
	if strings.ContainsAny(username, " \t\r\n/") {
		return errors.New("用户名不能包含空格或斜杠")
	}
	if len(password) < 6 {
		return errors.New("密码至少 6 位")
	}
	if _, err := s.store.GetUser(username); err == nil {
		return errors.New("用户已存在")
	}
	if role != "admin" && role != "user" {
		role = "user"
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.store.SaveUser(&store.UserRecord{
		ID:           newID(),
		Username:     username,
		PasswordHash: string(hash),
		Role:         role,
		CreatedAt:    time.Now().Unix(),
	})
}

// DeleteUser 删除用户：不能删自己，也要始终保留至少一个管理员。
func (s *Service) DeleteUser(username, operator string) error {
	if username == operator {
		return errors.New("不能删除当前登录账号")
	}
	rec, err := s.store.GetUser(username)
	if err != nil {
		return errors.New("用户不存在")
	}
	if rec.Role == "admin" {
		if n, _ := s.adminCount(); n <= 1 {
			return errors.New("至少要保留一个管理员")
		}
	}
	if err := s.store.DeleteUser(username); err != nil {
		return err
	}
	// 账号没了，它已签发的会话也要立刻失效（否则 token 还能用到过期）
	s.dropSessions(username)
	return nil
}

// SetRole 调整角色：始终保留至少一个管理员。
func (s *Service) SetRole(username, role string) error {
	if role != "admin" && role != "user" {
		return errors.New("角色只能是 admin 或 user")
	}
	rec, err := s.store.GetUser(username)
	if err != nil {
		return errors.New("用户不存在")
	}
	if rec.Role == role {
		return nil
	}
	if rec.Role == "admin" {
		if n, _ := s.adminCount(); n <= 1 {
			return errors.New("至少要保留一个管理员")
		}
	}
	rec.Role = role
	return s.store.SaveUser(rec)
}

// SetPassword 直接重设密码（管理员重置他人）。
func (s *Service) SetPassword(username, password string) error {
	if len(password) < 6 {
		return errors.New("密码至少 6 位")
	}
	rec, err := s.store.GetUser(username)
	if err != nil {
		return errors.New("用户不存在")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	rec.PasswordHash = string(hash)
	if err := s.store.SaveUser(rec); err != nil {
		return err
	}
	// 密码变了，旧会话全部作废（含管理员重置他人密码、自己改密码）
	s.dropSessions(username)
	return nil
}

// ChangePassword 修改自己的密码，需要校验旧密码。
func (s *Service) ChangePassword(username, oldPassword, newPassword string) error {
	rec, err := s.store.GetUser(username)
	if err != nil {
		return errors.New("用户不存在")
	}
	if bcrypt.CompareHashAndPassword([]byte(rec.PasswordHash), []byte(oldPassword)) != nil {
		return errors.New("原密码不正确")
	}
	return s.SetPassword(username, newPassword)
}

// adminCount 统计管理员数量。
func (s *Service) adminCount() (int, error) {
	users, err := s.store.ListUsers()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, u := range users {
		if u.Role == "admin" {
			n++
		}
	}
	return n, nil
}

// Audit 记录审计日志。
func (s *Service) Audit(user, action, detail string) {
	_ = s.store.AppendAudit(&store.AuditRecord{Time: time.Now().Unix(), User: user, Action: action, Detail: detail})
}

// ListAudits 返回审计日志（最近 500 条）。
func (s *Service) ListAudits() []AuditEntry {
	recs, err := s.store.ListAudits()
	if err != nil {
		return nil
	}
	out := make([]AuditEntry, 0, len(recs))
	for _, r := range recs {
		out = append(out, AuditEntry{Time: r.Time, User: r.User, Action: r.Action, Detail: r.Detail})
	}
	return out
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
