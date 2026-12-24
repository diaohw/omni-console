package conn

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"omni-console/engine/internal/idgen"
	"omni-console/engine/internal/store"
)

// Service 连接管理服务：CRUD、密码加解密、连接测试与分组标签检索。
type Service struct {
	store store.Store
	test  func(ctx context.Context, cfg *ConnConfig) error
	key   MasterKey
	// onChange 连接变更（保存/删除）后的回调：能力域用来丢弃缓存的客户端，
	// 否则改了地址后仍会继续用旧连接，表现就是「配置改好了但一直超时」。
	onChange []func(id string)
}

// NewService 构造连接管理服务。testFn 为连接测试分发函数（由能力域注册表提供）。
func NewService(s store.Store, testFn func(context.Context, *ConnConfig) error, key MasterKey) *Service {
	return &Service{store: s, test: testFn, key: key}
}

// OnChange 注册连接变更回调（保存、删除后触发，参数为连接 ID）。
func (svc *Service) OnChange(fn func(id string)) {
	if fn != nil {
		svc.onChange = append(svc.onChange, fn)
	}
}

func (svc *Service) notifyChange(id string) {
	for _, fn := range svc.onChange {
		fn(id)
	}
}

// List 返回全部连接（密码已解密为明文，仅用于内存/返回给前端）。
func (svc *Service) List() ([]*ConnConfig, error) {
	records, err := svc.store.ListConnections()
	if err != nil {
		return nil, err
	}
	// 批量加载数据库扩展配置，避免 N+1
	dbMap := map[string]*store.DBConnectionRecord{}
	if recs, err := svc.store.ListDBConnections(); err == nil {
		for _, d := range recs {
			dbMap[d.ConnectionID] = d
		}
	}
	groupNames := map[string]string{}
	if gs, err := svc.store.ListGroups(); err == nil {
		for _, g := range gs {
			groupNames[g.ID] = g.Name
		}
	}
	out := make([]*ConnConfig, 0, len(records))
	for _, r := range records {
		cfg := svc.toConfig(r, dbMap[r.ID])
		if name, ok := groupNames[cfg.GroupID]; ok {
			cfg.Group = name
		}
		out = append(out, cfg)
	}
	return out, nil
}

// Get 按 ID 返回连接。
func (svc *Service) Get(id string) (*ConnConfig, error) {
	r, err := svc.store.GetConnection(id)
	if err != nil {
		return nil, err
	}
	var db *store.DBConnectionRecord
	if r.Category == string(CategoryDatabase) {
		db, _ = svc.store.GetDBConnection(id)
	}
	return svc.toConfig(r, db), nil
}

