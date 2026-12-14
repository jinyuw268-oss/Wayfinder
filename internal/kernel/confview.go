package kernel

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
)

// configView 生成的配置里进程管理要用到的部分。
type configView struct {
	// Endpoint 管理接口的拨号地址与密钥(监听在通配地址时换成回环)。
	Endpoint ClashEndpoint
	// Tags outbounds 与 endpoints 的全部标签;就绪时管理接口 /proxies 里须一个不缺。
	Tags []string
	// Ports 启动前须可用的端口:管理接口(总在第一个)、local-in(TCP)、dns-in(TCP 与 UDP)。
	Ports []portUse
	// TProxy 透明代理方式:tun 入站(kconfig.TagInboundTun)开了 auto_redirect 为 auto_redirect,没开为 tun,
	// 没有 tun 入站为 off。
	TProxy model.TProxyMode
	// PassMark tun 入站上的放行位(pass_mark 扩展字段;透明代理模块只在内核有 pass_mark 能力、方式不是 off 时写)。
	PassMark string
}

// portUse 内核要监听的一个端口。
type portUse struct {
	// What 给人看的名称,如「管理接口」。
	What string
	// Network tcp 或 udp。
	Network string
	// Addr 监听地址 host:port。
	Addr string
}

// readConfigView 从配置 JSON 里读出管理接口、出站标签与要监听的端口。
func readConfigView(cfg []byte) (configView, error) {
	var raw struct {
		Inbounds []struct {
			Tag          string          `json:"tag"`
			Listen       string          `json:"listen"`
			ListenPort   int             `json:"listen_port"`
			Network      json.RawMessage `json:"network"`
			AutoRedirect bool            `json:"auto_redirect"`
			PassMark     json.RawMessage `json:"pass_mark"`
		} `json:"inbounds"`
		Outbounds []struct {
			Tag string `json:"tag"`
		} `json:"outbounds"`
		Endpoints []struct {
			Tag string `json:"tag"`
		} `json:"endpoints"`
		Experimental struct {
			ClashAPI struct {
				ExternalController string `json:"external_controller"`
				Secret             string `json:"secret"`
			} `json:"clash_api"`
		} `json:"experimental"`
	}
	if err := json.Unmarshal(cfg, &raw); err != nil {
		return configView{}, fmt.Errorf("配置不是合法的 JSON:%w", err)
	}
	ctl := raw.Experimental.ClashAPI.ExternalController
	host, port, err := net.SplitHostPort(ctl)
	if ctl == "" || err != nil {
		return configView{}, fmt.Errorf("配置里的内核管理接口地址不可用：%q", ctl)
	}
	dial := host
	switch host {
	case "", "0.0.0.0":
		dial = "127.0.0.1"
	case "::":
		dial = "::1"
	}
	v := configView{
		Endpoint: ClashEndpoint{Addr: net.JoinHostPort(dial, port), Secret: raw.Experimental.ClashAPI.Secret},
		Ports:    []portUse{{What: "管理接口", Network: "tcp", Addr: ctl}},
		TProxy:   model.TProxyOff,
	}
	for _, in := range raw.Inbounds {
		var what string
		var nets []string
		switch in.Tag {
		case kconfig.TagInboundTun:
			v.TProxy = model.TProxyTun
			if in.AutoRedirect {
				v.TProxy = model.TProxyAutoRedirect
			}
			var mark string
			if json.Unmarshal(in.PassMark, &mark) == nil {
				v.PassMark = mark
			}
			continue
		case kconfig.TagInboundLocal:
			what, nets = "本机入站", []string{"tcp"}
		case kconfig.TagInboundDNS:
			what, nets = "DNS 入站", inboundNetworks(in.Network)
		default:
			continue
		}
		if in.ListenPort <= 0 {
			continue
		}
		listen := in.Listen
		if listen == "" {
			listen = "127.0.0.1" // 与上游缺省一致
		}
		addr := net.JoinHostPort(listen, strconv.Itoa(in.ListenPort))
		for _, n := range nets {
			v.Ports = append(v.Ports, portUse{What: what, Network: n, Addr: addr})
		}
	}
	seen := map[string]bool{}
	add := func(tag string) {
		if tag != "" && !seen[tag] {
			seen[tag] = true
			v.Tags = append(v.Tags, tag)
		}
	}
	for _, o := range raw.Outbounds {
		add(o.Tag)
	}
	for _, e := range raw.Endpoints {
		add(e.Tag)
	}
	return v, nil
}

// inboundNetworks 入站的 network 字段:可写成字符串或字符串数组,缺省 TCP 与 UDP 都听。
func inboundNetworks(raw json.RawMessage) []string {
	var one string
	if json.Unmarshal(raw, &one) == nil && one != "" {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil && len(many) > 0 {
		return many
	}
	return []string{"tcp", "udp"}
}

// mgmtPort 管理接口的端口。
func (v configView) mgmtPort() portUse {
	return v.Ports[0]
}

// cacheFileOf 配置里内核缓存文件的路径;没开缓存文件或读不出时为空。
func cacheFileOf(cfg []byte) string {
	var raw struct {
		Experimental struct {
			CacheFile struct {
				Enabled bool   `json:"enabled"`
				Path    string `json:"path"`
			} `json:"cache_file"`
		} `json:"experimental"`
	}
	if json.Unmarshal(cfg, &raw) != nil || !raw.Experimental.CacheFile.Enabled {
		return ""
	}
	return raw.Experimental.CacheFile.Path
}
