package strictproxy

import (
	"context"
	"net/http"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

type service interface {
	list() model.StrictDeviceList
	create(context.Context, model.StrictDeviceInput) (model.StrictDeviceStatus, error)
	update(context.Context, string, model.StrictDeviceChange) (model.StrictDeviceStatus, error)
	action(context.Context, string, model.StrictActionRequest) (model.StrictDeviceStatus, error)
	connectionList(context.Context, string) ([]model.StrictDeviceConnection, error)
}

const persistentGuard = "/etc/wayfinder-strict.nft"

func init() {
	ports.RegisterModule(ports.Module{
		Name: "strict-proxy", Order: ports.OrderIntegration + 10, Start: startModule,
	})
	ports.RegisterCommand(ports.Command{Name: "strict-proxy-local", Summary: "独立网络命名空间内部检查", Run: localCommand})
	apiregistry.Handle(apiregistry.EpStrictDevicesList, listHandler)
	apiregistry.Handle(apiregistry.EpStrictDevicesCreate, createHandler)
	apiregistry.Handle(apiregistry.EpStrictDevicesUpdate, updateHandler)
	apiregistry.Handle(apiregistry.EpStrictDevicesAction, actionHandler)
	apiregistry.Handle(apiregistry.EpStrictDevicesConnections, connectionsHandler)
}

func startModule(ctx context.Context, env *ports.Env) error {
	store, err := ports.Lookup[settings.Store](env.Hub)
	if err != nil {
		return err
	}
	nodes, err := ports.Lookup[ports.NodeSource](env.Hub)
	if err != nil {
		return err
	}
	m := newManager(store, nodes, platformBackend(env.Paths), persistentGuard)
	ports.Provide[service](env.Hub, m)
	cancel := store.Subscribe(func(c settings.Change) {
		if c.Has(settings.SectionStrictDevices) || c.Has(settings.SectionChains) || c.Has(settings.SectionSubscriptions) {
			m.trigger()
		}
	})
	go func() {
		defer cancel()
		m.run(ctx)
	}()
	return nil
}

func listHandler(w http.ResponseWriter, r *http.Request) error {
	s, err := ports.Use[service](r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, s.list())
}

func createHandler(w http.ResponseWriter, r *http.Request) error {
	s, err := ports.Use[service](r.Context())
	if err != nil {
		return err
	}
	var body model.StrictDeviceInput
	if err := apiregistry.DecodeJSON(r, &body); err != nil {
		return err
	}
	out, err := s.create(r.Context(), body)
	if err != nil {
		return err
	}
	return apiregistry.Created(w, out)
}

func updateHandler(w http.ResponseWriter, r *http.Request) error {
	s, err := ports.Use[service](r.Context())
	if err != nil {
		return err
	}
	var body model.StrictDeviceChange
	if err := apiregistry.DecodeJSON(r, &body); err != nil {
		return err
	}
	out, err := s.update(r.Context(), r.PathValue("id"), body)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, out)
}

func actionHandler(w http.ResponseWriter, r *http.Request) error {
	s, err := ports.Use[service](r.Context())
	if err != nil {
		return err
	}
	var body model.StrictActionRequest
	if err := apiregistry.DecodeJSON(r, &body); err != nil {
		return err
	}
	out, err := s.action(r.Context(), r.PathValue("id"), body)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, out)
}

func connectionsHandler(w http.ResponseWriter, r *http.Request) error {
	s, err := ports.Use[service](r.Context())
	if err != nil {
		return err
	}
	out, err := s.connectionList(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return apiregistry.OK(w, out)
}
