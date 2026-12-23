package dialect

import (
	"errors"
	"io"
	"net"
	"strings"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// IsConnectErr 判断错误是否属于「连不上目标库」这类连接层失败。
//
// 这类失败不是引擎的内部错误：目标库关机、端口不通、协议不匹配（例如拿 PG 协议去接达梦）
// 都会走到这里。API 层据此返回 502 而不是 500，前端也可以走降级而不是报故障。
//
// 判定顺序很重要：服务端返回的协议错误（PgError / MySQLError）说明连接已建立，
// 属于 SQL 或权限问题，不能算连接失败。
func IsConnectErr(err error) bool {
	if err == nil {
		return false
	}
	// 服务端确实回了话：连接是通的。
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return false
	}
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		return false
	}
	// ClickHouse 服务端异常（Exception = proto.Exception）：说明协议握手已完成，是 SQL/权限错误。
	var chErr *clickhouse.Exception
	if errors.As(err, &chErr) {
		return false
	}
	// clickhouse-go 的握手失败（如密码错误时服务端回 Exception 后断开）需按连接错误处理，
	// 但上面的 Exception 已优先判定；这里只对明确的网络层错误归为连接错误。
	var connErr *pgconn.ConnectError
	if errors.As(err, &connErr) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}

	// 驱动层的文案兜底：pgx/mysql 的握手错误常被包成普通 error。
	s := strings.ToLower(err.Error())
	for _, kw := range []string{
		"failed to connect",
		"connection refused",
		"no such host",
		"i/o timeout",
		"connection reset",
		"broken pipe",
		"unexpected eof",
		"bad connection",
		"connection timed out",
		"connection closed",
		"tls handshake",
		"dial tcp",
	} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}
