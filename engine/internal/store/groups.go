package store

import (
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite，避免 CGO
)

const groupColumns = "id,parent_id,name,sort_order,created_at,updated_at"

func (s *SQLStore) ListGroups() ([]*GroupRecord, error) {
	// 同级按 sort_order 排；同号（老数据都是 0）时退回创建时间，保证顺序稳定
	rows, err := s.Query(
		"SELECT " + groupColumns + " FROM connection_group ORDER BY parent_id, sort_order, created_at",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*GroupRecord
	for rows.Next() {
		r, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SQLStore) GetGroup(id string) (*GroupRecord, error) {
	row := s.QueryRow("SELECT "+groupColumns+" FROM connection_group WHERE id = ?", id)
	return scanGroup(row)
}

func (s *SQLStore) GetGroupByName(name string) (*GroupRecord, error) {
	row := s.QueryRow("SELECT "+groupColumns+" FROM connection_group WHERE name = ?", name)
	return scanGroup(row)
}

func (s *SQLStore) SaveGroup(r *GroupRecord) error {
	upsert := `INSERT INTO connection_group (id, parent_id, name, sort_order, created_at, updated_at)
VALUES (?,?,?,?,?,?) ` + s.onConflict([]string{"id"}, []string{"parent_id", "name", "sort_order", "updated_at"})
	_, err := s.Exec(upsert,
		r.ID, r.ParentID, r.Name, r.Sort,
		r.CreatedAt.UTC().Format(timeLayout), r.UpdatedAt.UTC().Format(timeLayout),
	)
	return err
}

// ReorderGroups 按 ids 的先后把同父级分组的 sort_order 重写为 0..n-1。
// 不在 ids 里的同父级分组不会被动到，排在被重排的这些之后。
func (s *SQLStore) ReorderGroups(parentID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	// 走 s.fix 把 ? 换成 Postgres 的 $N（SQLite/MySQL 原样）
	stmt, err := tx.Prepare(s.fix(
		"UPDATE connection_group SET sort_order = ?, updated_at = ? WHERE id = ? AND parent_id = ?",
	))
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	now := time.Now().UTC().Format(timeLayout)
	for i, id := range ids {
		if _, err := stmt.Exec(i, now, id, parentID); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLStore) DeleteGroup(id string) error {
	_, err := s.Exec("DELETE FROM connection_group WHERE id = ?", id)
	return err
}

func (s *SQLStore) CountConnectionsInGroup(groupID string) (int, error) {
	var n int
	err := s.QueryRow("SELECT COUNT(*) FROM connection WHERE group_id = ?", groupID).Scan(&n)
	return n, err
}

func (s *SQLStore) MoveConnectionsToGroup(fromID, toID string) error {
	_, err := s.Exec("UPDATE connection SET group_id = ? WHERE group_id = ?", toID, fromID)
	return err
}

func scanGroup(sc scanner) (*GroupRecord, error) {
	var r GroupRecord
	var createdAt, updatedAt string
	err := sc.Scan(&r.ID, &r.ParentID, &r.Name, &r.Sort, &createdAt, &updatedAt)
	if err != nil {
		return nil, err
	}
	r.CreatedAt, _ = time.Parse(timeLayout, createdAt)
	r.UpdatedAt, _ = time.Parse(timeLayout, updatedAt)
	return &r, nil
}
