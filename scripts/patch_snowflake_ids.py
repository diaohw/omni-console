# -*- coding: utf-8 -*-
"""用雪花 ID 替换随机 hex（保持 string 形式，API/前端不变）。"""
import io

# ---------- conn/service.go ----------
P1 = r"E:\Workspace\omni-console\engine\internal\conn\service.go"
s1 = io.open(P1, encoding="utf-8").read()

s1 = s1.replace(
    '''// newID 生成 16 字节随机十六进制 ID。
func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}''',
    '''// newID 生成雪花 ID（十进制字符串，保持 API 兼容）。
// 生成失败时回退到随机 hex，保证业务不中断。
func newID() string {
	if id, err := idgen.Next(); err == nil {
		return strconv.FormatInt(id, 10)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}''',
    1,
)

# 分组 ID 去掉 16 位截断（雪花是全量唯一）
s1 = s1.replace('ID:        "g_" + newID()[:16],', 'ID:        "g_" + newID(),')

# import
s1 = s1.replace(
    '\t"omni-console/engine/internal/store"',
    '\t"omni-console/engine/internal/idgen"\n\t"omni-console/engine/internal/store"',
    1,
)
if '"strconv"' not in s1:
    s1 = s1.replace('\t"strings"\n', '\t"strconv"\n\t"strings"\n', 1)

io.open(P1, "w", encoding="utf-8").write(s1)

# ---------- app/app.go：初始化 idgen ----------
P2 = r"E:\Workspace\omni-console\engine\internal\app\app.go"
s2 = io.open(P2, encoding="utf-8").read()

s2 = s2.replace(
    "\traw, err := store.Open(storeDriver, storeDSN)",
    "\t// 初始化雪花 ID 生成器（worker 由配置指定，多实例必须各不相同）\n"
    "\tif idErr := idgen.Init(workerID); idErr != nil {\n"
    "\t\treturn fmt.Errorf(\"初始化 ID 生成器失败: %w\", idErr)\n"
    "\t}\n\n"
    "\traw, err := store.Open(storeDriver, storeDSN)",
    1,
)

s2 = s2.replace(
    "func Run(mode, addr, storeDriver, storeDSN string) error {",
    "func Run(mode, addr, storeDriver, storeDSN string, workerID int64) error {",
    1,
)

s2 = s2.replace(
    '\t"omni-console/engine/internal/conn"',
    '\t"omni-console/engine/internal/conn"\n\t"omni-console/engine/internal/idgen"',
    1,
)

io.open(P2, "w", encoding="utf-8").write(s2)
print("ok")
