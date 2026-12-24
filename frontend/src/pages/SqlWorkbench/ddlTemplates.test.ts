import { describe, expect, it } from "vitest";
import { buildCreateTemplate } from "./ddlTemplates";

/**
 * 模板拼错的表现是「点了没反应 / 执行报语法错误」，在浏览器里查很慢，所以按方言钉住关键片段。
 */
describe("buildCreateTemplate", () => {
  it("MySQL 视图：反引号 + 库名.对象", () => {
    const sql = buildCreateTemplate("view", { type: "mysql", db: "shop" });
    expect(sql).toContain("CREATE OR REPLACE VIEW `shop`.`v_视图名` AS");
    expect(sql).toContain("FROM `shop`.`表名` AS t");
    expect(sql).toContain("WHERE t.id IS NOT NULL;");
  });

  it("MySQL 无库名时不带前缀", () => {
    const sql = buildCreateTemplate("view", { type: "mysql" });
    expect(sql).toContain("CREATE OR REPLACE VIEW `v_视图名` AS");
  });

  it("PostgreSQL 视图：双引号 + 模式优先、默认 public", () => {
    expect(buildCreateTemplate("view", { type: "postgresql", schema: "app" })).toContain(
      'CREATE OR REPLACE VIEW "app"."v_视图名" AS'
    );
    expect(buildCreateTemplate("view", { type: "postgresql" })).toContain(
      'CREATE OR REPLACE VIEW "public"."v_视图名" AS'
    );
  });

  it("PostgreSQL 存储过程：plpgsql + $$ 包裹", () => {
    const sql = buildCreateTemplate("procedure", { type: "postgresql", schema: "app" });
    expect(sql).toContain("LANGUAGE plpgsql");
    expect(sql).toContain("AS $$");
    expect(sql).toContain("$$;");
  });

  it("达梦存储过程：Oracle 风格 AS … BEGIN … END", () => {
    const sql = buildCreateTemplate("procedure", { type: "dm", schema: "SYSDBA" });
    expect(sql).toContain('CREATE OR REPLACE PROCEDURE "SYSDBA"."p_名称"(p_id IN INT) AS');
    expect(sql).toContain("END;");
    expect(sql).not.toContain("$$");
  });

  it("MySQL 存储过程不写 DELIMITER（驱动直连不需要）", () => {
    const sql = buildCreateTemplate("procedure", { type: "mysql", db: "shop" });
    expect(sql).toContain("CREATE PROCEDURE `shop`.`p_名称`(IN p_id INT)");
    // 注释里会提到「不要写 DELIMITER」，这里只要求没有任何 DELIMITER 语句
    expect(sql).not.toMatch(/^\s*DELIMITER/m);
  });

  it("ClickHouse 没有存储过程：给一句提示而不是无效模板", () => {
    const sql = buildCreateTemplate("procedure", { type: "clickhouse" });
    expect(sql).toContain("ClickHouse 没有存储过程");
    expect(sql).not.toContain("CREATE PROCEDURE");
  });
});
