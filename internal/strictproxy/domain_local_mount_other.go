//go:build !linux

package strictproxy

import (
	"context"
	"wayfinder/internal/ports"
)

func mountPlatformDomain(context.Context, *ports.Env, *manager) error { return nil }
