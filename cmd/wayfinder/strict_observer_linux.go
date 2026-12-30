//go:build linux

package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"wayfinder/internal/ports"
	"wayfinder/internal/strictfield"
	"wayfinder/internal/strictprobe"
	"wayfinder/internal/strictproxy"
)

func init() {
	ports.RegisterCommand(ports.Command{Name: "strict-observer", Summary: "受信现场观察、终端接收和主备审核（独立进程）", Run: runStrictObserver})
}

func runStrictObserver(ctx context.Context, env *ports.Env, args []string) error {
	if env == nil || len(args) != 2 || os.Geteuid() != 0 || !filepath.IsAbs(env.Paths.RunDir) {
		return errors.New("strict-observer requires role and absolute private configuration path")
	}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	dir := filepath.Join(env.Paths.RunDir, "strict-observers")
	role, file := args[0], args[1]
	switch role {
	case "pair-review":
		var config strictproxy.PairConsoleConfig
		if e := strictfield.PrivateSettings(file, &config); e != nil {
			return e
		}
		return strictfield.ServeObserver(ctx, dir, role, config.Review)
	case "pair-witness":
		var p localNetworkProfile
		if e := strictfield.PrivateSettings(file, &p); e != nil {
			return e
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM([]byte(p.RootsPEM)) {
			return errStrictFieldAuthorities
		}
		targets := p.pairTargets()
		profile := strictprobe.EndpointProfile{ID: p.TargetID, TLSName: p.TLSName, Zone: p.Zone, STUNPeer: p.STUN, Roots: roots}
		reader, e := strictproxy.NewPairWitnessReader(env.Paths, p.Device, p.Node, targets, profile)
		if e != nil {
			return e
		}
		return strictfield.ServeObserver(ctx, dir, role, reader.Observe)
	case "drills":
		return strictfield.ServeObserver(ctx, dir, role, func(ctx context.Context, op string, raw json.RawMessage) (any, error) {
			var latest strictproxy.ProtectionDrill
			if op != "latest" || strictfield.PrivateSettings(file, &latest) != nil || !latest.Matches(raw) {
				return nil, errStrictFieldAuthorities
			}
			return latest, nil
		})
	default:
		var c strictfield.ObserverConfig
		if e := strictfield.PrivateSettings(file, &c); e != nil {
			return e
		}
		return strictfield.RunObserver(ctx, dir, role, c)
	}
}
