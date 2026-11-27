//go:build !darwin && !linux

package store

import "os"

func sameChangeTime(a, b os.FileInfo) bool { return false }
