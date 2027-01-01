//go:build android && cgo

package main

/*
#include <stdint.h>
*/
import "C"

import (
	"unsafe"
	"wayfinder/internal/remote/localsetup/mobile"
)

var bridge = mobile.New()

//export SetupExchange
func SetupExchange(input *C.uchar, n C.int, password *C.uchar, size C.int, out *C.uchar, limit C.int) (written C.int) {
	if n < 1 || n > 4096 || size < 0 || size > 256 || input == nil || password == nil || out == nil || limit != 256<<10 {
		return 0
	}
	request := unsafe.Slice((*byte)(unsafe.Pointer(input)), int(n))
	secret := unsafe.Slice((*byte)(unsafe.Pointer(password)), int(size))
	defer func() {
		clear(secret)
		clear(request)
		if recover() != nil {
			written = 0
		}
	}()
	answer := bridge.Exchange(request, secret)
	defer clear(answer)
	if len(answer) > int(limit) {
		return 0
	}
	return C.int(copy(unsafe.Slice((*byte)(unsafe.Pointer(out)), int(limit)), answer))
}

//export SetupClose
func SetupClose(handle C.int64_t) { bridge.Close(int64(handle)) }

func main() {}
