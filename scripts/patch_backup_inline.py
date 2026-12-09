# -*- coding: utf-8 -*-
"""1) 备份内置到 alter 接口；2) 新增 NOT NULL 列必须有默认值。"""
import io

# ---------------- ddl.go：校验 + 结果字段 ----------------
P1 = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s1 = io.open(P1, encoding="utf-8").read()

# 结果加备份路径
s1 = s1.replace(
    """// AlterResult 执行结果。
type AlterResult struct {
	Statements []string `json:"statements"`
	Affected   int64    `json:"affected"`
}""",
    """// AlterResult 执行结果。
type AlterResult struct {
	Statements []string `json:"statements"`
	Affected   int64    `json:"affected"`
	// BackupPath 执行前备份的原结构文件路径（新建表为空）
	BackupPath string `json:"backupPath,omitempty"`
}""",
)

# 新增列校验：非空且无默认值
s1 = s1.replace(
    """	// ---- 3. 新增字段 ----
	for _, c := range adds {
		if err := checkIdent("字段名", c.Name); err != nil {
			return nil, err
		}""",
    """	// ---- 3. 新增字段 ----
	for _, c := range adds {
		if err := checkIdent("字段名", c.Name); err != nil {
			return nil, err
		}
		// 已有数据的表：非空且无默认值的列无法为历史行填充值
		// MySQL 会隐式填 0/'' ，PostgreSQL / 达梦 会直接报 23502
		if !isMySQL && !c.Nullable && (c.Default == nil || strings.TrimSpace(*c.Default) == "") && len(req.Columns) > 0 {
			return nil, fmt.Errorf(
				"新增非空字段 %q 必须指定默认值：表中已有数据，%s 无法为历史行填充 NULL。请设置默认值，或允许该字段为 NULL",
				c.Name, strings.ToUpper(string(typ)))
		}""",
)

io.open(P1, "w", encoding="utf-8").write(s1)

# ---------------- api/database.go：备份内置 ----------------
P2 = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s2 = io.open(P2, encoding="utf-8").read()

# 抽出 saveDDLBackup
OLD_BACKUP = '''	dir := filepath.Join(config.DefaultDir(), "ddl-backup", cfg.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	prefix := ""
	if schema != "" {
		prefix = schema + "."
	}
	name := fmt.Sprintf("%s%s.%s.sql", prefix, table, time.Now().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(ddl), 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path})
}'''
NEW_BACKUP = '''	path, err := saveDDLBackup(cfg.ID, schema, table, ddl)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path})
}

// saveDDLBackup 把建表语句写入本地备份目录，返回文件路径。
func saveDDLBackup(connID, schema, table, ddl string) (string, error) {
	dir := filepath.Join(config.DefaultDir(), "ddl-backup", connID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	prefix := ""
	if schema != "" {
		prefix = schema + "."
	}
	name := fmt.Sprintf("%s%s.%s.sql", prefix, table, time.Now().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(ddl), 0o644); err != nil {
		return "", err
	}
	return path, nil
}'''
assert OLD_BACKUP in s2, "backup handler 未匹配"
s2 = s2.replace(OLD_BACKUP, NEW_BACKUP, 1)

# alterTable：执行前备份
OLD_ALTER = '''	res, err := h.exec.AlterTable(r.Context(), cfg, &req, r.URL.Query().Get("database"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}'''
NEW_ALTER = '''	// 执行前备份原结构（表已存在时）；备份失败不阻塞，但会记录日志
	if !req.Create {
		if ddl, derr := h.exec.TableDDL(r.Context(), cfg, req.Schema, req.Table); derr == nil {
			if p, berr := saveDDLBackup(cfg.ID, req.Schema, req.Table, ddl); berr == nil {
				req.BackupPath = p
			} else {
				log.Printf("[alter] 备份失败: %v", berr)
			}
		}
	}

	res, err := h.exec.AlterTable(r.Context(), cfg, &req, r.URL.Query().Get("database"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res.BackupPath = req.BackupPath'''
assert OLD_ALTER in s2, "alter handler 未匹配"
s2 = s2.replace(OLD_ALTER, NEW_ALTER, 1)

io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
