import { describe, expect, it } from "vitest";
import { extractConnId } from "./safety";

/**
 * 安全网关靠这个函数找「这次写操作属于哪个连接」：
 * 返回 undefined 就不会弹二次确认 —— 宁可多认，也不能漏认。
 */
describe("extractConnId", () => {
  it("兼容网关绝对路径与实例内相对路径", () => {
    expect(extractConnId("http://127.0.0.1:18000/api/database/abc123/query")).toBe("abc123");
    expect(extractConnId("/database/abc123/query")).toBe("abc123");
    expect(extractConnId("/api/redis/abc123/command")).toBe("abc123");
  });

  it("各类资源前缀都能识别", () => {
    const kinds = ["database", "redis", "mongo", "es", "influxdb", "kafka", "rabbitmq", "rocketmq", "mqtt", "zk", "ssh"];
    kinds.forEach((kind) => {
      expect(extractConnId(`/api/${kind}/id-1/x`)).toBe("id-1");
    });
  });

  it("识别带查询参数、锚点与多级子路径", () => {
    expect(extractConnId("/api/database/id-9/table/data?table=t1#a")).toBe("id-9");
    expect(extractConnId("http://h:18000/api/database/id-9/safety/confirm")).toBe("id-9");
  });

  it("URL 编码的 ID 会被解码", () => {
    expect(extractConnId("/api/database/a%20b/query")).toBe("a b");
  });

  it("不是连接级接口时返回 undefined（不触发二次确认）", () => {
    expect(extractConnId("/api/connections/health")).toBeUndefined();
    expect(extractConnId("/api/connections")).toBeUndefined();
    expect(extractConnId("/settings")).toBeUndefined();
    expect(extractConnId(undefined)).toBeUndefined();
    expect(extractConnId("")).toBeUndefined();
  });

  it("不会把普通路径段误当资源前缀", () => {
    expect(extractConnId("/api/mydatabase/abc/query")).toBeUndefined();
  });
});
