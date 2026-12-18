package ssh

import (
	"strconv"
	"strings"
	"time"

	"omni-console/engine/internal/conn"
)

// 运行状态采样脚本：一次 exec 拿全部指标。
// 每 2 秒刷新一次，如果每项指标各开一条 session，很容易撞上 sshd 的 MaxSessions（默认 10），
// 和终端、SFTP 抢额度，所以合并成一次执行。
const statsScript = `echo '#CPU'; head -n 1 /proc/stat
echo '#CORES'; grep -c '^cpu[0-9]' /proc/stat
echo '#MEM'; cat /proc/meminfo
echo '#LOAD'; cat /proc/loadavg
echo '#UPTIME'; cut -d' ' -f1 /proc/uptime
echo '#NET'; cat /proc/net/dev
echo '#DF'; df -P -k 2>/dev/null`

const procsScript = `ps -eo pid,pcpu,pmem,args --sort=-pcpu 2>/dev/null | head -n 16`

// CPUStat CPU 使用率与负载。
type CPUStat struct {
	// Percent 两次采样之间的 CPU 利用率；-1 表示首次采样还没有对比基准
	Percent float64 `json:"percent"`
	Cores   int     `json:"cores"`
	Load1   float64 `json:"load1"`
	Load5   float64 `json:"load5"`
	Load15  float64 `json:"load15"`
}

// MemStat 内存与交换分区（单位字节）。
type MemStat struct {
	Total     uint64  `json:"total"`
	Used      uint64  `json:"used"`
	Available uint64  `json:"available"`
	Percent   float64 `json:"percent"`
	SwapTotal uint64  `json:"swapTotal"`
	SwapUsed  uint64  `json:"swapUsed"`
	SwapPct   float64 `json:"swapPercent"`
}

// NetStat 单块网卡：累计字节与当前速率（字节/秒）。
type NetStat struct {
	Name   string  `json:"name"`
	RxRate float64 `json:"rxRate"`
	TxRate float64 `json:"txRate"`
}

// DiskStat 单个挂载点（单位字节）。
type DiskStat struct {
	Path      string  `json:"path"`
	Total     uint64  `json:"total"`
	Used      uint64  `json:"used"`
	Available uint64  `json:"available"`
	Percent   float64 `json:"percent"`
}

// Stats 一次运行状态采样结果。
type Stats struct {
	CPU    CPUStat    `json:"cpu"`
	Mem    MemStat    `json:"mem"`
	Nets   []NetStat  `json:"nets"`
	Disks  []DiskStat `json:"disks"`
	Uptime float64    `json:"uptime"`
	// At 采样时刻（毫秒），前端据此判断数据新鲜度
	At int64 `json:"at"`
}

// ProcInfo 进程列表行。
type ProcInfo struct {
	PID  int     `json:"pid"`
	CPU  float64 `json:"cpu"`
	Mem  float64 `json:"mem"`
	Args string  `json:"args"`
}

// rawSnapshot 原始累计量，用于求两次采样之间的差值。
type rawSnapshot struct {
	cpuTotal uint64
	cpuIdle  uint64
	rx       map[string]uint64
	tx       map[string]uint64
	at       time.Time
}

