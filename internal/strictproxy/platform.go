package strictproxy

import (
	"context"
	"errors"

	"wayfinder/internal/model"
)

type backend interface {
	Supported() bool
	InstallGuard(context.Context, []byte) error
	GuardPresent(context.Context, []identity) bool
	Start(context.Context, model.StrictDevice, kernelConfig) (instance, error)
}

type instance interface {
	Alive() bool
	Lease(ctx context.Context, open bool) error
	Check(ctx context.Context, reportIP bool) (string, error)
	Online(context.Context) bool
	Connections(context.Context) ([]model.StrictDeviceConnection, error)
	Close(context.Context)
}

type unsupportedBackend struct{}

var errUnsupported = errors.New("OpenWrt 独立保护服务尚未安装或不可用")

func (unsupportedBackend) Supported() bool                               { return false }
func (unsupportedBackend) InstallGuard(context.Context, []byte) error    { return errUnsupported }
func (unsupportedBackend) GuardPresent(context.Context, []identity) bool { return false }
func (unsupportedBackend) Start(context.Context, model.StrictDevice, kernelConfig) (instance, error) {
	return nil, errUnsupported
}
