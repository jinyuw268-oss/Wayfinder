//go:build !windows

package domainreview

import "os"

func syncLedgerDir(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}
