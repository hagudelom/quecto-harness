//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// LockState takes the state directory home for this process until release is
// called or the process ends, however it ends. A second taker is refused.
func LockState(home string) (release func(), err error) {
	path := filepath.Join(home, "lock")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("Open %s: check the permissions on the state directory: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("Another quecto-harness is already running on the state in %s: stop it first, or pass --home to use another state directory", home)
		}
		return nil, fmt.Errorf("Lock %s: %w", path, err)
	}
	return func() { f.Close() }, nil
}
