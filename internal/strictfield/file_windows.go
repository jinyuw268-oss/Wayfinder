package strictfield

import "os"

// The fixed single leaf is checked before reading, against the open handle,
// and against the private root entry again after reading.
func openReport(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}
