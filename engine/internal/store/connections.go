package store

import (
	"strings"
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite，避免 CGO
)

// user 是保留字，必须按方言引用（PG/SQLite 双引号，MySQL 反引号）。
func (s *SQLStore) connColumns() string {
	return "id,name,category,type,host,port," + s.q("user") + ",password_enc," + s.q("database") + ",group_id,group_name,tags_json,extra_json,ssh_host,ssh_port,ssh_user,ssh_pass,ssl_json,read_only,created_at,updated_at"
}

func (s *SQLStore) ListConnections() ([]*ConnRecord, error) {
	rows, err := s.Query("SELECT " + s.connColumns() + " FROM connection ORDER BY created_at")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*ConnRecord
	for rows.Next() {
		r, err := scanConn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SQLStore) GetConnection(id string) (*ConnRecord, error) {
	row := s.QueryRow("SELECT "+s.connColumns()+" FROM connection WHERE id = ?", id)
	return scanConn(row)
}

func (s *SQLStore) SaveConnection(r *ConnRecord) error {
	readOnly := 0
	if r.ReadOnly {
		readOnly = 1
	}
	cols := "id,name,category,type,host,port," + s.q("user") + ",password_enc," + s.q("database") + ",group_id,group_name,tags_json,extra_json,ssh_host,ssh_port,ssh_user,ssh_pass,ssl_json,read_only,created_at,updated_at"
	placeholders := "?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?"
	upsert := `INSERT INTO connection (` + cols + `) VALUES (` + placeholders + `) ` +
		s.onConflict([]string{"id"}, []string{
			"name", "category", "type", "host", "port", "user", "password_enc", "database",
			"group_id", "group_name", "tags_json", "extra_json", "ssh_host", "ssh_port",
			"ssh_user", "ssh_pass", "ssl_json", "read_only", "updated_at",
		})
	_, err := s.Exec(upsert,
		r.ID, r.Name, r.Category, r.Type, r.Host, r.Port, r.User, r.PasswordEnc, r.Database, r.GroupID,
		r.GroupName, r.TagsJSON, r.ExtraJSON, r.SSHHost, r.SSHPort, r.SSHUser, r.SSHPassEnc,
		nullJSON(r.SSLJSON), readOnly,
		r.CreatedAt.UTC().Format(timeLayout), r.UpdatedAt.UTC().Format(timeLayout),
	)
	return err
}

// nullJSON 空值统一落成 '{}'，避免读出来是空串导致 json.Unmarshal 失败。
func nullJSON(s string) string {
	if strings.TrimSpace(s) == "" {
		return "{}"
	}
	return s
}

func (s *SQLStore) DeleteConnection(id string) error {
	_, err := s.Exec("DELETE FROM connection WHERE id = ?", id)
	return err
}

func (s *SQLStore) dbConnColumns() string {
	return "connection_id,db_type,host,port," + s.q("user") + ",password_enc," + s.q("database") + ",remember_password,read_only,ssl_json,http_json,advanced_json,created_at,updated_at"
}

func (s *SQLStore) GetDBConnection(id string) (*DBConnectionRecord, error) {
	row := s.QueryRow("SELECT "+s.dbConnColumns()+" FROM db_connection WHERE connection_id = ?", id)
	return scanDBConn(row)
}

func (s *SQLStore) ListDBConnections() ([]*DBConnectionRecord, error) {
	rows, err := s.Query("SELECT " + s.dbConnColumns() + " FROM db_connection")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*DBConnectionRecord
	for rows.Next() {
		r, err := scanDBConn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SQLStore) SaveDBConnection(r *DBConnectionRecord) error {
	remember := 0
	if r.RememberPassword {
		remember = 1
	}
	readOnly := 0
	if r.ReadOnly {
		readOnly = 1
	}
	cols := "connection_id,db_type,host,port," + s.q("user") + ",password_enc," + s.q("database") + ",remember_password,read_only,ssl_json,http_json,advanced_json,created_at,updated_at"
	upsert := `INSERT INTO db_connection (` + cols + `) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?) ` +
		s.onConflict([]string{"connection_id"}, []string{
			"db_type", "host", "port", "user", "password_enc", "database",
			"remember_password", "read_only", "ssl_json", "http_json", "advanced_json", "updated_at",
		})
	_, err := s.Exec(upsert,
		r.ConnectionID, r.DBType, r.Host, r.Port, r.User, r.PasswordEnc, r.Database,
		remember, readOnly, r.SSLJSON, r.HTTPJSON, r.AdvancedJSON,
		r.CreatedAt.UTC().Format(timeLayout), r.UpdatedAt.UTC().Format(timeLayout),
	)
	return err
}

func (s *SQLStore) DeleteDBConnection(id string) error {
	_, err := s.Exec("DELETE FROM db_connection WHERE connection_id = ?", id)
	return err
}

func scanConn(sc scanner) (*ConnRecord, error) {
	var r ConnRecord
	var readOnly int
	var createdAt, updatedAt string
	err := sc.Scan(
		&r.ID, &r.Name, &r.Category, &r.Type, &r.Host, &r.Port, &r.User, &r.PasswordEnc, &r.Database,
		&r.GroupID, &r.GroupName, &r.TagsJSON, &r.ExtraJSON,
		&r.SSHHost, &r.SSHPort, &r.SSHUser, &r.SSHPassEnc, &r.SSLJSON, &readOnly,
		&createdAt, &updatedAt,
	)
	if err != nil {
		return nil, err
	}
	r.ReadOnly = readOnly != 0
	r.CreatedAt, _ = time.Parse(timeLayout, createdAt)
	r.UpdatedAt, _ = time.Parse(timeLayout, updatedAt)
	return &r, nil
}

func scanDBConn(sc scanner) (*DBConnectionRecord, error) {
	var r DBConnectionRecord
	var remember, readOnly int
	var createdAt, updatedAt string
	err := sc.Scan(
		&r.ConnectionID, &r.DBType, &r.Host, &r.Port, &r.User, &r.PasswordEnc, &r.Database,
		&remember, &readOnly, &r.SSLJSON, &r.HTTPJSON, &r.AdvancedJSON,
		&createdAt, &updatedAt,
	)
	if err != nil {
		return nil, err
	}
	r.RememberPassword = remember != 0
	r.ReadOnly = readOnly != 0
	r.CreatedAt, _ = time.Parse(timeLayout, createdAt)
	r.UpdatedAt, _ = time.Parse(timeLayout, updatedAt)
	return &r, nil
}
