package setupowner

import (
	"regexp"
	"slices"
)

var displayLabel = regexp.MustCompile(`^[\p{L}\p{N}_ .-]{1,32}$`)

// The exact operations used in ConfirmPhone also produce the explanation
// on the phone. An unsupported or hidden action fails the whole presentation.
func (p *Profile) forConfirmation() *Profile {
	if p == nil || len(p.Details.Maintenance) != 0 || len(p.Operations) > 2 {
		return nil
	}
	out := &Profile{Trust: p.Trust, Details: p.Details}
	out.Details.Scope = slices.Clone(p.Details.Scope)
	out.Details.Maintenance = []string{}
	var prior string
	for _, op := range p.Operations {
		if op.Action <= prior || len(op.Targets) == 0 || len(op.Targets) > 12 || !slices.IsSorted(op.Targets) {
			return nil
		}
		prior = op.Action
		op.Targets = slices.Clone(op.Targets)
		var last string
		for _, target := range op.Targets {
			if target <= last || !slices.Contains(out.Details.Scope, target) {
				return nil
			}
			last = target
			var item string
			switch op.Action {
			case "device.revoke":
				if target != "catalog" {
					return nil
				}
				item = "挂失同账号且权限范围内的非授权管理员手机"
			case "proxy.select":
				label := p.Labels[target]
				if target == "catalog" || !displayLabel.MatchString(label) {
					return nil
				}
				item = "切换节点组「" + label + "」的线路"
			default:
				return nil
			}
			if slices.Contains(out.Details.Maintenance, item) {
				return nil
			}
			out.Details.Maintenance = append(out.Details.Maintenance, item)
		}
		out.Operations = append(out.Operations, op)
	}
	return out
}
