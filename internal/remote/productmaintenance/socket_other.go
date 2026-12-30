//go:build !linux

package productmaintenance

import "context"

func Client(bool, string, uint32) (func(context.Context, Request) (Preview, error), error) {
	return nil, ErrOff
}

func CatalogClient(bool, string, uint32) (func(context.Context, CatalogRequest) (Catalog, error), error) {
	return nil, ErrOff
}

func ReadGrantFile(string, int) ([]byte, error) {
	return nil, ErrOff
}
