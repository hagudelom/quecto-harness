package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
