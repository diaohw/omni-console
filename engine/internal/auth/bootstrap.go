package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"omni-console/engine/internal/store"
)

// MinBootstrapPasswordLen 是集群模式初始管理员口令的最小字符数。
const MinBootstrapPasswordLen = 12

// AdminBootstrap 描述集群模式首次初始化管理员的结果。
// GeneratedPassword 仅在本次启动安全随机生成口令时非空，调用方只能提示一次。
type AdminBootstrap struct {
	Created           bool
	Username          string
	GeneratedPassword string
}

// legacyWeakPasswords 明确拒绝的历史/常见弱口令（大小写不敏感）。
var legacyWeakPasswords = map[string]bool{
	"admin123":     true,
	"admin":        true,
	"admin888":     true,
	"password":     true,
	"password123":  true,
	"12345678":     true,
	"123456789":    true,
	"1234567890":   true,
	"omni-console": true,
	"changeme":     true,
	"qwerty123":    true,
	"letmein123":   true,
}

// ValidateBootstrapPassword 校验集群首次初始化管理员口令的强度：
//   - 12 个字符以上、72 字节以内（bcrypt 的有效输入上限）；
//   - 大写字母、小写字母、数字、符号四类中至少包含三类；
//   - 不含空白/控制字符，且不是常见弱口令（含旧内置默认值 admin123）。
func ValidateBootstrapPassword(pass string) error {
	if !utf8.ValidString(pass) {
		return errors.New("口令必须是合法的 UTF-8 文本")
	}
	n := utf8.RuneCountInString(pass)
	if n < MinBootstrapPasswordLen {
		return fmt.Errorf("口令至少 %d 个字符", MinBootstrapPasswordLen)
	}
	if len(pass) > 72 {
		return errors.New("口令过长（bcrypt 最多支持 72 字节）")
	}
	upper, lower, digit, symbol := false, false, false, false
	for _, r := range pass {
		switch {
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		case unicode.IsDigit(r):
			digit = true
		case unicode.IsSpace(r) || unicode.IsControl(r):
			return errors.New("口令不能包含空白或控制字符")
		default:
			symbol = true
		}
	}
	classes := 0
	for _, ok := range []bool{upper, lower, digit, symbol} {
		if ok {
			classes++
		}
	}
	if classes < 3 {
		return errors.New("口令需包含大写字母、小写字母、数字、符号中的至少三类")
	}
	if legacyWeakPasswords[strings.ToLower(pass)] || pass == DefaultAdminPassword {
		return errors.New("口令过于常见或为内置默认值，请更换为随机强口令")
	}
	return nil
}

// generateBootstrapPassword 生成安全随机的初始管理员口令（24 字节随机数 → 32 字符 URL-safe base64）。
func generateBootstrapPassword() (string, error) {
	for i := 0; i < 16; i++ {
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			return "", fmt.Errorf("生成随机管理员口令失败: %w", err)
		}
		pass := base64.RawURLEncoding.EncodeToString(b)
		if ValidateBootstrapPassword(pass) == nil {
			return pass, nil
		}
	}
	return "", errors.New("无法生成符合强度要求的随机管理员口令")
}

// NewClusterService 构造集群模式鉴权服务，并仅在用户表为空时初始化首个管理员：
//   - 配置了 OMNI_ADMIN_PASSWORD：必须通过 ValidateBootstrapPassword，否则返回可操作错误，不创建弱口令账号；
//   - 未配置：生成安全随机口令，通过 AdminBootstrap.GeneratedPassword 返回给调用方仅提示一次；
//   - 已存在任何用户：绝不修改/重建用户，未配置或环境变量内容都不影响既有账号。
//
// 与单机兼容的 NewService 不同，这里绝不使用内置默认口令。
func NewClusterService(st store.Store) (*Service, AdminBootstrap, error) {
	s := &Service{
		store:   st,
		tokens:  map[string]sessionEntry{},
		limiter: newLoginLimiter(),
		ttl:     sessionTTL(),
	}
	users, err := st.ListUsers()
	if err != nil {
		return nil, AdminBootstrap{}, fmt.Errorf("读取已有用户失败: %w", err)
	}
	var boot AdminBootstrap
	if len(users) == 0 {
		user := strings.TrimSpace(os.Getenv("OMNI_ADMIN_USER"))
		if user == "" {
			user = DefaultAdminUser
		}
		if strings.ContainsAny(user, " \t\r\n/") {
			return nil, AdminBootstrap{}, errors.New("OMNI_ADMIN_USER 不能包含空格或斜杠")
		}
		pass := os.Getenv("OMNI_ADMIN_PASSWORD")
		generated := false
		if pass == "" {
			pass, err = generateBootstrapPassword()
			if err != nil {
				return nil, AdminBootstrap{}, err
			}
			generated = true
		} else if err = ValidateBootstrapPassword(pass); err != nil {
			return nil, AdminBootstrap{}, fmt.Errorf("OMNI_ADMIN_PASSWORD 不符合集群初始管理员口令要求: %w", err)
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
		if err != nil {
			return nil, AdminBootstrap{}, fmt.Errorf("生成管理员口令哈希失败: %w", err)
		}
		if err := st.SaveUser(&store.UserRecord{
			ID:           newID(),
			Username:     user,
			PasswordHash: string(hash),
			Role:         "admin",
			IsOwner:      true,
			CreatedAt:    time.Now().Unix(),
		}); err != nil {
			return nil, AdminBootstrap{}, fmt.Errorf("写入初始管理员失败: %w", err)
		}
		boot = AdminBootstrap{Created: true, Username: user}
		if generated {
			boot.GeneratedPassword = pass
		}
	}
	// 老库升级兜底：已有用户但没有初始账户标记时，把最早创建的管理员补标为初始账户
	s.ensureOwner()
	// 启动时清掉过期会话，避免表无限增长
	_ = st.PurgeExpiredSessions(time.Now().Unix())
	return s, boot, nil
}
