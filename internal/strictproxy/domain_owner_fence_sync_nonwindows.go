//go:build !windows

package strictproxy

import (
	"errors"
	"os"
)

type domainFenceDir interface {
	Sync() error
	Close() error
}

func syncDomainFenceParent(root *os.Root) error {
	return commitDomainFenceDir(func() (domainFenceDir, error) { return root.Open(".") })
}

func commitDomainFenceDir(open func() (domainFenceDir, error)) error {
	dir, err := open()
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
