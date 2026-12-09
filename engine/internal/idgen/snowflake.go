// Package idgen 提供雪花算法 ID 生成器。
//
// 结构（64 位）：
//
//	1 位符号位（恒 0） | 41 位毫秒时间戳 | 10 位机器号 | 12 位序列号
//
// 特性：
//   - 单调递增（同毫秒内靠序列号保证）
//   - 单机可生成 4096 个/毫秒
//   - 时钟回拨时：短暂回拨（<=5s）等待恢复，超过则报错
//
// 注意：返回的 int64 超出 JavaScript 安全整数范围（2^53），
// 序列化到前端时必须转成字符串（`json:"id,string"`）。
package idgen

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	epoch        int64 = 1704067200000 // 2024-01-01 00:00:00 UTC，自定义起始时间
	workerBits         = 10
	sequenceBits       = 12
	maxWorker          = -1 ^ (-1 << workerBits)   // 1023
	maxSequence        = -1 ^ (-1 << sequenceBits) // 4095
	workerShift        = sequenceBits
	timeShift          = sequenceBits + workerBits
	maxClockBackoff    = 5 * time.Second
)

// ErrClockBackwards 时钟回拨超过容忍范围。
var ErrClockBackwards = errors.New("系统时钟回拨超过 5 秒，拒绝生成 ID")

// Gen 雪花生成器（并发安全）。
type Gen struct {
	mu       sync.Mutex
	worker   int64
	lastTime int64
	sequence int64
}

var defaultGen *Gen

// Init 初始化全局生成器。worker 取值 0–1023（单机部署传 0 或 1）。
func Init(worker int64) error {
	g, err := New(worker)
	if err != nil {
		return err
	}
	defaultGen = g
	return nil
}

// New 创建生成器。
func New(worker int64) (*Gen, error) {
	if worker < 0 || worker > maxWorker {
		return nil, fmt.Errorf("worker ID 必须在 0–%d 之间，收到 %d", maxWorker, worker)
	}
	return &Gen{worker: worker, lastTime: -1}, nil
}

// Next 生成下一个 ID。
func (g *Gen) Next() (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := time.Now().UnixMilli()
	if now < g.lastTime {
		back := time.Duration(g.lastTime-now) * time.Millisecond
		if back > maxClockBackoff {
			return 0, ErrClockBackwards
		}
		// 短暂回拨：等待时间追上来
		time.Sleep(back)
		now = time.Now().UnixMilli()
		if now < g.lastTime {
			return 0, ErrClockBackwards
		}
	}

	if now == g.lastTime {
		g.sequence = (g.sequence + 1) & maxSequence
		if g.sequence == 0 {
			// 当前毫秒序列用尽，等待下一毫秒
			for now <= g.lastTime {
				now = time.Now().UnixMilli()
			}
		}
	} else {
		g.sequence = 0
	}

	g.lastTime = now
	return ((now - epoch) << timeShift) | (g.worker << workerShift) | g.sequence, nil
}

// Next 用全局生成器生成 ID（需先 Init）。
func Next() (int64, error) {
	if defaultGen == nil {
		return 0, errors.New("idgen 未初始化，请先调用 idgen.Init(worker)")
	}
	return defaultGen.Next()
}

// TimeOf 从 ID 反解生成时间（用于排查）。
func TimeOf(id int64) time.Time {
	ms := (id >> timeShift) + epoch
	return time.UnixMilli(ms)
}
