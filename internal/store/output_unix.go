//go:build darwin || linux

package store

import (
	"fmt"
	"os"
	"syscall"
)

func outputIdentity(info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%x-%x", st.Dev, st.Ino)
}

func removeEmptyOutput(path string) error { return syscall.Rmdir(path) }
