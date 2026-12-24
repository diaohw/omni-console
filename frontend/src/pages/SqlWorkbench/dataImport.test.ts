import { describe, expect, it } from "vitest";
import { splitSqlStatements } from "./dataImport";

/**
 * 拆分正确的意义：脚本按语句逐条执行，切多了会在字符串中间断掉（语法错），
 * 切少了会把整段当一条（驱动不允许多语句时直接失败）。
 */
describe("splitSqlStatements", () => {
  it("按分号拆分多条语句，并丢掉空段", () => {
    expect(splitSqlStatements("SELECT 1; SELECT 2;", "mysql")).toEqual(["SELECT 1", "SELECT 2"]);
    expect(splitSqlStatements(";; SELECT 1 ;;", "mysql")).toEqual(["SELECT 1"]);
    expect(splitSqlStatements("", "mysql")).toEqual([]);
    expect(splitSqlStatements("   \n\t ", "mysql")).toEqual([]);
  });

  it("字符串里的分号不切分", () => {
    const sql = "INSERT INTO t VALUES ('a;b', \"c;d\");";
    expect(splitSqlStatements(sql, "mysql")).toHaveLength(1);
  });

  it("MySQL 反斜杠转义的引号不会提前结束字符串", () => {
    const sql = String.raw`SELECT 'it\'s ; fine'; SELECT 2;`;
    expect(splitSqlStatements(sql, "mysql")).toHaveLength(2);
  });

  it("PostgreSQL 的 $$ 与 $tag$ 函数体不切分", () => {
    const sql = [
      "CREATE FUNCTION f() RETURNS void AS $$",
      "BEGIN",
      "  PERFORM 1;",
      "END;",
      "$$ LANGUAGE plpgsql;",
      "SELECT 1;",
    ].join("\n");
    expect(splitSqlStatements(sql, "postgresql")).toHaveLength(2);
  });

  it("MySQL 存储过程的 BEGIN…END 体内的分号不切分", () => {
    const sql = [
      "CREATE PROCEDURE p()",
      "BEGIN",
      "  UPDATE t SET a = 1;",
      "  UPDATE t SET b = 2;",
      "END;",
      "SELECT 1;",
    ].join("\n");
    expect(splitSqlStatements(sql, "mysql")).toHaveLength(2);
  });

  it("事务的 BEGIN; 不会被当成程序体开头", () => {
    const sql = "BEGIN;\nUPDATE t SET a = 1;\nCOMMIT;";
    expect(splitSqlStatements(sql, "mysql")).toHaveLength(3);
  });

  it("行注释与块注释里的分号不切分", () => {
    const sql = "-- 说明; 这里不是语句\n/* 块;注释 */\nSELECT 1;";
    const out = splitSqlStatements(sql, "mysql");
    expect(out).toHaveLength(1);
    expect(out[0]).toContain("SELECT 1");
  });

  it("去掉 BOM", () => {
    const out = splitSqlStatements("\uFEFFSELECT 1;", "mysql");
    expect(out).toEqual(["SELECT 1"]);
  });
});
