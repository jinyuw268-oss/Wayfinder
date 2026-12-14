package kconfig

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// stageExperimental 内核管理接口与缓存文件(StageExperimental)。
type stageExperimental struct{}

func (stageExperimental) Name() string { return "kernel.experimental" }

func (stageExperimental) Stage() Stage { return StageExperimental }

func (stageExperimental) Contribute(ctx context.Context, in *Input, cfg *Config) error {
	api, err := clashAPI(in.Settings.Kernel)
	if err != nil {
		return err
	}
	// DNS 分段已经执行过,按编码后的内容找 FakeIP 服务器的地址段。
	raw, err := Marshal(ctx, cfg)
	if err != nil {
		return err
	}
	doc, err := decodeJSON(raw)
	if err != nil {
		return err
	}
	storeFakeIP := in.Settings.DNS.FakeIP.Enabled
	// 只改副本,不动别的分段交来的原值。
	exp := &option.ExperimentalOptions{}
	if cfg.Options.Experimental != nil {
		*exp = *cfg.Options.Experimental
	}
	exp.ClashAPI = api
	exp.CacheFile = &option.CacheFileOptions{
		Enabled:     true,
		Path:        filepath.Join(in.Paths.KernelDir, cacheFileName(doc, storeFakeIP)),
		StoreFakeIP: storeFakeIP,
	}
	cfg.Options.Experimental = exp
	return nil
}

// cacheFileName 内核缓存文件名,放在内核工作目录(ports.Paths.KernelDir)下。
//
// 缓存文件存 FakeIP 映射、且配置里有 FakeIP 服务器时,文件名带上其地址段的摘要,地址段一变就换新文件。
// 依据上游 v1.14.1:FakeIP 存储启动时发现地址段与缓存里记下的不同,会调用 FakeIPReset 清空旧映射
// (dns/transport/fakeip/store.go 的 Start);但 FakeIPReset 在同一个事务里依次删除 fakeip_address、
// fakeip_domain4、fakeip_domain6 三个桶,任何一个不存在就返回错误、整个事务回滚,而这个错误被忽略
// (experimental/cachefile/fakeip.go)。只用 IPv4 或只用 IPv6 时总有一个桶从未建过,于是旧地址段的映射
// 原样留下,同一个域名继续拿到旧地址段里的地址。换文件的代价是节点组的选择等其他缓存从头开始,
// 只在改地址段、开关 FakeIP 时发生。其余情况用固定的 cache.db。
func cacheFileName(doc map[string]any, storeFakeIP bool) string {
	if storeFakeIP {
		for _, s := range objectsAt(objectAt(doc["dns"])["servers"]) {
			if stringAt(s["type"]) != C.DNSTypeFakeIP {
				continue
			}
			sum := sha256.Sum256([]byte(stringAt(s["inet4_range"]) + "," + stringAt(s["inet6_range"])))
			return "cache-fakeip-" + hex.EncodeToString(sum[:6]) + ".db"
		}
	}
	return "cache.db"
}

// clashAPI 内核管理接口:只听回环,带密钥。正常配置与兜底配置相同。
// 密钥为空(或只有空白)、或是去敏占位值 settings.Redacted 时报 bad_request:空密钥会让管理接口不鉴权,
// 备份恢复等可能把密钥写成这样;进程管理应在生成前写入有效密钥,这里是最后一道防线。
func clashAPI(k settings.Kernel) (*option.ClashAPIOptions, error) {
	if !loopbackListen(k.ClashAPIListen) {
		return nil, model.Errorf(model.CodeBadRequest, "内核管理接口监听地址不合法：%q（须为回环地址加端口，如 127.0.0.1:9090）", k.ClashAPIListen)
	}
	if strings.TrimSpace(k.ClashAPISecret) == "" || k.ClashAPISecret == settings.Redacted {
		return nil, model.NewError(model.CodeBadRequest, "内核管理接口密钥为空或无效")
	}
	return &option.ClashAPIOptions{ExternalController: k.ClashAPIListen, Secret: k.ClashAPISecret}, nil
}

// loopbackListen 报告 addr 是否为「回环地址:端口」。
func loopbackListen(addr string) bool {
	_, ok := listenPort(addr)
	if !ok {
		return false
	}
	host, _, _ := net.SplitHostPort(addr)
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// listenPort 取「主机:端口」里的端口(1–65535)。
func listenPort(addr string) (int, bool) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, false
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return 0, false
	}
	return p, true
}
