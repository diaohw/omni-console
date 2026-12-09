# -*- coding: utf-8 -*-
"""配置增加 worker_id（雪花机器号）。"""
import io

P = r"E:\Workspace\omni-console\engine\internal\config\config.go"
s = io.open(P, encoding="utf-8").read()

s = s.replace(
    """type Config struct {
	Mode  string // standalone | sidecar | cluster
	Addr  string // HTTP 监听地址""",
    """type Config struct {
	Mode  string // standalone | sidecar | cluster
	Addr  string // HTTP 监听地址
	// WorkerID 雪花 ID 的机器号（0–1023）。单机部署用 0 或 1；
	// 多实例部署时必须各不相同，否则可能生成重复 ID。
	WorkerID int64""",
    1,
)

s = s.replace(
    """			case "addr":""",
    """			case "worker_id":
				if n, err := strconv.ParseInt(val, 10, 64); err == nil {
					cfg.WorkerID = n
				}
			case "addr":""",
    1,
)

s = s.replace(
    """	b.WriteString("addr = " + cfg.Addr + "\\n\\n")""",
    """	b.WriteString("addr = " + cfg.Addr + "\\n\\n")
	b.WriteString("# 雪花 ID 机器号（0–1023）：单机用 0；多实例必须各不相同\\n")
	b.WriteString("worker_id = " + strconv.FormatInt(cfg.WorkerID, 10) + "\\n\\n")""",
    1,
)

io.open(P, "w", encoding="utf-8").write(s)

# 检查 strconv 是否已导入
if '"strconv"' not in s:
    print("WARN: config.go 可能缺少 strconv 导入")
print("ok")
