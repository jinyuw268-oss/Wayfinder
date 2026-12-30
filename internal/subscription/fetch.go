package subscription

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"wayfinder/internal/model"
)

const (
	defaultFetchTimeout = 30 * time.Second
	defaultMaxBytes     = 32 << 20
	maxConcurrentFetch  = 4
	maxRedirects        = 5
	defaultUserAgent    = "clash.meta"
)

// fetchResult 一条链接的拉取结果。err 是固定写法的中文原因,不含链接、主机名与错误原文。
type fetchResult struct {
	data    *linkData
	ok      bool
	err     string
	traffic *model.SubscriptionTraffic
	usage   bool // 响应给出了上传与下载两项用量
}

// fetchAll 并发拉取(上限 maxConcurrentFetch)并按链接顺序返回结果。
// kernelUp 且 localPort>0 时,直连失败且目标不是内网 / 本机地址的链接经内核回环入站重试一次。
func (svc *Service) fetchAll(ctx context.Context, urls []string, ua string, verifyTLS bool, localPort int, kernelUp bool) []fetchResult {
	if ua == "" {
		ua = defaultUserAgent
	}
	results := make([]fetchResult, len(urls))
	sem := make(chan struct{}, maxConcurrentFetch)
	var wg sync.WaitGroup
	for i, u := range urls {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = svc.fetchOne(ctx, u, ua, verifyTLS, localPort, kernelUp)
		}(i, u)
	}
	wg.Wait()
	return results
}

// fetchOne 拉取单条链接;直连失败、内核在运行、回环入站端口已设且目标不是内网 / 本机地址时,
// 经内核回环入站(HTTP 代理方式)重试一次,两次都失败时原因里两次的都给出。
func (svc *Service) fetchOne(ctx context.Context, u, ua string, verifyTLS bool, localPort int, kernelUp bool) fetchResult {
	r := svc.fetchVia(ctx, u, ua, verifyTLS, "")
	if r.ok || !kernelUp || localPort <= 0 || isIntranetOrLocal(u) || ctx.Err() != nil {
		return r
	}
	p := svc.fetchVia(ctx, u, ua, verifyTLS, "http://127.0.0.1:"+strconv.Itoa(localPort))
	if p.ok {
		return p
	}
	return fetchResult{err: r.err + "；经内核回环入站重试：" + p.err}
}

// fetchVia 拉取一次(proxy 非空时经该 HTTP 代理)。拉到的内容须能识别,否则也算失败
// (服务器回了错误页之类),调用方沿用上次成功的内容。
func (svc *Service) fetchVia(ctx context.Context, u, ua string, verifyTLS bool, proxy string) fetchResult {
	body, hdr, err := svc.httpGet(ctx, u, ua, verifyTLS, proxy)
	if err != nil {
		return fetchResult{err: fetchReason(err)}
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return fetchResult{err: "内容为空"}
	}
	data := newLinkData(body)
	if _, rerr := data.read(); rerr != nil {
		return fetchResult{err: fmt.Sprintf("内容无法识别：%s", rerr)}
	}
	traffic, usage := parseUserInfo(hdr)
	return fetchResult{data: data, ok: true, traffic: traffic, usage: usage}
}

// 拉取失败的几类原因;只用来归类,原文从不进接口、日志与缓存。
var (
	errTooManyRedirects = errors.New("too many redirects")
	errTooLarge         = errors.New("content too large")
)

type statusError struct{ code int }

func (e statusError) Error() string { return "status " + strconv.Itoa(e.code) }

