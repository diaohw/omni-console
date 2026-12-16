// Package auth 提供多用户登录、token 会话与审计日志。
// 用户与审计日志持久化到 store（SQLite），登录 token 为会话级（内存）。
package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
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

// Service 鉴权服务。
type Service struct {
	mu     sync.RWMutex
	store  store.Store
	tokens map[string]string // token -> username（会话级，内存）
}

// NewService 构造鉴权服务；若用户表为空则写入默认 admin 用户。
func NewService(st store.Store) *Service {
	s := &Service{
		store:  st,
		tokens: map[string]string{},
	}
	s.ensureAdmin()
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
	s.mu.Lock()
	s.tokens[token] = username
	s.mu.Unlock()
	_ = s.store.AppendAudit(&store.AuditRecord{Time: time.Now().Unix(), User: username, Action: "login", Detail: username})
	return token, &User{
		ID:        rec.ID,
		Username:  rec.Username,
		Role:      rec.Role,
		CreatedAt: rec.CreatedAt,
	}, nil
}

// Validate 校验 token，返回用户名。
func (s *Service) Validate(token string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.tokens[token]
	return u, ok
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
	s.mu.Lock()
	delete(s.tokens, token)
	s.mu.Unlock()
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
	return s.store.DeleteUser(username)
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
	return s.store.SaveUser(rec)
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
