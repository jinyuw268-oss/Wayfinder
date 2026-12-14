// Package wfdirect 是直连应答放行(direct_answer,本仓库的内核扩展)。
//
// 指定的直连侧 DNS 服务器的应答在交回客户端之前,把其中「入口本来会送进内核」的地址同步写进 nftables 表
// inet wayfinder 的集合 direct_answer4 / direct_answer6,超时按应答 TTL 夹在 15 分钟到 24 小时之间。同一张表里本内核
// 再建两条链(prerouting、output,优先级 -151,早于 auto_redirect 的各条链),给去往这些地址的新连接的包标记与连接标记
// 按位或上放行位(pass_mark);auto_redirect 的规则见到放行位就放行,这些连接就不进 tun,走路由器自己的路由。面板不写
// nftables 规则。入口名单更新时删掉此刻已不会进内核的元素;内核退出时把未到期的元素连同钥匙存档,下次启动按剩余时间
// 恢复。面板清空放行集时给内核发 SIGUSR1:两个集合清空,存档删掉。
package wfdirect

import (
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/logger"

	mDNS "github.com/miekg/dns"
	"go4.org/netipx"
)

// nftables 里的名字,与面板约定。
const (
	TableName = "wayfinder"
	SetName4  = "direct_answer4"
	SetName6  = "direct_answer6"
)

// 元素超时的上下限;存档里剩余不足 MinRestoreRemaining 的不恢复。
const (
	MinTimeout          = 15 * time.Minute
	MaxTimeout          = 24 * time.Hour
	MinRestoreRemaining = time.Minute
)

// ClampTimeout 把应答 TTL(秒)换算成元素超时,夹在 [MinTimeout, MaxTimeout]。
func ClampTimeout(ttl uint32) time.Duration {
	timeout := time.Duration(ttl) * time.Second
	if timeout < MinTimeout {
		return MinTimeout
	}
	if timeout > MaxTimeout {
		return MaxTimeout
	}
	return timeout
}

// Routes 是入口此刻的进内核名单与旁路名单。
type Routes struct {
	include []*netipx.IPSet // 每一项都要命中;一项都没有表示全部进内核
	exclude []*netipx.IPSet // 命中任一项就不进内核
}

// NewRoutes 由 tun 的静态 route_address / route_exclude_address 与规则集 route_address_set /
// route_exclude_address_set 得出名单。静态与规则集各自为一项,与 auto_redirect 的 nft 规则逐项判断相同。
func NewRoutes(includeAddress []netip.Prefix, includeSets []*netipx.IPSet, excludeAddress []netip.Prefix, excludeSets []*netipx.IPSet) Routes {
	var routes Routes
	if set := buildSet(includeAddress, nil); set != nil {
		routes.include = append(routes.include, set)
	}
	if set := buildSet(nil, includeSets); set != nil {
		routes.include = append(routes.include, set)
	}
	if set := buildSet(excludeAddress, excludeSets); set != nil {
		routes.exclude = append(routes.exclude, set)
	}
	return routes
}

func buildSet(prefixes []netip.Prefix, sets []*netipx.IPSet) *netipx.IPSet {
	if len(prefixes) == 0 && len(sets) == 0 {
		return nil
	}
	var builder netipx.IPSetBuilder
	for _, prefix := range prefixes {
		builder.AddPrefix(prefix)
	}
	for _, set := range sets {
		builder.AddSet(set)
	}
	set, _ := builder.IPSet()
	return set
}

// Captures 判断去往 addr 的流量此刻会不会被入口送进内核。
func (r Routes) Captures(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, set := range r.include {
		if !set.Contains(addr) {
			return false
		}
	}
	for _, set := range r.exclude {
		if set.Contains(addr) {
			return false
		}
	}
	return true
}

// Element 是放行集里的一个地址与它的(剩余)超时。
type Element struct {
	Addr    netip.Addr
	Timeout time.Duration
}

