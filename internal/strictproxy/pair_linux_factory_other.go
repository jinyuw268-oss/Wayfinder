//go:build !linux

package strictproxy

import "wayfinder/internal/ports"

func NewLinuxPairLocalOwnerProvider(ports.Paths, PairLinuxAuthority) (PairLocalOwnerProvider, error) {
	return nil, errUnsupported
}
