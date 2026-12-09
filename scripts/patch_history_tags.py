# -*- coding: utf-8 -*-
"""给 DDLHistoryRecord 加 JSON tag；前端去掉 backupPath。"""
import io

# ---- store.go ----
P1 = r"E:\Workspace\omni-console\engine\internal\store\store.go"
s1 = io.open(P1, encoding="utf-8").read()

OLD = '''type DDLHistoryRecord struct {
	ID         int64
	Time       int64  // unix 秒
	User string
	// ConnID 连接 ID（稳定主键，不含库名）
	ConnID string
	// ConnName 当时的连接名快照（连接改名后历史仍显示旧名）
	ConnName string
	// Database 目标库名（PostgreSQL 一个连接下可有多个库）
	Database string
	Schema   string
	Table    string
	Action   string // create / alter
	BeforeDDL  string // 变更前的建表语句（新建表为空）
	Statements string // 实际执行的 SQL（多条以 ; 换行分隔）
	OK         bool
	Error      string
	DurationMs int64
}'''

NEW = '''type DDLHistoryRecord struct {
	ID   int64  `json:"id"`
	Time int64  `json:"time"` // unix 秒
	User string `json:"user"`
	// ConnID 连接 ID（稳定主键，不含库名）
	ConnID string `json:"connId"`
	// ConnName 当时的连接名快照（连接改名后历史仍显示旧名）
	ConnName string `json:"connName"`
	// Database 目标库名（PostgreSQL 一个连接下可有多个库）
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
	Action   string `json:"action"`    // create / alter
	BeforeDDL  string `json:"beforeDdl"`  // 变更前的建表语句（新建表为空）
	Statements string `json:"statements"` // 实际执行的 SQL（多条以 ; 换行分隔）
	OK         bool   `json:"ok"`
	Error      string `json:"error"`
	DurationMs int64  `json:"durationMs"`
}'''

assert OLD in s1, "结构未匹配"
s1 = s1.replace(OLD, NEW, 1)
io.open(P1, "w", encoding="utf-8").write(s1)

# ---- 前端 API ----
P2 = r"E:\Workspace\omni-console\frontend\src\api\database.ts"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    """): Promise<{ statements: string[]; affected: number; backupPath?: string }> {
  const { data } = await http.post<{
    statements: string[];
    affected: number;
    backupPath?: string;
  }>(`/database/${id}/table/alter`, req, {
    params: database ? { database } : undefined,
  });
  return data;
}""",
    """): Promise<{ statements: string[]; affected: number }> {
  const { data } = await http.post<{ statements: string[]; affected: number }>(
    `/database/${id}/table/alter`,
    req,
    { params: database ? { database } : undefined }
  );
  return data;
}""",
)
io.open(P2, "w", encoding="utf-8").write(s2)

# ---- TableDesigner：去掉 backupPath 提示 ----
P3 = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\TableDesigner.tsx"
s3 = io.open(P3, encoding="utf-8").read()
s3 = s3.replace(
    """          message.success(
            res.backupPath
              ? `结构已更新（${res.statements.length} 条语句），原结构已备份`
              : `结构已更新（${res.statements.length} 条语句）`
          );""",
    """          message.success(`结构已更新（${res.statements.length} 条语句）`);""",
)
io.open(P3, "w", encoding="utf-8").write(s3)

print("ok")
