//go:build !linux

package strictproxy

import "wayfinder/internal/ports"

func platformBackend(ports.Paths) backend { return unsupportedBackend{} }
