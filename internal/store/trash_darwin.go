package store

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"unsafe"
)

// homeTrash is the trash in the home folder, which macOS uses for the boot volume.
func homeTrash() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".Trash")
}

// trashOf is the trash for a folder on the volume info names: the home trash
// on the home volume, or .Trashes/<uid> at the top of another. Neither is
// made here; one that is missing leaves the folder where it is.
func trashOf(path string, info os.FileInfo) (trashCan, error) {
	dev, ok := device(info)
	if !ok {
		return trashCan{}, errNoTrash
	}
	if home := TrashHome(); home != "" && ownFolder(home, dev) {
		return trashCan{files: home}, nil
	}
	if top := TrashTop(path); top != "" {
		dir := filepath.Join(top, ".Trashes", strconv.Itoa(os.Getuid()))
		if ownFolder(dir, dev) {
			return trashCan{files: dir}, nil
		}
	}
	return trashCan{}, errNoTrash
}

// renameNoReplace renames from to to, and fails with EEXIST rather than
// replace anything at to.
func renameNoReplace(from, to string) error {
	const (
		sysRenameatxNP = 488
		atFDCWD        = -2
		renameExcl     = 0x4
	)
	a, err := syscall.BytePtrFromString(from)
	if err != nil {
		return err
	}
	b, err := syscall.BytePtrFromString(to)
	if err != nil {
		return err
	}
	fd := atFDCWD
	_, _, errno := syscall.Syscall6(sysRenameatxNP, uintptr(fd), uintptr(unsafe.Pointer(a)), uintptr(fd), uintptr(unsafe.Pointer(b)), renameExcl, 0)
	if errno != 0 {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: errno}
	}
	return nil
}
