//go:build linux

package main

import (
	"context"
	"crypto/x509"
	"errors"
	"path/filepath"
	"time"

	"wayfinder/internal/httpserver"
	"wayfinder/internal/ports"
	"wayfinder/internal/strictfield"
	"wayfinder/internal/strictprobe"
	"wayfinder/internal/strictproxy"
)

func configureStrictLiveSources(s *strictLocalSources, run, bin, raw string, field, pair bool) (func(), error) {
	if s == nil || !filepath.IsAbs(run) || !field && !pair ||
		field && (s.gateway != nil || s.endpoint != nil || s.file != nil) ||
		pair && (s.pair != nil || s.review != nil) {
		return nil, errStrictFieldAuthorities
	}
	// Validate every grant before touching any observer. Publish nothing until
	// every role has been pinned and all per-device file roots are held.
	p, _, err := parseStrictNetworkProfile(raw)
	if err != nil {
		return nil, err
	}
	if field {
		if !p.UseAtomicLease {
			return nil, errors.New("单出口续租换代会使现场检测失效，请在固定配置中设置 UseAtomicLease 为 true")
		}
		for _, grant := range p.AdditionalDevices {
			if !grant.UseAtomicLease {
				return nil, errors.New("附加设备不能沿用主设备的原子租约，请在 AdditionalDevices 中为每台设备设置 UseAtomicLease 为 true")
			}
		}
	}
	next := *s
	gateways, endpoints, files := liveGateways{}, liveEndpoints{}, liveFiles{}
	drills := liveDrills{}
	var identities strictfield.ObserverIdentities
	committed := false
	defer func() {
		if !committed {
			_ = files.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	open := func(device, base string, drill, paired bool) error {
		var roles []string
		if field {
			roles = append(roles, "gateway", "endpoint", "intake")
		}
		if paired {
			roles = append(roles, "pair-review", "pair-witness")
		}
		if drill {
			roles = append(roles, "drills")
		}
		if len(roles) == 0 {
			return nil
		}
		dir := filepath.Join(base, "strict-observers")
		peers, e := strictfield.OpenPeers(ctx, dir, roles...)
		if e != nil {
			return e
		}
		if len(p.AdditionalDevices) != 0 {
			if e := identities.Add(ctx, peers, device, p.TargetID, p.Zone, field); e != nil {
				return e
			}
		}
		if drill {
			if s.drills != nil {
				return errStrictFieldAuthorities
			}
			drills[device] = peers["drills"]
		}
		if paired {
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM([]byte(p.RootsPEM)) {
				return errStrictFieldAuthorities
			}
			t := p.pairTargets()
			profile := strictprobe.EndpointProfile{ID: p.TargetID, TLSName: p.TLSName, Zone: p.Zone, STUNPeer: p.STUN, Roots: roots}
			next.pair, next.review, e = strictproxy.LiveLinuxPairSources(p.Device, p.Node, p.ExpectedIPv4, bin, t, profile, peers["pair-review"], peers["pair-witness"])
			if e != nil {
				return e
			}
		}
		if !field {
			return nil
		}
		// ReadTerminalDNS uses the request's actual manager and admitted child,
		// never this startup context or a synthetic observer.
		g, h, f, e := strictfield.LiveSources(peers, dir, func(ctx context.Context, id, name string, since time.Time) (time.Time, bool) {
			if id != device || ports.HubFrom(ctx) == nil {
				return time.Time{}, false
			}
			return strictproxy.ReadTerminalDNS(ctx, id, name, since)
		})
		if e != nil {
			return e
		}
		gateways[device], endpoints[device], files[device] = g, h, f
		return nil
	}
	if err = open(p.Device, run, p.EnableProtectionDrills, pair); err != nil {
		return nil, err
	}
	for _, grant := range p.AdditionalDevices {
		if err = open(grant.Device, filepath.Join(run, grant.Device), grant.EnableProtectionDrills, false); err != nil {
			return nil, err
		}
	}
	if len(drills) > 0 {
		next.drills = drills
	}
	if field {
		local, e := makeStrictObservationSources(strictLocalAuthorities{
			GatewayIdentity: httpserver.NewFieldProducerIdentity(), EndpointIdentity: httpserver.NewFieldProducerIdentity(), FileIdentity: httpserver.NewFieldProducerIdentity(),
			Gateway: gateways, Endpoint: endpoints, File: files, ReleaseFile: files.Close,
		})
		if e != nil {
			return nil, e
		}
		next.gateway, next.endpoint, next.file = local.gateway, local.endpoint, local.file
	}
	*s = next
	committed = true
	return func() { _ = files.Close() }, nil
}

// Dispatch by the owned binding only. A terminal file or UI request never
// selects another process, file root or device's rehearsal.
type liveDrills map[string]strictproxy.ProtectionDrills

func (r liveDrills) Call(ctx context.Context, op string, input, result any) error {
	q, ok := input.(strictproxy.ProtectionDrillQuery)
	if !ok || op != "latest" || r[q.Device] == nil {
		return errStrictFieldAuthorities
	}
	return r[q.Device].Call(ctx, op, input, result)
}

type liveGateways map[string]httpserver.FieldGatewaySource
type liveEndpoints map[string]httpserver.FieldEndpointSource
type liveFiles map[string]*strictfield.FileReceiver

func (s liveFiles) Close() error {
	var err error
	for _, f := range s {
		err = errors.Join(err, f.Close())
	}
	return err
}
