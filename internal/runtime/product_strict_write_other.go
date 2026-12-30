//go:build !linux

package runtime

import (
	"context"

	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/productwrite"
)

// OpenProductStrictWrite cannot enable writes without the audited Linux guard.
func OpenProductStrictWrite(context.Context, ProductStrictWriteOptions) (*productwrite.Service, error) {
	return nil, changeplan.ErrOff
}
