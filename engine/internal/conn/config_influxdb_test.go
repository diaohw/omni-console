package conn

import "testing"

// TestInfluxDBCategoryAndMasking 验证新的时序数据库类型归入 timeseries 大类，
// 并且仅有既有的 Password 字段承载 API Token，Masked 后不会泄露 token 或 org。
func TestInfluxDBCategoryAndMasking(t *testing.T) {
	if TypeInfluxDB != "influxdb" {
		t.Errorf("TypeInfluxDB = %q, want influxdb", TypeInfluxDB)
	}
	if CategoryTimeseries != "timeseries" {
		t.Errorf("CategoryTimeseries = %q, want timeseries", CategoryTimeseries)
	}
	if got := CategoryOf(TypeInfluxDB); got != CategoryTimeseries {
		t.Errorf("CategoryOf(TypeInfluxDB) = %q, want %q", got, CategoryTimeseries)
	}
	// 新增类型不能影响已有类型的分类。
	if got := CategoryOf(TypeES); got != CategoryES {
		t.Errorf("CategoryOf(TypeES) = %q, want %q", got, CategoryES)
	}

	cfg := &ConnConfig{
		ID:       "influx-mask",
		Name:     "influx",
		Type:     TypeInfluxDB,
		Host:     "127.0.0.1",
		Port:     8086,
		Password: "super-secret-token",
		Extra:    map[string]string{"org": "team"},
	}
	if got := CategoryOf(cfg.Type); got != CategoryTimeseries {
		t.Errorf("CategoryOf(cfg.Type) = %q, want timeseries", got)
	}
	masked := cfg.Masked()
	if masked.Password != "" {
		t.Errorf("Masked().Password = %q, want empty", masked.Password)
	}
	if masked.Extra["org"] != "team" {
		t.Errorf("Masked().Extra[org] = %q, want team", masked.Extra["org"])
	}
	if masked.SecretsSet == nil || !masked.SecretsSet.Password {
		t.Error("Masked().SecretsSet.Password = false, want true")
	}
	if cfg.Password != "super-secret-token" {
		t.Error("Masked() mutated the original password")
	}
}
