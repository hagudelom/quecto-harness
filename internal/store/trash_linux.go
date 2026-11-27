package store

import "os"

// homeTrash is the freedesktop home trash.
func homeTrash() string { return xdgHomeTrash() }

// trashOf is the freedesktop trash for a folder on the volume info names:
// the home trash on its own volume, or the trash at the top of another.
func trashOf(path string, info os.FileInfo) (trashCan, error) {
	dev, ok := device(info)
	if !ok {
		return trashCan{}, errNoTrash
	}
	if home := TrashHome(); home != "" {
		if c, ok := xdgCan(home, dev, ""); ok {
			return c, nil
		}
	}
	if top := TrashTop(path); top != "" {
		if c, ok := xdgTopCan(top, dev); ok {
			return c, nil
		}
	}
	return trashCan{}, errNoTrash
}
