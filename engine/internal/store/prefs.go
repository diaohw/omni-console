package store

import (
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite，避免 CGO
)

// ListPrefs 读取某用户的全部偏好。
func (s *SQLStore) ListPrefs(userID string) (map[string]string, error) {
	rows, err := s.Query(`SELECT `+s.q("key")+`, `+s.q("value")+` FROM user_pref WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// SavePrefs 批量写入偏好：value 非空为 upsert，空串表示删除该键。
// 放在一个事务里，避免「改了一半」的中间状态。
func (s *SQLStore) SavePrefs(userID string, kv map[string]string) error {
	if len(kv) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	keyCol := s.q("key")
	valCol := s.q("value")
	for k, v := range kv {
		if v == "" {
			if _, err := tx.Exec(s.fix(`DELETE FROM user_pref WHERE user_id = ? AND `+keyCol+` = ?`), userID, k); err != nil {
				_ = tx.Rollback()
				return err
			}
			continue
		}
		upsert := `INSERT INTO user_pref (user_id, ` + keyCol + `, ` + valCol + `, updated_at) VALUES (?,?,?,?) ` +
			s.onConflict([]string{"user_id", "key"}, []string{"value", "updated_at"})
		if _, err := tx.Exec(s.fix(upsert), userID, k, v, now); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// DeletePrefs 清空某用户的全部偏好（登出/重置界面时使用）。
func (s *SQLStore) DeletePrefs(userID string) error {
	_, err := s.Exec(`DELETE FROM user_pref WHERE user_id = ?`, userID)
	return err
}
