//go:build !linux && !windows

package trustprep

import "os"

func privateMode(_ os.FileMode, _ bool) bool { return false }
func isSamePath(a, b string) bool            { return a == b }
func takeLock(_ *os.File) error              { return ErrUnsafe }
func replaceDurable(_, _ string) error       { return ErrUnsafe }
func syncParent(_ string) error              { return ErrUnsafe }
