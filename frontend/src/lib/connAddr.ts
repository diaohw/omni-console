import type { ConnConfig } from "../types";

/** 该段是否已自带端口：host:9092 / [::1]:9092，注意裸 IPv6 的 ::1 不算 */
export const hasPort = (part: string) =>
  /^\[[^\]]*\]:\d+$/.test(part) || /^[^:[\]]+:\d+$/.test(part);

/** 逗号（含中文逗号）、分号、空白都当分隔符 */
export const splitHosts = (host: string) => (host ?? "").split(/[,;，；\s]+/).filter(Boolean);

/**
 * 给没写端口的地址补上默认端口，已有端口的原样保留。
 *
 * Kafka 允许把多个 broker 写在 host 里，且每个 broker 可以带自己的端口，
 * 这种规则下「整串 host 再拼一次端口」会拼出 host1:9092,host2:9093:9092 这种错地址，
 * 所以到处统一走这个函数逐段处理，和后端 brokersOf 的规则保持一致。
 */
export function hostWithPorts(host: string, port: number, sep = ", "): string {
  const raw = (host ?? "").trim();
  const parts = splitHosts(raw);
  if (parts.length === 0) return `${raw}:${port}`;
  return parts.map((p) => (hasPort(p) ? p : `${p}:${port}`)).join(sep);
}

/**
 * host:port[/database] 的统一拼接。
 *
 * Redis 的 database 是库序号，默认库 0 不显示（否则到处出现 127.0.0.1:6379/0）。
 */
export function connAddr(conn: Pick<ConnConfig, "host" | "port" | "database">): string {
  const target = hostWithPorts(conn.host, conn.port);
  const db = conn.database;
  const showDb = db !== undefined && db !== null && db !== "" && String(db) !== "0";
  return `${target}${showDb ? `/${db}` : ""}`;
}
