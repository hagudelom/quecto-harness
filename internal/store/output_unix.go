//go:build darwin || linux

package store

import (
	"fmt"
	"os"
	"syscall"
)

func markerIdentity(info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	t := statChangeTime(st)
	return fmt.Sprintf("%x-%x-%x", st.Ino, t.Sec, t.Nsec)
}

func removeEmptyOutput(path string) error { return syscall.Rmdir(path) }
