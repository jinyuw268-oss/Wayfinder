//go:build linux

package subscription

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"slices"
	"unicode/utf8"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// ProductPassword only accepts the dedicated one-outbound JSON profile.
// The mobile input is a password. It cannot supply a URI, server or key.
func ProductPassword(ctx context.Context, sub model.Subscription, id string, nodes []ports.NodeDefinition, secret []byte) (model.Subscription, []ports.NodeDefinition, error) {
	if !utf8.Valid(secret) || len(secret) == 0 || len(secret) > 255 || bytes.ContainsAny(secret, "\x00\r\n") || ctx.Err() != nil ||
		sub.Source != model.SourceInline || !sub.Enabled || sub.Inline == "" || len(sub.Inline) > 65536 || sub.AutoUpdate.Enabled {
		return sub, nil, errProductData
	}
	var profile struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if json.Unmarshal([]byte(sub.Inline), &profile, json.RejectUnknownMembers(true)) != nil || len(profile.Outbounds) != 1 {
		return sub, nil, errProductData
	}
	ob := profile.Outbounds[0]
	switch ob["type"] {
	case "socks", "http", "trojan":
	default:
		return sub, nil, errProductData
	}
	prior, ok := ob["password"].(string)
	if !ok || prior == "" || prior == string(secret) {
		return sub, nil, errProductData
	}
	ob["password"] = string(secret)
	raw, e := json.Marshal(profile, json.Deterministic(true))
	if e != nil {
		return sub, nil, errProductData
	}
	defer clear(raw)
	pos := -1
	for i, v := range nodes {
		if v.Node.SubscriptionID != sub.ID {
			continue
		}
		if pos != -1 || v.Node.ID != id || v.Endpoint {
			return sub, nil, errProductData
		}
		pos = i
	}
	if pos < 0 {
		return sub, nil, errProductData
	}
	p, errs := buildPlan(sub, []*linkData{newLinkData(raw)})
	if len(errs) > 0 || len(p.items) != 1 || p.items[0].state != stateKept || p.items[0].id != id {
		return sub, nil, errProductData
	}
	p.items[0].display = nodes[pos].Node.Name
	next, ok := buildNodeDefinition(&p.items[0], sub.ID)
	if !ok || next.Endpoint {
		return sub, nil, errProductData
	}
	// Normalize the old and new generated outbounds and prove that the only
	// effective change is the approved password field.
	var old, newDef map[string]any
	if json.Unmarshal(nodes[pos].Outbound, &old) != nil || json.Unmarshal(next.Outbound, &newDef) != nil ||
		old["password"] != prior || newDef["password"] != string(secret) {
		return sub, nil, errProductData
	}
	delete(old, "password")
	delete(newDef, "password")
	a, e := json.Marshal(old, json.Deterministic(true))
	if e != nil {
		return sub, nil, errProductData
	}
	defer clear(a)
	b, e := json.Marshal(newDef, json.Deterministic(true))
	defer clear(b)
	if e != nil || !bytes.Equal(a, b) {
		return sub, nil, errProductData
	}
	result := slices.Clone(nodes)
	result[pos] = next
	sub.Inline = string(raw)
	return sub, result, nil
}
