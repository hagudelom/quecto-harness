package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDirectoryAttributesKeepTheSource(t *testing.T) {
	for _, name := range []string{".", "empty"} {
		t.Run(name, func(t *testing.T) {
			src, dst := t.TempDir(), t.TempDir()
			if err := os.Mkdir(filepath.Join(src, "empty"), 0700); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("xattr", "-w", "com.quecto.test", "value", filepath.Join(src, name)).CombinedOutput(); err != nil {
				t.Skipf("Cannot write a directory attribute: %s (%v)", out, err)
			}
			c, err := CarryScratch(src, dst)
			if err != nil {
				t.Fatal(err)
			}
			if c.Complete() || c.Attrs != 1 {
				t.Errorf("Copy with directory metadata = %+v", c)
			}
			if err := sameCopy(src, dst); err == nil {
				t.Fatal("A directory missing metadata matched")
			}
		})
	}
}

// A file with an access control list is not lost to the sweep: the copy is
// not called whole, so its folder stays, or it goes to the trash with the list.
func TestAnACLIsNotLostToTheSweep(t *testing.T) {
	home := useTrash(t)
	root, dst := t.TempDir(), t.TempDir()
	l := NewScratchLedger(t.TempDir(), root, "1:1")
	dir, err := MintScratch(root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "note"), "x")
	if out, err := exec.Command("chmod", "+a", "group:everyone allow read", filepath.Join(dir, "note")).CombinedOutput(); err != nil {
		t.Skipf("Cannot add an access control list: %s (%v)", out, err)
	}
	info, _ := os.Lstat(dir)
	if err := l.Own(dir, "s1", info); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	c, err := CarryScratch(dir, dst)
	if err != nil {
		t.Fatal(err)
	}
	if c.Complete() || c.Attrs != 1 {
		t.Errorf("a copy without the access control list = %+v", c)
	}
	if c.Complete() {
		if err := l.Order(dir, "s1", RemoveCopied, dst, began); err != nil {
			t.Fatal(err)
		}
	}
	l.Sweep(nil, time.Now().Add(8*24*time.Hour))
	path := keptOrTrashed(t, dir, home, "note")
	out, err := exec.Command("ls", "-le", path).CombinedOutput()
	if path == "" || err != nil || !strings.Contains(string(out), "everyone allow read") {
		t.Fatalf("%q after the sweep: %s %v", path, out, err)
	}
}
