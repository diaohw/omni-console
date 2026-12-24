package dialect

// Supports 描述方言支持的对象能力，供前端决定树里显示哪些节点、工具栏开放哪些动作。
type Supports struct {
	Schema    bool `json:"schema"`    // 是否有「模式」层
	View      bool `json:"view"`      // 普通视图
	Matview   bool `json:"matview"`   // 物化视图
	Function  bool `json:"function"`  // 函数
	Procedure bool `json:"procedure"` // 存储过程
	Trigger   bool `json:"trigger"`   // 触发器
	Check     bool `json:"check"`     // 检查约束
	UserMgr   bool `json:"userMgr"`   // 用户/权限管理
	DDL       bool `json:"ddl"`       // 结构变更（设计表）
	Query     bool `json:"query"`     // SQL 查询/执行
	// 工作台动作能力（Capability Manifest 扩展）：页面只按能力开关展示动作，不再散落 dbType 判断。
	TableDataEdit bool `json:"tableDataEdit"` // 表数据增删改
	DataTransfer  bool `json:"dataTransfer"`  // 库级导入/导出/传输
	Diagram       bool `json:"diagram"`       // ER 图
	SchemaDoc     bool `json:"schemaDoc"`     // 结构文档导出
}

// Capability 单个方言的能力描述。
type Capability struct {
	Type     string            `json:"type"`
	Label    string            `json:"label"`
	Category string            `json:"category"` // database / nosql / timeseries / middleware / ssh
	Supports Supports          `json:"supports"`
	Labels   map[string]string `json:"labels,omitempty"` // 覆盖默认节点名，如 procedure→存储过程
	// Quote 标识符引用风格：backtick（反引号，MySQL） / double（双引号，PG/达梦）
	Quote string `json:"quote"`
}

// Capabilities 按「大类 → 类型」两层组织，便于前端按连接类型直接取用。
// 新增方言时只需在这里加一条，前端无需改动。
var Capabilities = map[string]map[string]Capability{
	"database": {
		"postgresql": {
			Type:     "postgresql",
			Label:    "PostgreSQL",
			Category: "database",
			Supports: Supports{
				Schema: true, View: true, Matview: true, Function: true,
				Procedure: true, Trigger: true, Check: true, UserMgr: true,
				DDL: true, Query: true,
				TableDataEdit: true, DataTransfer: true, Diagram: true, SchemaDoc: true,
			},
			Labels: map[string]string{"schema": "模式", "function": "函数"},
			Quote:  "double",
		},
		"mysql": {
			Type:     "mysql",
			Label:    "MySQL",
			Category: "database",
			Supports: Supports{
				Schema: false, View: true, Matview: false, Function: true,
				Procedure: true, Trigger: true, Check: true, UserMgr: true,
				DDL: true, Query: true,
				TableDataEdit: true, DataTransfer: true, Diagram: true, SchemaDoc: true,
			},
			Labels: map[string]string{"procedure": "存储过程"},
			Quote:  "backtick",
		},
		"dm": {
			Type:     "dm",
			Label:    "达梦",
			Category: "database",
			Supports: Supports{
				// 达梦是「单库 + 多模式」模型，模式层对应 Oracle 的 schema
				Schema: true, View: true, Matview: false, Function: true,
				Procedure: true, Trigger: true, Check: true, UserMgr: true,
				DDL: true, Query: true,
				TableDataEdit: true, DataTransfer: true, Diagram: true, SchemaDoc: true,
			},
			Labels: map[string]string{"schema": "模式", "function": "函数"},
			Quote:  "double",
		},
		"clickhouse": {
			Type:     "clickhouse",
			Label:    "ClickHouse",
			Category: "database",
			Supports: Supports{
				// ClickHouse 一个实例多个库（database），库下没有模式层；无外键/触发器/检查约束/存储过程
				Schema: false, View: true, Matview: true, Function: true,
				Procedure: false, Trigger: false, Check: false, UserMgr: true,
				DDL: true, Query: true,
				TableDataEdit: true, DataTransfer: true, Diagram: true, SchemaDoc: true,
			},
			Labels: map[string]string{"function": "函数", "matview": "物化视图"},
			Quote:  "backtick",
		},
	},

	"nosql": {
		"redis": {
			Type:     "redis",
			Label:    "Redis",
			Category: "nosql",
			Supports: Supports{},
			Labels:   map[string]string{},
		},
		"mongodb": {
			Type:     "mongodb",
			Label:    "MongoDB",
			Category: "nosql",
			Supports: Supports{},
			Labels:   map[string]string{},
		},
		"elasticsearch": {
			Type:     "elasticsearch",
			Label:    "Elasticsearch",
			Category: "nosql",
			Supports: Supports{},
			Labels:   map[string]string{},
		},
	},

	"timeseries": {
		"influxdb": {
			Type:     "influxdb",
			Label:    "InfluxDB",
			Category: "timeseries",
			Supports: Supports{},
			Labels:   map[string]string{},
		},
	},

	"middleware": {
		"kafka": {
			Type:     "kafka",
			Label:    "Kafka",
			Category: "middleware",
			Supports: Supports{},
			Labels:   map[string]string{},
		},
		"rabbitmq": {
			Type:     "rabbitmq",
			Label:    "RabbitMQ",
			Category: "middleware",
			Supports: Supports{},
			Labels:   map[string]string{},
		},
		"rocketmq": {
			Type:     "rocketmq",
			Label:    "RocketMQ",
			Category: "middleware",
			Supports: Supports{},
			Labels:   map[string]string{},
		},
		"mqtt": {
			Type:     "mqtt",
			Label:    "MQTT",
			Category: "middleware",
			Supports: Supports{},
			Labels:   map[string]string{},
		},
		"zookeeper": {
			Type:     "zookeeper",
			Label:    "ZooKeeper",
			Category: "middleware",
			Supports: Supports{},
			Labels:   map[string]string{},
		},
	},

	"ssh": {
		"ssh": {
			Type:     "ssh",
			Label:    "SSH / SFTP",
			Category: "ssh",
			Supports: Supports{},
			Labels:   map[string]string{},
		},
	},
}

// CapabilityOf 按类型取能力；未知类型返回全 false。
func CapabilityOf(typ string) Capability {
	for _, group := range Capabilities {
		if c, ok := group[typ]; ok {
			return c
		}
	}
	return Capability{Type: typ, Supports: Supports{}, Labels: map[string]string{}}
}
