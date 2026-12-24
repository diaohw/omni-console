package policy

import "testing"

func TestAnalyzeRedis(t *testing.T) {
	cases := []struct {
		args     []string
		readOnly bool
		risk     string
	}{
		{[]string{"GET", "k"}, true, RiskLow},
		{[]string{"get", "k"}, true, RiskLow},
		{[]string{"hgetall", "h"}, true, RiskLow},
		{[]string{"SET", "k", "v"}, false, RiskMedium},
		{[]string{"HSET", "h", "f", "v"}, false, RiskMedium},
		{[]string{"DEL", "k"}, false, RiskMedium},
		{[]string{"DEL", "a", "b", "c"}, false, RiskHigh},
		{[]string{"FLUSHALL"}, false, RiskHigh},
		{[]string{"FLUSHDB"}, false, RiskHigh},
		{[]string{"CONFIG", "SET", "maxmemory", "0"}, false, RiskHigh},
		{[]string{"EVAL", "return 1", "0"}, false, RiskHigh},
		{[]string{"UNKNOWN_CMD"}, false, RiskMedium},
		{[]string{}, false, RiskMedium},
	}
	for _, tc := range cases {
		got := AnalyzeRedis(tc.args)
		if got.ReadOnly != tc.readOnly || got.Risk != tc.risk {
			t.Errorf("AnalyzeRedis(%v) = %+v, want readOnly=%v risk=%s", tc.args, got, tc.readOnly, tc.risk)
		}
	}
}