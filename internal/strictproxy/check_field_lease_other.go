//go:build !linux

package strictproxy

import (
	"context"
	"wayfinder/internal/strictchecks"
)

func (*CheckRuntime) WithFieldLease(context.Context, string, func(strictchecks.FieldLease) error) error {
	return errCheckBinding
}
