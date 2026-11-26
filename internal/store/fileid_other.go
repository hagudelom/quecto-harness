//go:build !unix

package store

import "os"

// FileID is empty where the system gives no stable identity for a file, and
// a check by identity then rests on the path alone.
func FileID(os.FileInfo) string { return "" }
