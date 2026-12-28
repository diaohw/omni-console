package store

import (
	_ "modernc.org/sqlite" // 纯 Go SQLite，避免 CGO
)

func (s *SQLStore) ListUsers() ([]*UserRecord, error) {
	rows, err := s.Query(`SELECT id, username, password_hash, role, is_owner, created_at FROM ` + s.q("user") + ` ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*UserRecord
	for rows.Next() {
		var r UserRecord
		var owner int
		if err := rows.Scan(&r.ID, &r.Username, &r.PasswordHash, &r.Role, &owner, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.IsOwner = owner != 0
		out = append(out, &r)
	}
	return out, rows.Err()
}

func (s *SQLStore) GetUser(username string) (*UserRecord, error) {
	var r UserRecord
	var owner int
	err := s.QueryRow(`SELECT id, username, password_hash, role, is_owner, created_at FROM `+s.q("user")+` WHERE username = ?`, username).
		Scan(&r.ID, &r.Username, &r.PasswordHash, &r.Role, &owner, &r.CreatedAt)
	if err != nil {
		return nil, err
	}
	r.IsOwner = owner != 0
	return &r, nil
}

func (s *SQLStore) SaveUser(r *UserRecord) error {
	owner := 0
	if r.IsOwner {
		owner = 1
	}
	upsert := `INSERT INTO ` + s.q("user") + ` (id, username, password_hash, role, is_owner, created_at)
VALUES (?,?,?,?,?,?) ` + s.onConflict([]string{"username"}, []string{"password_hash", "role", "is_owner"})
	_, err := s.Exec(upsert, r.ID, r.Username, r.PasswordHash, r.Role, owner, r.CreatedAt)
	return err
}

func (s *SQLStore) DeleteUser(username string) error {
	_, err := s.Exec(`DELETE FROM `+s.q("user")+` WHERE username = ?`, username)
	return err
}

func (s *SQLStore) SaveSession(r *SessionRecord) error {
	upsert := `INSERT INTO session (token, username, created_at, expires_at, last_seen)
VALUES (?,?,?,?,?) ` + s.onConflict([]string{"token"}, []string{"username", "expires_at", "last_seen"})
	_, err := s.Exec(upsert, r.Token, r.Username, r.CreatedAt, r.ExpiresAt, r.LastSeen)
	return err
}

func (s *SQLStore) GetSession(token string) (*SessionRecord, error) {
	row := s.QueryRow(`SELECT token, username, created_at, expires_at, last_seen FROM session WHERE token = ?`, token)
	var r SessionRecord
	if err := row.Scan(&r.Token, &r.Username, &r.CreatedAt, &r.ExpiresAt, &r.LastSeen); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *SQLStore) TouchSession(token string, lastSeen, expiresAt int64) error {
	_, err := s.Exec(`UPDATE session SET last_seen = ?, expires_at = ? WHERE token = ?`, lastSeen, expiresAt, token)
	return err
}

func (s *SQLStore) DeleteSession(token string) error {
	_, err := s.Exec(`DELETE FROM session WHERE token = ?`, token)
	return err
}

func (s *SQLStore) DeleteUserSessions(username string) error {
	_, err := s.Exec(`DELETE FROM session WHERE username = ?`, username)
	return err
}

func (s *SQLStore) PurgeExpiredSessions(now int64) error {
	_, err := s.Exec(`DELETE FROM session WHERE expires_at <= ?`, now)
	return err
}

func (s *SQLStore) ListAudits() ([]*AuditRecord, error) {
	rows, err := s.Query(`SELECT time, ` + s.q("user") + `, action, detail FROM audit ORDER BY id DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*AuditRecord
	for rows.Next() {
		var r AuditRecord
		if err := rows.Scan(&r.Time, &r.User, &r.Action, &r.Detail); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

func (s *SQLStore) AppendAudit(r *AuditRecord) error {
	_, err := s.Exec(`INSERT INTO audit (time, `+s.q("user")+`, action, detail) VALUES (?,?,?,?)`,
		r.Time, r.User, r.Action, r.Detail)
	return err
}
