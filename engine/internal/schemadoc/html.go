package schemadoc

import (
	"fmt"
	"html"
	"strings"
)

// RenderHTML 渲染为单文件 HTML（内联样式，可直接看/打印成 PDF）。
func RenderHTML(d *Doc) []byte {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8">
<title>` + html.EscapeString(d.Title) + `</title>
<style>
:root { color-scheme: light; }
* { box-sizing: border-box; }
body { margin: 0; padding: 32px 40px 64px; font: 14px/1.7 -apple-system, "Segoe UI", "Microsoft YaHei", sans-serif; color: #0d1526; background: #fff; }
h1 { font-size: 26px; margin: 0 0 4px; }
h2 { font-size: 19px; margin: 32px 0 12px; padding-bottom: 6px; border-bottom: 1px solid #e2e8f1; }
h3 { font-size: 15px; margin: 22px 0 8px; }
p.meta { color: #64748b; margin: 0 0 18px; }
table { border-collapse: collapse; width: 100%; margin: 8px 0 18px; font-size: 12.5px; }
th, td { border: 1px solid #e2e8f1; padding: 6px 8px; text-align: left; vertical-align: top; }
th { background: #f4f6fa; font-weight: 600; white-space: nowrap; }
td.num, td.mono { font-family: ui-monospace, Consolas, monospace; }
tr:nth-child(even) td { background: #fbfcfe; }
.kv th { width: 140px; }
.toc { columns: 2; column-gap: 32px; font-size: 13px; }
.toc a { color: #2563eb; text-decoration: none; }
.toc li { break-inside: avoid; margin-bottom: 3px; }
.tag { display: inline-block; padding: 0 6px; border-radius: 4px; background: #eef2ff; color: #3730a3; font-size: 11px; margin-left: 6px; }
.empty { color: #94a3b8; }
</style></head><body>
`)
	fmt.Fprintf(&b, "<h1>%s</h1>\n", html.EscapeString(d.Title))
	fmt.Fprintf(&b, `<p class="meta">连接 %s · %s · 库 %s · 生成于 %s</p>`+"\n",
		html.EscapeString(d.ConnName), html.EscapeString(d.DBType), html.EscapeString(d.Database),
		d.Generated.Format("2006-01-02 15:04:05"))

	b.WriteString(`<table class="kv">`)
	rows := [][2]string{
		{"连接", d.ConnName},
		{"数据库类型", d.DBType},
		{"数据库", d.Database},
	}
	if d.ConnHost != "" {
		rows = append(rows, [2]string{"地址", d.ConnHost})
	}
	rows = append(rows, [2]string{"模式数", fmt.Sprint(len(d.Schemas))},
		[2]string{"表数量", fmt.Sprint(d.TableCount())},
		[2]string{"字段数量", fmt.Sprint(d.ColumnCount())},
		[2]string{"生成时间", d.Generated.Format("2006-01-02 15:04:05")})
	for _, r := range rows {
		fmt.Fprintf(&b, "<tr><th>%s</th><td>%s</td></tr>", html.EscapeString(r[0]), html.EscapeString(orDash(r[1])))
	}
	b.WriteString("</table>\n")

	// 目录
	b.WriteString("<h2>目录</h2>\n<ul class=\"toc\">\n")
	for _, s := range d.Schemas {
		fmt.Fprintf(&b, `<li><a href="#schema-%s">模式 %s（%d 张表）</a></li>`+"\n",
			anchor(schemaLabel(s)), html.EscapeString(schemaLabel(s)), len(s.Tables))
	}
	b.WriteString("</ul>\n")

	for _, s := range d.Schemas {
		fmt.Fprintf(&b, `<h2 id="schema-%s">模式 %s</h2>`+"\n", anchor(schemaLabel(s)), html.EscapeString(schemaLabel(s)))
		if len(s.Tables) == 0 {
			b.WriteString("<p class=\"empty\">该模式下没有表</p>\n")
			continue
		}
		for _, t := range s.Tables {
			fmt.Fprintf(&b, `<h3 id="table-%s">%s`, anchor(schemaLabel(s)+"."+t.Name), html.EscapeString(t.Name))
			if strings.TrimSpace(t.Comment) != "" {
				fmt.Fprintf(&b, `<span class="tag">%s</span>`, html.EscapeString(t.Comment))
			}
			b.WriteString("</h3>\n")

			var meta []string
			if t.Engine != "" {
				meta = append(meta, "引擎 "+t.Engine)
			}
			if t.Charset != "" {
				meta = append(meta, "字符集 "+t.Charset)
			}
			if t.Rows >= 0 {
				meta = append(meta, fmt.Sprintf("约 %d 行", t.Rows))
			}
			meta = append(meta, fmt.Sprintf("%d 列", len(t.Columns)))
			fmt.Fprintf(&b, `<p class="meta">%s</p>`+"\n", html.EscapeString(strings.Join(meta, " · ")))

			b.WriteString(`<table><thead><tr><th>字段</th><th>类型</th><th>可空</th><th>默认值</th><th>主键</th><th>自增</th><th>注释</th></tr></thead><tbody>` + "\n")
			for _, c := range t.Columns {
				fmt.Fprintf(&b, `<tr><td class="mono">%s</td><td class="mono">%s</td><td>%s</td><td class="mono">%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`+"\n",
					html.EscapeString(c.Name), html.EscapeString(c.DataType), yesNo(c.Nullable),
					html.EscapeString(orDash(c.Default)), yesNo(c.PrimaryKey), yesNo(c.AutoIncrement),
					html.EscapeString(orDash(c.Comment)))
			}
			b.WriteString("</tbody></table>\n")

			if len(t.Indexes) > 0 {
				b.WriteString(`<table><thead><tr><th>索引</th><th>列</th><th>唯一</th><th>主键</th><th>类型</th><th>条件</th><th>注释</th></tr></thead><tbody>` + "\n")
				for _, ix := range t.Indexes {
					fmt.Fprintf(&b, `<tr><td class="mono">%s</td><td class="mono">%s</td><td>%s</td><td>%s</td><td>%s</td><td class="mono">%s</td><td>%s</td></tr>`+"\n",
						html.EscapeString(ix.Name), html.EscapeString(strings.Join(ix.Columns, ", ")),
						yesNo(ix.Unique), yesNo(ix.Primary), html.EscapeString(orDash(ix.Method)),
						html.EscapeString(orDash(ix.Where)), html.EscapeString(orDash(ix.Comment)))
				}
				b.WriteString("</tbody></table>\n")
			}

			if len(t.Foreigns) > 0 {
				b.WriteString(`<table><thead><tr><th>外键</th><th>字段</th><th>引用</th><th>删除规则</th><th>更新规则</th></tr></thead><tbody>` + "\n")
				for _, fk := range t.Foreigns {
					fmt.Fprintf(&b, `<tr><td class="mono">%s</td><td class="mono">%s</td><td class="mono">%s.%s</td><td>%s</td><td>%s</td></tr>`+"\n",
						html.EscapeString(fk.Name), html.EscapeString(fk.Column), html.EscapeString(fk.RefTable),
						html.EscapeString(fk.RefColumn), html.EscapeString(orDash(fk.OnDelete)), html.EscapeString(orDash(fk.OnUpdate)))
				}
				b.WriteString("</tbody></table>\n")
			}
		}
	}
	b.WriteString("</body></html>\n")
	return []byte(b.String())
}

// anchor 生成 HTML id：只保留安全字符，避免中文/特殊符号影响跳转。
func anchor(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '.' || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteString(fmt.Sprintf("u%04x", r))
		}
	}
	return b.String()
}
