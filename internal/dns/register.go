package dns

import (
	"wayfinder/internal/apiregistry"
	"wayfinder/internal/kconfig"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

func init() {
	apiregistry.Handle(apiregistry.EpDNSGet, handleDNSGet)
	apiregistry.Handle(apiregistry.EpDNSPut, handleDNSPut)
	apiregistry.Handle(apiregistry.EpDirectAnswerClear, handleDirectAnswerClear)
	kconfig.Register(stageContributor{})
	settings.RegisterDefaults(settings.SectionDNS, applyDefaults)
	ports.RegisterModule(ports.Module{Name: "dns", Order: ports.OrderRouting, Start: startModule})
}
