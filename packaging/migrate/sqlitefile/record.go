package sqlitefile

import (
	"encoding/binary"
	"math"
	"strconv"
)

// Kind 列值的存储类型。
type Kind uint8

const (
	KindNull Kind = iota
	KindInteger
	KindFloat
	KindText
	KindBlob
)

func (k Kind) String() string {
	switch k {
	case KindNull:
		return "null"
	case KindInteger:
		return "integer"
	case KindFloat:
		return "real"
	case KindText:
		return "text"
	case KindBlob:
		return "blob"
	}
	return "kind(" + strconv.Itoa(int(k)) + ")"
}

// Value 一个列值。
type Value struct {
	Kind Kind
	// Int KindInteger 的值。
	Int int64
	// Float KindFloat 的值。
	Float float64
	// Bytes KindText(库的文本编码,本读取器只接受 UTF-8)与 KindBlob 的内容。
	Bytes []byte
}

// Text 返回文本值;不是文本时 ok 为 false。
func (v Value) Text() (s string, ok bool) {
	if v.Kind != KindText {
		return "", false
	}
	return string(v.Bytes), true
}

// maxColumns 一条记录最多的列数(SQLite 编译期上限 SQLITE_MAX_COLUMN 的最大取值)。
const maxColumns = 32767

// varint 读取 SQLite 变长整数:大端序,前 8 个字节各取低 7 位(最高位为 1 表示后面还有字节),
// 第 9 个字节取全部 8 位。返回值与占用的字节数;数据不够时字节数为 0。
func varint(b []byte) (uint64, int) {
	var v uint64
	for i := range 8 {
		if i >= len(b) {
			return 0, 0
		}
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
	}
	if len(b) < 9 {
		return 0, 0
	}
	return v<<8 | uint64(b[8]), 9
}

// serialSize 序列类型对应的内容字节数;10 与 11 是保留值,出现在文件里即为损坏。
func serialSize(t uint64) (uint64, bool) {
	switch t {
	case 0, 8, 9:
		return 0, true
	case 1, 2, 3, 4:
		return t, true
	case 5:
		return 6, true
	case 6, 7:
		return 8, true
	case 10, 11:
		return 0, false
	}
	return (t - 12) / 2, true
}

// decodeRecord 按记录格式把载荷拆成列值:记录头(头长 varint,随后每列一个序列类型 varint)后接各列内容。
func decodeRecord(pgno uint32, b []byte) ([]Value, error) {
	hlen, k := varint(b)
	if k == 0 || hlen < uint64(k) || hlen > uint64(len(b)) {
		return nil, corrupt(pgno, "记录头长度无效")
	}
	head, body := b[k:hlen], b[hlen:]
	var vals []Value
	for len(head) > 0 {
		t, n := varint(head)
		if n == 0 {
			return nil, corrupt(pgno, "记录头不完整")
		}
		head = head[n:]
		if len(vals) == maxColumns {
			return nil, corrupt(pgno, "记录的列数超过 %d", maxColumns)
		}
		size, ok := serialSize(t)
		if !ok {
			return nil, corrupt(pgno, "记录里出现保留的序列类型 %d", t)
		}
		if size > uint64(len(body)) {
			return nil, corrupt(pgno, "记录内容不完整")
		}
		vals = append(vals, decodeValue(t, body[:size]))
		body = body[size:]
	}
	return vals, nil
}

// decodeValue 按序列类型取值:1–6 为 1/2/3/4/6/8 字节大端补码整数,7 为大端 IEEE 754 双精度,
// 8 / 9 为整数 0 / 1,≥12 的偶数为 BLOB,≥13 的奇数为文本。
func decodeValue(t uint64, b []byte) Value {
	switch {
	case t == 0:
		return Value{Kind: KindNull}
	case t <= 6:
		v := int64(int8(b[0]))
		for _, c := range b[1:] {
			v = v<<8 | int64(c)
		}
		return Value{Kind: KindInteger, Int: v}
	case t == 7:
		return Value{Kind: KindFloat, Float: math.Float64frombits(binary.BigEndian.Uint64(b))}
	case t == 8:
		return Value{Kind: KindInteger, Int: 0}
	case t == 9:
		return Value{Kind: KindInteger, Int: 1}
	case t%2 == 0:
		return Value{Kind: KindBlob, Bytes: b}
	}
	return Value{Kind: KindText, Bytes: b}
}
