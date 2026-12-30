package strictfield

import (
	"os"
	"syscall"
)

// Avoid waiting on a non-regular replacement during the open/stat race.
// A regular handle still has to match the private root entry.
func openReport(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
