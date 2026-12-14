package sqlitefile

import (
	"encoding/binary"
)

// B 树页类型(页头第一个字节)。
const (
	pageInteriorIndex = 0x02
	pageInteriorTable = 0x05
	pageLeafIndex     = 0x0a
	pageLeafTable     = 0x0d
)

// walker 一次表 B 树遍历的状态。
//
// 格式良好的文件里,每一页只在一处被引用:属于一棵 B 树(树页,或某个单元格的溢出页),或在空闲链上。
// 读取器据此约束改坏的文件:seen 记下本次遍历读过的页,同一页再次出现即为页指针成环或重复引用;
// DB.owner 记下每页属于哪棵树,一页不能同时属于两棵树。再加上 sqlite_schema 里根页不得重复、
// 一页上的单元格不得重叠,读完全部表的总读页数不超过文件页数,读取量与文件大小成正比。
type walker struct {
	db   *DB
	root uint32
	seen map[uint32]bool
}

// cellFunc 收到一个叶子单元格:所在页号、rowid 与完整载荷。
type cellFunc func(pgno uint32, rowid int64, payload []byte) error

// walkTable 按 rowid 从小到大遍历以 root 为根的表 B 树,对每个单元格调用 fn。
func (db *DB) walkTable(root uint32, fn cellFunc) error {
	w := &walker{db: db, root: root, seen: map[uint32]bool{}}
	return w.walk(0, root, 1, fn)
}

// read 读出 from 引用的第 pgno 页;这一页不能在本次遍历里出现过,也不能属于别的树。
func (w *walker) read(from, pgno uint32) ([]byte, error) {
	if w.seen[pgno] {
		return nil, corrupt(from, "第 %d 页被重复引用（页指针成环）", pgno)
	}
	if owner, ok := w.db.owner[pgno]; ok && owner != w.root {
		return nil, corrupt(from, "第 %d 页同时属于根页为 %d 与 %d 的两棵 B 树", pgno, owner, w.root)
	}
	p, err := w.db.page(from, pgno)
	if err != nil {
		return nil, err
	}
	w.seen[pgno] = true
	w.db.owner[pgno] = w.root
	return p, nil
}

func (w *walker) walk(from, pgno uint32, depth int, fn cellFunc) error {
	if depth > maxDepth {
		return corrupt(from, "B 树超过 %d 层", maxDepth)
	}
	p, err := w.read(from, pgno)
	if err != nil {
		return err
	}
	off := 0
	if pgno == 1 {
		off = headerSize
	}
	if off+8 > len(p) {
		return corrupt(pgno, "页头不完整")
	}
	flag := p[off]
	hsize := 8
	switch flag {
	case pageLeafTable:
	case pageInteriorTable:
		hsize = 12
	case pageLeafIndex, pageInteriorIndex:
		return corrupt(pgno, "这里应是表 B 树页，却是索引 B 树页")
	default:
		return corrupt(pgno, "页类型 0x%02x 无效", flag)
	}
	if off+hsize > len(p) {
		return corrupt(pgno, "页头不完整")
	}
	n := int(binary.BigEndian.Uint16(p[off+3:]))
	ptrs := off + hsize
	if ptrs+2*n > len(p) {
		return corrupt(pgno, "单元格数 %d 超出页面", n)
	}
	cellAt := func(i int) (int, error) {
		c := int(binary.BigEndian.Uint16(p[ptrs+2*i:]))
		if c < ptrs+2*n || c >= len(p) {
			return 0, corrupt(pgno, "第 %d 个单元格的偏移 %d 越界", i, c)
		}
		return c, nil
	}
	// 单元格互不重叠:大小之和不超过单元格指针数组之后的空间。
	area, used := uint64(len(p)-ptrs-2*n), uint64(0)
	claim := func(i int, size uint64) error {
		if used += size; used > area {
			return corrupt(pgno, "第 %d 个单元格与其他单元格重叠", i)
		}
		return nil
	}

	if flag == pageInteriorTable {
		for i := range n {
			c, err := cellAt(i)
			if err != nil {
				return err
			}
			if c+4 > len(p) {
				return corrupt(pgno, "第 %d 个单元格不完整", i)
			}
			child := binary.BigEndian.Uint32(p[c:])
			_, k := varint(p[c+4:])
			if k == 0 {
				return corrupt(pgno, "第 %d 个单元格的键不完整", i)
			}
			if err := claim(i, uint64(4+k)); err != nil {
				return err
			}
			if err := w.walk(pgno, child, depth+1, fn); err != nil {
				return err
			}
		}
		return w.walk(pgno, binary.BigEndian.Uint32(p[off+8:]), depth+1, fn)
	}

	usable := uint64(w.db.hdr.UsableSize)
	for i := range n {
		c, err := cellAt(i)
		if err != nil {
			return err
		}
		size, k1 := varint(p[c:])
		if k1 == 0 {
			return corrupt(pgno, "第 %d 个单元格的载荷长度不完整", i)
		}
		rowid, k2 := varint(p[c+k1:])
		if k2 == 0 {
			return corrupt(pgno, "第 %d 个单元格的 rowid 不完整", i)
		}
		local := localPayload(usable, size)
		cell := uint64(k1+k2) + local
		if local < size {
			cell += 4
		}
		if err := claim(i, cell); err != nil {
			return err
		}
		payload, err := w.payload(pgno, p, c+k1+k2, size, local)
		if err != nil {
			return err
		}
		if err := fn(pgno, int64(rowid), payload); err != nil {
			return err
		}
	}
	return nil
}

// localPayload 按格式文档的公式计算表 B 树叶子单元格留在本页的载荷字节数。
// U 为页的可用大小,P 为载荷总长:P ≤ U-35 时全部留在本页;否则 M = (U-12)*32/255 - 23,
// K = M + (P-M) % (U-4),K ≤ U-35 时留 K 字节,否则留 M 字节,其余放进溢出页链。
func localPayload(usable, size uint64) uint64 {
	x := usable - 35
	if size <= x {
		return size
	}
	m := (usable-12)*32/255 - 23
	k := m + (size-m)%(usable-4)
	if k <= x {
		return k
	}
	return m
}

// payload 取出从 p[at:] 开始、总长 size 字节(本页留存 local 字节)的载荷,必要时顺着溢出页链读完。
func (w *walker) payload(pgno uint32, p []byte, at int, size, local uint64) ([]byte, error) {
	if size > maxPayload {
		return nil, corrupt(pgno, "载荷长度 %d 超过上限", size)
	}
	end := uint64(at) + local
	if end > uint64(len(p)) || local < size && end+4 > uint64(len(p)) {
		return nil, corrupt(pgno, "单元格载荷超出页面")
	}
	if local == size {
		return append([]byte(nil), p[at:end]...), nil
	}
	usable := uint64(w.db.hdr.UsableSize)
	if need := (size - local + usable - 5) / (usable - 4); need > uint64(w.db.hdr.PageCount) {
		return nil, corrupt(pgno, "载荷长度 %d 超过文件能容纳的大小", size)
	}
	out := make([]byte, 0, size)
	out = append(out, p[at:end]...)
	from, next := pgno, binary.BigEndian.Uint32(p[end:])
	for uint64(len(out)) < size {
		if next == 0 {
			return nil, corrupt(from, "溢出页链提前结束")
		}
		op, err := w.read(from, next)
		if err != nil {
			return nil, err
		}
		take := min(size-uint64(len(out)), usable-4)
		out = append(out, op[4:4+take]...)
		from, next = next, binary.BigEndian.Uint32(op)
	}
	return out, nil
}
