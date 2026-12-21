package store

import (
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite，避免 CGO
)

func (s *SQLStore) ddlHistoryColumns() string {
	return "id,ts," + s.q("user") + ",conn_id,conn_name,database_name,schema_name,table_name,action,db_type,before_json,after_json,statements,result,duration_ms"
}

func (s *SQLStore) AppendDDLHistory(r *DDLHistoryRecord) error {
	result := r.Result
	if result == "" {
		result = ResultOK
	}
	_, err := s.Exec(`INSERT INTO ddl_history
(ts,`+s.q("user")+`,conn_id,conn_name,database_name,schema_name,table_name,action,db_type,before_json,after_json,statements,result,duration_ms)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Time, r.User, r.ConnID, r.ConnName, r.Database, r.Schema, r.Table, r.Action,
		r.DBType, r.BeforeJSON, r.AfterJSON, r.Statements, result, r.DurationMs,
	)
	return err
}

// ListDDLHistory 按时间倒序返回变更历史；connID / table 为空表示不过滤。
func (s *SQLStore) ListDDLHistory(connID, table string, limit int) ([]*DDLHistoryRecord, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	q := "SELECT " + s.ddlHistoryColumns() + " FROM ddl_history WHERE 1=1"
	args := []any{}
	if connID != "" {
		q += " AND conn_id = ?"
		args = append(args, connID)
	}
	if table != "" {
		q += " AND table_name = ?"
		args = append(args, table)
	}
	q += " ORDER BY ts DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*DDLHistoryRecord
	for rows.Next() {
		var r DDLHistoryRecord
		if err := rows.Scan(&r.ID, &r.Time, &r.User, &r.ConnID, &r.ConnName, &r.Database,
			&r.Schema, &r.Table, &r.Action, &r.DBType, &r.BeforeJSON, &r.AfterJSON,
			&r.Statements, &r.Result, &r.DurationMs); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// GetERLayout 读取某个连接某个模式的 ER 图布局；不存在时返回 sql.ErrNoRows。
func (s *SQLStore) GetERLayout(connID, schema string) (*ERLayoutRecord, error) {
	row := s.QueryRow(
		`SELECT conn_id, schema_name, layout_json, updated_at FROM er_layout WHERE conn_id = ? AND schema_name = ?`,
		connID, schema)
	var r ERLayoutRecord
	var updated string
	if err := row.Scan(&r.ConnID, &r.Schema, &r.LayoutJSON, &updated); err != nil {
		return nil, err
	}
	if t, err := time.Parse(time.RFC3339Nano, updated); err == nil {
		r.UpdatedAt = t
	}
	return &r, nil
}

// SaveERLayout 保存（覆盖）布局。
func (s *SQLStore) SaveERLayout(r *ERLayoutRecord) error {
	ts := r.UpdatedAt.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	upsert := `INSERT INTO er_layout (conn_id, schema_name, layout_json, updated_at)
VALUES (?,?,?,?) ` + s.onConflict([]string{"conn_id", "schema_name"}, []string{"layout_json", "updated_at"})
	_, err := s.Exec(upsert, r.ConnID, r.Schema, r.LayoutJSON, ts.Format(time.RFC3339Nano))
	return err
}

// DeleteERLayout 删除布局（前端「重新布局」后回到自动网格）。
func (s *SQLStore) DeleteERLayout(connID, schema string) error {
	_, err := s.Exec(`DELETE FROM er_layout WHERE conn_id = ? AND schema_name = ?`, connID, schema)
	return err
}
