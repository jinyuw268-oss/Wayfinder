package wfdirect

import (
	"errors"
	"net/netip"
	"runtime"
	"strings"

	"github.com/sagernet/nftables"
	"github.com/sagernet/nftables/binaryutil"
	"github.com/sagernet/nftables/expr"
	E "github.com/sagernet/sing/common/exceptions"

	"golang.org/x/sys/unix"
)

// answerSets 是 inet wayfinder 表里的两个放行集,以及给去往其中地址的新连接打放行位的两条链。连接在 tun 所在的
// 网络命名空间里建立并一直用着(netlink 套接字留在那个命名空间),之后从哪个线程调用都写进同一处。
type answerSets struct {
	conn   *nftables.Conn
	table  *nftables.Table
	set4   *nftables.Set
	set6   *nftables.Set
	chains []*nftables.Chain
}

// 打放行位的两条链:早于 auto_redirect 的各条链(预匹配 -101、prerouting 的 nat / filter 链 -99 到 -97、
// output 的 -150 到 -148),也早于 mwan3 等在 mangle(-150)上的规则。
const (
	chainPreRouting                          = "prerouting"
	chainOutput                              = "output"
	passChainPriority nftables.ChainPriority = -151
)

// openAnswerSets 建立表与两个带超时的地址集合(已有则沿用)。passMark 不为 0 时再建两条链:去往集合里地址的新连接,
// 包标记与连接标记各按位或上放行位,其余位不动。链里先清空再加规则,上次没收尾(被强行结束)留下的表不会叠出重复规则。
func openAnswerSets(netns string, passMark uint32) (*answerSets, error) {
	var sets *answerSets
	err := inNetworkNamespace(netns, func() error {
		conn, err := nftables.New(nftables.AsLasting())
		if err != nil {
			return E.Cause(err, "open nftables")
		}
		table := conn.AddTable(&nftables.Table{Name: TableName, Family: nftables.TableFamilyINet})
		set4 := &nftables.Set{Table: table, Name: SetName4, KeyType: nftables.TypeIPAddr, HasTimeout: true}
		set6 := &nftables.Set{Table: table, Name: SetName6, KeyType: nftables.TypeIP6Addr, HasTimeout: true}
		for _, set := range []*nftables.Set{set4, set6} {
			if err = conn.AddSet(set, nil); err != nil {
				_ = conn.CloseLasting()
				return err
			}
		}
		var chains []*nftables.Chain
		if passMark != 0 {
			chains = addPassChains(conn, table, set4, set6, passMark)
		}
		if err = conn.Flush(); err != nil {
			_ = conn.CloseLasting()
			return err
		}
		sets = &answerSets{conn: conn, table: table, set4: set4, set6: set6, chains: chains}
		return nil
	})
	return sets, err
}

func addPassChains(conn *nftables.Conn, table *nftables.Table, set4, set6 *nftables.Set, passMark uint32) []*nftables.Chain {
	priority := passChainPriority
	chains := []*nftables.Chain{
		{Name: chainPreRouting, Table: table, Type: nftables.ChainTypeFilter, Hooknum: nftables.ChainHookPrerouting, Priority: &priority},
		{Name: chainOutput, Table: table, Type: nftables.ChainTypeRoute, Hooknum: nftables.ChainHookOutput, Priority: &priority},
	}
	for _, chain := range chains {
		conn.AddChain(chain)
		conn.FlushChain(chain)
		for _, family := range []struct {
			nfproto byte
			set     *nftables.Set
			offset  uint32
			length  uint32
		}{
			{unix.NFPROTO_IPV4, set4, 16, 4},
			{unix.NFPROTO_IPV6, set6, 24, 16},
		} {
			exprs := []expr.Any{
				&expr.Meta{Key: expr.MetaKeyNFPROTO, Register: 1},
				&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{family.nfproto}},
				&expr.Ct{Key: expr.CtKeySTATE, Register: 1},
				&expr.Bitwise{
					SourceRegister: 1,
					DestRegister:   1,
					Len:            4,
					Mask:           binaryutil.NativeEndian.PutUint32(expr.CtStateBitNEW),
					Xor:            binaryutil.NativeEndian.PutUint32(0),
				},
				&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: binaryutil.NativeEndian.PutUint32(0)},
				&expr.Payload{
					OperationType: expr.PayloadLoad,
					DestRegister:  1,
					Base:          expr.PayloadBaseNetworkHeader,
					Offset:        family.offset,
					Len:           family.length,
				},
				&expr.Lookup{SourceRegister: 1, SetName: family.set.Name, SetID: family.set.ID},
			}
			exprs = append(exprs, orMark(&expr.Meta{Key: expr.MetaKeyMARK, Register: 1},
				&expr.Meta{Key: expr.MetaKeyMARK, Register: 1, SourceRegister: true}, passMark)...)
			exprs = append(exprs, orMark(&expr.Ct{Key: expr.CtKeyMARK, Register: 1},
				&expr.Ct{Key: expr.CtKeyMARK, Register: 1, SourceRegister: true}, passMark)...)
			conn.AddRule(&nftables.Rule{Table: table, Chain: chain, Exprs: append(exprs, &expr.Counter{})})
		}
	}
	return chains
}

