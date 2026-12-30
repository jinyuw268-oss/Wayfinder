//go:build !linux

package main

import (
	"context"
	"wayfinder/internal/ports"
)

type strictDomainConsole struct{}

func openStrictDomainConsole(context.Context, *ports.Hub) (*strictDomainConsole, error) {
	return nil, errStrictDomainLocalHost
}
func (*strictDomainConsole) start(context.Context) error { return errStrictDomainLocalHost }
func (*strictDomainConsole) close()                      {}
