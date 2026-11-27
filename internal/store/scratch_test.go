package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A scratch folder is new, empty, private and named by its date.
func TestMintScratchMakesAPrivateFolder(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scratch-workspaces")
	now := time.Date(2026, 11, 26, 23, 30, 0, 0, time.FixedZone("x", -5*3600))
	dir, err := MintScratch(root, now)
	if err != nil {
		t.Fatal(err)
	}
	if !scratchName.MatchString(filepath.Base(dir)) || filepath.Base(dir)[8:18] != "2026-11-27" {
		t.Errorf("name = %s, want scratch-<UTC date>-<hex>", filepath.Base(dir))
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("mode = %v, %v, want 0700", info.Mode().Perm(), err)
	}
	if !IsScratch(root, dir) || IsScratch(root, filepath.Join(dir, "sub")) || IsScratch(root, root) {
		t.Error("IsScratch does not tell the folder itself apart")
	}
	if !InScratchRoot(root, filepath.Join(dir, "a")) || InScratchRoot(root, t.TempDir()) {
		t.Error("InScratchRoot does not tell the root's contents apart")
	}
}

// A sweep removes only folders no session holds, dated after it first ran,
// once they have sat unused long enough.
func TestSweepTakesOnlyOrphansPastTheirTime(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	old := now.Add(-8 * 24 * time.Hour)
	mk := func(name string, file bool, at time.Time) string {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if file {
			f := filepath.Join(dir, "a.txt")
			if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			os.Chtimes(f, at, at)
		}
		os.Chtimes(dir, at, at)
		return dir
	}
	held := mk("scratch-2026-12-01-aaaaaa", false, old)
	emptyOld := mk("scratch-2026-12-01-bbbbbb", false, now.Add(-2*time.Hour))
	emptyNew := mk("scratch-2026-12-01-cccccc", false, now.Add(-10*time.Minute))
	fullOld := mk("scratch-2026-12-01-dddddd", true, old)
	fullNew := mk("scratch-2026-12-01-eeeeee", true, now.Add(-24*time.Hour))
	early := mk("scratch-2026-11-01-ffffff", false, old)
	other := mk("projects", false, old)

	removed := Sweep(root, []string{held}, since, now)
	gone := map[string]bool{}
	for _, d := range removed {
		gone[filepath.Base(d)] = true
	}
	for dir, want := range map[string]bool{held: false, emptyOld: true, emptyNew: false, fullOld: true, fullNew: false, early: false, other: false} {
		if gone[filepath.Base(dir)] != want {
			t.Errorf("%s removed = %v, want %v", filepath.Base(dir), !want, want)
		}
		if _, err := os.Stat(dir); (err == nil) == want {
			t.Errorf("%s on disk after the sweep = %v", filepath.Base(dir), err == nil)
		}
	}
}

// A move copies new files and leaves a file the new folder already has, a
// dependency folder, repository metadata and links where they are.
func TestCarryKeepsWhatIsThere(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	write := func(path, body string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(src, "a.txt"), "new")
	write(filepath.Join(src, "sub", "b.txt"), "b")
	write(filepath.Join(src, "node_modules", "x", "i.js"), "x")
	write(filepath.Join(src, ".git", "HEAD"), "ref")
	if err := os.Symlink("/etc/hosts", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dst, "a.txt"), "mine")

	c, err := CarryScratch(src, dst)
	if err != nil {
		t.Fatal(err)
	}
	want := Carried{Copied: 1, There: 1, Held: 2, Dependencies: 1}
	if c != want {
		t.Errorf("carried = %+v, want %+v", c, want)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "a.txt")); string(b) != "mine" {
		t.Errorf("the file already there = %q, want it kept", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "sub", "b.txt")); string(b) != "b" {
		t.Errorf("the new file = %q", b)
	}
	for _, name := range []string{"node_modules", ".git", "link"} {
		if _, err := os.Lstat(filepath.Join(dst, name)); err == nil {
			t.Errorf("%s was copied", name)
		}
	}
	// A second run finds everything there and copies nothing.
	if again, _ := CarryScratch(src, dst); again.Copied != 0 || again.There != 2 {
		t.Errorf("the second copy = %+v", again)
	}
}

