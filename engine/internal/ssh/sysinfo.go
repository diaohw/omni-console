package ssh

import (
	"strconv"
	"strings"

	"omni-console/engine/internal/conn"
)

// sysinfoScript 采集「系统信息」浮层需要的全部字段。
// 这是一次性查看动作（点开详情才拉），不像 stats 那样高频轮询，
// 但同样合并成一次 exec，避免多开 session 撞 MaxSessions。
const sysinfoScript = `echo '#OS'; cat /etc/os-release 2>/dev/null
echo '#KERNEL'; uname -r 2>/dev/null
echo '#ARCH'; uname -m 2>/dev/null
echo '#HOST'; hostname 2>/dev/null
echo '#IPS'; hostname -I 2>/dev/null
echo '#LOAD'; cat /proc/loadavg 2>/dev/null
echo '#UPTIME'; cut -d' ' -f1 /proc/uptime 2>/dev/null
echo '#CORES'; grep -c '^processor' /proc/cpuinfo 2>/dev/null
echo '#CPUINFO'; grep -E '^(model name|Hardware|cpu model|cpu MHz|bogomips|BogoMIPS|cache size)' /proc/cpuinfo 2>/dev/null | head -n 160
echo '#TOPCPU'; LC_ALL=C top -bn1 -w 200 2>/dev/null | grep -m1 '%Cpu'
echo '#MEM'; cat /proc/meminfo 2>/dev/null
echo '#NET'; cat /proc/net/dev 2>/dev/null
echo '#DF'; df -P -k 2>/dev/null`

// CPUUsage CPU 时间片构成（百分比，口径同 top 的 %Cpu(s) 行）。
type CPUUsage struct {
	User    float64 `json:"user"`
	System  float64 `json:"system"`
	Nice    float64 `json:"nice"`
	Idle    float64 `json:"idle"`
	IoWait  float64 `json:"iowait"`
	Irq     float64 `json:"irq"`
	SoftIrq float64 `json:"softirq"`
	Steal   float64 `json:"steal"`
}

// CPUInfo 处理器型号与规格。多路/多型号时取第一块，Cores 取逻辑核数。
type CPUInfo struct {
	Name     string  `json:"name"`
	Cores    int     `json:"cores"`
	MHz      float64 `json:"mhz"`
	Cache    string  `json:"cache"`
	BogoMips float64 `json:"bogomips"`
}

// MemDetail 内存明细（字节）。
type MemDetail struct {
	Total     uint64  `json:"total"`
	Used      uint64  `json:"used"`
	Free      uint64  `json:"free"`
	Available uint64  `json:"available"`
	Cached    uint64  `json:"cached"`
	Buffers   uint64  `json:"buffers"`
	Percent   float64 `json:"percent"`
}

// SwapDetail 交换分区明细（字节）。
type SwapDetail struct {
	Total   uint64  `json:"total"`
	Used    uint64  `json:"used"`
	Free    uint64  `json:"free"`
	Percent float64 `json:"percent"`
}

// NetIface 网卡累计收发量（字节）。速率不在详情里算，交给常驻面板的 stats。
type NetIface struct {
	Name    string `json:"name"`
	TxBytes uint64 `json:"txBytes"`
	RxBytes uint64 `json:"rxBytes"`
}

// DiskDetail 文件系统条目。
type DiskDetail struct {
	Device    string  `json:"device"`
	Path      string  `json:"path"`
	Total     uint64  `json:"total"`
	Used      uint64  `json:"used"`
	Available uint64  `json:"available"`
	Percent   float64 `json:"percent"`
}

// SysInfo 「系统信息」浮层的完整数据。
type SysInfo struct {
	OS     string       `json:"os"`
	Kernel string       `json:"kernel"`
	Arch   string       `json:"arch"`
	Host   string       `json:"host"`
	IPs    []string     `json:"ips"`
	Load1  float64      `json:"load1"`
	Load5  float64      `json:"load5"`
	Load15 float64      `json:"load15"`
	Uptime float64      `json:"uptime"`
	CPU    CPUInfo      `json:"cpu"`
	Usage  CPUUsage     `json:"usage"`
	Mem    MemDetail    `json:"mem"`
	Swap   SwapDetail   `json:"swap"`
	Nets   []NetIface   `json:"nets"`
	Disks  []DiskDetail `json:"disks"`
}

