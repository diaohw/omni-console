# -*- coding: utf-8 -*-
import io

P1 = r"E:\Workspace\omni-console\engine\internal\sqlexec\ddl.go"
s1 = io.open(P1, encoding="utf-8").read()
s1 = s1.replace(
    """	Columns     []ColumnChange     `json:"columns"`""",
    """	// BackupPath 内部字段：执行前的备份文件路径（不接受客户端传入）
	BackupPath string `json:"-"`

	Columns     []ColumnChange     `json:"columns"`""",
    1,
)
io.open(P1, "w", encoding="utf-8").write(s1)

P2 = r"E:\Workspace\omni-console\engine\internal\api\database.go"
s2 = io.open(P2, encoding="utf-8").read()
s2 = s2.replace(
    '\t"fmt"\n\t"net/http"',
    '\t"fmt"\n\t"log"\n\t"net/http"',
    1,
)
io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
