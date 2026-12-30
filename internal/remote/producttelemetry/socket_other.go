//go:build !linux

package producttelemetry

import "context"

func ReaderFrom(string, int) (Read, error)                                  { return nil, ErrOff }
func ServeTo(context.Context, string, int, int, Read) (func() error, error) { return nil, ErrOff }

func Serve(context.Context, string, Read) (func() error, error) { return nil, ErrOff }
func Reader(string) (Read, error)                               { return nil, ErrOff }
