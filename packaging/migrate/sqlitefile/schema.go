package sqlitefile

import (
	"errors"
	"fmt"
	"strings"
)

// SchemaEntry sqlite_schema 表的一行。
type SchemaEntry struct {
	// Type table / index / view / trigger。
	Type    string
	Name    string
	TblName string
	// RootPage B 树根页号;视图、触发器与虚拟表为 0。
	RootPage int64
	// SQL 建表(建索引等)语句原文;自动建的索引为空。
	SQL string
}

// Table 一张表的结构。
type Table struct {
	Name     string
	RootPage int64
	// Columns 列名,按建表语句的顺序。
	Columns []string
	// RowidAlias rowid 别名列(声明类型恰为 INTEGER 的单列主键)的序号;没有时为 -1。
	RowidAlias int
	// WithoutRowid 建表语句带 WITHOUT ROWID:数据存在索引 B 树里,本读取器不读它的行。
	WithoutRowid bool
	// Virtual 虚拟表:库文件里没有它自己的数据。
	Virtual bool
	// Generated 有生成列:记录里的列序与建表语句不同,本读取器不读它的行。
	Generated bool

	// err 建表语句认不出的原因;非空时 Columns 为空。
	err error
}

// Schema 读出 sqlite_schema 表的全部行(按 rowid 顺序)。
func (db *DB) Schema() ([]SchemaEntry, error) {
	if db.schemaLoaded {
		return db.schema, nil
	}
	var out []SchemaEntry
	err := db.walkTable(1, func(pgno uint32, _ int64, payload []byte) error {
		vals, err := decodeRecord(pgno, payload)
		if err != nil {
			return err
		}
		if len(vals) < 5 {
			return corrupt(pgno, "sqlite_schema 的行只有 %d 列", len(vals))
		}
		var e SchemaEntry
		e.Type, _ = vals[0].Text()
		e.Name, _ = vals[1].Text()
		e.TblName, _ = vals[2].Text()
		if vals[3].Kind == KindInteger {
			e.RootPage = vals[3].Int
		}
		e.SQL, _ = vals[4].Text()
		out = append(out, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 每棵 B 树有自己的根页;第 1 页是 sqlite_schema 自己的根。视图、触发器与虚拟表的根页为 0。
	roots := map[int64]bool{}
	for _, e := range out {
		if e.RootPage == 0 {
			continue
		}
		if e.RootPage == 1 || roots[e.RootPage] {
			return nil, corrupt(0, "sqlite_schema 里 %q 的根页 %d 与其他对象重复", e.Name, e.RootPage)
		}
		roots[e.RootPage] = true
	}
	db.schema, db.schemaLoaded = out, true
	return out, nil
}

// Tables 返回库里的全部表(不含 sqlite_schema 自身),按 sqlite_schema 里的顺序。
func (db *DB) Tables() ([]Table, error) {
	entries, err := db.Schema()
	if err != nil {
		return nil, err
	}
	var out []Table
	for _, e := range entries {
		if e.Type != "table" {
			continue
		}
		t := Table{Name: e.Name, RootPage: e.RootPage, RowidAlias: -1}
		def, err := readCreateTable(e.SQL)
		if err != nil {
			t.err = unsupported("表 %s 的建表语句认不出：%v", e.Name, err)
		} else {
			t.Columns, t.RowidAlias = def.columns, def.rowidAlias
			t.WithoutRowid, t.Virtual, t.Generated = def.withoutRowid, def.virtual, def.generated
		}
		out = append(out, t)
	}
	return out, nil
}

// Table 按名字(ASCII 字母不分大小写)查表;没有时返回的错误满足 errors.Is(err, ErrNoTable)。
func (db *DB) Table(name string) (Table, error) {
	tables, err := db.Tables()
	if err != nil {
		return Table{}, err
	}
	for _, t := range tables {
		if strings.EqualFold(t.Name, name) {
			return t, nil
		}
	}
	return Table{}, fmt.Errorf("%w:%s", ErrNoTable, name)
}

// Rows 按 rowid 从小到大遍历表 t 的每一行,对每行调用 fn(rowid, 各列的值);fn 返回错误即停止并原样返回。
// rowid 别名列填入 rowid;记录里缺少的尾部列(用 ALTER TABLE 加列之前写入的行)为 NULL,多出的值丢弃。
func (db *DB) Rows(t Table, fn func(rowid int64, row []Value) error) error {
	switch {
	case t.err != nil:
		return t.err
	case t.Virtual:
		return unsupported("表 %s 是虚拟表", t.Name)
	case t.WithoutRowid:
		return unsupported("表 %s 是 WITHOUT ROWID 表", t.Name)
	case t.Generated:
		return unsupported("表 %s 含生成列", t.Name)
	case t.RootPage < 1 || t.RootPage > int64(db.hdr.PageCount):
		return corrupt(0, "表 %s 的根页号 %d 无效", t.Name, t.RootPage)
	}
	return db.walkTable(uint32(t.RootPage), func(pgno uint32, rowid int64, payload []byte) error {
		vals, err := decodeRecord(pgno, payload)
		if err != nil {
			return err
		}
		row := make([]Value, len(t.Columns))
		copy(row, vals)
		if t.RowidAlias >= 0 {
			row[t.RowidAlias] = Value{Kind: KindInteger, Int: rowid}
		}
		return fn(rowid, row)
	})
}

// ---- 建表语句 ---------------------------------------------------------------

type tableDef struct {
	columns      []string
	rowidAlias   int
	withoutRowid bool
	virtual      bool
	generated    bool
}

type tokKind uint8

const (
	tokWord   tokKind = iota // 未加引号的标识符或关键字
	tokQuoted                // 加引号的标识符:"x"、`x`、[x]
	tokString                // 字符串字面量 'x'
	tokNumber
	tokPunct // 单个符号:( ) , ; . 等
)

type token struct {
	kind tokKind
	// text 去掉引号与转义后的内容。
	text string
}

func (t token) is(word string) bool { return t.kind == tokWord && strings.EqualFold(t.text, word) }

func isIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80
}

func isIdentPart(c byte) bool { return isIdentStart(c) || c >= '0' && c <= '9' || c == '$' }

// tokenize 把 SQL 文本切成记号,跳过空白与注释。
func tokenize(sql string) ([]token, error) {
	var out []token
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
			if j := strings.IndexByte(sql[i:], '\n'); j >= 0 {
				i += j + 1
			} else {
				i = len(sql)
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			if j := strings.Index(sql[i+2:], "*/"); j >= 0 {
				i += j + 4
			} else {
				i = len(sql)
			}
		case c == '\'' || c == '"' || c == '`':
			s, n, ok := unquote(sql[i:], c)
			if !ok {
				return nil, errors.New("引号没有闭合")
			}
			kind := tokQuoted
			if c == '\'' {
				kind = tokString
			}
			out = append(out, token{kind, s})
			i += n
		case c == '[':
			j := strings.IndexByte(sql[i:], ']')
			if j < 0 {
				return nil, errors.New("方括号没有闭合")
			}
			out = append(out, token{tokQuoted, sql[i+1 : i+j]})
			i += j + 1
		case isIdentStart(c):
			j := i + 1
			for j < len(sql) && isIdentPart(sql[j]) {
				j++
			}
			out = append(out, token{tokWord, sql[i:j]})
			i = j
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(sql) && (isIdentPart(sql[j]) || sql[j] == '.') {
				j++
			}
			out = append(out, token{tokNumber, sql[i:j]})
			i = j
		default:
			out = append(out, token{tokPunct, sql[i : i+1]})
			i++
		}
	}
	return out, nil
}

// unquote 读取以 q 开头的带引号片段(两个 q 连写表示一个 q),返回内容与占用的字节数。
func unquote(s string, q byte) (string, int, bool) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		if s[i] != q {
			b.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) && s[i+1] == q {
			b.WriteByte(q)
			i++
			continue
		}
		return b.String(), i + 1, true
	}
	return "", 0, false
}

