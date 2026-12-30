package main

import (
	"errors"

	"wayfinder/internal/httpserver"
	"wayfinder/internal/ports"
	"wayfinder/internal/strictproxy"
)

// The local assembly, not the incoming report, chooses the independent
// owners. Each owner receives only its writer. No default says an observer
// exists, and an empty store never increases the confidence of a report.
type strictFieldGatewayObserver interface {
	BindFieldGateway(*httpserver.FieldGatewayReceiver) error
}
type strictFieldEndpointObserver interface {
	BindFieldEndpoint(*httpserver.FieldEndpointReceiver) error
}
type strictFieldFileIntake interface {
	BindFieldFileIntake(*httpserver.FieldFileReceiver) error
}

// strictLocalSources is an in-process dependency boundary. Nothing in HTTP,
// persisted settings or the ordinary fixed profile can fill this struct.
type strictLocalSources struct {
	round    strictproxy.LocalRoundAuthority
	pair     strictproxy.PairLinuxAuthority
	review   *strictproxy.PairReview
	drills   strictproxy.ProtectionDrills
	gateway  strictFieldGatewayObserver
	endpoint strictFieldEndpointObserver
	file     strictFieldFileIntake
	// Supplied only by the trusted local composition owner. The observation
	// source must be independently owned, never a wrapper around the admin,
	// presenter or runtime installation provider. No default creates these.
	domainReview      *strictproxy.DomainLocalReviewController
	domainObservation strictproxy.DomainLocalObservationAuthority
}

func newStrictServeHub(enable bool, listen, raw string, sources strictLocalSources) (*ports.Hub, error) {
	h := ports.NewHub()
	if sources.round != nil || sources.pair != nil || sources.review != nil || sources.drills != nil || sources.gateway != nil || sources.endpoint != nil || sources.file != nil || sources.domainReview != nil || sources.domainObservation != nil {
		if !enable || !strictNetworkListenAllowed(listen) {
			return nil, errors.New("trusted strict sources require an enabled exact Linux loopback")
		}
	}
	if raw != "" && sources.round != nil {
		return nil, errors.New("two local fixed-network profiles provided")
	}
	if err := registerStrictNetworkProfile(enable, listen, raw, h); err != nil {
		return nil, err
	}
	if sources.round != nil {
		ports.Provide[strictproxy.LocalRoundAuthority](h, sources.round)
	}
	if sources.pair != nil {
		ports.Provide[strictproxy.PairLinuxAuthority](h, sources.pair)
	}
	if sources.review != nil {
		if sources.pair == nil {
			return nil, errors.New("本机批准缺少主备来源")
		}
		ports.Provide[strictproxy.PairLocalReturnAuthorizer](h, sources.review)
	}
	if sources.drills != nil {
		ports.Provide[strictproxy.ProtectionDrills](h, sources.drills)
	}
	if sources.gateway != nil {
		ports.Provide[strictFieldGatewayObserver](h, sources.gateway)
	}
	if sources.endpoint != nil {
		ports.Provide[strictFieldEndpointObserver](h, sources.endpoint)
	}
	if sources.file != nil {
		ports.Provide[strictFieldFileIntake](h, sources.file)
	}
	if sources.domainObservation != nil {
		if _, editor := sources.domainObservation.(strictproxy.DomainLocalAdministrator); editor {
			return nil, errors.New("domain observer cannot be the local administrator")
		}
		if _, presenter := sources.domainObservation.(strictproxy.DomainLocalPresenter); presenter {
			return nil, errors.New("domain observer cannot be the local presenter")
		}
	}
	if sources.domainReview != nil {
		if err := strictproxy.RegisterDomainLocalReviewController(h, sources.domainReview); err != nil {
			return nil, err
		}
	}
	if sources.domainObservation != nil {
		if err := strictproxy.RegisterDomainLocalObservationAuthority(h, sources.domainObservation); err != nil {
			return nil, err
		}
	}
	return h, nil
}

func attachStrictFieldObservers(hub *ports.Hub) (*httpserver.FieldEvidenceAdapter, error) {
	g, _ := ports.Lookup[strictFieldGatewayObserver](hub)
	e, _ := ports.Lookup[strictFieldEndpointObserver](hub)
	f, _ := ports.Lookup[strictFieldFileIntake](hub)
	if g == nil && e == nil && f == nil {
		return nil, nil
	}
	read, gateway, endpoint, file := httpserver.NewFieldEvidence()
	var rollback []func()
	committed := false
	defer func() {
		if !committed {
			for i := len(rollback) - 1; i >= 0; i-- {
				rollback[i]()
			}
		}
	}()
	if g != nil {
		if u, ok := g.(interface {
			UnbindFieldGateway(*httpserver.FieldGatewayReceiver)
		}); ok {
			rollback = append(rollback, func() { u.UnbindFieldGateway(gateway) })
		}
		if g.BindFieldGateway(gateway) != nil {
			return nil, errors.New("trusted field gateway observer did not bind")
		}
	}
	if e != nil {
		if u, ok := e.(interface {
			UnbindFieldEndpoint(*httpserver.FieldEndpointReceiver)
		}); ok {
			rollback = append(rollback, func() { u.UnbindFieldEndpoint(endpoint) })
		}
		if e.BindFieldEndpoint(endpoint) != nil {
			return nil, errors.New("trusted independent endpoint observer did not bind")
		}
	}
	if f != nil {
		if u, ok := f.(interface {
			UnbindFieldFileIntake(*httpserver.FieldFileReceiver)
		}); ok {
			rollback = append(rollback, func() { u.UnbindFieldFileIntake(file) })
		}
		if f.BindFieldFileIntake(file) != nil {
			return nil, errors.New("trusted field intake did not bind")
		}
	}
	committed = true
	return read, nil
}
