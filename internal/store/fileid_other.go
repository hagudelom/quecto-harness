//go:build !unix

package store

import "os"

// FileID is empty where the system gives no stable identity for a file, and
// a check by identity then rests on the path alone.
func FileID(os.FileInfo) string { return "" }

// removeEmptyDir removes path, which a caller has just emptied. Without an
// identity to check, RemoveAside keeps every folder, so this is not reached.
func removeEmptyDir(path string) error { return os.Remove(path) }
