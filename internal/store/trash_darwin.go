package store

import (
	"os"
	"path/filepath"
	"strconv"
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
		shared := filepath.Join(top, ".Trashes")
		dir := filepath.Join(shared, strconv.Itoa(os.Getuid()))
		if info, err := os.Lstat(shared); err == nil && info.IsDir() && ownFolder(dir, dev) {
			return trashCan{files: dir}, nil
		}
	}
	return trashCan{}, errNoTrash
}

func renameNoReplace(from, to string) error {
	const sysRenameatxNP, atFDCWD, renameExcl = 488, -2, 0x4
	return exclusiveRename(sysRenameatxNP, atFDCWD, renameExcl, from, to)
}
