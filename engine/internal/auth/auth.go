// Package auth 提供多用户登录、token 会话与审计日志。
// 用户与审计日志持久化到 store（SQLite），登录 token 为会话级（内存）。
package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"omni-console/engine/internal/store"
)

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

// ensureAdmin 在用户表为空时写入默认 admin/admin123。
func (s *Service) ensureAdmin() {
	users, err := s.store.ListUsers()
	if err == nil && len(users) == 0 {
		hash, _ := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.DefaultCost)
		_ = s.store.SaveUser(&store.UserRecord{
			ID:           newID(),
			Username:     "admin",
			PasswordHash: string(hash),
			Role:         "admin",
			CreatedAt:    time.Now().Unix(),
		})
	}
}

var errInvalidLogin = errors.New("用户名或密码错误")

// Login 校验用户名密码，返回 token。
func (s *Service) Login(username, password string) (string, error) {
	rec, err := s.store.GetUser(username)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(rec.PasswordHash), []byte(password)) != nil {
		_ = s.store.AppendAudit(&store.AuditRecord{Time: time.Now().Unix(), User: username, Action: "login_failed", Detail: username})
		return "", errInvalidLogin
	}
	token := newID()
	s.mu.Lock()
	s.tokens[token] = username
	s.mu.Unlock()
	_ = s.store.AppendAudit(&store.AuditRecord{Time: time.Now().Unix(), User: username, Action: "login", Detail: username})
	return token, nil
}

// Validate 校验 token，返回用户名。
func (s *Service) Validate(token string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.tokens[token]
	return u, ok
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

// DeleteUser 删除用户（admin 不可删除）。
func (s *Service) DeleteUser(username string) error {
	if username == "admin" {
		return errors.New("默认 admin 不可删除")
	}
	return s.store.DeleteUser(username)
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