// A link in the destination does not lead a copy out of it, a worktree's
// .git file stays behind, and a source that is gone is an error rather than
// an empty result.
func TestCarryStaysInTheDestination(t *testing.T) {
	src, dst, elsewhere := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, "sub", "b.txt"), "b")
	writeFile(t, filepath.Join(src, ".git"), "gitdir: /x")
	if err := os.Symlink(elsewhere, filepath.Join(dst, "sub")); err != nil {
		t.Fatal(err)
	}
	c, err := CarryScratch(src, dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "b.txt")); err == nil {
		t.Error("the copy followed a link out of the destination")
	}
	if c.Held != 1 || c.Failed != 1 || c.Copied != 0 {
		t.Errorf("carried = %+v", c)
	}
	if _, err := os.Lstat(filepath.Join(dst, ".git")); err == nil {
		t.Error("the .git file was copied")
	}
	entries, _ := os.ReadDir(dst)
	for _, e := range entries {
		if e.Name() != "sub" {
			t.Errorf("the destination holds %s", e.Name())
		}
	}
	if _, err := CarryScratch(filepath.Join(src, "gone"), dst); err == nil {
		t.Error("a missing source was taken as an empty one")
	}
}

// A copied folder keeps its source's permissions, and a file whose name is
// near the longest the volume takes is still copied.
func TestCarryKeepsPermissionsAndLongNames(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(src, "private"), 0o700); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("n", 246)
	if err := os.WriteFile(filepath.Join(src, long), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := CarryScratch(src, dst)
	if err != nil {
		t.Fatal(err)
	}
	if c.Copied != 1 || c.Failed != 0 {
		t.Errorf("carried = %+v", c)
	}
	if info, err := os.Stat(filepath.Join(dst, "private")); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the folder's mode = %v, %v, want 0700", info.Mode().Perm(), err)
	}
}

// A folder that is not the one meant is put back under its name, and the one
// meant is removed with nothing left beside it.
func TestRemoveAsideChecksTheFolderOutOfTheWay(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "scratch-2026-11-26-aaaaaa")
	os.MkdirAll(filepath.Join(dir, "sub"), 0o700)
	writeFile(t, filepath.Join(dir, "sub", "a.txt"), "x")
	if err := RemoveAside(root, dir, "0:0"); err == nil {
		t.Error("a folder with another identity was removed")
	}
	// The refused folder is kept aside, whole, and out of the sweep's reach.
	kept, _ := filepath.Glob(filepath.Join(root, removalPrefix+"*", "sub", "a.txt"))
	ids, _ := filepath.Glob(filepath.Join(root, "*.id"))
	if len(kept) != 1 || len(ids) != 0 {
		t.Fatalf("kept = %v, identity files = %v", kept, ids)
	}
	os.RemoveAll(filepath.Dir(filepath.Dir(kept[0])))
	os.MkdirAll(filepath.Join(dir, "sub"), 0o700)
	writeFile(t, filepath.Join(dir, "sub", "a.txt"), "x")
	info, _ := os.Lstat(dir)
	if err := RemoveAside(root, dir, FileID(info)); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("the root still holds %d entries", len(entries))
	}
}

