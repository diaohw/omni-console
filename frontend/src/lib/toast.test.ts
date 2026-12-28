import { describe, it, expect } from "vitest";
import { errText, statusText } from "./toast";

/** 构造一个最小可用的 axios 风格错误 */
function axiosErr(status: number, error?: string) {
  return {
    response: {
      status,
      data: error === undefined ? {} : { error },
    },
    message: "Request failed",
  };
}

describe("errText", () => {
  it("业务错误原文照常透出", () => {
    expect(errText(axiosErr(400, "连接名称不能为空"))).toBe("连接名称不能为空");
  });

  it("不透出驱动/存储层原文", () => {
    const text = errText(axiosErr(404, "sql: no rows in result set"));
    expect(text).not.toContain("no rows");
    expect(text).toContain("不存在");
  });

  it("pq / mysql 前缀的驱动原文同样被替换", () => {
    expect(errText(axiosErr(500, "pq: relation \"t\" does not exist"))).not.toContain("pq:");
    expect(errText(axiosErr(500, "mysql: bad connection"))).not.toContain("mysql:");
  });

  it("没有服务端文案时按状态码翻译", () => {
    expect(errText(axiosErr(403))).toContain("权限");
    expect(errText(axiosErr(404))).toContain("不存在");
  });

  it("网络层错误给出可读提示", () => {
    expect(errText({ code: "ERR_NETWORK", message: "Network Error" })).toContain("引擎");
  });
});

describe("statusText", () => {
  it("未知状态码回落到通用文案", () => {
    expect(statusText(599)).toContain("599");
  });
});
