package redis

import (
	"context"
	"errors"
	"strings"

	"github.com/redis/go-redis/v9"

	"omni-console/engine/internal/conn"
)

// Exec 执行任意命令，args 为命令及参数。
func (m *Manager) Exec(ctx context.Context, cfg *conn.ConnConfig, args []string) (any, error) {
	if len(args) == 0 {
		return nil, nil
	}
	c := m.getClient(cfg)
	cmdArgs := make([]any, len(args))
	for i, a := range args {
		cmdArgs[i] = a
	}
	res, err := c.Do(ctx, cmdArgs...).Result()
	// 「键/字段不存在」不是执行失败：GET 空键、ZSCORE 空成员都会返回 redis.Nil，
	// 当成 null 结果交给前端，别让它变成 500。
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	// 控制台敲的写命令同样要作废快照，否则页面还显示旧数据
	if err == nil {
		m.invalidateByCommand(cfg, args)
	}
	return res, err
}

// 会改动数据的命令：命中就把相关键的快照丢掉。
// 只列常用的，宁可多清（清早了大不了重扫一遍），不要漏清。
var writeCommands = map[string]bool{
	"SET": true, "SETNX": true, "SETEX": true, "PSETEX": true, "MSET": true, "MSETNX": true,
	"APPEND": true, "SETRANGE": true, "GETSET": true, "GETDEL": true, "GETEX": true,
	"INCR": true, "DECR": true, "INCRBY": true, "DECRBY": true, "INCRBYFLOAT": true,
	"HSET": true, "HSETNX": true, "HMSET": true, "HDEL": true, "HINCRBY": true,
	"HINCRBYFLOAT": true, "HRANDFIELD": false,
	"LPUSH": true, "RPUSH": true, "LPUSHX": true, "RPUSHX": true, "LPOP": true, "RPOP": true,
	"LSET": true, "LINSERT": true, "LREM": true, "LTRIM": true, "RPOPLPUSH": true,
	"LMOVE": true, "BLPOP": true, "BRPOP": true,
	"SADD": true, "SREM": true, "SPOP": true, "SMOVE": true, "SINTERSTORE": true,
	"SUNIONSTORE": true, "SDIFFSTORE": true,
	"ZADD": true, "ZREM": true, "ZINCRBY": true, "ZPOPMIN": true, "ZPOPMAX": true,
	"ZREMRANGEBYRANK": true, "ZREMRANGEBYSCORE": true, "ZREMRANGEBYLEX": true,
	"ZUNIONSTORE": true, "ZINTERSTORE": true, "ZDIFFSTORE": true,
	"XADD": true, "XDEL": true, "XTRIM": true,
	"DEL": true, "UNLINK": true, "RENAME": true, "RENAMENX": true, "RESTORE": true,
	"EXPIRE": true, "PEXPIRE": true, "EXPIREAT": true, "PERSIST": true,
}

// invalidateByCommand 按命令名与首个参数清快照；FLUSH 类整库清。
func (m *Manager) invalidateByCommand(cfg *conn.ConnConfig, args []string) {
	name := strings.ToUpper(args[0])
	switch name {
	case "FLUSHDB", "FLUSHALL", "SWAPDB":
		m.invalidateOwner(ownerOf(cfg))
		return
	}
	if !writeCommands[name] {
		return
	}
	owner := ownerOf(cfg)
	// 双键命令（RENAME、SMOVE、LMOVE 等）两个键都要清
	for _, k := range args[1:] {
		m.invalidate(owner, k)
		if name != "RENAME" && name != "RENAMENX" && name != "SMOVE" && name != "LMOVE" && name != "RPOPLPUSH" {
			break
		}
	}
}

// ClearCache 清掉这个连接下所有库的分页会话与快照。
// 点「刷新」时调，让用户明确知道「现在看到的就是 Redis 里的现状」。
func (m *Manager) ClearCache(cfg *conn.ConnConfig) {
	prefix := cfg.ID + "#"
	m.pagedMu.Lock()
	for id, p := range m.pagedScans {
		if strings.HasPrefix(p.owner, prefix) {
			delete(m.pagedScans, id)
		}
	}
	m.pagedMu.Unlock()
	m.keysMu.Lock()
	for id, s := range m.keyScans {
		if strings.HasPrefix(s.owner, prefix) {
			delete(m.keyScans, id)
		}
	}
	m.keysMu.Unlock()
	m.snaps.clearPrefix(prefix)
}

// Info 返回解析后的 INFO 结果（section 为空则全部）。
func (m *Manager) Info(ctx context.Context, cfg *conn.ConnConfig, section string) (map[string]string, error) {
	c := m.getClient(cfg)
	var info string
	var err error
	if section != "" {
		info, err = c.Info(ctx, section).Result()
	} else {
		info, err = c.Info(ctx).Result()
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(info, "\r\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		kv := strings.SplitN(line, ":", 2)
		if len(kv) == 2 {
			out[kv[0]] = kv[1]
		}
	}
	return out, nil
}

// SlowLogEntry 慢查询记录。
type SlowLogEntry struct {
	ID       int64    `json:"id"`
	Time     int64    `json:"time"`     // unix 秒
	Duration int64    `json:"duration"` // 微秒
	Args     []string `json:"args"`
}

// SlowLog 返回最近 count 条慢查询日志。
func (m *Manager) SlowLog(ctx context.Context, cfg *conn.ConnConfig, count int64) ([]SlowLogEntry, error) {
	c := m.getClient(cfg)
	entries, err := c.SlowLogGet(ctx, count).Result()
	if err != nil {
		return nil, err
	}
	out := make([]SlowLogEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, SlowLogEntry{
			ID:       e.ID,
			Time:     e.Time.Unix(),
			Duration: e.Duration.Microseconds(),
			Args:     e.Args,
		})
	}
	return out, nil
}
