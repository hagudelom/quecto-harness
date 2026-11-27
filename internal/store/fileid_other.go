//go:build !unix

package store

import "os"

// FileID is empty where the system gives no stable identity for a file, and
// a check by identity then rests on the path alone.
func FileID(os.FileInfo) string { return "" }

// removeEmptyDir removes path, which a caller has just emptied. With no file
// identity no folder passes the check before it, so it is not reached.
func removeEmptyDir(path string) error { return os.Remove(path) }

// KnowsFileID reports whether FileID names files here. It does not, so no
// scratch folder is removed.
const KnowsFileID = false