// AnswerElements 取应答里会进内核的 A / AAAA 地址,超时按 TTL 夹取;同一地址取最长的超时。
func AnswerElements(response *mDNS.Msg, routes Routes) []Element {
	if response == nil {
		return nil
	}
	var elements []Element
	for _, answer := range response.Answer {
		var addr netip.Addr
		switch record := answer.(type) {
		case *mDNS.A:
			addr, _ = netip.AddrFromSlice(record.A.To4())
		case *mDNS.AAAA:
			addr, _ = netip.AddrFromSlice(record.AAAA.To16())
		default:
			continue
		}
		addr = addr.Unmap()
		if !addr.IsValid() || !routes.Captures(addr) {
			continue
		}
		timeout := ClampTimeout(answer.Header().Ttl)
		if index := slices.IndexFunc(elements, func(it Element) bool { return it.Addr == addr }); index >= 0 {
			elements[index].Timeout = max(elements[index].Timeout, timeout)
			continue
		}
		elements = append(elements, Element{Addr: addr, Timeout: timeout})
	}
	return elements
}

// 存档格式:钥匙、存档时刻与各元素的到期时刻(Unix 毫秒)。
type archive struct {
	Key     string         `json:"key"`
	SavedAt int64          `json:"saved_at"`
	Entries []archiveEntry `json:"entries"`
}

type archiveEntry struct {
	Address   string `json:"address"`
	ExpiresAt int64  `json:"expires_at"`
}

// EncodeArchive 把此刻的元素(Timeout 为剩余时间)连同钥匙编码成存档。
func EncodeArchive(key string, now time.Time, elements []Element) ([]byte, error) {
	content := archive{Key: key, SavedAt: now.UnixMilli(), Entries: []archiveEntry{}}
	for _, element := range elements {
		content.Entries = append(content.Entries, archiveEntry{
			Address:   element.Addr.String(),
			ExpiresAt: now.Add(element.Timeout).UnixMilli(),
		})
	}
	return json.Marshal(content)
}

// RestoreElements 从存档里取出此刻还该放行的元素(Timeout 为剩余时间)。钥匙不同、存档时刻晚于现在
// (时钟回拨,剩余时间无从判断)时一个都不恢复;剩余不足 MinRestoreRemaining、此刻不会进内核的地址跳过。
func RestoreElements(data []byte, key string, now time.Time, routes Routes) ([]Element, error) {
	var content archive
	if err := json.Unmarshal(data, &content); err != nil {
		return nil, err
	}
	if content.Key != key || content.SavedAt > now.UnixMilli() {
		return nil, nil
	}
	var elements []Element
	for _, entry := range content.Entries {
		addr, err := netip.ParseAddr(entry.Address)
		if err != nil {
			continue
		}
		remaining := time.UnixMilli(entry.ExpiresAt).Sub(now)
		if remaining < MinRestoreRemaining || !routes.Captures(addr) {
			continue
		}
		elements = append(elements, Element{Addr: addr.Unmap(), Timeout: min(remaining, MaxTimeout)})
	}
	return elements, nil
}

// Observer 接收 DNS 应答(dns 包在应答交回客户端之前调用 Observe)。
type Observer interface {
	ObserveAnswer(transportTag string, response *mDNS.Msg)
}

var (
	observerAccess sync.RWMutex
	observers      []Observer
)

// Register 登记一个应答观察者,返回撤销登记的函数。
func Register(observer Observer) (unregister func()) {
	observerAccess.Lock()
	defer observerAccess.Unlock()
	observers = append(observers, observer)
	return func() {
		observerAccess.Lock()
		defer observerAccess.Unlock()
		observers = slices.DeleteFunc(observers, func(it Observer) bool { return it == observer })
	}
}

// Observe 把一份应答交给全部观察者;没有观察者时直接返回。
func Observe(transportTag string, response *mDNS.Msg) {
	observerAccess.RLock()
	defer observerAccess.RUnlock()
	for _, observer := range observers {
		observer.ObserveAnswer(transportTag, response)
	}
}

// Config 是 tun 入站的 direct_answer 选项。
type Config struct {
	Servers   []string // 只看这些 DNS 服务器(标签)的应答
	StatePath string   // 存档文件;空表示不存档
	Key       string   // 钥匙:与存档里的不同则不恢复
	PassMark  uint32   // tun 入站的 pass_mark:去往放行集里地址的新连接按位或上它;0 表示不建打标记的链
}

// Manager 管一个 tun 入站的放行集。
type Manager struct {
	config Config
	logger logger.ContextLogger
	now    func() time.Time

	access     sync.Mutex
	routes     Routes
	sets       *answerSets
	unregister func()
	stopFlush  func() // 撤销 SIGUSR1 登记(见 wayfinder_direct_answer_flush_linux.go)
	closed     bool
}

