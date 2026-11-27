package store

import (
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
	n, _, errno := syscall.Syscall(syscall.SYS_FLISTXATTR, fd, uintptr(p), uintptr(len(buf)))
	if errno != 0 {
		return 0, errno
	}
	return int(n), nil
}

// Security attributes can differ between the source and the new inode.
func systemAttr(string) bool { return false }