// Save 保存连接（新增或更新），密码加密后落库。
// 数据库类：connection 仅存元信息（category=database），连接信息存 db_connection。
func (svc *Service) Save(cfg *ConnConfig) error {
	if cfg.ID == "" {
		cfg.ID = newID()
	}
	// 更新时先在服务端合并敏感字段：请求里留空或回传掩码占位符表示"沿用已保存值"，
	// 只有 ClearSecrets 显式列出（或提交了新的非空值）才会改变/清除密钥。
	// 必须在加密落库之前执行，保证空值与占位符永远不会覆盖或加密已存密钥。
	existing, err := svc.loadExisting(cfg.ID)
	if err != nil {
		return err
	}
	svc.mergeSecrets(cfg, existing)
	if cfg.Category == "" {
		cfg.Category = CategoryOf(cfg.Type)
	}
	now := time.Now().UTC()
	if cfg.CreatedAt.IsZero() {
		cfg.CreatedAt = now
	}
	cfg.UpdatedAt = now

	isDB := cfg.Category == CategoryDatabase

	// 分组：GroupID 优先；否则按名称查找/创建；都没有则归默认分组
	if cfg.GroupID == "" {
		if cfg.Group != "" {
			if g, err := svc.store.GetGroupByName(cfg.Group); err == nil {
				cfg.GroupID = g.ID
			} else {
				ng := &store.GroupRecord{
					ID:        "g_" + newID(),
					Name:      cfg.Group,
					CreatedAt: now,
					UpdatedAt: now,
				}
				if err := svc.store.SaveGroup(ng); err != nil {
					return err
				}
				cfg.GroupID = ng.ID
			}
		} else {
			cfg.GroupID = store.DefaultGroupID
		}
	}
	if g, err := svc.store.GetGroup(cfg.GroupID); err == nil {
		cfg.Group = g.Name
	}

	enc, err := EncryptPassword(svc.key, cfg.Password)
	if err != nil {
		return err
	}
	sshEnc, err := EncryptPassword(svc.key, cfg.SSHPass)
	if err != nil {
		return err
	}
	tagsJSON, _ := json.Marshal(cfg.Tags)
	// extra 里的敏感键（OAuth token/secret、Schema Registry 密码）加密后再落库。
	extraJSON, _ := json.Marshal(svc.sealExtra(cfg.Extra))

	// 数据库类的连接信息存在 db_connection，主表连接字段留空；非数据库直接存主表
	recordType := string(cfg.Type)
	host, port, user, passEnc, database := cfg.Host, cfg.Port, cfg.User, enc, cfg.Database
	if isDB {
		recordType = string(CategoryDatabase)
		host, port, user, passEnc, database = "", 0, "", "", ""
	}

	if err := svc.store.SaveConnection(&store.ConnRecord{
		ID:          cfg.ID,
		Name:        cfg.Name,
		Category:    string(cfg.Category),
		Type:        recordType,
		Host:        host,
		Port:        port,
		User:        user,
		PasswordEnc: passEnc,
		Database:    database,
		GroupID:     cfg.GroupID,
		GroupName:   cfg.Group,
		TagsJSON:    string(tagsJSON),
		ExtraJSON:   string(extraJSON),
		SSHHost:     cfg.SSHHost,
		SSHPort:     cfg.SSHPort,
		SSHUser:     cfg.SSHUser,
		SSHPassEnc:  sshEnc,
		// SSLJSON 非数据库连接的 TLS 配置（Redis / MongoDB / ES / Kafka / RabbitMQ / ZooKeeper）
		SSLJSON: func() string {
			if isDB {
				return "{}"
			}
			return svc.encryptJSON(cfg.SSL)
		}(),
		ReadOnly:    cfg.ReadOnly,
		CreatedAt:   cfg.CreatedAt,
		UpdatedAt:   cfg.UpdatedAt,
	}); err != nil {
		return err
	}

	if isDB {
		err = svc.store.SaveDBConnection(&store.DBConnectionRecord{
			ConnectionID:     cfg.ID,
			DBType:           string(cfg.Type),
			Host:             cfg.Host,
			Port:             cfg.Port,
			User:             cfg.User,
			PasswordEnc:      enc,
			Database:         cfg.Database,
			RememberPassword: cfg.RememberPassword,
			ReadOnly:         cfg.ReadOnly,
			SSLJSON:          svc.encryptJSON(cfg.SSL),
			HTTPJSON:         svc.encryptJSON(cfg.HTTP),
			AdvancedJSON:     marshalOrEmpty(cfg.Advanced),
			CreatedAt:        cfg.CreatedAt,
			UpdatedAt:        cfg.UpdatedAt,
		})
	} else {
		// 非数据库：清理可能残留的 db_connection（类型由数据库改为其他时）
		_ = svc.store.DeleteDBConnection(cfg.ID)
	}
	if err != nil {
		return err
	}
	svc.notifyChange(cfg.ID)
	return nil
}

// Delete 删除连接（同时清理数据库扩展配置）。
func (svc *Service) Delete(id string) error {
	_ = svc.store.DeleteDBConnection(id)
	if err := svc.store.DeleteConnection(id); err != nil {
		return err
	}
	svc.notifyChange(id)
	return nil
}

// Test 通过注入的连接测试分发函数测试连接。
// 带已保存连接 ID 且密钥留空/为占位符时，会临时合并服务端已保存的密钥（含 extra 敏感键）
// 用于本次测试；合并结果只存在于本次调用的内存副本中，绝不会写回存储。
func (svc *Service) Test(ctx context.Context, cfg *ConnConfig) error {
	existing, err := svc.loadExisting(cfg.ID)
	if err != nil {
		return err
	}
	svc.mergeSecrets(cfg, existing)
	return svc.test(ctx, cfg)
}

