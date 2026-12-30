//go:build !linux

package strictproxy

func NewLinuxRoundAuthority(FixedLinuxProfile, ...FixedDevice) (LocalRoundAuthority, error) {
	return nil, errUnsupported
}
