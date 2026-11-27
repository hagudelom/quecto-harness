//go:build darwin || linux

package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestSlowCacheReadsLeaveTheManagerAvailable(t *testing.T) {
	for _, op := range []string{"status", "offer"} {
		t.Run(op, func(t *testing.T) {
			s := fakeServer("remote")
			s.Command = "/no/such/server"
			m := newTestManager(t, s)
			if err := os.MkdirAll(m.cacheDir, 0700); err != nil {
				t.Fatal(err)
			}
			path := m.cachePath(s.Name)
			if err := syscall.Mkfifo(path, 0600); err != nil {
				t.Fatal(err)
			}
			var offered []Offered
			done := make(chan struct{})
			go func() {
				defer close(done)
				if op == "status" {
					m.Status()
				} else {
					offered, _ = m.Tools(context.Background(), "")
				}
			}()
			var writer *os.File
			waitFor(t, func() bool {
				var err error
				writer, err = os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
				if err != nil && !errors.Is(err, syscall.ENXIO) {
					t.Fatal(err)
				}
				return err == nil
			})
			available := make(chan struct{})
			go func() {
				m.Server(s.Name)
				if op == "offer" {
					m.Configure(nil)
				}
				close(available)
			}()
			select {
			case <-available:
			case <-time.After(time.Second):
				t.Error("A cache read blocked the configuration lookup")
			}
			defer writer.Close()
			if _, err := fmt.Fprintf(writer, `{"launch":"%s","tools":[{"name":"old"}]}`, m.launchDigest(s, keyFor(s, ""))); err != nil {
				t.Fatal(err)
			}
			writer.Close()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("Cache reader did not finish")
			}
			if len(offered) > 0 {
				t.Errorf("Removed server offered %s", wires(offered))
			}
			select {
			case <-available:
			case <-time.After(time.Second):
				t.Fatal("Configuration lookup did not finish")
			}
		})
	}
}
