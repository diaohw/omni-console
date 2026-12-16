// Package schemadoc 把库结构渲染成数据库设计文档（Markdown / HTML / Word docx）。
//
// 入参是与方言无关的纯数据结构，取数逻辑在 api 层完成；
// 这样三种格式共享同一份内容模型，字段顺序与文案只维护一处。
package schemadoc

import "time"

// Column 字段。
type Column struct {
	Name          string
	DataType      string
	Nullable      bool
	Default       string
	PrimaryKey    bool
	AutoIncrement bool
	Comment       string
}

// Index 索引。
type Index struct {
	Name    string
	Columns []string
	Unique  bool
	Primary bool
	Method  string
	Where   string
	Comment string
}

// ForeignKey 外键。
type ForeignKey struct {
	Name      string
	Column    string
	RefTable  string
	RefColumn string
	OnDelete  string
	OnUpdate  string
}

// Table 表。
type Table struct {
	Schema   string
	Name     string
	Comment  string
	Engine   string
	Charset  string
	Rows     int64
	Columns  []Column
	Indexes  []Index
	Foreigns []ForeignKey
}

// Schema 模式（MySQL 视为一个空名模式）。
type Schema struct {
	Name   string
	Tables []Table
}

// Doc 整份文档。
type Doc struct {
	Title     string
	ConnName  string
	DBType    string
	Database  string
	ConnHost  string
	Schemas   []Schema
	Generated time.Time
}

// TableCount 统计表数量（标题与摘要用）。
func (d *Doc) TableCount() int {
	n := 0
	for _, s := range d.Schemas {
		n += len(s.Tables)
	}
	return n
}

// ColumnCount 统计字段数量。
func (d *Doc) ColumnCount() int {
	n := 0
	for _, s := range d.Schemas {
		for _, t := range s.Tables {
			n += len(t.Columns)
		}
	}
	return n
}
