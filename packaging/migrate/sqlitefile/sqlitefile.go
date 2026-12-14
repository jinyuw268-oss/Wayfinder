// Package sqlitefile 只读地读取 SQLite 数据库文件,按官方文件格式文档
// (https://www.sqlite.org/fileformat2.html)自行实现,只用标准库。
//
// 支持:文件头校验(魔数、页大小及 65536 的写法、保留字节、载荷比例、读版本、只接受 UTF-8 文本编码)、
// 表 B 树(内部页与叶子页)、溢出页链、记录格式与全部序列类型、sqlite_schema 表,以及从建表语句里
// 认出列名、rowid 别名列(INTEGER PRIMARY KEY)与 WITHOUT ROWID 选项。
//
// 不支持:索引 B 树的遍历、WITHOUT ROWID 表与虚拟表的行(返回 ErrUnsupported)、UTF-16 编码的库(打开即拒绝)、
// 回滚日志与预写日志(WAL)里尚未写回主文件的内容(调用方须先确认库文件旁边没有这两种文件)、
// 列的 DEFAULT 值(用 ALTER TABLE 加列之前写入的行,缺少的尾部列读出为 NULL)。
//
// 对损坏的文件只返回错误、不 panic:页号越界、页指针成环(同一页在一次遍历里被引用两次)、
// 一页同时属于两棵树、sqlite_schema 里根页重复、单元格重叠、树深度、载荷长度与记录头都有检查,
// 读取量与文件大小成正比,改坏的文件不会让读取卡住。
package sqlitefile

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// Magic SQLite 数据库文件开头的 16 字节。
const Magic = "SQLite format 3\x00"

const (
	headerSize = 100
	// maxDepth 表 B 树的最大层数,与 SQLite 自身的游标深度上限相同。
	maxDepth = 20
	// maxPayload 单个单元格载荷的上限(SQLite 缺省允许的最大长度是 10 亿字节)。
	maxPayload = 1 << 30
	// maxPages 格式允许的最大页号。
	maxPages = 1<<32 - 2
)

var (
	// ErrNotDatabase 文件开头不是 SQLite 魔数。
	ErrNotDatabase = errors.New("不是 SQLite 数据库文件")
	// ErrUnsupported 文件用了本读取器不支持的特性(UTF-16 编码、更高的格式版本、WITHOUT ROWID 表等)。
	ErrUnsupported = errors.New("不支持的数据库特性")
	// ErrCorrupt 文件结构不符合格式(截断、改坏)。
	ErrCorrupt = errors.New("数据库文件已损坏")
	// ErrNoTable 库里没有指定名字的表。
	ErrNoTable = errors.New("没有这张表")
)

// CorruptError 文件结构不符合格式;errors.Is(err, ErrCorrupt) 为真。
type CorruptError struct {
	// Page 出问题的页号;0 表示与具体页无关(如文件头)。
	Page uint32
	Msg  string
}

func (e *CorruptError) Error() string {
	if e.Page == 0 {
		return "数据库文件已损坏：" + e.Msg
	}
	return fmt.Sprintf("数据库文件已损坏（第 %d 页）：%s", e.Page, e.Msg)
}

// Is 让 errors.Is(err, ErrCorrupt) 成立。
func (e *CorruptError) Is(target error) bool { return target == ErrCorrupt }

func corrupt(page uint32, format string, args ...any) error {
	return &CorruptError{Page: page, Msg: fmt.Sprintf(format, args...)}
}

// UnsupportedError 文件用了不支持的特性;errors.Is(err, ErrUnsupported) 为真。
type UnsupportedError struct{ Msg string }

func (e *UnsupportedError) Error() string { return "不支持的数据库特性：" + e.Msg }

// Is 让 errors.Is(err, ErrUnsupported) 成立。
func (e *UnsupportedError) Is(target error) bool { return target == ErrUnsupported }

func unsupported(format string, args ...any) error {
	return &UnsupportedError{Msg: fmt.Sprintf(format, args...)}
}

// Header 数据库文件头(前 100 字节)里与读取有关的字段。
type Header struct {
	// PageSize 页大小(字节),512–65536 之间的 2 的幂。
	PageSize int
	// ReservedBytes 每页末尾留给扩展的字节数;UsableSize = PageSize - ReservedBytes。
	ReservedBytes int
	UsableSize    int
	// WriteVersion / ReadVersion 文件格式版本:1 为回滚日志,2 为 WAL。
	WriteVersion int
	ReadVersion  int
	// ChangeCounter 文件修改计数。
	ChangeCounter uint32
	// PageCount 数据库的页数(文件头记录的值有效时取它,否则按文件大小计算)。
	PageCount uint32
	// FreelistTrunk 第一个空闲链主干页;FreelistPages 空闲页总数。
	FreelistTrunk uint32
	FreelistPages uint32
	SchemaCookie  uint32
	// SchemaFormat 结构格式号(1–4)。
	SchemaFormat uint32
	// TextEncoding 文本编码:1 为 UTF-8(0 表示尚未设定,按 UTF-8 处理)。
	TextEncoding  uint32
	UserVersion   uint32
	ApplicationID uint32
	// VersionValidFor 与 ChangeCounter 相等时,文件头记录的页数有效。
	VersionValidFor uint32
	// SQLiteVersion 最近一次写入该文件的 SQLite 版本号(如 3045001)。
	SQLiteVersion uint32
}

