//go:build linux

package tun

import (
	"slices"

	"github.com/sagernet/nftables"
	"github.com/sagernet/nftables/binaryutil"
	"github.com/sagernet/nftables/expr"
	"github.com/sagernet/sing/common/ranges"
)

func (o *Options) wayfinderServicePair() bool {
	ids := o.ExcludeUID
	if len(ids) != 2 || ids[0].Start == ids[1].Start {
		return false
	}
	for _, id := range ids {
		if id.Start == 0 || id.Start != id.End {
			return false
		}
	}
	return true
}

// ExcludedRanges merges and sorts in place. The original pair is also
// consumed by nftables, including when the two accounts are consecutive.
func (o *Options) wayfinderExcludedRanges() []ranges.Range[uint32] {
	if !o.wayfinderServicePair() {
		return o.ExcludedRanges()
	}
	copy := *o
	copy.ExcludeUID = slices.Clone(o.ExcludeUID)
	return copy.ExcludedRanges()
}

// Only the two dedicated local senders use this form. Never test a socket
// owner on forwarded traffic. Compare each scalar in native byte order.
func (r *autoRedirect) wayfinderServiceUIDRules(table *nftables.Table, chain *nftables.Chain) []*nftables.Rule {
	if chain.Hooknum != nftables.ChainHookOutput || !r.tunOptions.wayfinderServicePair() {
		return nil
	}
	ids := r.tunOptions.ExcludeUID
	rules := make([]*nftables.Rule, 0, len(ids))
	for _, id := range ids {
		rules = append(rules, &nftables.Rule{
			Table: table,
			Chain: chain,
			Exprs: []expr.Any{
				&expr.Meta{Key: expr.MetaKeySKUID, Register: 1},
				&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: binaryutil.NativeEndian.PutUint32(id.Start)},
				&expr.Counter{},
				&expr.Verdict{Kind: expr.VerdictReturn},
			},
		})
	}
	return rules
}