// orMark:读出标记,按位或上 bits(与 ^bits 再异或 bits),写回去;其余位不动。
func orMark(load, store expr.Any, bits uint32) []expr.Any {
	return []expr.Any{
		load,
		&expr.Bitwise{
			SourceRegister: 1,
			DestRegister:   1,
			Len:            4,
			Mask:           binaryutil.NativeEndian.PutUint32(^bits),
			Xor:            binaryutil.NativeEndian.PutUint32(bits),
		},
		store,
	}
}

func (s *answerSets) setOf(addr netip.Addr) *nftables.Set {
	if addr.Is4() {
		return s.set4
	}
	return s.set6
}

// add 写入元素并按给定超时重新计时:同一批里先确保元素存在、删掉、再带超时加回去(只「加」不会刷新已有元素的超时)。
func (s *answerSets) add(elements []Element) error {
	for _, set := range []*nftables.Set{s.set4, s.set6} {
		var plain, timed []nftables.SetElement
		for _, element := range elements {
			if s.setOf(element.Addr) != set {
				continue
			}
			plain = append(plain, nftables.SetElement{Key: element.Addr.AsSlice()})
			timed = append(timed, nftables.SetElement{Key: element.Addr.AsSlice(), Timeout: element.Timeout})
		}
		if len(plain) == 0 {
			continue
		}
		if err := errors.Join(
			s.conn.SetAddElements(set, plain),
			s.conn.SetDeleteElements(set, plain),
			s.conn.SetAddElements(set, timed),
		); err != nil {
			return err
		}
	}
	return s.conn.Flush()
}

// remove 删掉这些地址;同一批里先确保存在再删,刚好到期的元素不会让整批失败。
func (s *answerSets) remove(addrs []netip.Addr) error {
	for _, set := range []*nftables.Set{s.set4, s.set6} {
		var plain []nftables.SetElement
		for _, addr := range addrs {
			if s.setOf(addr) == set {
				plain = append(plain, nftables.SetElement{Key: addr.AsSlice()})
			}
		}
		if len(plain) == 0 {
			continue
		}
		if err := errors.Join(s.conn.SetAddElements(set, plain), s.conn.SetDeleteElements(set, plain)); err != nil {
			return err
		}
	}
	return s.conn.Flush()
}

// list 列出两个集合里的元素,Timeout 为剩余时间。
func (s *answerSets) list() ([]Element, error) {
	var elements []Element
	for _, set := range []*nftables.Set{s.set4, s.set6} {
		items, err := s.conn.GetSetElements(set)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			addr, ok := netip.AddrFromSlice(item.Key)
			if !ok {
				continue
			}
			elements = append(elements, Element{Addr: addr.Unmap(), Timeout: item.Expires})
		}
	}
	return elements, nil
}

// destroy 先删本内核的两条链,再删两个集合(还被别的规则引用而删不掉时改为清空),表里没有别的东西了就连表一起删,
// 最后关连接。每条链单独提交:链已经不在(被别人删掉)时不影响其余步骤。
func (s *answerSets) destroy() error {
	defer s.conn.CloseLasting()
	for _, chain := range s.chains {
		s.conn.FlushChain(chain)
		s.conn.DelChain(chain)
		_ = s.conn.Flush()
	}
	s.conn.DelSet(s.set4)
	s.conn.DelSet(s.set6)
	err := s.conn.Flush()
	if err != nil {
		s.conn.FlushSet(s.set4)
		s.conn.FlushSet(s.set6)
		if flushErr := s.conn.Flush(); flushErr != nil {
			return E.Cause(errors.Join(err, flushErr), "remove direct answer sets")
		}
	}
	sets, err := s.conn.GetSets(s.table)
	if err != nil {
		return nil
	}
	chains, err := s.conn.ListChainsOfTableFamily(nftables.TableFamilyINet)
	if err != nil {
		return nil
	}
	for _, chain := range chains {
		if chain.Table.Name == TableName {
			return nil
		}
	}
	if len(sets) == 0 {
		s.conn.DelTable(s.table)
		_ = s.conn.Flush()
	}
	return nil
}

// inNetworkNamespace 在 netns 里执行 fn:名字不以 / 开头时按 /run/netns/<名字> 找。换过命名空间的线程不再交还
// 给调度器,随这个协程结束丢弃。
func inNetworkNamespace(netns string, fn func() error) error {
	if netns == "" {
		return fn()
	}
	path := netns
	if !strings.HasPrefix(path, "/") {
		path = "/run/netns/" + netns
	}
	result := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			result <- E.Cause(err, "open netns ", netns)
			return
		}
		defer unix.Close(fd)
		if err = unix.Setns(fd, unix.CLONE_NEWNET); err != nil {
			result <- E.Cause(err, "enter netns ", netns)
			return
		}
		result <- fn()
	}()
	return <-result
}