// CollectStats 采集一次运行状态。CPU 与网卡速率依赖上一次样本，首次调用对应字段为 0 / -1。
func (m *Manager) CollectStats(cfg *conn.ConnConfig) (*Stats, error) {
	out, err := m.ExecOutput(cfg, statsScript)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	st := &Stats{At: now.UnixMilli()}
	snap := &rawSnapshot{rx: map[string]uint64{}, tx: map[string]uint64{}, at: now}

	section := ""
	var netNames []string
	var swapFree uint64
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "#") {
			section = strings.TrimSpace(line[1:])
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		switch section {
		case "CPU":
			// cpu  user nice system idle iowait irq softirq steal guest guest_nice
			f := strings.Fields(line)
			if len(f) < 5 {
				continue
			}
			var total uint64
			for i := 1; i < len(f); i++ {
				v, _ := strconv.ParseUint(f[i], 10, 64)
				// guest / guest_nice 已经计入 user / nice，避免重复累加
				if i-1 >= 8 {
					continue
				}
				total += v
				if i == 4 || i == 5 { // idle + iowait
					snap.cpuIdle += v
				}
			}
			snap.cpuTotal = total
		case "CORES":
			st.CPU.Cores, _ = strconv.Atoi(strings.TrimSpace(line))
		case "MEM":
			k, v := parseMemLine(line)
			switch k {
			case "MemTotal":
				st.Mem.Total = v
			case "MemAvailable":
				st.Mem.Available = v
			case "SwapTotal":
				st.Mem.SwapTotal = v
			case "SwapFree":
				swapFree = v
			}
		case "LOAD":
			f := strings.Fields(line)
			if len(f) >= 3 {
				st.CPU.Load1, _ = strconv.ParseFloat(f[0], 64)
				st.CPU.Load5, _ = strconv.ParseFloat(f[1], 64)
				st.CPU.Load15, _ = strconv.ParseFloat(f[2], 64)
			}
		case "UPTIME":
			st.Uptime, _ = strconv.ParseFloat(strings.TrimSpace(line), 64)
		case "NET":
			// eth0: rx_bytes ... tx_bytes ...
			i := strings.Index(line, ":")
			if i < 0 {
				continue
			}
			name := strings.TrimSpace(line[:i])
			if name == "lo" || name == "Inter-|" || name == "face" {
				continue
			}
			if strings.Contains(name, "|") {
				continue // 表头
			}
			f := strings.Fields(line[i+1:])
			if len(f) < 9 {
				continue
			}
			rx, _ := strconv.ParseUint(f[0], 10, 64)
			tx, _ := strconv.ParseUint(f[8], 10, 64)
			snap.rx[name] = rx
			snap.tx[name] = tx
			netNames = append(netNames, name)
		case "DF":
			if strings.HasPrefix(line, "Filesystem") {
				continue
			}
			f := strings.Fields(line)
			if len(f) < 6 {
				continue
			}
			total, _ := strconv.ParseUint(f[1], 10, 64)
			used, _ := strconv.ParseUint(f[2], 10, 64)
			avail, _ := strconv.ParseUint(f[3], 10, 64)
			d := DiskStat{
				Path:      strings.Join(f[5:], " "),
				Total:     total * 1024,
				Used:      used * 1024,
				Available: avail * 1024,
			}
			if d.Total > 0 {
				d.Percent = float64(d.Used) / float64(d.Total) * 100
			}
			st.Disks = append(st.Disks, d)
		}
	}

	// 内存占用按 total - available 算，和 free 的 used 口径一致
	if st.Mem.Total > 0 {
		if st.Mem.Available < st.Mem.Total {
			st.Mem.Used = st.Mem.Total - st.Mem.Available
		}
		st.Mem.Percent = float64(st.Mem.Used) / float64(st.Mem.Total) * 100
	}
	if st.Mem.SwapTotal > 0 {
		if swapFree < st.Mem.SwapTotal {
			st.Mem.SwapUsed = st.Mem.SwapTotal - swapFree
		}
		st.Mem.SwapPct = float64(st.Mem.SwapUsed) / float64(st.Mem.SwapTotal) * 100
	}

	// 与上一次样本求差
	m.statsMu.Lock()
	prev := m.stats[cfg.ID]
	m.stats[cfg.ID] = snap
	m.statsMu.Unlock()

	st.CPU.Percent = -1
	if prev != nil {
		dTotal := float64(snap.cpuTotal - prev.cpuTotal)
		dIdle := float64(snap.cpuIdle - prev.cpuIdle)
		if dTotal > 0 && dTotal >= dIdle {
			st.CPU.Percent = (dTotal - dIdle) / dTotal * 100
		}
		dt := snap.at.Sub(prev.at).Seconds()
		if dt > 0 {
			for _, name := range netNames {
				var rx, tx float64
				if p, ok := prev.rx[name]; ok && snap.rx[name] >= p {
					rx = float64(snap.rx[name]-p) / dt
				}
				if p, ok := prev.tx[name]; ok && snap.tx[name] >= p {
					tx = float64(snap.tx[name]-p) / dt
				}
				st.Nets = append(st.Nets, NetStat{Name: name, RxRate: rx, TxRate: tx})
			}
		}
	}
	if st.Nets == nil {
		for _, name := range netNames {
			st.Nets = append(st.Nets, NetStat{Name: name})
		}
	}

	st.At = now.UnixMilli()
	return st, nil
}

// ListProcs 按 CPU 倒序取前若干进程。
func (m *Manager) ListProcs(cfg *conn.ConnConfig) ([]ProcInfo, error) {
	out, err := m.ExecOutput(cfg, procsScript)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	procs := make([]ProcInfo, 0, len(lines))
	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue // 表头
		}
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		cpu, _ := strconv.ParseFloat(f[1], 64)
		mem, _ := strconv.ParseFloat(f[2], 64)
		args := strings.Join(f[3:], " ")
		if len(args) > 80 {
			args = args[:80] + "…"
		}
		procs = append(procs, ProcInfo{PID: pid, CPU: cpu, Mem: mem, Args: args})
	}
	return procs, nil
}

// parseMemLine 解析 /proc/meminfo 的一行，返回 key 与字节数。
func parseMemLine(line string) (string, uint64) {
	i := strings.Index(line, ":")
	if i < 0 {
		return "", 0
	}
	key := strings.TrimSpace(line[:i])
	f := strings.Fields(line[i+1:])
	if len(f) == 0 {
		return key, 0
	}
	v, _ := strconv.ParseUint(f[0], 10, 64)
	return key, v * 1024
}
