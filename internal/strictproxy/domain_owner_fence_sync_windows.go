//go:build windows

package strictproxy

import "os"

// Windows requires file Sync, close and root-relative identity/content readback
// in the common path. Standard users are not required to flush a directory
// handle. Directory-metadata and power-loss durability are not established.
func syncDomainFenceParent(_ *os.Root) error { return nil }