// toConfig 将持久化记录转换为带明文密码的配置对象（数据库类合并 db_connection）。
func (svc *Service) toConfig(r *store.ConnRecord, db *store.DBConnectionRecord) *ConnConfig {
	sshPass, _ := DecryptPassword(svc.key, r.SSHPassEnc)
	var tags []string
	_ = json.Unmarshal([]byte(r.TagsJSON), &tags)
	var extra map[string]string
	_ = json.Unmarshal([]byte(r.ExtraJSON), &extra)
	extra = svc.openExtra(extra)

	cfg := &ConnConfig{
		ID:        r.ID,
		Name:      r.Name,
		Category:  ConnCategory(r.Category),
		Type:      ConnType(r.Type),
		Host:      r.Host,
		Port:      r.Port,
		User:      r.User,
		Database:  r.Database,
		GroupID:   r.GroupID,
		Group:     r.GroupName,
		Tags:      tags,
		Extra:     extra,
		SSHHost:   r.SSHHost,
		SSHPort:   r.SSHPort,
		SSHUser:   r.SSHUser,
		SSHPass:   sshPass,
		ReadOnly:  r.ReadOnly,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}

	if r.Category == string(CategoryDatabase) {
		// 数据库类：从独立表合并连接信息与扩展配置
		if db != nil {
			cfg.Type = ConnType(db.DBType)
			cfg.Host = db.Host
			cfg.Port = db.Port
			cfg.User = db.User
			cfg.Database = db.Database
			cfg.Password, _ = DecryptPassword(svc.key, db.PasswordEnc)
			cfg.RememberPassword = db.RememberPassword
			cfg.ReadOnly = db.ReadOnly
			if db.SSLJSON != "" && db.SSLJSON != "null" {
				var ssl SSLConfig
				if svc.decryptJSON(db.SSLJSON, &ssl) {
					cfg.SSL = &ssl
				}
			}
			if db.HTTPJSON != "" && db.HTTPJSON != "null" {
				var http HTTPConfig
				if svc.decryptJSON(db.HTTPJSON, &http) {
					cfg.HTTP = &http
				}
			}
			if db.AdvancedJSON != "" && db.AdvancedJSON != "null" {
				var adv AdvancedConfig
				if json.Unmarshal([]byte(db.AdvancedJSON), &adv) == nil {
					cfg.Advanced = &adv
				}
			}
		}
	} else {
		cfg.Password, _ = DecryptPassword(svc.key, r.PasswordEnc)
		// 非数据库连接（Redis / MongoDB / ES / Kafka / RabbitMQ / ZooKeeper）的 TLS 配置存主表
		if r.SSLJSON != "" && r.SSLJSON != "null" && r.SSLJSON != "{}" {
			var ssl SSLConfig
			if svc.decryptJSON(r.SSLJSON, &ssl) {
				cfg.SSL = &ssl
			}
		}
	}

	// 兼容旧数据：category 为空时按 type 推导
	if cfg.Category == "" {
		cfg.Category = CategoryOf(cfg.Type)
	}
	return cfg
}

// ListGroups 返回全部分组。
func (svc *Service) ListGroups() ([]*store.GroupRecord, error) {
	return svc.store.ListGroups()
}

// UpdateGroup 重命名分组。
func (svc *Service) UpdateGroup(id, name string) (*store.GroupRecord, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("分组名称不能为空")
	}
	g, err := svc.store.GetGroup(id)
	if err != nil {
		return nil, err
	}
	g.Name = name
	g.UpdatedAt = time.Now().UTC()
	if err := svc.store.SaveGroup(g); err != nil {
		return nil, err
	}
	return g, nil
}

