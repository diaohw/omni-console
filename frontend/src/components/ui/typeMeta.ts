import type { LucideIcon } from "lucide-react";
import { Database, MessageSquare, FolderTree, Terminal } from "lucide-react";
import mysqlSvg from "../../assets/brands/mysql.svg";
import postgresqlSvg from "../../assets/brands/postgresql.svg";
import clickhouseSvg from "../../assets/brands/clickhouse.svg";
import redisSvg from "../../assets/brands/redis.svg";
import mongodbSvg from "../../assets/brands/mongodb.svg";
import elasticsearchSvg from "../../assets/brands/elasticsearch.svg";
import influxdbSvg from "../../assets/brands/influxdb.svg";
import kafkaSvg from "../../assets/brands/apachekafka.svg";
import rabbitmqSvg from "../../assets/brands/rabbitmq.svg";
import rocketmqSvg from "../../assets/brands/rocketmq.svg";
import mqttSvg from "../../assets/brands/mqtt.svg";

/**
 * 能力域的图标与配色单一来源。
 * 品牌图标来自 Simple Icons（本地打包，不走 CDN，桌面端离线可用），
 * 用 CSS mask 上色，因此同一份 SVG 能按亮/暗主题取不同明度的品牌色。
 * 达梦、ZooKeeper、SSH 没有官方图形，退回线性图标。
 */
export type TypeMeta = {
  /** 兜底线性图标 */
  icon: LucideIcon;
  label: string;
  /** 亮色主题下的品牌色 */
  color: string;
  /** 暗色主题下的品牌色（同色相提亮，保证在深底上可辨） */
  colorDark: string;
  /** 品牌 SVG 资源；没有则为空，回退到 icon */
  brand?: string;
  route: string;
};

export const TYPE_META: Record<string, TypeMeta> = {
  mysql: {
    icon: Database,
    label: "MySQL",
    color: "#4479A1",
    colorDark: "#6BA6C9",
    brand: mysqlSvg,
    route: "sql",
  },
  postgresql: {
    icon: Database,
    label: "PostgreSQL",
    color: "#4169E1",
    colorDark: "#7C9BF0",
    brand: postgresqlSvg,
    route: "sql",
  },
  clickhouse: {
    icon: Database,
    label: "ClickHouse",
    color: "#D4A800",
    colorDark: "#FFCC01",
    brand: clickhouseSvg,
    route: "sql",
  },
  dm: {
    icon: Database,
    label: "达梦",
    color: "#4F46E5",
    colorDark: "#8B8FF5",
    route: "sql",
  },
  database: {
    icon: Database,
    label: "数据库",
    color: "#4479A1",
    colorDark: "#6BA6C9",
    route: "sql",
  },
  redis: {
    icon: Database,
    label: "Redis",
    color: "#DC382D",
    colorDark: "#F0736A",
    brand: redisSvg,
    route: "redis",
  },
  mongodb: {
    icon: Database,
    label: "MongoDB",
    color: "#47A248",
    colorDark: "#5FCB60",
    brand: mongodbSvg,
    route: "mongo",
  },
  elasticsearch: {
    icon: Database,
    label: "Elasticsearch",
    color: "#005571",
    colorDark: "#2CA9CF",
    brand: elasticsearchSvg,
    route: "es",
  },
  influxdb: {
    icon: Database,
    label: "InfluxDB",
    color: "#22ADF6",
    colorDark: "#5BC4FA",
    brand: influxdbSvg,
    route: "influxdb",
  },
  timeseries: {
    icon: Database,
    label: "时序数据库",
    color: "#22ADF6",
    colorDark: "#5BC4FA",
    brand: influxdbSvg,
    route: "influxdb",
  },
  kafka: {
    icon: MessageSquare,
    label: "Kafka",
    color: "#231F20",
    colorDark: "#C3CAD6",
    brand: kafkaSvg,
    route: "kafka",
  },
  rabbitmq: {
    icon: MessageSquare,
    label: "RabbitMQ",
    color: "#FF6600",
    colorDark: "#FF8A3D",
    brand: rabbitmqSvg,
    route: "rabbitmq",
  },
  rocketmq: {
    icon: MessageSquare,
    label: "RocketMQ",
    color: "#DC4F2E",
    colorDark: "#F07A5A",
    brand: rocketmqSvg,
    route: "rocketmq",
  },
  mqtt: {
    icon: MessageSquare,
    label: "MQTT",
    color: "#7A4FA0",
    colorDark: "#A987D0",
    brand: mqttSvg,
    route: "mqtt",
  },
  mq: {
    icon: MessageSquare,
    label: "消息队列",
    color: "#64748B",
    colorDark: "#94A3B8",
    route: "mq",
  },
  zookeeper: {
    icon: FolderTree,
    label: "ZooKeeper",
    color: "#B58900",
    colorDark: "#EAB308",
    route: "zk",
  },
  ssh: {
    icon: Terminal,
    label: "SSH",
    color: "#64748B",
    colorDark: "#94A3B8",
    route: "terminal",
  },
};

export function typeMeta(type?: string): TypeMeta {
  return TYPE_META[type ?? ""] ?? TYPE_META.database;
}

/**
 * 连接该用哪个图标：优先具体类型（mysql/postgresql/dm…），
 * 没有专属条目时退回大类型（database/redis…）。
 * 这样 MySQL 与 PostgreSQL 同属 category=database，但图标各自不同。
 */
export function connIconType(conn: { type?: string; category?: string }): string {
  const t = conn.type ?? "";
  if (TYPE_META[t]) return t;
  return conn.category ?? t;
}

/** 新建连接时可选的大类（顺序即展示顺序，与侧栏分组一致） */
export const CATEGORY_OPTIONS: { value: string; label: string }[] = [
  { value: "database", label: "数据库" },
  { value: "timeseries", label: "时序数据库" },
  { value: "redis", label: "Redis" },
  { value: "mongodb", label: "MongoDB" },
  { value: "elasticsearch", label: "Elasticsearch" },
  { value: "mq", label: "消息队列" },
  { value: "zookeeper", label: "ZooKeeper" },
  { value: "ssh", label: "SSH" },
];

/** 消息队列大类下的具体子类（后续 RocketMQ / MQTT 在此处追加），各 broker 工作台与后端实现保持独立 */
export const MQ_SUBTYPES: { label: string; value: string }[] = [
  { label: "Kafka", value: "kafka" },
  { label: "RabbitMQ", value: "rabbitmq" },
  { label: "RocketMQ", value: "rocketmq" },
  { label: "MQTT", value: "mqtt" },
];

/** 路由段 → 域名称（面包屑、标题用） */
export const ROUTE_LABEL: Record<string, string> = {
  sql: "SQL 工作台",
  redis: "Redis",
  mongo: "MongoDB",
  es: "Elasticsearch",
  influxdb: "InfluxDB",
  kafka: "Kafka",
  rabbitmq: "RabbitMQ",
  rocketmq: "RocketMQ",
  mqtt: "MQTT",
  zk: "ZooKeeper",
  terminal: "SSH 终端",
  connections: "连接管理",
  settings: "设置",
};