// isTableConstraint 表级约束的起始关键字。
func isTableConstraint(t token) bool {
	for _, w := range []string{"CONSTRAINT", "PRIMARY", "UNIQUE", "CHECK", "FOREIGN"} {
		if t.is(w) {
			return true
		}
	}
	return false
}

// isColumnConstraint 列约束的起始关键字(列的声明类型到此为止)。
func isColumnConstraint(t token) bool {
	for _, w := range []string{"CONSTRAINT", "PRIMARY", "NOT", "NULL", "UNIQUE", "CHECK", "DEFAULT",
		"COLLATE", "REFERENCES", "GENERATED", "AS"} {
		if t.is(w) {
			return true
		}
	}
	return false
}

// readCreateTable 从 CREATE TABLE 语句里认出列名、rowid 别名列与表选项;
// 虚拟表(CREATE VIRTUAL TABLE)只标记 virtual。
func readCreateTable(sql string) (tableDef, error) {
	def := tableDef{rowidAlias: -1}
	toks, err := tokenize(sql)
	if err != nil {
		return def, err
	}
	i := 0
	word := func(w string) bool {
		if i < len(toks) && toks[i].is(w) {
			i++
			return true
		}
		return false
	}
	punct := func(p string) bool {
		if i < len(toks) && toks[i].kind == tokPunct && toks[i].text == p {
			i++
			return true
		}
		return false
	}
	name := func() bool {
		if i < len(toks) && (toks[i].kind == tokWord || toks[i].kind == tokQuoted || toks[i].kind == tokString) {
			i++
			return true
		}
		return false
	}

	if !word("CREATE") {
		return def, errors.New("不是 CREATE 语句")
	}
	if !word("TEMP") {
		word("TEMPORARY")
	}
	if word("VIRTUAL") {
		def.virtual = true
		return def, nil
	}
	if !word("TABLE") {
		return def, errors.New("不是 CREATE TABLE 语句")
	}
	if word("IF") && !(word("NOT") && word("EXISTS")) {
		return def, errors.New("IF NOT EXISTS 不完整")
	}
	if !name() {
		return def, errors.New("缺少表名")
	}
	if punct(".") && !name() {
		return def, errors.New("缺少表名")
	}
	if !punct("(") {
		return def, errors.New("缺少列定义")
	}

	// 按顶层逗号切分括号里的各项。
	var items [][]token
	var cur []token
	depth := 0
	for closed := false; !closed; i++ {
		if i >= len(toks) {
			return def, errors.New("括号没有闭合")
		}
		t := toks[i]
		switch {
		case t.kind == tokPunct && t.text == "(":
			depth++
		case t.kind == tokPunct && t.text == ")":
			if depth == 0 {
				items = append(items, cur)
				closed = true
				continue
			}
			depth--
		case t.kind == tokPunct && t.text == "," && depth == 0:
			items = append(items, cur)
			cur = nil
			continue
		}
		cur = append(cur, t)
	}
	for i < len(toks) {
		switch {
		case word("WITHOUT"):
			if !word("ROWID") {
				return def, errors.New("表选项 WITHOUT 后面不是 ROWID")
			}
			def.withoutRowid = true
		case word("STRICT"), punct(","), punct(";"):
		default:
			return def, fmt.Errorf("建表语句末尾有认不出的内容 %q", toks[i].text)
		}
	}

	type column struct {
		name    string
		integer bool // 声明类型恰为 INTEGER
		pk      bool // 列约束里有 PRIMARY KEY
		pkDesc  bool // PRIMARY KEY DESC(此时不是 rowid 别名)
	}
	var cols []column
	var tablePK []string
	for _, it := range items {
		if len(it) == 0 {
			return def, errors.New("有空的列定义")
		}
		if isTableConstraint(it[0]) {
			if pk := primaryKeyColumns(it); pk != nil {
				tablePK = pk
			}
			continue
		}
		if it[0].kind == tokPunct || it[0].kind == tokNumber {
			return def, fmt.Errorf("列名位置上是 %q", it[0].text)
		}
		c := column{name: it[0].text}
		j := 1
		for j < len(it) && !isColumnConstraint(it[j]) {
			j++
		}
		c.integer = j == 2 && it[1].kind != tokPunct && strings.EqualFold(it[1].text, "INTEGER")
		d := 0
		for k := j; k < len(it); k++ {
			t := it[k]
			switch {
			case t.kind == tokPunct && t.text == "(":
				d++
			case t.kind == tokPunct && t.text == ")":
				d--
			case d != 0:
			case t.is("PRIMARY") && k+1 < len(it) && it[k+1].is("KEY"):
				c.pk = true
				c.pkDesc = k+2 < len(it) && it[k+2].is("DESC")
			case t.is("AS"):
				def.generated = true
			}
		}
		cols = append(cols, c)
	}
	if len(cols) == 0 {
		return def, errors.New("没有列")
	}
	for _, c := range cols {
		def.columns = append(def.columns, c.name)
	}
	if def.withoutRowid {
		return def, nil
	}
	for k, c := range cols {
		if c.pk && c.integer && !c.pkDesc {
			def.rowidAlias = k
		}
	}
	if def.rowidAlias < 0 && len(tablePK) == 1 {
		for k, c := range cols {
			if c.integer && strings.EqualFold(c.name, tablePK[0]) {
				def.rowidAlias = k
			}
		}
	}
	return def, nil
}

// primaryKeyColumns 从表级约束 [CONSTRAINT 名] PRIMARY KEY (列, …) 里取出列名;不是主键约束时返回 nil。
func primaryKeyColumns(it []token) []string {
	k := 0
	if it[k].is("CONSTRAINT") {
		k += 2
	}
	if k+2 >= len(it) || !it[k].is("PRIMARY") || !it[k+1].is("KEY") || it[k+2].kind != tokPunct || it[k+2].text != "(" {
		return nil
	}
	var names []string
	expectName, depth := true, 0
	for _, t := range it[k+3:] {
		switch {
		case t.kind == tokPunct && t.text == "(":
			depth++
		case t.kind == tokPunct && t.text == ")":
			if depth == 0 {
				return names
			}
			depth--
		case depth == 0 && t.kind == tokPunct && t.text == ",":
			expectName = true
		case depth == 0 && expectName:
			names = append(names, t.text)
			expectName = false
		}
	}
	return names
}
