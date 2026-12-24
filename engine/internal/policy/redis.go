package policy

import "strings"

// Redis 命令风险分析：只读命令直接放行；写命令按破坏性分级。
// 未知命令按写操作处理（保守策略），避免绕过只读/生产保护。

var redisReadOnlyCommands = map[string]bool{
	"GET": true, "MGET": true, "GETRANGE": true, "STRLEN": true, "EXISTS": true,
	"TYPE": true, "TTL": true, "PTTL": true, "EXPIRETIME": true, "PEXPIRETIME": true,
	"HGET": true, "HMGET": true, "HGETALL": true, "HKEYS": true, "HVALS": true,
	"HLEN": true, "HEXISTS": true, "HSTRLEN": true, "HSCAN": true,
	"LRANGE": true, "LLEN": true, "LINDEX": true, "LPOS": true,
	"SMEMBERS": true, "SCARD": true, "SISMEMBER": true, "SMISMEMBER": true, "SRANDMEMBER": true, "SSCAN": true,
	"ZRANGE": true, "ZREVRANGE": true, "ZRANGEBYSCORE": true, "ZREVRANGEBYSCORE": true,
	"ZRANGEBYLEX": true, "ZREVRANGEBYLEX": true, "ZRANK": true, "ZREVRANK": true,
	"ZCARD": true, "ZCOUNT": true, "ZSCORE": true, "ZMSCORE": true, "ZSCAN": true,
	"SCAN": true, "KEYS": true, "DBSIZE": true, "RANDOMKEY": true, "DUMP": true,
	"PING": true, "ECHO": true, "TIME": true, "INFO": true, "ROLE": true,
	"XLEN": true, "XRANGE": true, "XREVRANGE": true, "XINFO": true, "XPENDING": true,
	"GEOPOS": true, "GEODIST": true, "GEOHASH": true, "PFCOUNT": true, "BITCOUNT": true,
	"BITPOS": true, "GETBIT": true, "OBJECT": true, "MEMORY": true,
}

var redisHighRiskCommands = map[string]bool{
	"FLUSHALL": true, "FLUSHDB": true, "SHUTDOWN": true, "CONFIG": true,
	"DEBUG": true, "MIGRATE": true, "RESTORE": true, "EVAL": true, "EVALSHA": true,
	"EVAL_RO": false, "FCALL": true, "FCALL_RO": false, "SCRIPT": true,
	"SWAPDB": true, "CLUSTER": true, "REPLICAOF": true, "SLAVEOF": true,
	"MODULE": true, "ACL": true, "MONITOR": true, "SYNC": true, "PSYNC": true,
	"SAVE": true, "BGSAVE": true, "BGREWRITEAOF": true, "LASTSAVE": true,
	"DEL": true, "UNLINK": true, "KEYS": true,
}

// RedisAnalysis Redis 命令分析结果。
type RedisAnalysis struct {
	ReadOnly bool   `json:"readOnly"`
	Command  string `json:"command"`
	Risk     string `json:"risk"`
	Reason   string `json:"reason,omitempty"`
}

// AnalyzeRedis 分析一条 Redis 命令参数（args[0] 为命令名）。
func AnalyzeRedis(args []string) RedisAnalysis {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return RedisAnalysis{Command: "", Risk: RiskMedium, Reason: "empty redis command"}
	}
	cmd := strings.ToUpper(strings.TrimSpace(args[0]))
	if redisReadOnlyCommands[cmd] {
		// KEYS 在大实例上可能阻塞，但仍是读命令；只读连接允许
		return RedisAnalysis{ReadOnly: true, Command: cmd, Risk: RiskLow}
	}
	if cmd == "DEL" || cmd == "UNLINK" {
		// 删除键：多键/无 key 无法精确判断，按高风险确认；单键仍属于写操作
		risk := RiskMedium
		if len(args) > 3 {
			risk = RiskHigh
		}
		return RedisAnalysis{Command: cmd, Risk: risk, Reason: "redis key delete"}
	}
	if redisHighRiskCommands[cmd] {
		return RedisAnalysis{Command: cmd, Risk: RiskHigh, Reason: "high-risk redis command: " + cmd}
	}
	return RedisAnalysis{Command: cmd, Risk: RiskMedium, Reason: "redis write command"}
}