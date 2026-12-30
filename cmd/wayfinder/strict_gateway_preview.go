package main

import (
	"errors"
	"runtime"
	"strings"

	"wayfinder/internal/httpserver"
	"wayfinder/internal/ports"
	"wayfinder/internal/strictproxy"
)

func strictGatewayPreviewConfig(enable bool, listen string) (httpserver.StrictGatewayPreviewConfig, error) {
	if !enable {
		return httpserver.StrictGatewayPreviewConfig{}, nil
	}
	if runtime.GOOS != "linux" || !httpserver.StrictGatewayLoopback(listen) {
		return httpserver.StrictGatewayPreviewConfig{}, errors.New("网关只读预览要求 Linux 和精确回环监听地址")
	}
	return httpserver.StrictGatewayPreviewConfig{Listen: listen, Source: &strictproxy.CheckRuntime{}}, nil
}

func strictNetworkListenAllowed(listen string) bool {
	return runtime.GOOS == "linux" && httpserver.StrictGatewayLoopback(listen)
}

// strictNetworkCheckConfig makes the explicit loopback-only product
// assembly usable when a real, trusted owner is provided in-process.
// Without an explicit local profile, the shipped default registers no owner.
func strictNetworkCheckConfig(enable bool, listen string, hub *ports.Hub) (httpserver.StrictChecksPreviewConfig, error) {
	if !enable {
		return httpserver.StrictChecksPreviewConfig{}, nil
	}
	if !strictNetworkListenAllowed(listen) {
		return httpserver.StrictChecksPreviewConfig{}, errors.New("本地网络检测要求 Linux 和精确回环监听地址")
	}
	authority, err := ports.Lookup[strictproxy.LocalRoundAuthority](hub)
	if err != nil || authority == nil {
		return httpserver.StrictChecksPreviewConfig{}, errors.New("本地网络检测缺少可信固定出站")
	}
	target, explicit := authority.ApprovedCheckTarget()
	if !explicit {
		return httpserver.StrictChecksPreviewConfig{}, errors.New("本地网络检测未批准固定目标")
	}
	rt := &strictproxy.CheckRuntime{}
	field := httpserver.StrictChecksFieldConfig{Listen: listen, FixedTarget: target, Engine: rt.NewNetworkRounds(authority)}
	if scoped, ok := authority.(interface {
		CheckScope(string, string) (bool, bool)
	}); ok {
		field.Scope = scoped.CheckScope
	}
	auth, _ := ports.Lookup[strictproxy.PairLocalReturnAuthorizer](hub)
	review, _ := auth.(*strictproxy.PairReview)
	if review != nil {
		single := field.Scope
		field.Scope = func(device, node string) (bool, bool) {
			if strings.HasPrefix(node, "pair:") {
				// Pair selection requires its own concrete expected IPv4.
				return false, review.ApprovedCheckScope(device, node)
			}
			if single == nil {
				return false, false
			}
			return single(device, node)
		}
	}
	if !field.Valid() {
		return httpserver.StrictChecksPreviewConfig{}, errors.New("本地网络检测的固定目标无效")
	}
	field.Evidence, err = attachStrictFieldObservers(hub)
	if err != nil {
		return httpserver.StrictChecksPreviewConfig{}, err
	}
	// An explicitly enabled domain observer still needs the real live lease
	// even without a terminal intake. A fresh store has no receipt writers.
	// It can never attribute a terminal request or produce a correlated pass.
	if field.Evidence == nil {
		if source, ok := authority.(interface{ HasDomainObservation() bool }); review != nil || ok && source.HasDomainObservation() {
			field.Evidence, _, _, _ = httpserver.NewFieldEvidence()
		}
	}
	return httpserver.StrictChecksPreviewConfig{Enabled: true, LocalOrigin: "http://" + listen, Source: rt, Field: &field}, nil
}
