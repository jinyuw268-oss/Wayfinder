package strictproxy

import (
	"context"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// ProductReadStatus returns only the existing local check. The caller must
// project identifiers/state and must not forward this raw local structure.
func ProductReadStatus(ctx context.Context) (model.StrictDeviceList, error) {
	s, err := ports.Use[service](ctx)
	if err != nil || ctx.Err() != nil {
		return model.StrictDeviceList{}, model.NewError(model.CodeUnavailable, "strict observations unavailable")
	}
	return s.list(), nil
}
