package sql

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSchemaFilesMatchData 校验 sql_data.go 与 data/sql 下的源文件逐字一致。
// 改完 SQL 忘记 go generate 时，这里会失败。
func TestSchemaFilesMatchData(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "..", "data", "sql")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", dir, err)
	}

	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		n++
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", e.Name(), err)
		}
		key := strings.TrimSuffix(e.Name(), ".sql")
		got, ok := schemaFiles[key]
		if !ok {
			t.Fatalf("生成物缺少 %s，请重新执行 go generate ./internal/store/sql", e.Name())
		}
		if got != string(raw) {
			t.Fatalf("%s 与 data/sql 下的源文件不一致，请重新执行 go generate ./internal/store/sql", e.Name())
		}
	}
	if n == 0 {
		t.Fatal("data/sql 下没有 .sql 文件")
	}
}

// TestLoadDrivers 校验驱动名归一化与缺文件报错。
func TestLoadDrivers(t *testing.T) {
	cases := map[string]string{
		"":           "sqlite",
		"sqlite":     "sqlite",
		"postgres":   "postgres",
		"postgresql": "postgres",
		"mysql":      "mysql",
	}
	for driver, want := range cases {
		ddl, err := Load(driver)
		if err != nil {
			t.Fatalf("Load(%q) 失败: %v", driver, err)
		}
		if ddl != schemaFiles[want] {
			t.Fatalf("Load(%q) 没有返回 %s.sql 的内容", driver, want)
		}
	}
	if _, err := Load("oracle"); err == nil {
		t.Fatal("Load(oracle) 应当报错")
	}
}
