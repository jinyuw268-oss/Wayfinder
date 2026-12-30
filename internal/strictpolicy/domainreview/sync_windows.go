//go:build windows

package domainreview

import "os"

// Windows does not support directory fsync through os.File. No claim of
// physical power-loss durability is made here.
func syncLedgerDir(_ *os.Root) error { return nil }
