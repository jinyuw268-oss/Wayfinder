package routing

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-box/common/srs"
	"github.com/sagernet/sing-box/option"
	"golang.org/x/sync/errgroup"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

const (
	ruleSetExt      = ".srs"
	maxRuleSetBytes = 64 << 20
	fetchTimeout    = 60 * time.Second
	fetchParallel   = 4
	maxRuleSetName  = 128
)

// ruleSetSource 一类公共规则集的来源:Desc 为展示用的来源说明(仓库名与数据出处),URLs 为依次尝试的下载地址模板。
// 模板里的 {name} 换成规则集名去掉 Trim 前缀后的部分(见 file)。
type ruleSetSource struct {
	Desc string
	URLs []string
	Trim string
}

// file 下载地址里代替 {name} 的部分。
func (s ruleSetSource) file(name string) string { return strings.TrimPrefix(name, s.Trim) }

// url 第 i 个下载地址。
func (s ruleSetSource) url(i int, name string) string {
	return strings.ReplaceAll(s.URLs[i], "{name}", s.file(name))
}

// defaultSources 默认来源(主来源):上游发布的二进制规则集(SagerNet/sing-geosite 与 SagerNet/sing-geoip 两个仓库的
// rule-set 分支,文件名就是规则集名),官方地址失败时依次换 jsDelivr 在中国大陆可达的两个节点。
// 来源与许可登记在 provenance/lanes/r.json。
var defaultSources = map[model.RuleSetKind]ruleSetSource{
	model.RuleSetGeosite: {
		Desc: "SagerNet/sing-geosite · v2fly/domain-list-community",
		URLs: []string{
			"https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/{name}.srs",
			"https://testingcf.jsdelivr.net/gh/SagerNet/sing-geosite@rule-set/{name}.srs",
			"https://fastly.jsdelivr.net/gh/SagerNet/sing-geosite@rule-set/{name}.srs",
		},
	},
	model.RuleSetGeoIP: {
		Desc: "SagerNet/sing-geoip · GeoLite2 data created by MaxMind",
		URLs: []string{
			"https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/{name}.srs",
			"https://testingcf.jsdelivr.net/gh/SagerNet/sing-geoip@rule-set/{name}.srs",
			"https://fastly.jsdelivr.net/gh/SagerNet/sing-geoip@rule-set/{name}.srs",
		},
	},
}

// secondSources 第二来源:MetaCubeX/meta-rules-dat 的 sing 分支,只用于主来源里没有、它有的规则集(secondOnly)。
// 名字的对应:geosite-<x> 是 geo/geosite/<x>.srs,geoip-<x> 是 geo/geoip/<x>.srs,<x> 原样(含 ! @ 等)。
// 下载地址的回退与主来源相同。来源与许可登记在 provenance/lanes/r.json。
var secondSources = map[model.RuleSetKind]ruleSetSource{
	model.RuleSetGeosite: {
		Desc: "MetaCubeX/meta-rules-dat · v2fly/domain-list-community 等",
		Trim: prefixGeosite,
		URLs: []string{
			"https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/{name}.srs",
			"https://testingcf.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@sing/geo/geosite/{name}.srs",
			"https://fastly.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@sing/geo/geosite/{name}.srs",
		},
	},
	model.RuleSetGeoIP: {
		Desc: "MetaCubeX/meta-rules-dat · GeoLite2 data created by MaxMind",
		Trim: prefixGeoIP,
		URLs: []string{
			"https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/{name}.srs",
			"https://testingcf.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@sing/geo/geoip/{name}.srs",
			"https://fastly.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@sing/geo/geoip/{name}.srs",
		},
	},
}

// second_source.txt 第二来源里有、主来源里没有的规则集名,由 packaging/migrate/gen_rulesets.py 按两个来源的文件列表
// 生成,随版本发布;以 # 开头的行是说明。
//
//go:embed second_source.txt
var secondSourceList string

// secondOnly 从第二来源下载的规则集名。
var secondOnly = func() map[string]bool {
	m := map[string]bool{}
	for _, line := range strings.Split(secondSourceList, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			m[line] = true
		}
	}
	return m
}()

