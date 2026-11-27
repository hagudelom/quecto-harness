package store

import (
	"strings"
	"syscall"
	"unsafe"
)

// flistxattr writes the names of the extended attributes of fd into buf, or
// with an empty buf reports the room they need.
func flistxattr(fd uintptr, buf []byte) (int, error) {
	var p unsafe.Pointer
	if len(buf) > 0 {
		p = unsafe.Pointer(&buf[0])
	}
	n, _, errno := syscall.Syscall6(syscall.SYS_FLISTXATTR, fd, uintptr(p), uintptr(len(buf)), 0, 0, 0)
	if errno != 0 {
		return 0, errno
	}
	return int(n), nil
}

// systemAttr reports whether name is the tag naming the app that wrote a
// file, which the system puts on the copy as well.
func systemAttr(name string) bool { return strings.EqualFold(name, "com.apple.provenance") }
