package kernel

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// 内核设置的出厂默认值。端口避开常见代理工具的默认端口。
const (
	kernelDefaultLogLevel      = "warn"
	kernelDefaultClashListen   = "127.0.0.1:9096"
	kernelDefaultLocalInbound  = 7896
	kernelDefaultDNSInbound    = 7856
	kernelSecretRandomByteSize = 16
)

// kernelLogLevels 内核日志级别的可选值。
var kernelLogLevels = []string{"debug", "info", "warn", "error"}

func init() {
	settings.RegisterDefaults(settings.SectionKernel, func(doc *settings.Document) {
		doc.Kernel = kernelSettingsDefaults()
	})
}

// kernelSettingsDefaults 出厂默认的内核设置;每次调用都生成新的管理接口密钥。
func kernelSettingsDefaults() settings.Kernel {
	return settings.Kernel{
		Autostart:        false,
		LogLevel:         kernelDefaultLogLevel,
		ClashAPIListen:   kernelDefaultClashListen,
		ClashAPISecret:   newClashSecret(),
		LocalInboundPort: kernelDefaultLocalInbound,
		DNSInboundPort:   kernelDefaultDNSInbound,
	}
}

// newClashSecret 生成内核管理接口密钥:32 位十六进制随机串。
func newClashSecret() string {
	var b [kernelSecretRandomByteSize]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read 不会返回错误(读不到随机数时进程直接终止)
	return hex.EncodeToString(b[:])
}

// validateKernelSettings 校验内核设置(密钥占位值须先换回原值);不合法时返回 bad_request,消息指明哪一项。
func validateKernelSettings(k settings.Kernel) error {
	listenPort, err := kernelLoopbackPort(k.ClashAPIListen)
	if err != nil {
		return err
	}
	if !slices.Contains(kernelLogLevels, k.LogLevel) {
		return model.NewError(model.CodeBadRequest, "内核日志级别须为 debug、info、warn、error 之一")
	}
	if k.ClashAPISecret == "" {
		return model.NewError(model.CodeBadRequest, "内核管理接口密钥不能为空")
	}
	if strings.ContainsFunc(k.ClashAPISecret, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return model.NewError(model.CodeBadRequest, "内核管理接口密钥不能含空白或控制字符")
	}
	if !kernelPortValid(k.LocalInboundPort) {
		return model.NewError(model.CodeBadRequest, "回环入站端口须在 1–65535 之间")
	}
	if !kernelPortValid(k.DNSInboundPort) {
		return model.NewError(model.CodeBadRequest, "DNS 入站端口须在 1–65535 之间")
	}
	switch {
	case k.LocalInboundPort == listenPort:
		return model.NewError(model.CodeBadRequest, "回环入站端口不能与内核管理接口端口相同")
	case k.DNSInboundPort == listenPort:
		return model.NewError(model.CodeBadRequest, "DNS 入站端口不能与内核管理接口端口相同")
	case k.DNSInboundPort == k.LocalInboundPort:
		return model.NewError(model.CodeBadRequest, "DNS 入站端口不能与回环入站端口相同")
	}
	return nil
}

// kernelLoopbackPort 检查管理接口监听地址是回环地址(127.0.0.0/8、::1、localhost)加端口,返回端口。
func kernelLoopbackPort(listen string) (int, error) {
	bad := model.NewError(model.CodeBadRequest, "内核管理接口监听地址须为回环地址加端口，如 127.0.0.1:9096 或 [::1]:9096")
	host, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return 0, bad
	}
	if !strings.EqualFold(host, "localhost") {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.IsLoopback() || addr.Zone() != "" {
			return 0, bad
		}
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return 0, model.NewError(model.CodeBadRequest, "内核管理接口监听端口须在 1–65535 之间")
	}
	return int(port), nil
}

func kernelPortValid(p int) bool {
	return p >= 1 && p <= 65535
}

// kernelSettingsAffectConfig 报告两份内核设置的差别是否影响内核配置;开机自启不进配置。
func kernelSettingsAffectConfig(a, b settings.Kernel) bool {
	a.Autostart, b.Autostart = false, false
	return a != b
}

// completeKernelSettings 补齐内核设置里空着的项,返回补齐后的值与是否有改动:密钥为空、只有空白或是去敏占位值时
// 换新的随机密钥;日志级别、管理接口地址与两个入站端口为空时取出厂默认值;开机自启不动。
func completeKernelSettings(k settings.Kernel) (settings.Kernel, bool) {
	def := kernelSettingsDefaults()
	changed := false
	if strings.TrimSpace(k.ClashAPISecret) == "" || k.ClashAPISecret == settings.Redacted {
		k.ClashAPISecret, changed = def.ClashAPISecret, true
	}
	if k.LogLevel == "" {
		k.LogLevel, changed = def.LogLevel, true
	}
	if k.ClashAPIListen == "" {
		k.ClashAPIListen, changed = def.ClashAPIListen, true
	}
	if k.LocalInboundPort == 0 {
		k.LocalInboundPort, changed = def.LocalInboundPort, true
	}
	if k.DNSInboundPort == 0 {
		k.DNSInboundPort, changed = def.DNSInboundPort, true
	}
	return k, changed
}
