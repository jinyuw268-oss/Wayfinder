package httpserver

import (
	"context"
	"net/http"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/buildinfo"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/timezone"
)

// 本包自己实现的接口:健康检查、构建信息(带生效时区)、事件流。
func init() {
	apiregistry.Handle(apiregistry.EpHealth, func(w http.ResponseWriter, r *http.Request) error {
		return apiregistry.OK(w, model.Health{OK: true})
	})
	apiregistry.Handle(apiregistry.EpMeta, func(w http.ResponseWriter, r *http.Request) error {
		m := buildinfo.Meta()
		m.TimeZone = timezone.Current(r.Context())
		return apiregistry.OK(w, m)
	})
	apiregistry.HandleStream(apiregistry.EpEvents, func(ctx context.Context, sw apiregistry.StreamWriter, r *http.Request) error {
		bus, err := ports.Use[ports.Bus](ctx)
		if err != nil {
			return err
		}
		events, cancel := bus.Subscribe(64)
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return nil
			case e, ok := <-events:
				if !ok {
					return nil
				}
				if err := sw.Send(ctx, e); err != nil {
					return err
				}
			}
		}
	})
}
