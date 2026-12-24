package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"omni-console/engine/internal/conn"
	"omni-console/engine/internal/policy"
)

func guardReq(t *testing.T, cfg *conn.ConnConfig, sql string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/database/"+cfg.ID+"/exec", nil)
	r.SetPathValue("id", cfg.ID)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h := &DatabaseHandler{}
	if h.denyWriteSQL(w, r, cfg, "exec", sql) {
		return w
	}
	return w
}

func TestWriteGuardReadOnlyAndUnlock(t *testing.T) {
	policy.ResetTokensForTest()
	cfg := &conn.ConnConfig{ID: "c1", Name: "ro", Type: conn.TypeMySQL, ReadOnly: true}

	// 只读语句直接放行
	if w := guardReq(t, cfg, "SELECT 1", nil); w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("read query should pass, got %d body=%s", w.Code, w.Body.String())
	}
	// 写语句被 403 拒绝
	w := guardReq(t, cfg, "UPDATE t SET a = 1 WHERE id = 1", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("readonly write should be 403, got %d", w.Code)
	}
	// 临时解锁后放行
	tok, _ := policy.IssueUnlock("c1", 60*time.Second)
	if w := guardReq(t, cfg, "UPDATE t SET a = 1 WHERE id = 1", map[string]string{policy.HeaderUnlock: tok}); w.Code != http.StatusOK {
		t.Fatalf("unlocked write should pass, got %d %s", w.Code, w.Body.String())
	}
	// 提前锁定后再次拒绝
	policy.LockConnection("c1", tok)
	if w := guardReq(t, cfg, "UPDATE t SET a = 1 WHERE id = 1", map[string]string{policy.HeaderUnlock: tok}); w.Code != http.StatusForbidden {
		t.Fatalf("locked token should be rejected, got %d", w.Code)
	}
}

func TestWriteGuardProductionConfirmOneTime(t *testing.T) {
	policy.ResetTokensForTest()
	cfg := &conn.ConnConfig{
		ID: "p1", Name: "prod", Type: conn.TypePostgres,
		Extra: map[string]string{"environment": "production"},
	}
	const sqlText = "DELETE FROM t WHERE id = 1"
	// 读语句不需要确认
	if w := guardReq(t, cfg, "SELECT * FROM t", nil); w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("read query should pass, got %d", w.Code)
	}
	// 生产写操作返回 428 + challengeId
	w := guardReq(t, cfg, sqlText, nil)
	if w.Code != http.StatusPreconditionRequired {
		t.Fatalf("production write should be 428, got %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Code        string `json:"code"`
		ChallengeID string `json:"challengeId"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid 428 body: %v", err)
	}
	if body.Code != "CONFIRM_REQUIRED" || body.ChallengeID == "" {
		t.Fatalf("428 body should include challengeId/code: %s", w.Body.String())
	}
	// 从响应里取 challengeId 并批准
	tok, ok := policy.ApproveChallenge("p1", body.ChallengeID)
	if !ok {
		t.Fatal("approve challenge failed")
	}
	// 携带一次性令牌放行
	if w := guardReq(t, cfg, sqlText, map[string]string{policy.HeaderConfirm: tok}); w.Code != http.StatusOK {
		t.Fatalf("confirmed write should pass, got %d %s", w.Code, w.Body.String())
	}
	// 同一令牌重放被拒绝
	if w := guardReq(t, cfg, sqlText, map[string]string{policy.HeaderConfirm: tok}); w.Code != http.StatusPreconditionRequired {
		t.Fatalf("replayed confirm token should be rejected, got %d", w.Code)
	}
}

func TestWriteGuardHighRiskInDev(t *testing.T) {
	policy.ResetTokensForTest()
	cfg := &conn.ConnConfig{ID: "d1", Name: "dev", Type: conn.TypeMySQL}
	// 普通写入非生产环境直接放行
	if w := guardReq(t, cfg, "UPDATE t SET a = 1 WHERE id = 1", nil); w.Code != http.StatusOK {
		t.Fatalf("medium write in dev should pass, got %d", w.Code)
	}
	// 高危 DDL 需要确认
	if w := guardReq(t, cfg, "DROP TABLE t", nil); w.Code != http.StatusPreconditionRequired {
		t.Fatalf("high risk DDL should require confirm, got %d %s", w.Code, w.Body.String())
	}
	// 非破坏性 DDL（CREATE TABLE）在非生产环境同样需要二次确认
	if w := guardReq(t, cfg, "CREATE TABLE t(a int)", nil); w.Code != http.StatusPreconditionRequired {
		t.Fatalf("CREATE TABLE should require confirm, got %d %s", w.Code, w.Body.String())
	}
}

func TestWriteGuardProductionDatabaseScope(t *testing.T) {
	policy.ResetTokensForTest()
	cfg := &conn.ConnConfig{
		ID: "m1", Name: "shared", Type: conn.TypeMySQL, Database: "dev_db",
		Extra: map[string]string{"productionDatabases": "prod_db, analytics"},
	}
	// 未命中的库按非生产处理，普通条件更新直接放行
	if w := guardReq(t, cfg, "UPDATE t SET a = 1 WHERE id = 1", nil); w.Code != http.StatusOK {
		t.Fatalf("dev database write should pass, got %d %s", w.Code, w.Body.String())
	}
	// 连接默认库命中生产列表 → 428
	prodCfg := *cfg
	prodCfg.Database = "prod_db"
	if w := guardReq(t, &prodCfg, "UPDATE t SET a = 1 WHERE id = 1", nil); w.Code != http.StatusPreconditionRequired {
		t.Fatalf("production database write should require confirm, got %d %s", w.Code, w.Body.String())
	}
	// 通过 ?database= 指定生产库（MySQL 共用连接场景）→ 428
	r := httptest.NewRequest(http.MethodPost, "/api/database/m1/exec?database=analytics", nil)
	r.SetPathValue("id", "m1")
	w := httptest.NewRecorder()
	h := &DatabaseHandler{}
	if !h.denyWriteSQL(w, r, cfg, "exec", "UPDATE t SET a = 1 WHERE id = 1") {
		t.Fatal("production target database via query param should be blocked")
	}
	if w.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 for production target db, got %d %s", w.Code, w.Body.String())
	}
}

