package dialect

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"omni-console/engine/internal/conn"
)

// TestCapabilitiesManifestValid 校验能力清单的完整性，避免新增类型/字段时漏配或拼错。
func TestCapabilitiesManifestValid(t *testing.T) {
	validCategories := map[string]bool{
		"database": true, "nosql": true, "timeseries": true, "middleware": true, "ssh": true,
	}
	validQuotes := map[string]bool{"backtick": true, "double": true, "": true}
	validLabels := map[string]bool{
		"schema": true, "view": true, "matview": true, "function": true,
		"procedure": true, "trigger": true, "check": true,
	}
	if len(Capabilities) == 0 {
		t.Fatal("Capabilities 为空")
	}
	for category, group := range Capabilities {
		if !validCategories[category] {
			t.Errorf("未知 Capabilities 分类: %q", category)
		}
		if len(group) == 0 {
			t.Errorf("分类 %q 下没有类型", category)
		}
		for typ, cap := range group {
			if typ == "" || cap.Type != typ {
				t.Errorf("分类 %q 下类型键/Type 不一致: key=%q Type=%q", category, typ, cap.Type)
			}
			if cap.Label == "" {
				t.Errorf("类型 %q 缺少 Label", typ)
			}
			if cap.Category != category {
				t.Errorf("类型 %q 的 Category=%q 与外层分类 %q 不一致", typ, cap.Category, category)
			}
			if !validQuotes[cap.Quote] {
				t.Errorf("类型 %q 的 Quote=%q 非法", typ, cap.Quote)
			}
			if category == "database" && cap.Quote == "" {
				t.Errorf("SQL 数据库 %q 必须声明 Quote 风格", typ)
			}
			if category != "database" && cap.Quote != "" {
				t.Errorf("非 SQL 类型 %q 不应声明 Quote，实际 %q", typ, cap.Quote)
			}
			for k := range cap.Labels {
				if !validLabels[k] {
					t.Errorf("类型 %q 使用了未知 Labels key %q", typ, k)
				}
			}
		}
	}
}

// TestAllConnectionTypesInManifest 确保 conn 包里的每一种连接类型都在能力清单中且仅出现一次。
func TestAllConnectionTypesInManifest(t *testing.T) {
	all := []conn.ConnType{
		conn.TypeMySQL, conn.TypePostgres, conn.TypeDM, conn.TypeClickHouse,
		conn.TypeRedis, conn.TypeMongo, conn.TypeES, conn.TypeInfluxDB,
		conn.TypeKafka, conn.TypeRabbitMQ, conn.TypeRocketMQ, conn.TypeMQTT,
		conn.TypeZookeeper, conn.TypeSSH,
	}
	seen := map[string]int{}
	for _, group := range Capabilities {
		for typ := range group {
			seen[typ]++
		}
	}
	for _, typ := range all {
		if seen[string(typ)] != 1 {
			t.Errorf("连接类型 %q 在能力清单中出现 %d 次，期望恰好 1 次", typ, seen[string(typ)])
		}
		if got := CapabilityOf(string(typ)); got.Type != string(typ) || got.Label == "" {
			t.Errorf("CapabilityOf(%q) 未返回有效能力: %+v", typ, got)
		}
	}
	if len(seen) != len(all) {
		t.Errorf("能力清单存在 %d 个类型，conn 定义为 %d 个（可能漏配或多了未知类型）", len(seen), len(all))
	}
}

// TestDatabaseDialectsManifestComplete 校验已注册的 SQL 方言都有能力描述、核心能力齐全、
// 引用符与后端方言实现一致。
func TestDatabaseDialectsManifestComplete(t *testing.T) {
	required := []string{"mysql", "postgresql", "dm", "clickhouse"}
	group, ok := Capabilities["database"]
	if !ok {
		t.Fatal("缺少 database 能力分组")
	}
	if len(group) != len(required) {
		t.Errorf("database 分组有 %d 个类型，注册方言有 %d 个", len(group), len(required))
	}
	for _, typ := range required {
		cap, ok := group[typ]
		if !ok {
			t.Errorf("缺少数据库类型 %q 的能力描述", typ)
			continue
		}
		if !cap.Supports.Query {
			t.Errorf("%s 未开启 query 能力", typ)
		}
		if !cap.Supports.DDL {
			t.Errorf("%s 未开启 ddl 能力", typ)
		}
		if !cap.Supports.TableDataEdit {
			t.Errorf("%s 未开启 tableDataEdit 能力", typ)
		}
		if !cap.Supports.DataTransfer {
			t.Errorf("%s 未开启 dataTransfer 能力", typ)
		}
		if !cap.Supports.Diagram {
			t.Errorf("%s 未开启 diagram 能力", typ)
		}
		if !cap.Supports.SchemaDoc {
			t.Errorf("%s 未开启 schemaDoc 能力", typ)
		}
		if got := CapabilityOf(typ); got.Type != typ {
			t.Errorf("CapabilityOf(%q) 返回的 Type=%q", typ, got.Type)
		}
		d, ok := Get(conn.ConnType(typ))
		if !ok {
			t.Errorf("方言 %q 未在 dialect 注册表中", typ)
			continue
		}
		quoted := d.EscapeIdent("x")
		wantPrefix := "\""
		if cap.Quote == "backtick" {
			wantPrefix = "`"
		}
		if !strings.HasPrefix(quoted, wantPrefix) {
			t.Errorf("%s 清单 Quote=%q 与 EscapeIdent(%q) 不一致", typ, cap.Quote, quoted)
		}
	}
}

// TestCapabilitiesMatchFrontend 确保后端 Supports 字段与前端 DialectSupports / EMPTY 定义同步。
func TestCapabilitiesMatchFrontend(t *testing.T) {
	path := filepath.Join("..", "..", "..", "frontend", "src", "api", "dialects.ts")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("前端源码不可读，跳过一致性校验: %v", err)
	}
	text := string(raw)
	typ := reflect.TypeOf(Supports{})
	for i := 0; i < typ.NumField(); i++ {
		tag := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if tag == "" {
			continue
		}
		if !strings.Contains(text, tag+":") && !strings.Contains(text, tag+"?:") {
			t.Errorf("前端 dialects.ts 缺少能力字段 %q", tag)
		}
	}
}