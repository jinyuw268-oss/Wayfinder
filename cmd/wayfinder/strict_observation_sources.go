package main

import (
	"errors"
	"reflect"

	"wayfinder/internal/httpserver"
	"wayfinder/internal/strictproxy"
)

// strictLocalAuthorities is an in-process assembly input only. No CLI flag,
// HTTP request, persisted settings or handoff file can create these objects.
// Callers own real independent authority provisioning and must not wrap one
// underlying authority as multiple roles.
type strictLocalAuthorities struct {
	Round strictproxy.LocalRoundAuthority

	GatewayIdentity  *httpserver.FieldProducerIdentity
	EndpointIdentity *httpserver.FieldProducerIdentity
	FileIdentity     *httpserver.FieldProducerIdentity

	Gateway  httpserver.FieldGatewaySource
	Endpoint httpserver.FieldEndpointSource
	File     httpserver.FieldFileSource

	// ReleaseFile belongs to the private intake that owns its root. It is
	// called once when the explicitly configured service returns.
	ReleaseFile func() error
}

var errStrictFieldAuthorities = errors.New("three independent local field authorities are required")

func strictObservationSourcePresent(x any) bool {
	if x == nil {
		return false
	}
	v := reflect.ValueOf(x)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return !v.IsNil()
	default:
		return true
	}
}

func strictSameObservationSource(a, b any) bool {
	av, bv := reflect.ValueOf(a), reflect.ValueOf(b)
	if av.Kind() == reflect.Pointer && bv.Kind() == reflect.Pointer {
		return av.Pointer() == bv.Pointer()
	}
	return av.Type() == bv.Type() && av.Comparable() && bv.Comparable() && av.Interface() == bv.Interface()
}

func makeStrictObservationSources(cfg strictLocalAuthorities) (strictLocalSources, error) {
	gid, eid, fid := cfg.GatewayIdentity, cfg.EndpointIdentity, cfg.FileIdentity
	if gid == nil || eid == nil || fid == nil || gid == eid || gid == fid || eid == fid ||
		!strictObservationSourcePresent(cfg.Gateway) || !strictObservationSourcePresent(cfg.Endpoint) ||
		!strictObservationSourcePresent(cfg.File) || cfg.ReleaseFile == nil ||
		(cfg.Round != nil && !strictObservationSourcePresent(cfg.Round)) ||
		strictSameObservationSource(cfg.Gateway, cfg.Endpoint) ||
		strictSameObservationSource(cfg.Gateway, cfg.File) ||
		strictSameObservationSource(cfg.Endpoint, cfg.File) {
		return strictLocalSources{}, errStrictFieldAuthorities
	}

	return strictLocalSources{
		round:    cfg.Round,
		gateway:  httpserver.NewFieldGatewayProducer(gid, cfg.Gateway),
		endpoint: httpserver.NewFieldEndpointProducer(eid, cfg.Endpoint),
		file:     httpserver.NewFieldFileProducer(fid, cfg.File),
	}, nil
}

// serveWithStrictLocalAuthorities is the explicit local embedding entry
// point. It preserves the existing strict startup checks and does not make
// the default command or any public route accept an authority.
func serveWithStrictLocalAuthorities(args []string, cfg strictLocalAuthorities) (err error) {
	if cfg.ReleaseFile != nil {
		defer func() { err = errors.Join(err, cfg.ReleaseFile()) }()
	}
	sources, err := makeStrictObservationSources(cfg)
	if err != nil {
		return err
	}
	return serveWithStrictSources(args, sources)
}