func NewManager(config Config, logger logger.ContextLogger) *Manager {
	return &Manager{config: config, logger: logger, now: time.Now}
}

// Apply 在 auto_redirect 按规则集建立或重建入口地址集合之后调用。第一次调用时在 netns 里建立放行集、按存档恢复,
// 并开始接收应答;之后每次删掉此刻已不会进内核的元素。
func (m *Manager) Apply(netns string, routes Routes) {
	m.access.Lock()
	defer m.access.Unlock()
	if m.closed {
		return
	}
	m.routes = routes
	if m.sets != nil {
		m.prune()
		return
	}
	sets, err := openAnswerSets(netns, m.config.PassMark)
	if err != nil {
		m.logger.Error("direct answer: create nftables sets: ", err)
		return
	}
	m.sets = sets
	m.restore()
	m.unregister = Register(m)
	m.stopFlush = m.watchFlush()
}

// ObserveAnswer 把指定服务器应答里会进内核的地址写进放行集;写完才返回,应答随后才交回客户端。
func (m *Manager) ObserveAnswer(transportTag string, response *mDNS.Msg) {
	if !slices.Contains(m.config.Servers, transportTag) {
		return
	}
	m.access.Lock()
	defer m.access.Unlock()
	if m.sets == nil || m.closed {
		return
	}
	elements := AnswerElements(response, m.routes)
	if len(elements) == 0 {
		return
	}
	if err := m.sets.add(elements); err != nil {
		m.logger.Warn("direct answer: add ", len(elements), " addresses: ", err)
	}
}

func (m *Manager) prune() {
	elements, err := m.sets.list()
	if err != nil {
		m.logger.Warn("direct answer: list elements: ", err)
		return
	}
	var stale []netip.Addr
	for _, element := range elements {
		if !m.routes.Captures(element.Addr) {
			stale = append(stale, element.Addr)
		}
	}
	if len(stale) == 0 {
		return
	}
	if err = m.sets.remove(stale); err != nil {
		m.logger.Warn("direct answer: remove ", len(stale), " addresses: ", err)
	}
}

func (m *Manager) restore() {
	if m.config.StatePath == "" {
		return
	}
	data, err := os.ReadFile(m.config.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		// 存档只用一次:恢复过的元素以后由集合本身记着,下次退出时重新存档。
		err = os.Remove(m.config.StatePath)
	}
	if err != nil {
		m.logger.Warn("direct answer: read state: ", err)
		return
	}
	elements, err := RestoreElements(data, m.config.Key, m.now(), m.routes)
	if err != nil {
		m.logger.Warn("direct answer: decode state: ", err)
		return
	}
	if len(elements) == 0 {
		return
	}
	if err = m.sets.add(elements); err != nil {
		m.logger.Warn("direct answer: restore ", len(elements), " addresses: ", err)
		return
	}
	m.logger.Info("direct answer: restored ", len(elements), " addresses")
}

// Close 不再接收应答,把未到期的元素连同钥匙存档,然后删掉放行集。
func (m *Manager) Close() error {
	m.access.Lock()
	if m.closed {
		m.access.Unlock()
		return nil
	}
	m.closed = true
	unregister, stopFlush := m.unregister, m.stopFlush
	m.access.Unlock()
	// 在锁外撤销登记:正在投递的应答、正在处理的清空信号拿到锁后看到 closed 就返回,不会互相等待。
	if stopFlush != nil {
		stopFlush()
	}
	if unregister != nil {
		unregister()
	}
	m.access.Lock()
	defer m.access.Unlock()
	if m.sets == nil {
		return nil
	}
	var archiveErr error
	if m.config.StatePath != "" {
		elements, err := m.sets.list()
		if err == nil {
			err = writeArchive(m.config.StatePath, m.config.Key, m.now(), elements)
		}
		if err != nil {
			archiveErr = E.Cause(err, "save direct answer state")
		}
	}
	return errors.Join(archiveErr, m.sets.destroy())
}

// writeArchive 写存档:存档是终端访问过的直连站地址,只给内核自己读写(目录 0700、文件 0600)。
func writeArchive(path string, key string, now time.Time, elements []Element) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := EncodeArchive(key, now, elements)
	if err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err = os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}
