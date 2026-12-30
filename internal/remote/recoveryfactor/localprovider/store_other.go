//go:build !linux

package localprovider

import "context"

// The independent factor requires the validated Linux durability backend.
func Open(context.Context, bool, bool, string, Profile, LocalApproval) (*Provider, error) {
	return nil, ErrUnavailable
}
