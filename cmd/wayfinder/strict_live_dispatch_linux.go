//go:build linux

package main

import (
	"context"

	"wayfinder/internal/httpserver"
	"wayfinder/internal/strictchecks"
)

func (s liveGateways) FieldIngress(ctx context.Context, b strictchecks.Binding) (httpserver.FieldIngressSnapshot, bool) {
	if g := s[b.Device]; g != nil {
		return g.FieldIngress(ctx, b)
	}
	return httpserver.FieldIngressSnapshot{}, false
}
func (s liveGateways) ArmFieldRound(ctx context.Context, x strictchecks.FieldExchange) bool {
	g := s[x.Scope.Owner.Device]
	return g != nil && g.ArmFieldRound(ctx, x)
}
func (s liveGateways) FieldGateway(ctx context.Context, q httpserver.FieldRoundQuery) (httpserver.FieldGatewayReceipt, bool) {
	if g := s[q.Owner.Device]; g != nil {
		return g.FieldGateway(ctx, q)
	}
	return httpserver.FieldGatewayReceipt{}, false
}
func (s liveEndpoints) FieldEndpoint(ctx context.Context, q httpserver.FieldRoundQuery) (httpserver.FieldEndpointReceipt, bool) {
	if e := s[q.Owner.Device]; e != nil {
		return e.FieldEndpoint(ctx, q)
	}
	return httpserver.FieldEndpointReceipt{}, false
}
func (s liveFiles) FieldFile(ctx context.Context, q httpserver.FieldRoundQuery) (httpserver.FieldFileReceipt, bool) {
	if f := s[q.Owner.Device]; f != nil {
		return f.FieldFile(ctx, q)
	}
	return httpserver.FieldFileReceipt{}, false
}

// The file producer has one scoped registration. Keep each receiver's
// admission and withdrawal callbacks device-bound even across a rebind.
func (s liveFiles) BindFieldFileLifecycle(c httpserver.FieldFileRoundCallbacks) (func(), error) {
	if len(s) == 0 || c.Allow == nil || c.Withdraw == nil {
		return nil, errStrictFieldAuthorities
	}
	var release []func()
	undo := func() {
		for i := len(release) - 1; i >= 0; i-- {
			release[i]()
		}
	}
	for device, f := range s {
		stop, err := f.BindFieldFileLifecycle(httpserver.FieldFileRoundCallbacks{
			Allow:    func(q httpserver.FieldRoundQuery) bool { return q.Owner.Device == device && c.Allow(q) },
			Withdraw: func(q httpserver.FieldRoundQuery) bool { return q.Owner.Device == device && c.Withdraw(q) },
		})
		if err != nil {
			undo()
			return nil, err
		}
		release = append(release, stop)
	}
	return undo, nil
}
