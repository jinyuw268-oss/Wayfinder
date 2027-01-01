//go:build !linux || android

package cfsetup

import (
	"context"
	"net/http"
)

func CleanupInterrupted(uid, gid uint32) error { return errUnavailable }
func supported() bool                          { return false }
func login(context.Context, Config, *http.Client, func(string)) (grant, string) {
	return grant{}, "unavailable"
}