// DB 一个只读打开的数据库文件。不能并发使用。
type DB struct {
	r      io.ReaderAt
	size   int64
	closer io.Closer
	hdr    Header
	// owner 已读过的页属于哪棵树(根页号),见 walker。
	owner map[uint32]uint32

	schema       []SchemaEntry
	schemaLoaded bool
}

// Open 只读打开 path 指向的数据库文件。
func Open(path string) (*DB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("%s 不是普通文件", path)
	}
	db, err := NewReader(f, st.Size())
	if err != nil {
		f.Close()
		return nil, err
	}
	db.closer = f
	return db, nil
}

// NewReader 从 r(长度为 size 字节)读取数据库。
func NewReader(r io.ReaderAt, size int64) (*DB, error) {
	if size < int64(len(Magic)) {
		return nil, ErrNotDatabase
	}
	n := min(size, headerSize)
	buf := make([]byte, n)
	if err := readFull(r, buf, 0); err != nil {
		return nil, err
	}
	if string(buf[:len(Magic)]) != Magic {
		return nil, ErrNotDatabase
	}
	if n < headerSize {
		return nil, corrupt(0, "文件头不完整（只有 %d 字节）", n)
	}
	hdr, err := readHeader(buf, size)
	if err != nil {
		return nil, err
	}
	return &DB{r: r, size: size, hdr: hdr, owner: map[uint32]uint32{}}, nil
}

// Close 关闭由 Open 打开的文件;NewReader 得到的 DB 不需要关闭。
func (db *DB) Close() error {
	if db.closer == nil {
		return nil
	}
	err := db.closer.Close()
	db.closer = nil
	return err
}

// Header 返回文件头信息。
func (db *DB) Header() Header { return db.hdr }

func readHeader(b []byte, size int64) (Header, error) {
	var h Header
	be16 := func(off int) int { return int(binary.BigEndian.Uint16(b[off:])) }
	be32 := func(off int) uint32 { return binary.BigEndian.Uint32(b[off:]) }

	ps := be16(16)
	if ps == 1 {
		ps = 65536
	}
	if ps < 512 || ps > 32768 && ps != 65536 || ps&(ps-1) != 0 {
		return h, corrupt(0, "文件头里的页大小 %d 无效", ps)
	}
	h.PageSize = ps
	h.WriteVersion, h.ReadVersion = int(b[18]), int(b[19])
	switch {
	case h.ReadVersion == 0:
		return h, corrupt(0, "文件头里的读版本为 0")
	case h.ReadVersion > 2:
		return h, unsupported("文件格式读版本 %d", h.ReadVersion)
	}
	h.ReservedBytes = int(b[20])
	h.UsableSize = ps - h.ReservedBytes
	if h.UsableSize < 480 {
		return h, corrupt(0, "每页保留 %d 字节，可用空间不足 480 字节", h.ReservedBytes)
	}
	if b[21] != 64 || b[22] != 32 || b[23] != 32 {
		return h, corrupt(0, "载荷比例不是 64 / 32 / 32")
	}
	h.ChangeCounter = be32(24)
	h.FreelistTrunk, h.FreelistPages = be32(32), be32(36)
	h.SchemaCookie, h.SchemaFormat = be32(40), be32(44)
	if h.SchemaFormat > 4 {
		return h, unsupported("结构格式号 %d", h.SchemaFormat)
	}
	h.TextEncoding = be32(56)
	switch h.TextEncoding {
	case 0, 1:
	case 2:
		return h, unsupported("文本编码是 UTF-16LE，只支持 UTF-8")
	case 3:
		return h, unsupported("文本编码是 UTF-16BE，只支持 UTF-8")
	default:
		return h, corrupt(0, "文件头里的文本编码 %d 无效", h.TextEncoding)
	}
	h.UserVersion, h.ApplicationID = be32(60), be32(68)
	h.VersionValidFor, h.SQLiteVersion = be32(92), be32(96)

	filePages := size / int64(ps)
	if filePages > maxPages {
		filePages = maxPages
	}
	if inHeader := be32(28); inHeader != 0 && h.ChangeCounter == h.VersionValidFor {
		if int64(inHeader) > filePages {
			return h, corrupt(0, "文件被截断：文件头记录 %d 页，文件里只有 %d 页", inHeader, filePages)
		}
		h.PageCount = inHeader
	} else {
		h.PageCount = uint32(filePages)
	}
	if h.PageCount == 0 {
		return h, corrupt(0, "文件里没有完整的页")
	}
	return h, nil
}

func readFull(r io.ReaderAt, buf []byte, off int64) error {
	n, err := r.ReadAt(buf, off)
	if n == len(buf) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		return corrupt(0, "在偏移 %d 处读不全（文件被截断）", off)
	}
	return err
}

// page 读出第 pgno 页的可用部分(去掉末尾保留字节)。from 是引用它的页,只用于报错。
func (db *DB) page(from, pgno uint32) ([]byte, error) {
	if pgno == 0 || pgno > db.hdr.PageCount {
		return nil, corrupt(from, "引用的页号 %d 超出范围（共 %d 页）", pgno, db.hdr.PageCount)
	}
	buf := make([]byte, db.hdr.PageSize)
	if err := readFull(db.r, buf, int64(pgno-1)*int64(db.hdr.PageSize)); err != nil {
		var ce *CorruptError
		if errors.As(err, &ce) {
			return nil, corrupt(pgno, "读不全（文件被截断）")
		}
		return nil, err
	}
	return buf[:db.hdr.UsableSize], nil
}
