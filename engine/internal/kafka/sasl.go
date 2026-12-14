package kafka

// 认证扩展：OAUTHBEARER 与 Kerberos(GSSAPI)。
// 两者都通过 connection.extra 里的键配置，不额外加数据库列：
//   oauthbearer: oauthToken（静态 token）或 oauthTokenUrl + oauthClientId +
//                oauthClientSecret + oauthScope（client_credentials 换取）
//   kerberos:    krb5ConfPath / krb5KeytabPath / krb5Principal / krb5Realm / krb5Service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"omni-console/engine/internal/conn"

	"github.com/jcmturner/gokrb5/v8/client"
	krbconfig "github.com/jcmturner/gokrb5/v8/config"
	"github.com/jcmturner/gokrb5/v8/keytab"
	"github.com/twmb/franz-go/pkg/sasl"
	"github.com/twmb/franz-go/pkg/sasl/kerberos"
	"github.com/twmb/franz-go/pkg/sasl/oauth"
)

// oauthToken 缓存一次换来的 token，避免每条连接都去请求 token 端点。
type oauthToken struct {
	mu    sync.Mutex
	token string
	exp   time.Time
}

var oauthTokens sync.Map // cfg.ID -> *oauthToken

func oauthTokenCache(cfg *conn.ConnConfig) *oauthToken {
	key := cfg.ID
	if key == "" {
		key = cfg.Host + "|" + cfg.User
	}
	if v, ok := oauthTokens.Load(key); ok {
		return v.(*oauthToken)
	}
	t := &oauthToken{}
	actual, _ := oauthTokens.LoadOrStore(key, t)
	return actual.(*oauthToken)
}

// oauthMechanismOf 组装 OAUTHBEARER：静态 token 优先，否则走 client_credentials。
func OAuthBearerMechanism(cfg *conn.ConnConfig) (sasl.Mechanism, error) {
	if tok := strings.TrimSpace(cfg.Extra["oauthToken"]); tok != "" {
		return oauth.Auth{Token: tok}.AsMechanism(), nil
	}
	tokenURL := strings.TrimSpace(cfg.Extra["oauthTokenUrl"])
	clientID := strings.TrimSpace(cfg.Extra["oauthClientId"])
	secret := cfg.Extra["oauthClientSecret"]
	if tokenURL == "" || clientID == "" {
		return nil, fmt.Errorf("kafka: OAUTHBEARER 需要 oauthToken，或 oauthTokenUrl + oauthClientId")
	}
	cache := oauthTokenCache(cfg)
	scope := strings.TrimSpace(cfg.Extra["oauthScope"])
	// franz-go 在每次 SASL 会话（含重连）时调用该函数，过期才重新换取
	return oauth.Oauth(func(ctx context.Context) (oauth.Auth, error) {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if cache.token != "" && time.Now().Before(cache.exp) {
			return oauth.Auth{Token: cache.token}, nil
		}
		tok, ttl, err := fetchClientCredentials(ctx, tokenURL, clientID, secret, scope)
		if err != nil {
			return oauth.Auth{}, err
		}
		cache.token = tok
		// 提前 60s 过期，避免边界上用到即将失效的 token
		if ttl > 90*time.Second {
			ttl -= 60 * time.Second
		} else if ttl <= 0 {
			ttl = time.Minute
		}
		cache.exp = time.Now().Add(ttl)
		return oauth.Auth{Token: tok}, nil
	}), nil
}

// fetchClientCredentials 用 OAuth2 client_credentials 换 access_token。
func fetchClientCredentials(ctx context.Context, tokenURL, clientID, secret, scope string) (string, time.Duration, error) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", clientID)
	form.Set("client_secret", secret)
	if scope != "" {
		form.Set("scope", scope)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	hc := &http.Client{Timeout: 15 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("kafka: 请求 OAuth token 失败：%w", err)
	}
	defer resp.Body.Close()
	body := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		body = append(body, buf[:n]...)
		if err != nil || len(body) > 1<<20 {
			break
		}
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("kafka: OAuth token 端点返回 %d：%s", resp.StatusCode, truncateStr(string(body), 200))
	}
	var out struct {
		AccessToken string      `json:"access_token"`
		ExpiresIn   json.Number `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", 0, fmt.Errorf("kafka: 解析 OAuth token 响应失败：%w", err)
	}
	if out.AccessToken == "" {
		return "", 0, fmt.Errorf("kafka: OAuth token 响应里没有 access_token")
	}
	ttl := 5 * time.Minute
	if n, err := out.ExpiresIn.Int64(); err == nil && n > 0 {
		ttl = time.Duration(n) * time.Second
	}
	return out.AccessToken, ttl, nil
}

// kerberosMechanismOf 组装 GSSAPI：需要 krb5.conf + keytab 或密码。
func kerberosMechanismOf(cfg *conn.ConnConfig) (sasl.Mechanism, error) {
	confPath := strings.TrimSpace(cfg.Extra["krb5ConfPath"])
	if confPath == "" {
		return nil, fmt.Errorf("kafka: Kerberos 需要填写 krb5.conf 路径（krb5ConfPath）")
	}
	krbConf, err := krbconfig.Load(confPath)
	if err != nil {
		return nil, fmt.Errorf("kafka: 读取 krb5.conf 失败：%w", err)
	}
	principal := strings.TrimSpace(cfg.Extra["krb5Principal"])
	if principal == "" {
		principal = strings.TrimSpace(cfg.User)
	}
	if principal == "" {
		return nil, fmt.Errorf("kafka: Kerberos 需要 principal，例如 user@EXAMPLE.COM")
	}
	realm := strings.TrimSpace(cfg.Extra["krb5Realm"])
	user := principal
	if i := strings.Index(principal, "@"); i > 0 {
		user = principal[:i]
		if realm == "" {
			realm = principal[i+1:]
		}
	}
	if realm == "" {
		return nil, fmt.Errorf("kafka: Kerberos 需要 realm（krb5Realm 或 principal 里带 @REALM）")
	}
	service := strings.TrimSpace(cfg.Extra["krb5Service"])
	if service == "" {
		service = "kafka"
	}
	ktPath := strings.TrimSpace(cfg.Extra["krb5KeytabPath"])
	if ktPath != "" {
		kt, err := keytab.Load(ktPath)
		if err != nil {
			return nil, fmt.Errorf("kafka: 读取 keytab 失败：%w", err)
		}
		cl := client.NewWithKeytab(user, realm, kt, krbConf, client.DisablePAFXFAST(true))
		return kerberos.Auth{Client: cl, Service: service, PersistAfterAuth: true}.AsMechanism(), nil
	}
	if cfg.Password == "" {
		return nil, fmt.Errorf("kafka: Kerberos 需要 krb5KeytabPath，或用密码作为 kerberos 凭据")
	}
	cl := client.NewWithPassword(user, realm, cfg.Password, krbConf, client.DisablePAFXFAST(true))
	return kerberos.Auth{Client: cl, Service: service, PersistAfterAuth: true}.AsMechanism(), nil
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
