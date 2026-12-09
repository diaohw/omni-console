package conn

import "strconv"

// joinHostPort 拼接 host 与 port；port<=0 时仅返回 host。
func joinHostPort(host string, port int) string {
	if port <= 0 {
		return host
	}
	return host + ":" + strconv.Itoa(port)
}
