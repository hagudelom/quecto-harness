package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestImmediateCopyCleanupKeepsTemporaryMetadata(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "note"), "work")
	saved := linkFile
	t.Cleanup(func() { linkFile = saved })
	var name string
	linkFile = func(r *os.Root, tmp, rel string) error {
		name = tmp
		if err := os.WriteFile(filepath.Join(dst, tmp, "..namedfork", "rsrc"), []byte("fork"), 0600); err != nil {
			t.Fatal(err)
		}
		return os.ErrPermission
	}
	c := carryWith(t, src, dst, filepath.Join(t.TempDir(), "carry"))
	if len(c.InterruptedNames) != 1 || c.InterruptedNames[0] != name {
		t.Fatalf("Retained names = %v", c.InterruptedNames)
	}
	if data, err := os.ReadFile(filepath.Join(dst, name, "..namedfork", "rsrc")); err != nil || string(data) != "fork" {
		t.Fatalf("Resource fork = %q, %v", data, err)
	}
}

type failedCopyRead struct{ addFork func() }

func (r failedCopyRead) Read([]byte) (int, error) {
	r.addFork()
	return 0, errors.New("copy interrupted")
}

func TestFailedDirectCopyKeepsPartialMetadata(t *testing.T) {
	dst := t.TempDir()
	to, err := os.OpenRoot(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer to.Close()
	name := "note"
	fork := filepath.Join(dst, name, "..namedfork", "rsrc")
	read := failedCopyRead{func() {
		if err := os.WriteFile(fork, []byte("retained"), 0600); err != nil {
			t.Fatal(err)
		}
	}}
	log, err := openTemps(filepath.Join(t.TempDir(), "carry"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.f.Close()
	if err := fillNew(to, name, read, 0600, log, false); err == nil {
		t.Fatal("Expected a copy failure")
	}
	names, err := InspectCarry(nil, to, log.f.Name())
	if err != nil || len(names) != 1 || names[0] != name {
		t.Fatalf("Retained names = %v, %v", names, err)
	}
	if got, err := os.ReadFile(fork); err != nil || string(got) != "retained" {
		t.Fatalf("Resource fork = %q, %v", got, err)
	}
}