// publicKind 报告 name 是否是可下载的公共规则集名:geosite- / geoip- 开头,只含小写字母、数字与 ! @ . _ -,
// 不含 ".."(名字会成为文件名与下载地址的一部分)。
func publicKind(name string) (model.RuleSetKind, bool) {
	kind, ok := RuleSetKindOf(name)
	if !ok || kind == model.RuleSetLocal || len(name) > maxRuleSetName || strings.Contains(name, "..") {
		return "", false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("!@._-", c) >= 0) {
			return "", false
		}
	}
	return kind, true
}

// sourceFor 返回规则集 name 的来源:设置了 RuleSetSource 时全部规则集只用这一个模板;否则主来源里没有、第二来源
// 里有的取第二来源,其余按种类取主来源。
func sourceFor(r *settings.Routing, name string) ruleSetSource {
	if r.RuleSetSource != "" {
		return ruleSetSource{Desc: templateDesc(r.RuleSetSource), URLs: []string{r.RuleSetSource}}
	}
	kind, _ := RuleSetKindOf(name)
	if secondOnly[name] {
		return secondSources[kind]
	}
	return defaultSources[kind]
}

// templateDesc 自定义来源的展示形式:只留协议、主机与路径,去掉凭据与查询参数。
func templateDesc(tpl string) string {
	u, err := url.Parse(strings.ReplaceAll(tpl, "{name}", "NAME"))
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host + strings.ReplaceAll(u.Path, "NAME", "{name}")
}

// checkSourceTemplate 校验自定义来源模板:http / https 地址,含 {name}。
func checkSourceTemplate(tpl string) error {
	if !strings.Contains(tpl, "{name}") {
		return errors.New("地址模板须含 {name}")
	}
	u, err := url.Parse(strings.ReplaceAll(tpl, "{name}", "geosite-cn"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("须是 http:// 或 https:// 地址")
	}
	return nil
}

func ruleSetPath(dir, name string) string { return filepath.Join(dir, name+ruleSetExt) }

// ruleSetFile 返回已下载的规则集文件信息;不存在或为空时 ok 为 false。
func ruleSetFile(dir, name string) (fi os.FileInfo, ok bool) {
	fi, err := os.Stat(ruleSetPath(dir, name))
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return nil, false
	}
	return fi, true
}

// ruleSetStore 规则集目录:下载、校验与替换。同一时间只跑一批下载(busy 为容量 1 的信号量,等待时也看 ctx)。
type ruleSetStore struct {
	dir  string
	busy chan struct{}
}

func newRuleSetStore(dir string) *ruleSetStore {
	return &ruleSetStore{dir: dir, busy: make(chan struct{}, 1)}
}

// errFetchTimeout 一批下载在调用方给的时限内没有做完(见 handleRuleSetsUpdate)。
var errFetchTimeout = errors.New("超时，没有在时限内下载完")

// statusError 下载地址回了 200 以外的状态码。
type statusError struct {
	host string
	code int
}

func (e *statusError) Error() string { return fmt.Sprintf("%s:HTTP %d", e.host, e.code) }

// absentError 来源的每个下载地址都回 404:来源里没有这个规则集。404 是服务器的明确答复,不必再经内核重试。
type absentError struct{ hosts []string }

func (e *absentError) Error() string {
	verb := "都返回"
	if len(e.hosts) == 1 {
		verb = "返回"
	}
	return "来源里没有这个规则集（" + strings.Join(e.hosts, "、") + " " + verb + " HTTP 404）"
}

// fetchResult 一批下载的结果;absent 是来源里没有的规则集(每个下载地址都回 404),也计在 Failed 里。
type fetchResult struct {
	model.RuleSetUpdateResult
	absent []string
}

var directClient = &http.Client{
	Timeout:   fetchTimeout,
	Transport: directTransport(),
}

func directTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil // 直连:不跟随环境变量里的代理
	return t
}

