//go:build unix

package store

import (
	"fmt"
	"os"
	"syscall"
)

// FileID names a file by its device and inode, which survive a restart and
// change when another file is put under the same name. Empty when the system
// does not say.
func FileID(info os.FileInfo) string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino)
}

// removeEmptyDir removes path only if it is an empty folder, never a file
// or a folder with anything in it.
func removeEmptyDir(path string) error { return syscall.Rmdir(path) }

// KnowsFileID reports whether FileID names files here, which removing a
// scratch folder depends on.
const KnowsFileID = true
