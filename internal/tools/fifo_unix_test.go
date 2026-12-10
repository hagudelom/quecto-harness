//go:build unix

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A named pipe in the project, or a link to one, is never opened, since that
// waits for a writer. grep passes over it, read and the file panel refuse it,
// and a write over it neither reads it first nor counts as following a read.
func TestPipesAreNotOpened(t *testing.T) {
	base := t.TempDir()
	r := testRoot(t, base)
	if err := os.WriteFile(filepath.Join(base, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(base, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("pipe", filepath.Join(base, "pipe_link")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	within := func(name string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); fn() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s is still waiting on the pipe", name)
		}
	}

	within("grep", func() {
		res, err := r.Find(ctx, json.RawMessage(`{"text":"hello"}`))
		if err != nil || !strings.Contains(res.Output, "a.txt:1: hello") {
			t.Errorf("grep = %q, %v", res.Output, err)
		}
	})
	within("read", func() {
		r.Seen = NewSeen()
		_, err := r.ReadFile(ctx, json.RawMessage(`{"path":"pipe"}`))
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("read = %v", err)
		}
		_, err = r.WriteFile(ctx, json.RawMessage(`{"path":"pipe","content":"x"}`))
		if err == nil || !strings.Contains(err.Error(), "has not been read") {
			t.Errorf("write after a refused read = %v", err)
		}
		r.Seen = nil
	})
	within("the file panel", func() {
		if _, err := ViewFile(base, "pipe", 1<<20); !errors.Is(err, ErrNotFile) {
			t.Errorf("view = %v", err)
		}
	})
	within("write", func() {
		res, err := r.WriteFile(ctx, json.RawMessage(`{"path":"pipe_link","content":"x\n"}`))
		if err != nil {
			t.Errorf("write = %v", err)
		} else if res.Meta != nil {
			t.Errorf("a pipe was counted as text: %v", res.Meta)
		}
	})
}
