package store

import (
	"database/sql"

	"omni-console/engine/internal/policy"
)

// SaveSafetyToken 写入/刷新安全令牌（共享存储实现 policy.SharedTokenStore）。
func (s *SQLStore) SaveSafetyToken(t policy.SharedToken) error {
	q := `INSERT INTO safety_token (kind, token, conn_id, action, fingerprint, risk, reason, expires_at)
VALUES (?,?,?,?,?,?,?,?) ` +
		s.onConflict([]string{"kind", "token"}, []string{"conn_id", "action", "fingerprint", "risk", "reason", "expires_at"})
	_, err := s.Exec(s.fix(q), t.Kind, t.Token, t.ConnID, t.Action, t.Fingerprint, t.Risk, t.Reason, t.ExpiresAt)
	return err
}

// GetSafetyToken 读取令牌；不存在返回 (nil, nil)。
func (s *SQLStore) GetSafetyToken(kind, token string) (*policy.SharedToken, error) {
	row := s.QueryRow(`SELECT kind, token, conn_id, action, fingerprint, risk, reason, expires_at
FROM safety_token WHERE kind = ? AND token = ?`, kind, token)
	var t policy.SharedToken
	if err := row.Scan(&t.Kind, &t.Token, &t.ConnID, &t.Action, &t.Fingerprint, &t.Risk, &t.Reason, &t.ExpiresAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &t, nil
}

// ConsumeSafetyToken 原子消费一次性令牌：只有连接、指纹、未过期全部匹配且删除成功才返回 true。
func (s *SQLStore) ConsumeSafetyToken(kind, token, connID, fingerprint string, now int64) (bool, error) {
	res, err := s.Exec(`DELETE FROM safety_token
WHERE kind = ? AND token = ? AND conn_id = ? AND fingerprint = ? AND expires_at > ?`,
		kind, token, connID, fingerprint, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// DeleteSafetyTokens 撤销指定连接（或指定令牌）的某类令牌。
func (s *SQLStore) DeleteSafetyTokens(kind, connID, token string) error {
	if token != "" {
		_, err := s.Exec(`DELETE FROM safety_token WHERE kind = ? AND conn_id = ? AND token = ?`, kind, connID, token)
		return err
	}
	_, err := s.Exec(`DELETE FROM safety_token WHERE kind = ? AND conn_id = ?`, kind, connID)
	return err
}

// PurgeSafetyTokens 清理已过期令牌。
func (s *SQLStore) PurgeSafetyTokens(now int64) error {
	_, err := s.Exec(`DELETE FROM safety_token WHERE expires_at <= ?`, now)
	return err
}

// ---- Swappable 转发（保证运行期切换存储驱动后仍使用当前存储）----

func (s *Swappable) SaveSafetyToken(t policy.SharedToken) error {
	if st, ok := s.Current().(policy.SharedTokenStore); ok {
		return st.SaveSafetyToken(t)
	}
	return nil
}

func (s *Swappable) GetSafetyToken(kind, token string) (*policy.SharedToken, error) {
	if st, ok := s.Current().(policy.SharedTokenStore); ok {
		return st.GetSafetyToken(kind, token)
	}
	return nil, nil
}

func (s *Swappable) ConsumeSafetyToken(kind, token, connID, fingerprint string, now int64) (bool, error) {
	if st, ok := s.Current().(policy.SharedTokenStore); ok {
		return st.ConsumeSafetyToken(kind, token, connID, fingerprint, now)
	}
	return false, nil
}

func (s *Swappable) DeleteSafetyTokens(kind, connID, token string) error {
	if st, ok := s.Current().(policy.SharedTokenStore); ok {
		return st.DeleteSafetyTokens(kind, connID, token)
	}
	return nil
}

func (s *Swappable) PurgeSafetyTokens(now int64) error {
	if st, ok := s.Current().(policy.SharedTokenStore); ok {
		return st.PurgeSafetyTokens(now)
	}
	return nil
}