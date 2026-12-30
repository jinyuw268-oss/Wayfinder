//go:build linux

package runtime

import (
	"slices"

	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/strictproxy"
)

type productChainEdit struct {
	Target string `json:"target"`
	ID     string `json:"id"`
	First  string `json:"first"`
	Last   string `json:"last"`
}
type productChainLabels struct {
	first, last string
	choice      remote.ProductChainChoice
}

// Resolve node IDs at the owner boundary. No network address or node
// definition can be submitted with a mobile change request.
func (o *productOperations) configureEdits(c *productSessionConfig) error {
	list := c.Maintenance.ChainEdits
	if len(list) == 0 {
		return nil
	}
	if o.controls == nil || len(list) > 256 {
		return changeplan.ErrInvalid
	}
	labels := map[string]string{}
	nodes := map[string]string{}
	for _, r := range c.Reads {
		if r.Action == readpreview.ListRoutes {
			labels[r.RemoteID] = r.Label
			nodes[r.RemoteID] = r.LocalID
		}
	}
	o.edits = map[string][]productChainLabels{}
	var config []strictproxy.ProductChainChoice
	for _, v := range list {
		if v.ID == "test" || o.chains[v.Target] == "" || labels[v.First] == "" || labels[v.Last] == "" || labels[v.First] == labels[v.Last] || o.chains[v.First] != "" || o.chains[v.Last] != "" || labels[v.ID] != "" || o.devices[v.ID] != "" {
			return changeplan.ErrInvalid
		}
		config = append(config, strictproxy.ProductChainChoice{Target: v.Target, ID: v.ID, First: nodes[v.First], Last: nodes[v.Last]})
		pair := remote.ProductChainChoice{ID: v.ID, First: labels[v.First], Last: labels[v.Last]}
		for _, prior := range o.edits[v.Target] {
			if prior.choice.First == pair.First && prior.choice.Last == pair.Last {
				return changeplan.ErrInvalid
			}
		}
		o.edits[v.Target] = append(o.edits[v.Target], productChainLabels{v.First, v.Last, pair})
	}
	return o.controls.ConfigureChainChoices(config)
}

// The same local read grants are required for rendering and confirmation.
// A grant on a terminal alone permits only inclusion in a protected plan.
func (o *productOperations) ProductChainReadScope(id string) []string {
	var result []string
	for _, v := range o.edits[id] {
		for _, r := range []string{v.first, v.last} {
			if !slices.Contains(result, r) {
				result = append(result, r)
			}
		}
	}
	return result
}
func (o *productOperations) ProductChainTarget(id string) bool { return o.chains[id] != "" }