// GetSysInfo 采集一次系统信息。
func (m *Manager) GetSysInfo(cfg *conn.ConnConfig) (*SysInfo, error) {
	out, err := m.ExecOutput(cfg, sysinfoScript)
	if err != nil {
		return nil, err
	}
	info := &SysInfo{}
	section := ""
	var memRaw = map[string]uint64{}
	var mhzSum float64
	var mhzCount int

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
		case "OS":
			k, v := splitKV(line)
			if k == "PRETTY_NAME" {
				info.OS = strings.Trim(v, `"`)
			}
			if info.OS == "" && k == "NAME" {
				info.OS = strings.Trim(v, `"`)
			}
		case "KERNEL":
			info.Kernel = strings.TrimSpace(line)
		case "ARCH":
			info.Arch = strings.TrimSpace(line)
		case "HOST":
			info.Host = strings.TrimSpace(line)
		case "IPS":
			info.IPs = strings.Fields(line)
		case "LOAD":
			f := strings.Fields(line)
			if len(f) >= 3 {
				info.Load1, _ = strconv.ParseFloat(f[0], 64)
				info.Load5, _ = strconv.ParseFloat(f[1], 64)
				info.Load15, _ = strconv.ParseFloat(f[2], 64)
			}
		case "UPTIME":
			info.Uptime, _ = strconv.ParseFloat(strings.TrimSpace(line), 64)
		case "CPUINFO":
			// key ... : value
			i := strings.Index(line, ":")
			if i < 0 {
				continue
			}
			key := strings.TrimSpace(line[:i])
			val := strings.TrimSpace(line[i+1:])
			switch strings.ToLower(key) {
			case "model name", "hardware", "cpu model":
				if info.CPU.Name == "" {
					info.CPU.Name = val
				}
			case "cpu mhz":
				v, err := strconv.ParseFloat(val, 64)
				if err == nil && v > 0 {
					mhzSum += v
					mhzCount++
				}
			case "cache size":
				if info.CPU.Cache == "" {
					info.CPU.Cache = val
				}
			case "bogomips":
				if info.CPU.BogoMips == 0 {
					info.CPU.BogoMips, _ = strconv.ParseFloat(val, 64)
				}
			}
		case "CORES":
			info.CPU.Cores, _ = strconv.Atoi(strings.TrimSpace(line))
		case "TOPCPU":
			parseTopCPU(line, &info.Usage)
		case "MEM":
			k, v := parseMemLine(line)
			memRaw[k] = v
		case "NET":
			i := strings.Index(line, ":")
			if i < 0 || strings.Contains(line[:i], "|") {
				continue
			}
			name := strings.TrimSpace(line[:i])
			if name == "lo" || name == "" {
				continue
			}
			f := strings.Fields(line[i+1:])
			if len(f) < 9 {
				continue
			}
			rx, _ := strconv.ParseUint(f[0], 10, 64)
			tx, _ := strconv.ParseUint(f[8], 10, 64)
			info.Nets = append(info.Nets, NetIface{Name: name, RxBytes: rx, TxBytes: tx})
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
			d := DiskDetail{
				Device:    f[0],
				Path:      strings.Join(f[5:], " "),
				Total:     total * 1024,
				Used:      used * 1024,
				Available: avail * 1024,
			}
			if d.Total > 0 {
				d.Percent = float64(d.Used) / float64(d.Total) * 100
			}
			info.Disks = append(info.Disks, d)
		}
	}

	if mhzCount > 0 {
		info.CPU.MHz = mhzSum / float64(mhzCount)
	}
	// cpuinfo 里 CPU MHz 的条数就是逻辑核数，兜底用 grep -c 的结果
	if info.CPU.Cores == 0 {
		info.CPU.Cores = mhzCount
	}

	info.Mem.Total = memRaw["MemTotal"]
	info.Mem.Free = memRaw["MemFree"]
	info.Mem.Available = memRaw["MemAvailable"]
	// 和 free / FinalShell 的 Cache 口径一致：Cached + SReclaimable -Shmem
	cached := memRaw["Cached"] + memRaw["SReclaimable"]
	if cached > memRaw["Shmem"] {
		cached -= memRaw["Shmem"]
	}
	info.Mem.Cached = cached
	info.Mem.Buffers = memRaw["Buffers"]
	if info.Mem.Available == 0 {
		info.Mem.Available = info.Mem.Free + cached + info.Mem.Buffers
	}
	if info.Mem.Total > 0 && info.Mem.Available <= info.Mem.Total {
		info.Mem.Used = info.Mem.Total - info.Mem.Available
		info.Mem.Percent = float64(info.Mem.Used) / float64(info.Mem.Total) * 100
	}

	info.Swap.Total = memRaw["SwapTotal"]
	info.Swap.Free = memRaw["SwapFree"]
	if info.Swap.Total > 0 && info.Swap.Free <= info.Swap.Total {
		info.Swap.Used = info.Swap.Total - info.Swap.Free
		info.Swap.Percent = float64(info.Swap.Used) / float64(info.Swap.Total) * 100
	}

	return info, nil
}

// parseTopCPU 解析 top 的 %Cpu(s) 行：
// %Cpu(s):  0.1 us,  0.1 sy,  0.0 ni, 99.7 id,  0.0 wa,  0.0 hi,  0.0 si,  0.0 st
func parseTopCPU(line string, u *CPUUsage) {
	f := strings.Fields(line)
	if len(f) < 4 {
		return
	}
	for i := 1; i < len(f)-1; i++ {
		v, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSuffix(f[i-1], ","), "%"), 64)
		if err != nil {
			continue
		}
		// top 的每个字段形如 "us," / "id,"，末尾逗号要剥掉再比
		switch strings.TrimSuffix(f[i], ",") {
		case "us":
			u.User = v
		case "sy":
			u.System = v
		case "ni":
			u.Nice = v
		case "id":
			u.Idle = v
		case "wa":
			u.IoWait = v
		case "hi":
			u.Irq = v
		case "si":
			u.SoftIrq = v
		case "st":
			u.Steal = v
		}
	}
}

// splitKV 拆 os-release 的 KEY="value" 行。
func splitKV(line string) (string, string) {
	i := strings.Index(line, "=")
	if i < 0 {
		return "", ""
	}
	return strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
}
