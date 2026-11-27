//go:build !darwin && !linux

package store

import "os"

func sameChangeTime(a, b os.FileInfo) bool { return false }

func outputIdentity(os.FileInfo) string { return "" }
func removeEmptyOutput(string) error    { return os.ErrInvalid }
