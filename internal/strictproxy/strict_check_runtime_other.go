//go:build !linux

package strictproxy

import (
	"context"

	"wayfinder/internal/strictchecks"
)

type CheckRuntime struct{}

func (*CheckRuntime) WithBinding(context.Context, string, func(string, string, uint64, uint64) error) error {
	return errCheckBinding
}

func (*CheckRuntime) WithSnapshot(context.Context, string, func(strictchecks.PassiveGatewaySnapshot) error) error {
	return errCheckBinding
}
func (*CheckRuntime) ExplainBinding(context.Context, string, uint64) error { return nil }