// A file read again after it was saved or deleted meanwhile does not come
// back into the index.
func TestRereadDoesNotBringBackASettledFile(t *testing.T) {
	dir := t.TempDir()
	id := NewID()
	if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Unread()) != 1 {
		t.Fatalf("unread = %v", s.Unread())
	}
	if err := s.Save(&Session{ID: id, Project: "/p"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(id); err != nil {
		t.Fatal(err)
	}
	s.Reread()
	if s.Has(id) || len(s.Unread()) != 0 {
		t.Errorf("has = %v, unread = %v, want the deleted session gone", s.Has(id), s.Unread())
	}
}

// A removal cut short is finished by the next sweep for the folder whose
// identity was written down; one without it, one only named like it, and one
// a session names stay. A candidate that is not a folder is kept aside rather
// than put back over whatever took its name.
func TestARemovalCutShortIsFinished(t *testing.T) {
	root := t.TempDir()
	left := filepath.Join(root, removalPrefix+"aaaaaaaaaaaa")
	os.MkdirAll(filepath.Join(left, "sub"), 0o700)
	writeFile(t, filepath.Join(left, "sub", "a.txt"), "x")
	info, _ := os.Lstat(left)
	writeFile(t, left+".id", FileID(info))
	unconfirmed := filepath.Join(root, removalPrefix+"dddddddddddd")
	foreign := filepath.Join(root, ".removal-notas")
	claimed := filepath.Join(root, removalPrefix+"cccccccccccc")
	for _, d := range []string{unconfirmed, foreign, claimed} {
		os.Mkdir(d, 0o700)
	}
	cinfo, _ := os.Lstat(claimed)
	writeFile(t, claimed+".id", FileID(cinfo))
	now := time.Now()
	Sweep(root, []string{claimed}, now.Add(-30*24*time.Hour), now)
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Errorf("a removal cut short was not finished: %v", err)
	}
	if _, err := os.Stat(left + ".id"); !os.IsNotExist(err) {
		t.Errorf("its identity file was left: %v", err)
	}
	for _, d := range []string{unconfirmed, foreign, claimed} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s was removed: %v", filepath.Base(d), err)
		}
	}

	file := filepath.Join(root, "scratch-2026-11-26-bbbbbb")
	writeFile(t, file, "x")
	finfo, _ := os.Lstat(file)
	if err := RemoveAside(root, file, FileID(finfo)); err == nil {
		t.Error("a file was taken for a folder to remove")
	}
	if _, err := os.Lstat(file); err == nil {
		t.Error("the file was put back under a name something else may hold")
	}
}

// A folder moved out of the root with a link left in its place is not
// emptied, though the link leads to the same folder.
func TestPurgeDoesNotFollowALinkOut(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	dir := filepath.Join(outside, "moved")
	os.Mkdir(dir, 0o700)
	writeFile(t, filepath.Join(dir, "keep.txt"), "x")
	info, _ := os.Lstat(dir)
	aside := filepath.Join(root, removalPrefix+"eeeeeeeeeeee")
	if err := os.Symlink(dir, aside); err != nil {
		t.Fatal(err)
	}
	if err := purge(aside, FileID(info)); err == nil {
		t.Error("a link out of the root was purged")
	}
	if _, err := os.Stat(filepath.Join(dir, "keep.txt")); err != nil {
		t.Errorf("the folder the link leads to was emptied: %v", err)
	}
}

// A folder that cannot be checked for now keeps its removal due, and the
// sweep finishes it once it can be.
func TestARemovalThatCannotBeCheckedWaits(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "scratch-2026-11-26-ffffff")
	os.Mkdir(dir, 0o700)
	writeFile(t, filepath.Join(dir, "a.txt"), "x")
	info, _ := os.Lstat(dir)
	os.Chmod(dir, 0o400)
	t.Cleanup(func() {
		matches, _ := filepath.Glob(filepath.Join(root, "*"))
		for _, m := range matches {
			os.Chmod(m, 0o700)
		}
	})
	if err := RemoveAside(root, dir, FileID(info)); err == nil {
		t.Fatal("a folder that could not be opened was reported removed")
	}
	ids, _ := filepath.Glob(filepath.Join(root, removalPrefix+"*.id"))
	if len(ids) != 1 {
		t.Fatalf("identity files = %v, want the one kept for a retry", ids)
	}
	os.Chmod(strings.TrimSuffix(ids[0], ".id"), 0o700)
	now := time.Now()
	Sweep(root, nil, now.Add(-30*24*time.Hour), now)
	if left, _ := os.ReadDir(root); len(left) != 0 {
		t.Errorf("the root still holds %d entries after the sweep", len(left))
	}
}

// writeFile writes s to path, and fails the test when it cannot.
func writeFile(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}
