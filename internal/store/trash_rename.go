//go:build !darwin

package store

import (
	"errors"
	"io/fs"
	"os"
)

// renameNoReplace renames from to to when nothing is at to. The check and the
// rename are two steps here; in a freedesktop trash the record made first
// reserves the name.
func renameNoReplace(from, to string) error {
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		if err == nil {
			err = &os.LinkError{Op: "rename", Old: from, New: to, Err: fs.ErrExist}
		}
		return err
	}
	return os.Rename(from, to)
}
