package probe

import (
	"context"
	"sync"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

func init() {
	ports.RegisterModule(ports.Module{Name: "probe", Order: ports.OrderProbe, Start: startModule, Stop: stopModule})
	settings.RegisterDefaults(settings.SectionProbe, probeDefaults)
	apiregistry.Handle(apiregistry.EpProbesStart, handleProbesStart)
	apiregistry.Handle(apiregistry.EpProbesQueue, handleProbesQueue)
	apiregistry.Handle(apiregistry.EpProbeSettingsGet, handleProbeSettingsGet)
	apiregistry.Handle(apiregistry.EpProbeSettingsPut, handleProbeSettingsPut)
	apiregistry.Handle(apiregistry.EpConnectivityCheck, handleConnectivity)
	apiregistry.Handle(apiregistry.EpSitesCheck, handleSites)
}

// 出厂默认的测速地址,均为公共的连通性检测地址(HTTPS 下回 204):
//   - defaultURL:Google 的公共连通性检测地址,也是上游内核 urltest 的缺省测速地址;
//   - defaultDomesticURL:高通中国站点(www.qualcomm.cn)的公共连通性检测地址,国内可直接访问。
const (
	defaultURL         = "https://www.gstatic.com/generate_204"
	defaultDomesticURL = "https://www.qualcomm.cn/generate_204"
)

// probeDefaults 测速设置的出厂默认值。AcceptStatus 为空:任意应答都算通,与生态缺省一致。
func probeDefaults(doc *settings.Document) {
	doc.Probe = settings.Probe{
		URL:                   defaultURL,
		DomesticURL:           defaultDomesticURL,
		TimeoutMs:             5000,
		Concurrency:           6,
		ReservedCritical:      1,
		ReservedInteractive:   2,
		MinIntervalMs:         100,
		SlowThresholdMs:       1000,
		RecheckDelaySec:       15,
		BackgroundIntervalSec: 600,
	}
}

// 运行中的调度器,只供模块停止时使用;接口处理经 Hub 取 Prober 与 ConnectivityChecker。
var (
	moduleMu     sync.Mutex
	running      *scheduler
	sitesRunning *sitesChecker
)

func startModule(ctx context.Context, env *ports.Env) error {
	s := newScheduler(env.Hub, realClock{})
	s.start(ctx)
	ports.Provide[ports.Prober](env.Hub, s)
	ports.Provide[ports.ConnectivityChecker](env.Hub, newConnectivity(s))
	moduleMu.Lock()
	running = s
	sitesRunning = newSites(s, env.Paths)
	moduleMu.Unlock()
	return nil
}

func stopModule(ctx context.Context) error {
	moduleMu.Lock()
	s := running
	running = nil
	sitesRunning = nil
	moduleMu.Unlock()
	if s == nil {
		return nil
	}
	return s.stop(ctx)
}
