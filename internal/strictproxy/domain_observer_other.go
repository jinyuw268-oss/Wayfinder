//go:build !linux

package strictproxy

import (
	"wayfinder/internal/ports"
	"wayfinder/internal/strictprobe"
)

// No local observation receiver is available on unsupported platforms.
func RegisterDomainLocalObservationAuthority(*ports.Hub, DomainLocalObservationAuthority) error {
	return strictprobe.ErrRoundUnavailable
}
