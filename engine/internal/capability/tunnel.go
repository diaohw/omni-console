package capability

import "omni-console/engine/internal/conn"

// TunnelFunc 建立 SSH 隧道并返回本地转发地址（由 app 注入，避免能力域依赖 ssh 包）。
type TunnelFunc func(cfg *conn.ConnConfig, target string) (string, error)

// testTunnel 连接测试用的隧道函数；未注入时为空，测试按直连处理。
var testTunnel TunnelFunc

// SetTunnel 注入隧道函数（引擎启动时调用一次）。
// 各能力域的 Test 必须和工作台走同一套参数组装，
// 否则会出现「测试连接通过、进工作台读不到数据」的假绿灯。
func SetTunnel(fn TunnelFunc) {
	testTunnel = fn
}