// fetch 下载 names 列出的规则集并逐个汇报;下载内容读一遍确认是有效规则集后才替换旧文件。
// 每个规则集依次尝试来源地址;都回 404 时记为来源里没有;其余失败且内核在跑、回环混合入站可用(localPort > 0)时,
// 经内核再试一次官方地址。ctx 到期时还没下载完的规则集记为失败,原因写「超时」(等别的一批下载做完时到期也一样),
// 已下载的照常汇报。
func (s *ruleSetStore) fetch(ctx context.Context, r settings.Routing, localPort int, names []string) fetchResult {
	errs := make([]error, len(names))
	select {
	case s.busy <- struct{}{}:
		defer func() { <-s.busy }()
		var g errgroup.Group
		g.SetLimit(fetchParallel)
		for i, name := range names {
			g.Go(func() error {
				errs[i] = s.fetchOne(ctx, &r, localPort, name)
				return nil
			})
		}
		_ = g.Wait()
	case <-ctx.Done():
		for i := range errs {
			errs[i] = fetchStopped(ctx, nil)
		}
	}
	res := fetchResult{RuleSetUpdateResult: model.RuleSetUpdateResult{Updated: []string{}, At: time.Now().UTC()}}
	for i, name := range names {
		if errs[i] == nil {
			res.Updated = append(res.Updated, name)
			continue
		}
		res.Failed = append(res.Failed, name)
		res.Errors = append(res.Errors, name+"："+errs[i].Error())
		var ae *absentError
		if errors.As(errs[i], &ae) {
			res.absent = append(res.absent, name)
		}
	}
	return res
}

func (s *ruleSetStore) fetchOne(ctx context.Context, r *settings.Routing, localPort int, name string) error {
	if _, ok := publicKind(name); !ok {
		return errors.New("不是公共规则集名")
	}
	src := sourceFor(r, name)
	var reasons, notFound []string
	for i := range src.URLs {
		if ctx.Err() != nil {
			return fetchStopped(ctx, reasons)
		}
		err := s.download(ctx, directClient, src.url(i, name), name)
		if err == nil {
			return nil
		}
		reasons = append(reasons, err.Error())
		var se *statusError
		if errors.As(err, &se) && se.code == http.StatusNotFound {
			notFound = append(notFound, se.host)
		}
		if ctx.Err() != nil {
			return fetchStopped(ctx, reasons)
		}
	}
	if ctx.Err() != nil {
		return fetchStopped(ctx, reasons)
	}
	if len(src.URLs) > 0 && len(notFound) == len(src.URLs) {
		return &absentError{hosts: notFound}
	}
	if c := kernelClient(ctx, localPort); c != nil && len(src.URLs) > 0 {
		err := s.download(ctx, c, src.url(0, name), name)
		if err == nil {
			return nil
		}
		reasons = append(reasons, "经内核 "+err.Error())
	}
	return errors.New(strings.Join(reasons, "；"))
}

// fetchStopped ctx 结束时这个规则集的失败原因:到期为「超时」(之前各地址的失败原因附在后面),取消照原样。
func fetchStopped(ctx context.Context, reasons []string) error {
	head := ctx.Err().Error()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		head = errFetchTimeout.Error()
	}
	if len(reasons) == 0 {
		return errors.New(head)
	}
	return errors.New(head + "；" + strings.Join(reasons, "；"))
}

// kernelClient 内核在跑且回环混合入站可用时,返回经该入站访问外网的客户端;否则为 nil。
func kernelClient(ctx context.Context, localPort int) *http.Client {
	if localPort <= 0 {
		return nil
	}
	kc, err := ports.Use[ports.KernelController](ctx)
	if err != nil {
		return nil
	}
	st, err := kc.Status(ctx)
	if err != nil || st.State != model.KernelRunning {
		return nil
	}
	proxy := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(localPort))}
	t := directTransport()
	t.Proxy = http.ProxyURL(proxy)
	return &http.Client{Timeout: fetchTimeout, Transport: t}
}

