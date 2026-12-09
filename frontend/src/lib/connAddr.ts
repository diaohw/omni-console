import type { ConnConfig } from "../types";

/**
 * host:port[/database] 的统一拼接。
 * Redis 的 database 是库序号，默认库 0 不显示（否则到处出现 127.0.0.1:6379/0）。
 */
export function connAddr(conn: Pick<ConnConfig, "host" | "port" | "database">): string {
  const db = conn.database;
  const showDb = db !== undefined && db !== null && db !== "" && String(db) !== "0";
  return `${conn.host}:${conn.port}${showDb ? `/${db}` : ""}`;
}