// httpGet 执行一次 HTTP GET:忽略系统代理环境变量,默认不校验证书,跟随重定向至多 maxRedirects 次,
// 单条超时 svc.fetchTimeout,读取上限 svc.maxBytes(解压后)。proxy 非空时经该 HTTP 代理拉取。
func (svc *Service) httpGet(ctx context.Context, u, ua string, verifyTLS bool, proxy string) ([]byte, http.Header, error) {
	tr := &http.Transport{
		Proxy:                 nil, // 不使用系统代理环境变量
		DialContext:           svc.dial,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: !verifyTLS},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	if proxy != "" {
		p, err := url.Parse(proxy)
		if err != nil {
			return nil, nil, err
		}
		tr.Proxy = http.ProxyURL(p)
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		// via 是已经发出的请求(含第一条);第 n 次跟随重定向时 len(via)==n。
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return errTooManyRedirects
			}
			return nil
		},
	}

	timeout := svc.fetchTimeout
	if timeout <= 0 {
		timeout = defaultFetchTimeout
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", ua)
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, statusError{resp.StatusCode}
	}
	limit := svc.maxBytes
	if limit <= 0 {
		limit = defaultMaxBytes
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > limit {
		return nil, nil, errTooLarge
	}
	return body, resp.Header, nil
}

// fetchReason 把拉取错误归成固定写法的中文原因。错误原文里可能有链接、跳转目标(含路径、参数与账号)、
// 主机名或 IP,一律不回显。
func fetchReason(err error) string {
	var (
		status   statusError
		dnsErr   *net.DNSError
		netErr   net.Error
		certErr  *tls.CertificateVerificationError
		authErr  x509.UnknownAuthorityError
		hostErr  x509.HostnameError
		invalid  x509.CertificateInvalidError
		recErr   tls.RecordHeaderError
		alertErr tls.AlertError
		opErr    *net.OpError
	)
	switch {
	case errors.Is(err, errTooManyRedirects):
		return fmt.Sprintf("重定向超过 %d 次", maxRedirects)
	case errors.Is(err, errTooLarge):
		return "内容超过上限"
	case errors.As(err, &status):
		return fmt.Sprintf("服务器返回 %d", status.code)
	case errors.Is(err, context.Canceled):
		return "已取消"
	case errors.As(err, &dnsErr):
		return "DNS 查询失败"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "连接超时"
	case errors.As(err, &certErr), errors.As(err, &authErr), errors.As(err, &hostErr), errors.As(err, &invalid):
		return "证书校验失败"
	case errors.As(err, &recErr), errors.As(err, &alertErr):
		return "TLS 握手失败"
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "连接中断"
	case errors.As(err, &opErr):
		return "连接失败"
	default:
		return "拉取失败"
	}
}

// cgnat 运营商级 NAT 的共享地址段(100.64.0.0/10),常见于组网工具分配的内网地址。
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// localSuffixes 只在本地网络里有意义的域名后缀。
var localSuffixes = []string{".localhost", ".local", ".lan", ".localdomain", ".home.arpa", ".internal"}

// isIntranetOrLocal 判断链接目标是否是内网 / 本机地址:回环、私有、链路本地、未指定、共享地址段的 IP,
// localhost,不带点的单段主机名,以及只在本地网络有意义的后缀。其余域名按公网处理。
func isIntranetOrLocal(u string) bool {
	parsed, err := url.Parse(u)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if a, err := netip.ParseAddr(host); err == nil {
		a = a.Unmap()
		return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
			a.IsUnspecified() || cgnat.Contains(a)
	}
	if host == "localhost" || !strings.Contains(host, ".") {
		return true
	}
	for _, s := range localSuffixes {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}

// parseUserInfo 读取 subscription-userinfo 响应头(upload/download/total/expire)。
// usage 表示上传与下载两项都给出了;缺任一项时流量信息里的 0 不代表实际用量。
func parseUserInfo(hdr http.Header) (t *model.SubscriptionTraffic, usage bool) {
	raw := hdr.Get("subscription-userinfo")
	if raw == "" {
		return nil, false
	}
	t = &model.SubscriptionTraffic{}
	seen, up, down := false, false, false
	for _, part := range strings.Split(raw, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "upload":
			t.UploadBytes = n
			seen, up = true, true
		case "download":
			t.DownloadBytes = n
			seen, down = true, true
		case "total":
			t.TotalBytes = n
			seen = true
		case "expire":
			if n > 0 {
				tm := time.Unix(n, 0).UTC()
				t.ExpireAt = &tm
			}
			seen = true
		}
	}
	if !seen {
		return nil, false
	}
	return t, up && down
}
