export type ConnType =
  | "mysql"
  | "postgresql"
  | "clickhouse"
  | "dm"
  | "redis"
  | "mongodb"
  | "elasticsearch"
  | "influxdb"
  | "kafka"
  | "rabbitmq"
  | "rocketmq"
  | "mqtt"
  | "zookeeper"
  | "ssh";

export interface SSLConfig {
  enabled: boolean;
  mode: string; // disable / require / verify-ca / verify-full
  ca?: string; // CA 证书（PEM 内容）
  caName?: string; // CA 文件名（展示）
  cert?: string; // 客户端证书（PEM 内容）
  certName?: string;
  key?: string; // 客户端私钥（PEM 内容，加密落库）
  keyName?: string;
}

export interface HTTPConfig {
  enabled: boolean;
  host?: string;
  port?: number;
  user?: string;
  password?: string;
}

export interface AdvancedConfig {
  charset?: string;
  connectTimeout?: number;
  readTimeout?: number;
  writeTimeout?: number;
  keepalive?: number;
}

export interface GroupInfo {
  id: string;
  parentId?: string; // 父分组 ID（空 = 根级）
  name: string;
  sort?: number; // 同级排序号（后端持久化，拖拽排序写入）
  createdAt?: string;
  updatedAt?: string;
}

/** 服务端只告知敏感字段「是否已保存」，不回传明文（连接响应脱敏契约）。 */
export interface SecretPresence {
  password?: boolean;
  sshPass?: boolean;
  sslKey?: boolean;
  httpPassword?: boolean;
  extra?: string[];
}

export interface ConnConfig {
  id: string;
  name: string;
  groupId?: string; // 分组 ID（关联 connection_group）
  // 大类型：database / timeseries / redis / mongodb / elasticsearch / mq / zookeeper / ssh（mq 下细分 kafka / rabbitmq）
  category?: string;
  type: ConnType;
  host: string;
  port: number;
  user: string;
  password?: string;
  database?: string;
  group?: string;
  tags?: string[];
  sshHost?: string;
  sshPort?: number;
  sshUser?: string;
  sshPass?: string;
  extra?: Record<string, string>;
  // 数据库类专属（持久化于独立表 db_connection）
  rememberPassword?: boolean;
  /** 只读连接：后端拒绝一切非查询语句 */
  readOnly?: boolean;
  sshEnabled?: boolean; // SSH 隧道启用标记（前端 UI 用；未启用则不保存 SSH 字段）
  ssl?: SSLConfig;
  http?: HTTPConfig;
  advanced?: AdvancedConfig;
  /** 仅响应：各敏感字段是否已保存（值不会回传）。 */
  secretsSet?: SecretPresence;
  /**
   * 仅请求：显式清除已保存的敏感字段，避免「留空」被误解为删除。
   * 取值：password / sshPass / sslKey / httpPassword / extra:<key>。
   */
  clearSecrets?: string[];
  createdAt?: string;
  updatedAt?: string;
}

export interface TestResult {
  success: boolean;
  message: string;
  elapsedMs?: number;
}
