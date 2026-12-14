// Package tlsutil 把连接配置里的 SSL 字段翻译成 *tls.Config。
//
// 数据库方言（MySQL / PostgreSQL / 达梦）各自用自己的 TLS 参数体系，
// 但 Redis / MongoDB / ES / Kafka / RabbitMQ / ZooKeeper 这些客户端只认一个
// 标准的 tls.Config，所以统一在这里构造，避免每个 manager 各写一遍。
package tlsutil

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"

	"omni-console/engine/internal/conn"
)

// Enabled 判断连接是否启用了 TLS。
func Enabled(cfg *conn.ConnConfig) bool {
	return cfg.SSL != nil && cfg.SSL.Enabled
}

// VerifyMode 判断是否要求校验证书链。
//
// 数据库方言的 mode 语义（preferred/required/verify-ca/verify-full）在这里压缩成两种：
// 只有明确写了 verify* 才校验证书，其余（preferred/required/空）一律加密但不校验证书，
// 这也是各类中间件客户端最常见的「先用自签证书连上」的期望行为。
func VerifyMode(cfg *conn.ConnConfig) bool {
	if cfg.SSL == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(cfg.SSL.Mode)) {
	case "verify", "verify-ca", "verify-full", "verify-identity":
		return true
	}
	return false
}

// Config 构造 *tls.Config。
// serverName 传原始主机名（走 SSH 隧道时地址会变成 127.0.0.1:port，
// 但证书校验必须用用户填写的真实域名）。
// 第二个返回值表示是否启用 TLS；未启用时 tlsConfig 为 nil。
func Config(cfg *conn.ConnConfig, serverName string) (*tls.Config, bool, error) {
	if !Enabled(cfg) {
		return nil, false, nil
	}
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: serverName,
	}
	if !VerifyMode(cfg) {
		tlsCfg.InsecureSkipVerify = true
	}
	if cfg.SSL.CA != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(cfg.SSL.CA)) {
			return nil, true, errors.New("CA 证书格式无效")
		}
		tlsCfg.RootCAs = pool
	}
	if cfg.SSL.Cert != "" || cfg.SSL.Key != "" {
		if cfg.SSL.Cert == "" || cfg.SSL.Key == "" {
			return nil, true, errors.New("客户端证书与私钥需要同时提供")
		}
		cert, err := tls.X509KeyPair([]byte(cfg.SSL.Cert), []byte(cfg.SSL.Key))
		if err != nil {
			return nil, true, fmt.Errorf("客户端证书/私钥无效: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	return tlsCfg, true, nil
}

// Fingerprint 返回 TLS 配置的指纹片段，用于判断缓存客户端是否仍匹配当前配置。
// 证书内容做 sha256 摘要，避免把 PEM 直接塞进缓存 key。
func Fingerprint(cfg *conn.ConnConfig) string {
	if !Enabled(cfg) {
		return "tls:off"
	}
	return fmt.Sprintf("tls:on:%s:%t:%x:%x:%x",
		cfg.SSL.Mode, VerifyMode(cfg),
		digest(cfg.SSL.CA), digest(cfg.SSL.Cert), digest(cfg.SSL.Key))
}

func digest(s string) []byte {
	if s == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(s))
	return sum[:6]
}