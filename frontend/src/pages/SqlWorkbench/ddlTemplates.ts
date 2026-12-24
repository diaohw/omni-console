/**
 * 「新建视图 / 新建存储过程」写进 SQL 编辑器的骨架。
 *
 * 为什么不做「填表单 → 拼 SQL」的弹窗：视图各家语法基本一致，但存储过程差异极大
 * （MySQL 的 BEGIN…END、PostgreSQL 的 $$ plpgsql、达梦的 Oracle 式 AS…BEGIN…END，
 * ClickHouse 干脆没有存储过程）。表单会把方言差异藏起来，用户拿到一句语法错误更难查。
 * 给一份方言正确、可直接执行的骨架，改完名称和过程体自己跑，最可控。
 *
 * 抽成独立模块（而不是留在页面组件里）是为了能单独测：模板文字一旦拼错，
 * 表现是「点了没反应 / 执行报语法错误」，在浏览器里排查成本很高。
 */

export interface DdlTemplateCtx {
  /** 连接类型：mysql / postgresql / dm / clickhouse … */
  type?: string;
  /** 当前库，MySQL / ClickHouse 用来拼「库.对象」 */
  db?: string;
  /** 当前模式，PostgreSQL / 达梦用来拼「模式.对象」 */
  schema?: string;
}

/** 标识符引用：PostgreSQL / 达梦用双引号，MySQL / ClickHouse 用反引号 */
function quote(type: string, name: string): string {
  return type === "postgresql" || type === "dm" ? `"${name}"` : `\`${name}\``;
}

export function buildCreateTemplate(kind: "view" | "procedure", ctx: DdlTemplateCtx): string {
  const t = ctx.type || "mysql";
  const isPg = t === "postgresql";
  const isDm = t === "dm";
  const isCh = t === "clickhouse";
  const schema = ctx.schema || (isPg ? "public" : "");
  // PostgreSQL 不能跨库引用，只能「模式.对象」；其余用「库.对象」
  const prefix = isPg || isDm ? schema : ctx.db || "";
  const obj = (name: string) => (prefix ? `${quote(t, prefix)}.${quote(t, name)}` : quote(t, name));

  if (kind === "view") {
    return [
      `-- 新建视图（${t}）：CREATE OR REPLACE 会覆盖同名视图，改完名称和查询后执行`,
      `CREATE OR REPLACE VIEW ${obj("v_视图名")} AS`,
      "SELECT",
      "  t.id,",
      "  t.name",
      `FROM ${obj("表名")} AS t`,
      "WHERE t.id IS NOT NULL;",
      "",
    ].join("\n");
  }

  if (isCh) {
    return "-- ClickHouse 没有存储过程，请改用物化视图或 SQL UDF\n";
  }

  if (isPg) {
    return [
      "-- 新建存储过程（PostgreSQL）：过程体用 $$ 包起来，体内的分号不会被当成语句结束",
      `CREATE OR REPLACE PROCEDURE ${obj("p_名称")}(p_id integer)`,
      "LANGUAGE plpgsql",
      "AS $$",
      "BEGIN",
      "  -- 过程体写在这里",
      `  UPDATE ${obj("表名")} SET name = name WHERE id = p_id;`,
      "END;",
      "$$;",
      "",
      `-- 调用：CALL ${obj("p_名称")}(1);`,
      "",
    ].join("\n");
  }

  if (isDm) {
    return [
      "-- 新建存储过程（达梦）：Oracle 风格，AS … BEGIN … END 整体是一条语句，体内分号不会被拆分",
      `CREATE OR REPLACE PROCEDURE ${obj("p_名称")}(p_id IN INT) AS`,
      "BEGIN",
      "  -- 过程体写在这里",
      `  UPDATE ${obj("表名")} SET name = name WHERE id = p_id;`,
      "END;",
      "",
      `-- 调用：CALL ${obj("p_名称")}(1);`,
      "",
    ].join("\n");
  }

  return [
    "-- 新建存储过程（MySQL）：体内分号不会被拆分，整段一次执行；",
    "-- 不要写 DELIMITER，那是 mysql 命令行客户端的指令，这里是驱动直连",
    `CREATE PROCEDURE ${obj("p_名称")}(IN p_id INT)`,
    "BEGIN",
    "  -- 过程体写在这里",
    `  UPDATE ${obj("表名")} SET name = name WHERE id = p_id;`,
    "END;",
    "",
    `-- 调用：CALL ${obj("p_名称")}(1);`,
    "",
  ].join("\n");
}
