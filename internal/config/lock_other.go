//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package config

// LockState takes nothing where the system has no advisory file lock, so a
// second server on the same state directory is not refused there.
func LockState(home string) (release func(), err error) { return func() {}, nil }