// CreateGroup 新建分组（parentID 为空表示根级）。
func (svc *Service) CreateGroup(name, parentID string) (*store.GroupRecord, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("分组名称不能为空")
	}
	now := time.Now().UTC()
	g := &store.GroupRecord{
		ID:        "g_" + newID(),
		ParentID:  parentID,
		Name:      name,
		Sort:      svc.nextGroupSort(parentID),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := svc.store.SaveGroup(g); err != nil {
		return nil, err
	}
	return g, nil
}

// nextGroupSort 取同级最大排序号 +1，让新建分组排在最后。
// 取不到（查询失败）时回落 0，不影响建组。
func (svc *Service) nextGroupSort(parentID string) int {
	groups, err := svc.store.ListGroups()
	if err != nil {
		return 0
	}
	max := -1
	for _, g := range groups {
		if g.ParentID == parentID && g.Sort > max {
			max = g.Sort
		}
	}
	return max + 1
}

// ReorderGroups 保存拖拽后的同级顺序：ids 为同级分组的完整先后顺序。
func (svc *Service) ReorderGroups(parentID string, ids []string) error {
	if len(ids) == 0 {
		return errors.New("分组顺序不能为空")
	}
	// 只接受属于该父级的分组，避免前端传错把别的层也改了
	groups, err := svc.store.ListGroups()
	if err != nil {
		return err
	}
	valid := make(map[string]bool, len(groups))
	for _, g := range groups {
		if g.ParentID == parentID {
			valid[g.ID] = true
		}
	}
	for _, id := range ids {
		if !valid[id] {
			return fmt.Errorf("分组 %s 不属于该层级", id)
		}
	}
	for _, g := range groups {
		if g.ParentID == parentID && !contains(ids, g.ID) {
			return errors.New("分组顺序不完整，请刷新后重试")
		}
	}
	return svc.store.ReorderGroups(parentID, ids)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// DeleteGroup 删除分组（默认分组不可删；有子分组或连接时禁止删除）。
func (svc *Service) DeleteGroup(id string) error {
	if id == store.DefaultGroupID {
		return errors.New("默认分组不可删除")
	}
	// 有子分组 → 禁止
	groups, err := svc.store.ListGroups()
	if err != nil {
		return err
	}
	for _, g := range groups {
		if g.ParentID == id {
			return errors.New("该分组下还有子分组，请先删除子分组")
		}
	}
	// 有连接 → 禁止
	n, err := svc.store.CountConnectionsInGroup(id)
	if err != nil {
		return err
	}
	if n > 0 {
		return errors.New("该分组下还有连接，请先移出连接")
	}
	return svc.store.DeleteGroup(id)
}

// newID 生成雪花 ID（十进制字符串，保持 API 兼容）。
// 生成失败时回退到随机 hex，保证业务不中断。
func newID() string {
	if id, err := idgen.Next(); err == nil {
		return strconv.FormatInt(id, 10)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// marshalOrEmpty 序列化为 JSON；nil 时返回 "{}"。
func marshalOrEmpty(v any) string {
	if v == nil {
		return "{}"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// encryptJSON 序列化并 AES-GCM 加密（用于含私钥/密码的 SSL、HTTP 配置）；nil 返回 "{}"。
func (svc *Service) encryptJSON(v any) string {
	if v == nil {
		return "{}"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	enc, err := EncryptPassword(svc.key, string(b))
	if err != nil {
		return "{}"
	}
	return enc
}

// decryptJSON 解密并反序列化；兼容旧版明文 JSON。
func (svc *Service) decryptJSON(raw string, out any) bool {
	if raw == "" || raw == "null" {
		return false
	}
	plain := raw
	if dec, err := DecryptPassword(svc.key, raw); err == nil {
		plain = dec
	}
	return json.Unmarshal([]byte(plain), out) == nil
}

// extraSecretPrefix 标记 extra 中已加密的敏感值；没有前缀的旧数据按明文读取（向后兼容）。
const extraSecretPrefix = "enc:v1:"

// sealExtra 返回 extra 的副本，其中敏感键的非空值用主密钥加密并加上前缀。
func (svc *Service) sealExtra(extra map[string]string) map[string]string {
	if extra == nil {
		return nil
	}
	out := make(map[string]string, len(extra))
	for k, v := range extra {
		if IsSensitiveExtraKey(k) && v != "" {
			if enc, err := EncryptPassword(svc.key, v); err == nil {
				v = extraSecretPrefix + enc
			} else {
				// 加密失败时绝不能回退成明文落库，直接丢弃该值。
				v = ""
			}
		}
		out[k] = v
	}
	return out
}

// openExtra 解密 extra 中带前缀的敏感值；旧版明文值保持原样。
// 解密失败的损坏值按空值处理，不把密文透传给能力域当作密钥使用。
func (svc *Service) openExtra(extra map[string]string) map[string]string {
	if extra == nil {
		return nil
	}
	for k, v := range extra {
		if !IsSensitiveExtraKey(k) || !strings.HasPrefix(v, extraSecretPrefix) {
			continue
		}
		plain, err := DecryptPassword(svc.key, strings.TrimPrefix(v, extraSecretPrefix))
		if err != nil {
			extra[k] = ""
			continue
		}
		extra[k] = plain
	}
	return extra
}

// loadExisting 读取已保存连接；不存在（sql.ErrNoRows）时返回 (nil, nil)。
// 其它存储错误必须原样返回，避免在无法确认旧密钥时把留空字段当作清除处理。
func (svc *Service) loadExisting(id string) (*ConnConfig, error) {
	if id == "" {
		return nil, nil
	}
	cfg, err := svc.Get(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return cfg, nil
}

// resolveSecret 按契约决定敏感字段最终值：
//   - 请求提交了非空且非占位符的值 → 使用新值（即使同时被列入 ClearSecrets，新值优先）；
//   - 请求为空或仅含掩码占位符 → 未列出清除时沿用已保存值，列出清除时置空；
//   - 新连接（saved 为空）提交占位符 → 置空，绝不加密存入。
func resolveSecret(incoming, saved string, cleared bool) string {
	if incoming == "" || IsSecretPlaceholder(incoming) {
		if cleared {
			return ""
		}
		return saved
	}
	return incoming
}

// mergeSecrets 把服务端已保存的密钥合并进 cfg（更新保存与测试共用同一契约），
// 并消费掉只属于请求的 ClearSecrets/SecretsSet 字段。
func (svc *Service) mergeSecrets(cfg, existing *ConnConfig) {
	clear := func(name string) bool { return cfg.ShouldClearSecret(name) }
	var saved *ConnConfig
	if existing != nil {
		saved = existing
	} else {
		saved = &ConnConfig{}
	}

	cfg.Password = resolveSecret(cfg.Password, saved.Password, clear("password"))
	cfg.SSHPass = resolveSecret(cfg.SSHPass, saved.SSHPass, clear("sshPass"))

	if cfg.SSL != nil {
		savedKey := ""
		if saved.SSL != nil {
			savedKey = saved.SSL.Key
		}
		cfg.SSL.Key = resolveSecret(cfg.SSL.Key, savedKey, clear("sslKey"))
	}
	if cfg.HTTP != nil {
		savedPass := ""
		if saved.HTTP != nil {
			savedPass = saved.HTTP.Password
		}
		cfg.HTTP.Password = resolveSecret(cfg.HTTP.Password, savedPass, clear("httpPassword"))
	}
	for _, k := range SensitiveExtraKeys {
		incoming := ""
		if cfg.Extra != nil {
			incoming = cfg.Extra[k]
		}
		savedVal := ""
		if saved.Extra != nil {
			savedVal = saved.Extra[k]
		}
		merged := resolveSecret(incoming, savedVal, clear("extra:"+k))
		if merged == "" {
			if cfg.Extra != nil {
				// 保留键名并置空：响应里仍能通过 SecretsSet 看出该键是否曾设置，
				// 前端重新保存时也会继续传递这个键。
				if _, ok := cfg.Extra[k]; ok {
					cfg.Extra[k] = ""
				}
			}
			continue
		}
		if cfg.Extra == nil {
			cfg.Extra = map[string]string{}
		}
		cfg.Extra[k] = merged
	}
	cfg.ClearSecrets = nil
	cfg.SecretsSet = nil
}
