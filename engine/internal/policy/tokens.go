package policy

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

// 写入安全令牌管理器：
//   - Unlock：只读连接临时解锁（绑定连接，TTL 60s/300s，可提前锁定）
//   - Challenge + Confirm：危险/生产写操作二次确认（一次性、绑定连接与写操作指纹）
//
// 单机进程内存储即可满足 standalone/sidecar；cluster 多副本场景通过
// SetSharedTokenStore 接入元数据库共享存储（连接同一 SQLite/PG/MySQL 元数据库），
// 这样解锁、确认挑战和一次性令牌在所有副本间保持一致。

const (
	HeaderUnlock  = "X-Omni-Unlock"
	HeaderConfirm = "X-Omni-Confirm"
)

// SharedToken 跨副本共享的安全令牌记录。
type SharedToken struct {
	Kind        string // unlock / challenge / confirm
	Token       string
	ConnID      string
	Action      string
	Fingerprint string
	Risk        string
	Reason      string
	ExpiresAt   int64 // unix 秒
}

// SharedTokenStore 共享令牌后端（由元数据库 store 实现）。
type SharedTokenStore interface {
	SaveSafetyToken(t SharedToken) error
	GetSafetyToken(kind, token string) (*SharedToken, error)
	// ConsumeSafetyToken 原子消费一次性令牌；返回是否成功消费。
	ConsumeSafetyToken(kind, token, connID, fingerprint string, now int64) (bool, error)
	// DeleteSafetyTokens 撤销某类令牌：token 非空只删指定令牌，否则删该连接全部。
	DeleteSafetyTokens(kind, connID, token string) error
	PurgeSafetyTokens(now int64) error
}

var (
	sharedMu          sync.RWMutex
	sharedTokenBackend SharedTokenStore
)

// SetSharedTokenStore 设置共享令牌后端；传 nil 恢复单进程内存模式。
func SetSharedTokenStore(s SharedTokenStore) {
	sharedMu.Lock()
	sharedTokenBackend = s
	sharedMu.Unlock()
}

func getSharedTokenStore() SharedTokenStore {
	sharedMu.RLock()
	defer sharedMu.RUnlock()
	return sharedTokenBackend
}

type unlockEntry struct {
	connID    string
	token     string
	expiresAt time.Time
}

type challengeEntry struct {
	connID    string
	fingerprint string
	action    string
	risk      string
	reason    string
	expiresAt time.Time
}

type confirmEntry struct {
	connID      string
	fingerprint string
	expiresAt   time.Time
}

type tokenStore struct {
	mu         sync.Mutex
	unlocks    map[string]unlockEntry     // token -> entry
	challenges map[string]challengeEntry  // challengeId -> entry
	confirms   map[string]confirmEntry    // token -> entry
	now        func() time.Time
}

var tokens = &tokenStore{
	unlocks:    make(map[string]unlockEntry),
	challenges: make(map[string]challengeEntry),
	confirms:   make(map[string]confirmEntry),
	now:        time.Now,
}

func randomToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		// 极端情况下退回时间戳，仍保证非空；正常路径始终为加密随机数
		return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(b)
}

// Fingerprint 计算写操作指纹：绑定 action 与 SQL 文本（已规范化的换行）。
func Fingerprint(action, sql string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(action) + "\n" + strings.TrimSpace(sql)))
	return hex.EncodeToString(h[:])
}

func (s *tokenStore) gcLocked(now time.Time) {
	for k, v := range s.unlocks {
		if !v.expiresAt.After(now) {
			delete(s.unlocks, k)
		}
	}
	for k, v := range s.challenges {
		if !v.expiresAt.After(now) {
			delete(s.challenges, k)
		}
	}
	for k, v := range s.confirms {
		if !v.expiresAt.After(now) {
			delete(s.confirms, k)
		}
	}
}

// IssueUnlock 为只读连接签发临时解锁令牌。ttl 仅接受 60s / 300s，其余回退 60s。
func IssueUnlock(connID string, ttl time.Duration) (string, time.Time) {
	if ttl != 60*time.Second && ttl != 300*time.Second {
		ttl = 60 * time.Second
	}
	now := time.Now()
	exp := now.Add(ttl)
	tok := randomToken()
	if shared := getSharedTokenStore(); shared != nil {
		_ = shared.PurgeSafetyTokens(now.Unix())
		err := shared.SaveSafetyToken(SharedToken{
			Kind: "unlock", Token: tok, ConnID: connID, ExpiresAt: exp.Unix(),
		})
		if err == nil {
			return tok, exp
		}
		// 共享后端暂不可用时降级到本副本内存，至少保证当前副本可操作
	}
	s := tokens
	s.mu.Lock()
	defer s.mu.Unlock()
	now = s.now()
	s.gcLocked(now)
	exp = now.Add(ttl)
	s.unlocks[tok] = unlockEntry{connID: connID, token: tok, expiresAt: exp}
	return tok, exp
}

