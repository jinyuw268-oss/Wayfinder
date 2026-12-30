//go:build !linux && !windows

package strictfield

import "os"

func openReport(root *os.Root, name string) (*os.File, error) {
	return nil, errFileConfiguration
}
