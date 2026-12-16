package schemadoc

import (
	"fmt"
	"strings"
)

// RenderMarkdown 渲染为单文件 Markdown：标题 → 摘要 → 目录 → 每个模式/表的章节。
func RenderMarkdown(d *Doc) []byte {
	var b strings.Builder

	fmt.Fprintf(&b, "# %s\n\n", mdText(d.Title))
	fmt.Fprintf(&b, "| 项目 | 内容 |\n|---|---|\n")
	fmt.Fprintf(&b, "| 连接 | %s |\n", mdCell(d.ConnName))
	fmt.Fprintf(&b, "| 数据库类型 | %s |\n", mdCell(d.DBType))
	fmt.Fprintf(&b, "| 数据库 | %s |\n", mdCell(d.Database))
	if d.ConnHost != "" {
		fmt.Fprintf(&b, "| 地址 | %s |\n", mdCell(d.ConnHost))
	}
	fmt.Fprintf(&b, "| 模式数 | %d |\n", len(d.Schemas))
	fmt.Fprintf(&b, "| 表数量 | %d |\n", d.TableCount())
	fmt.Fprintf(&b, "| 字段数量 | %d |\n", d.ColumnCount())
	fmt.Fprintf(&b, "| 生成时间 | %s |\n\n", d.Generated.Format("2006-01-02 15:04:05"))

	// 目录
	b.WriteString("## 目录\n\n")
	for _, s := range d.Schemas {
		fmt.Fprintf(&b, "- 模式 %s（%d 张表）\n", mdText(schemaLabel(s)), len(s.Tables))
		for _, t := range s.Tables {
			fmt.Fprintf(&b, "  - %s%s\n", mdText(t.Name), commentSuffix(t.Comment))
		}
	}
	b.WriteString("\n")

	for _, s := range d.Schemas {
		fmt.Fprintf(&b, "## 模式 %s\n\n", mdText(schemaLabel(s)))
		if len(s.Tables) == 0 {
			b.WriteString("_该模式下没有表_\n\n")
			continue
		}
		for _, t := range s.Tables {
			fmt.Fprintf(&b, "### %s%s\n\n", mdText(t.Name), commentSuffix(t.Comment))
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
			b.WriteString(strings.Join(meta, " · ") + "\n\n")

			b.WriteString("| 字段 | 类型 | 可空 | 默认值 | 主键 | 自增 | 注释 |\n|---|---|---|---|---|---|---|\n")
			for _, c := range t.Columns {
				fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n",
					mdCell(c.Name), mdCell(c.DataType), yesNo(c.Nullable), mdCell(orDash(c.Default)),
					yesNo(c.PrimaryKey), yesNo(c.AutoIncrement), mdCell(orDash(c.Comment)))
			}
			b.WriteString("\n")

			if len(t.Indexes) > 0 {
				b.WriteString("**索引**\n\n| 名称 | 列 | 唯一 | 主键 | 类型 | 条件 | 注释 |\n|---|---|---|---|---|---|---|\n")
				for _, ix := range t.Indexes {
					method := ix.Method
					if method == "" {
						method = "—"
					}
					fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n",
						mdCell(ix.Name), mdCell(strings.Join(ix.Columns, ", ")), yesNo(ix.Unique), yesNo(ix.Primary),
						mdCell(method), mdCell(orDash(ix.Where)), mdCell(orDash(ix.Comment)))
				}
				b.WriteString("\n")
			}

			if len(t.Foreigns) > 0 {
				b.WriteString("**外键**\n\n| 名称 | 字段 | 引用 | 删除规则 | 更新规则 |\n|---|---|---|---|---|\n")
				for _, fk := range t.Foreigns {
					fmt.Fprintf(&b, "| %s | %s | %s.%s | %s | %s |\n",
						mdCell(fk.Name), mdCell(fk.Column), mdCell(fk.RefTable), mdCell(fk.RefColumn),
						mdCell(orDash(fk.OnDelete)), mdCell(orDash(fk.OnUpdate)))
				}
				b.WriteString("\n")
			}
		}
	}
	return []byte(b.String())
}

func schemaLabel(s Schema) string {
	if strings.TrimSpace(s.Name) == "" {
		return "(默认)"
	}
	return s.Name
}

func commentSuffix(c string) string {
	if strings.TrimSpace(c) == "" {
		return ""
	}
	return "（" + strings.TrimSpace(c) + "）"
}

func yesNo(v bool) string {
	if v {
		return "是"
	}
	return "否"
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// mdText 转义标题里的 Markdown 特殊字符，避免表名/注释把结构打断。
func mdText(s string) string {
	r := strings.NewReplacer("|", "\\|", "[", "\\[", "]", "\\]", "*", "\\*", "_", "\\_", "#", "\\#")
	return r.Replace(strings.TrimSpace(s))
}

// mdCell 单元格转义：竖线与换行会破坏表格。
func mdCell(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", " "))
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", "\\|")
	if s == "" {
		return "—"
	}
	return s
}