// download 取一个地址,写临时文件、校验后改名替换。失败原因只写主机与原因,不带完整地址。
func (s *ruleSetStore) download(ctx context.Context, c *http.Client, rawURL, name string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return errors.New("下载地址不合法")
	}
	host := req.URL.Host
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("%s:%v", host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &statusError{host: host, code: resp.StatusCode}
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("规则集目录不可写：%v", err)
	}
	tmp, err := os.CreateTemp(s.dir, "."+name+".*.tmp")
	if err != nil {
		return fmt.Errorf("规则集目录不可写：%v", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // 改名成功后这里什么也不做
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, maxRuleSetBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return fmt.Errorf("%s：下载中断：%v", host, err)
	case n > maxRuleSetBytes:
		return fmt.Errorf("%s：文件超过 %d MiB", host, maxRuleSetBytes>>20)
	}
	if err := checkRuleSetFile(tmpName); err != nil {
		return fmt.Errorf("%s：内容不是有效的规则集（%v）", host, err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpName, ruleSetPath(s.dir, name))
}

func checkRuleSetFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = srs.Read(bufio.NewReader(f), false)
	return err
}

// ruleSetInfos 规则集列表:被分流条目引用的(按条目顺序)在前,其后是目录里其他已下载的公共规则集(按名字)。
// fails 为最近一次下载失败的记录,有记录的标出来源里没有或失败原因与时间。
func ruleSetInfos(doc *settings.Document, dir string, fails map[string]fetchFailure) []model.RuleSetInfo {
	usedBy := map[string][]string{}
	var names []string
	for _, e := range doc.Routing.Entries {
		for _, n := range e.Match.RuleSets {
			if _, ok := usedBy[n]; !ok {
				names = append(names, n)
			}
			if !slices.Contains(usedBy[n], e.ID) {
				usedBy[n] = append(usedBy[n], e.ID)
			}
		}
	}
	if entries, err := os.ReadDir(dir); err == nil {
		var extra []string
		for _, de := range entries {
			n, ok := strings.CutSuffix(de.Name(), ruleSetExt)
			if !ok || !de.Type().IsRegular() {
				continue
			}
			if _, known := usedBy[n]; known {
				continue
			}
			if _, ok := publicKind(n); ok {
				extra = append(extra, n)
			}
		}
		slices.Sort(extra)
		names = append(names, extra...)
	}
	out := make([]model.RuleSetInfo, 0, len(names))
	for _, n := range names {
		kind, _ := RuleSetKindOf(n)
		info := model.RuleSetInfo{Name: n, Kind: kind, UsedBy: usedBy[n]}
		if _, ok := publicKind(n); ok {
			info.Source = sourceFor(&doc.Routing, n).Desc
			if fi, ok := ruleSetFile(dir, n); ok {
				at := fi.ModTime().UTC()
				info.UpdatedAt = &at
				info.SizeBytes = fi.Size()
			}
			if f, ok := fails[n]; ok {
				at := f.at
				info.Missing, info.LastError, info.LastErrorAt = f.absent, f.reason, &at
			}
		}
		out = append(out, info)
	}
	return out
}

// ---- 读取已下载的规则集(推算用)-------------------------------------------

type loadedSet struct {
	size  int64
	mod   time.Time
	rules []option.HeadlessRule
}

// setCache 按文件路径缓存读出的规则;文件大小或修改时间变了即重读。
var setCache = struct {
	sync.Mutex
	m map[string]*loadedSet
}{m: map[string]*loadedSet{}}

// loadRuleSetFile 读取 .srs 文件里的规则;文件不存在时返回的错误满足 errors.Is(err, os.ErrNotExist)。
func loadRuleSetFile(path string) ([]option.HeadlessRule, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	setCache.Lock()
	c := setCache.m[path]
	setCache.Unlock()
	if c != nil && c.size == fi.Size() && c.mod.Equal(fi.ModTime()) {
		return c.rules, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	compat, err := srs.Read(bufio.NewReader(f), false)
	if err != nil {
		return nil, err
	}
	plain, err := compat.Upgrade()
	if err != nil {
		return nil, err
	}
	setCache.Lock()
	setCache.m[path] = &loadedSet{size: fi.Size(), mod: fi.ModTime(), rules: plain.Rules}
	setCache.Unlock()
	return plain.Rules, nil
}