// ValidateUnlock 校验解锁令牌：必须存在、未过期且绑定同一连接。令牌在 TTL 内可复用。
func ValidateUnlock(connID, token string) bool {
	if connID == "" || token == "" {
		return false
	}
	if shared := getSharedTokenStore(); shared != nil {
		rec, err := shared.GetSafetyToken("unlock", token)
		if err != nil || rec == nil {
			return false
		}
		return rec.ConnID == connID && rec.ExpiresAt > time.Now().Unix()
	}
	s := tokens
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.gcLocked(now)
	e, ok := s.unlocks[token]
	return ok && e.connID == connID && e.expiresAt.After(now)
}

// LockConnection 提前锁定：撤销该连接全部解锁令牌；token 非空时仅撤销指定令牌。
func LockConnection(connID, token string) {
	if shared := getSharedTokenStore(); shared != nil {
		_ = shared.DeleteSafetyTokens("unlock", connID, token)
		return
	}
	s := tokens
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.unlocks {
		if v.connID != connID {
			continue
		}
		if token == "" || k == token {
			delete(s.unlocks, k)
		}
	}
}

// IssueChallenge 生成一次危险写操作确认挑战，绑定连接、动作和 SQL 指纹。
func IssueChallenge(connID, action, fingerprint, risk, reason string) (string, time.Time) {
	now := time.Now()
	id := randomToken()
	exp := now.Add(120 * time.Second)
	if shared := getSharedTokenStore(); shared != nil {
		_ = shared.PurgeSafetyTokens(now.Unix())
		err := shared.SaveSafetyToken(SharedToken{
			Kind: "challenge", Token: id, ConnID: connID, Action: action,
			Fingerprint: fingerprint, Risk: risk, Reason: reason, ExpiresAt: exp.Unix(),
		})
		if err == nil {
			return id, exp
		}
	}
	s := tokens
	s.mu.Lock()
	defer s.mu.Unlock()
	now = s.now()
	s.gcLocked(now)
	id = randomToken()
	exp = now.Add(120 * time.Second)
	s.challenges[id] = challengeEntry{
		connID:      connID,
		fingerprint: fingerprint,
		action:      action,
		risk:        risk,
		reason:      reason,
		expiresAt:   exp,
	}
	return id, exp
}

// ApproveChallenge 用户确认后，把挑战兑换为一次性确认令牌。
func ApproveChallenge(connID, challengeID string) (string, bool) {
	if connID == "" || challengeID == "" {
		return "", false
	}
	if shared := getSharedTokenStore(); shared != nil {
		ch, err := shared.GetSafetyToken("challenge", challengeID)
		if err != nil || ch == nil || ch.ConnID != connID || ch.ExpiresAt <= time.Now().Unix() {
			return "", false
		}
		consumed, err := shared.ConsumeSafetyToken("challenge", challengeID, connID, ch.Fingerprint, time.Now().Unix())
		if err != nil || !consumed {
			return "", false
		}
		tok := randomToken()
		if err := shared.SaveSafetyToken(SharedToken{
			Kind: "confirm", Token: tok, ConnID: connID, Action: ch.Action,
			Fingerprint: ch.Fingerprint, Risk: ch.Risk, Reason: ch.Reason,
			ExpiresAt: time.Now().Add(60 * time.Second).Unix(),
		}); err != nil {
			return "", false
		}
		return tok, true
	}
	s := tokens
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.gcLocked(now)
	ch, ok := s.challenges[challengeID]
	if !ok || ch.connID != connID || !ch.expiresAt.After(now) {
		return "", false
	}
	delete(s.challenges, challengeID)
	tok := randomToken()
	s.confirms[tok] = confirmEntry{
		connID:      connID,
		fingerprint: ch.fingerprint,
		expiresAt:   now.Add(60 * time.Second),
	}
	return tok, true
}

// ConsumeConfirm 校验并消费确认令牌：一次性、绑定连接与写操作指纹。
func ConsumeConfirm(connID, fingerprint, token string) bool {
	if connID == "" || fingerprint == "" || token == "" {
		return false
	}
	if shared := getSharedTokenStore(); shared != nil {
		ok, err := shared.ConsumeSafetyToken("confirm", token, connID, fingerprint, time.Now().Unix())
		return err == nil && ok
	}
	s := tokens
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.gcLocked(now)
	e, ok := s.confirms[token]
	if !ok || e.connID != connID || e.fingerprint != fingerprint || !e.expiresAt.After(now) {
		return false
	}
	delete(s.confirms, token)
	return true
}

// ResetTokensForTest 清空所有令牌，仅用于单元测试。
func ResetTokensForTest() {
	s := tokens
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unlocks = make(map[string]unlockEntry)
	s.challenges = make(map[string]challengeEntry)
	s.confirms = make(map[string]confirmEntry)
}