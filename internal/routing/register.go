package routing

import (
	"wayfinder/internal/apiregistry"
	"wayfinder/internal/kconfig"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	"wayfinder/internal/siteexplain"
)

func init() {
	for id, h := range map[apiregistry.EndpointID]apiregistry.HandlerFunc{
		apiregistry.EpRoutingGet:        handleRoutingGet,
		apiregistry.EpRoutingPut:        handleRoutingPut,
		apiregistry.EpRoutingEntryPatch: handleRoutingEntryPatch,
		apiregistry.EpRoutingReset:      handleRoutingReset,
		apiregistry.EpRuleSetsList:      handleRuleSetsList,
		apiregistry.EpRuleSetsUpdate:    handleRuleSetsUpdate,
		apiregistry.EpTerminalsList:     handleTerminalsList,
		apiregistry.EpTerminalsCreate:   handleTerminalsCreate,
		apiregistry.EpTerminalsUpdate:   handleTerminalsUpdate,
		apiregistry.EpTerminalsDelete:   handleTerminalsDelete,
		apiregistry.EpTerminalsReorder:  handleTerminalsReorder,
		apiregistry.EpLanClients:        handleLanClients,
		apiregistry.EpChainsList:        handleChainsList,
		apiregistry.EpChainsCreate:      handleChainsCreate,
		apiregistry.EpChainsUpdate:      handleChainsUpdate,
		apiregistry.EpChainsDelete:      handleChainsDelete,
		apiregistry.EpChainTest:         handleChainTest,
	} {
		apiregistry.Handle(id, h)
	}
	kconfig.Register(chainsContributor{})
	kconfig.Register(routeContributor{})
	kconfig.RegisterFiles(localFiles{})
	settings.RegisterDefaults(settings.SectionRouting, routingDefaults)
	settings.RegisterDefaults(settings.SectionTerminals, terminalsDefaults)
	settings.RegisterDefaults(settings.SectionChains, chainsDefaults)
	siteexplain.Explain = explainWatchedSite
	ports.RegisterModule(ports.Module{Name: "routing", Order: ports.OrderRouting, Start: startModule, Stop: stopModule})
}
