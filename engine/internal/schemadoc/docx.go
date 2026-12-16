package schemadoc

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
)

// RenderDOCX 生成一个最小可用的 Word docx（OOXML 包：内容类型 + 关系 + 正文 + 样式）。
// 不引入第三方库：docx 本质是 zip，正文用段落与表格即可满足设计文档需要。
func RenderDOCX(d *Doc) ([]byte, error) {
	var body strings.Builder

	body.WriteString(docPara(d.Title, "Title", true, 0))
	body.WriteString(docPara(fmt.Sprintf("连接：%s　数据库类型：%s　数据库：%s", d.ConnName, d.DBType, d.Database), "Normal", false, 0))
	if d.ConnHost != "" {
		body.WriteString(docPara("地址："+d.ConnHost, "Normal", false, 0))
	}
	body.WriteString(docPara(fmt.Sprintf("模式数 %d　表数量 %d　字段数量 %d　生成时间 %s",
		len(d.Schemas), d.TableCount(), d.ColumnCount(), d.Generated.Format("2006-01-02 15:04:05")), "Normal", false, 0))
	body.WriteString(docPara("", "Normal", false, 0))

	for _, s := range d.Schemas {
		body.WriteString(docPara("模式 "+schemaLabel(s), "Heading1", true, 0))
		if len(s.Tables) == 0 {
			body.WriteString(docPara("该模式下没有表", "Normal", false, 0))
			continue
		}
		for _, t := range s.Tables {
			title := t.Name
			if strings.TrimSpace(t.Comment) != "" {
				title += "（" + strings.TrimSpace(t.Comment) + "）"
			}
			body.WriteString(docPara(title, "Heading2", true, 0))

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
			body.WriteString(docPara(strings.Join(meta, " · "), "Normal", false, 0))

			rows := make([][]string, 0, len(t.Columns))
			for _, c := range t.Columns {
				rows = append(rows, []string{c.Name, c.DataType, yesNo(c.Nullable), orDash(c.Default),
					yesNo(c.PrimaryKey), yesNo(c.AutoIncrement), orDash(c.Comment)})
			}
			body.WriteString(docTable([]string{"字段", "类型", "可空", "默认值", "主键", "自增", "注释"},
				rows, []int{1500, 1500, 700, 1300, 700, 700, 2900}))

			if len(t.Indexes) > 0 {
				body.WriteString(docPara("索引", "Heading3", true, 0))
				rows = rows[:0]
				for _, ix := range t.Indexes {
					rows = append(rows, []string{ix.Name, strings.Join(ix.Columns, ", "), yesNo(ix.Unique),
						yesNo(ix.Primary), orDash(ix.Method), orDash(ix.Where), orDash(ix.Comment)})
				}
				body.WriteString(docTable([]string{"名称", "列", "唯一", "主键", "类型", "条件", "注释"},
					rows, []int{1900, 2000, 600, 600, 900, 1600, 1700}))
			}

			if len(t.Foreigns) > 0 {
				body.WriteString(docPara("外键", "Heading3", true, 0))
				rows = rows[:0]
				for _, fk := range t.Foreigns {
					rows = append(rows, []string{fk.Name, fk.Column, fk.RefTable + "." + fk.RefColumn,
						orDash(fk.OnDelete), orDash(fk.OnUpdate)})
				}
				body.WriteString(docTable([]string{"名称", "字段", "引用", "删除规则", "更新规则"},
					rows, []int{2200, 1800, 2400, 1500, 1500}))
			}
		}
	}

	document := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		body.String() +
		`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1134" w:right="1134" w:bottom="1134" w:left="1134"/></w:sectPr></w:body></w:document>`

	const contentTypes = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
</Types>`

	const rels = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`

	const docRels = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`

	const styles = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Segoe UI" w:hAnsi="Segoe UI" w:eastAsia="Microsoft YaHei"/><w:sz w:val="21"/></w:rPr></w:rPrDefault>
<w:pPrDefault><w:pPr><w:spacing w:after="80" w:line="276" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>
<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>
<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:basedOn w:val="Normal"/>
<w:pPr><w:spacing w:before="120" w:after="200"/></w:pPr><w:rPr><w:b/><w:sz w:val="44"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/>
<w:pPr><w:keepNext/><w:spacing w:before="360" w:after="140"/><w:outlineLvl w:val="0"/></w:pPr><w:rPr><w:b/><w:sz w:val="32"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="heading 2"/><w:basedOn w:val="Normal"/>
<w:pPr><w:keepNext/><w:spacing w:before="260" w:after="100"/><w:outlineLvl w:val="1"/></w:pPr><w:rPr><w:b/><w:sz w:val="26"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Heading3"><w:name w:val="heading 3"/><w:basedOn w:val="Normal"/>
<w:pPr><w:keepNext/><w:spacing w:before="180" w:after="80"/><w:outlineLvl w:val="2"/></w:pPr><w:rPr><w:b/><w:sz w:val="22"/></w:rPr></w:style>
</w:styles>`

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	parts := []struct{ name, content string }{
		{"[Content_Types].xml", contentTypes},
		{"_rels/.rels", rels},
		{"word/document.xml", document},
		{"word/_rels/document.xml.rels", docRels},
		{"word/styles.xml", styles},
	}
	for _, p := range parts {
		f, err := zw.Create(p.name)
		if err != nil {
			return nil, err
		}
		if _, err := f.Write([]byte(p.content)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// docPara 生成一个段落；style 为空时用 Normal。
func docPara(text, style string, bold bool, sizeHalfPt int) string {
	if style == "" {
		style = "Normal"
	}
	rPr := ""
	if bold || sizeHalfPt > 0 {
		rPr = "<w:rPr>"
		if bold {
			rPr += "<w:b/>"
		}
		if sizeHalfPt > 0 {
			rPr += fmt.Sprintf(`<w:sz w:val="%d"/>`, sizeHalfPt)
		}
		rPr += "</w:rPr>"
	}
	return `<w:p><w:pPr><w:pStyle w:val="` + style + `"/></w:pPr><w:r>` + rPr +
		`<w:t xml:space="preserve">` + xmlEsc(text) + `</w:t></w:r></w:p>`
}

// docTable 生成带边框的表格；widths 为各列宽度（dxa，1/20 磅）。
func docTable(headers []string, rows [][]string, widths []int) string {
	var b strings.Builder
	b.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="0" w:type="auto"/><w:tblBorders>`)
	for _, side := range []string{"top", "left", "bottom", "right", "insideH", "insideV"} {
		b.WriteString(`<w:` + side + ` w:val="single" w:sz="4" w:space="0" w:color="E2E8F1"/>`)
	}
	b.WriteString(`</w:tblBorders><w:tblCellMar><w:left w:w="72" w:type="dxa"/><w:right w:w="72" w:type="dxa"/></w:tblCellMar></w:tblPr><w:tblGrid>`)
	for _, w := range widths {
		fmt.Fprintf(&b, `<w:gridCol w:w="%d"/>`, w)
	}
	b.WriteString(`</w:tblGrid>`)

	b.WriteString(`<w:tr><w:trPr><w:tblHeader/></w:trPr>`)
	for i, h := range headers {
		b.WriteString(docCell(h, colWidth(widths, i), true))
	}
	b.WriteString(`</w:tr>`)

	for _, row := range rows {
		b.WriteString(`<w:tr>`)
		for i, cell := range row {
			b.WriteString(docCell(cell, colWidth(widths, i), false))
		}
		b.WriteString(`</w:tr>`)
	}
	b.WriteString(`</w:tbl>`)
	// 表格后补一个空段落，避免相邻表格在 Word 里黏在一起
	b.WriteString(docPara("", "Normal", false, 0))
	return b.String()
}

func colWidth(widths []int, i int) int {
	if i < len(widths) {
		return widths[i]
	}
	return 1400
}

func docCell(text string, width int, header bool) string {
	rPr := ""
	if header {
		rPr = `<w:rPr><w:b/></w:rPr>`
	}
	return `<w:tc><w:tcPr><w:tcW w:w="` + fmt.Sprint(width) + `" w:type="dxa"/></w:tcPr>` +
		`<w:p><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr><w:r>` + rPr +
		`<w:t xml:space="preserve">` + xmlEsc(orDash(text)) + `</w:t></w:r></w:p></w:tc>`
}

// xmlEsc 转义 XML 文本节点（Word 对非法字符很敏感，控制字符一并去掉）。
func xmlEsc(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		default:
			if r < 0x20 && r != '\t' && r != '\n' {
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}
