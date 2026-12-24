package store

import "sync"

// Swappable 支持运行时热替换底层 Store（用于在线切换元数据库）。
// 所有调用转发到当前实例；Swap 期间读写会短暂阻塞。
type Swappable struct {
	mu  sync.RWMutex
	cur Store
}

// NewSwappable 用初始存储创建可切换代理。
func NewSwappable(s Store) *Swappable { return &Swappable{cur: s} }

// Current 返回当前存储实例。
func (s *Swappable) Current() Store {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur
}

// Swap 替换底层存储，返回旧实例（由调用方决定何时 Close）。
func (s *Swappable) Swap(next Store) Store {
	s.mu.Lock()
	old := s.cur
	s.cur = next
	s.mu.Unlock()
	return old
}

func (s *Swappable) ListConnections() ([]*ConnRecord, error) {
	return s.Current().ListConnections()
}

func (s *Swappable) GetConnection(id string) (*ConnRecord, error) {
	return s.Current().GetConnection(id)
}

func (s *Swappable) SaveConnection(r *ConnRecord) error {
	return s.Current().SaveConnection(r)
}

func (s *Swappable) DeleteConnection(id string) error {
	return s.Current().DeleteConnection(id)
}

func (s *Swappable) GetDBConnection(id string) (*DBConnectionRecord, error) {
	return s.Current().GetDBConnection(id)
}

func (s *Swappable) ListDBConnections() ([]*DBConnectionRecord, error) {
	return s.Current().ListDBConnections()
}

func (s *Swappable) SaveDBConnection(r *DBConnectionRecord) error {
	return s.Current().SaveDBConnection(r)
}

func (s *Swappable) DeleteDBConnection(id string) error {
	return s.Current().DeleteDBConnection(id)
}

func (s *Swappable) ListGroups() ([]*GroupRecord, error) {
	return s.Current().ListGroups()
}

func (s *Swappable) GetGroup(id string) (*GroupRecord, error) {
	return s.Current().GetGroup(id)
}

func (s *Swappable) GetGroupByName(name string) (*GroupRecord, error) {
	return s.Current().GetGroupByName(name)
}

func (s *Swappable) SaveGroup(r *GroupRecord) error {
	return s.Current().SaveGroup(r)
}

func (s *Swappable) DeleteGroup(id string) error {
	return s.Current().DeleteGroup(id)
}

func (s *Swappable) ReorderGroups(parentID string, ids []string) error {
	return s.Current().ReorderGroups(parentID, ids)
}

func (s *Swappable) CountConnectionsInGroup(groupID string) (int, error) {
	return s.Current().CountConnectionsInGroup(groupID)
}

func (s *Swappable) MoveConnectionsToGroup(fromID, toID string) error {
	return s.Current().MoveConnectionsToGroup(fromID, toID)
}

func (s *Swappable) ListUsers() ([]*UserRecord, error) {
	return s.Current().ListUsers()
}

func (s *Swappable) GetUser(username string) (*UserRecord, error) {
	return s.Current().GetUser(username)
}

func (s *Swappable) SaveUser(r *UserRecord) error {
	return s.Current().SaveUser(r)
}

func (s *Swappable) DeleteUser(username string) error {
	return s.Current().DeleteUser(username)
}

func (s *Swappable) SaveSession(r *SessionRecord) error { return s.Current().SaveSession(r) }

func (s *Swappable) GetSession(token string) (*SessionRecord, error) {
	return s.Current().GetSession(token)
}

func (s *Swappable) TouchSession(token string, lastSeen, expiresAt int64) error {
	return s.Current().TouchSession(token, lastSeen, expiresAt)
}

func (s *Swappable) DeleteSession(token string) error { return s.Current().DeleteSession(token) }

func (s *Swappable) DeleteUserSessions(username string) error {
	return s.Current().DeleteUserSessions(username)
}

func (s *Swappable) PurgeExpiredSessions(now int64) error {
	return s.Current().PurgeExpiredSessions(now)
}

func (s *Swappable) ListAudits() ([]*AuditRecord, error) {
	return s.Current().ListAudits()
}

func (s *Swappable) AppendAudit(r *AuditRecord) error {
	return s.Current().AppendAudit(r)
}

func (s *Swappable) AppendDDLHistory(r *DDLHistoryRecord) error {
	return s.Current().AppendDDLHistory(r)
}

func (s *Swappable) ListDDLHistory(connID, table string, limit int) ([]*DDLHistoryRecord, error) {
	return s.Current().ListDDLHistory(connID, table, limit)
}

// Close 关闭当前存储。
func (s *Swappable) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return nil
	}
	return s.cur.Close()
}

func (s *Swappable) GetERLayout(connID, schema string) (*ERLayoutRecord, error) {
	return s.Current().GetERLayout(connID, schema)
}

func (s *Swappable) SaveERLayout(r *ERLayoutRecord) error { return s.Current().SaveERLayout(r) }

func (s *Swappable) DeleteERLayout(connID, schema string) error {
	return s.Current().DeleteERLayout(connID, schema)
}

func (s *Swappable) ListPrefs(userID string) (map[string]string, error) {
	return s.Current().ListPrefs(userID)
}

func (s *Swappable) SavePrefs(userID string, kv map[string]string) error {
	return s.Current().SavePrefs(userID, kv)
}

func (s *Swappable) DeletePrefs(userID string) error {
	return s.Current().DeletePrefs(userID)
}

func (s *Swappable) ListBackupPlans(connID string) ([]*BackupPlanRecord, error) {
	return s.Current().ListBackupPlans(connID)
}

func (s *Swappable) GetBackupPlan(id string) (*BackupPlanRecord, error) {
	return s.Current().GetBackupPlan(id)
}

func (s *Swappable) SaveBackupPlan(r *BackupPlanRecord) error {
	return s.Current().SaveBackupPlan(r)
}

func (s *Swappable) DeleteBackupPlan(id string) error {
	return s.Current().DeleteBackupPlan(id)
}

func (s *Swappable) ListBackupHistory(connID, planID string, limit int) ([]*BackupHistoryRecord, error) {
	return s.Current().ListBackupHistory(connID, planID, limit)
}

func (s *Swappable) GetBackupHistory(id string) (*BackupHistoryRecord, error) {
	return s.Current().GetBackupHistory(id)
}

func (s *Swappable) SaveBackupHistory(r *BackupHistoryRecord) error {
	return s.Current().SaveBackupHistory(r)
}

func (s *Swappable) DeleteBackupHistory(id string) error {
	return s.Current().DeleteBackupHistory(id)
}
